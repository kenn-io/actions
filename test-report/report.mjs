// @ts-check
import { copyFile, mkdir, mkdtemp, rm, stat, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import path from "node:path";
import * as glob from "@actions/glob";
import {
  evaluateSlowTests,
  formatSlowTestReport,
  loadAllowlist,
  parseReportFiles,
} from "./duration.mjs";

export const META_FILE = "kenn-test-report.meta";
const KINDS = new Set(["gotestsum", "vitest", "playwright"]);

/**
 * @typedef {{
 *   kind: string,
 *   suite: string,
 *   jobId: string,
 *   attempt: string,
 *   patterns: string,
 *   retentionDays?: string,
 *   maxTestSeconds?: string,
 *   slowTestAllowlist?: string,
 *   slowTestMode?: string,
 * }} ReportInput
 *
 * @typedef {{
 *   uploadArtifact(
 *     name: string,
 *     files: string[],
 *     rootDirectory: string,
 *     options?: { retentionDays?: number }
 *   ): Promise<{ id?: number, size?: number }>,
 * }} ArtifactUploader
 */

/**
 * Validates the action inputs and returns normalized metadata and artifact settings.
 * @param {ReportInput} input
 */
export function validateInputs(input) {
  const kind = input.kind.trim();
  if (!KINDS.has(kind)) {
    throw new Error(`kind must be gotestsum, vitest, or playwright, not '${kind}'`);
  }
  const suite = input.suite.trim();
  // GitHub artifact names reject control characters and these punctuation characters.
  if (suite === "" || /[\x00-\x1f\x7f"\\/:<>|*?]/.test(suite)) {
    throw new Error(`suite must be printable and contain none of " \\ / : < > | * ?`);
  }
  const jobIdRaw = input.jobId.trim();
  const jobId = Number(jobIdRaw);
  if (!/^[1-9][0-9]*$/.test(jobIdRaw) || !Number.isSafeInteger(jobId)) {
    throw new Error("job.check_run_id is unavailable, so the report cannot name its job");
  }
  const attemptRaw = input.attempt.trim();
  const attempt = Number(attemptRaw);
  if (!/^[1-9][0-9]*$/.test(attemptRaw) || !Number.isSafeInteger(attempt)) {
    throw new Error(`GITHUB_RUN_ATTEMPT must be a positive integer, not '${attemptRaw}'`);
  }
  const retentionRaw = (input.retentionDays ?? "30").trim();
  /** @type {number | undefined} */
  let retentionDays;
  if (retentionRaw !== "" && retentionRaw !== "0") {
    const parsed = Number(retentionRaw);
    if (!/^[1-9][0-9]*$/.test(retentionRaw) || !Number.isSafeInteger(parsed)) {
      throw new Error(`retention-days must be a non-negative integer, not '${retentionRaw}'`);
    }
    retentionDays = parsed;
  }
  const maxTestSecondsRaw = (input.maxTestSeconds ?? "").trim();
  /** @type {number | undefined} */
  let maxTestSeconds;
  if (maxTestSecondsRaw !== "") {
    const parsed = Number(maxTestSecondsRaw);
    if (!/^(?:\d+(?:\.\d+)?|\.\d+)$/.test(maxTestSecondsRaw) || !Number.isFinite(parsed) || parsed <= 0) {
      throw new Error(`max-test-seconds must be a positive number, not '${maxTestSecondsRaw}'`);
    }
    maxTestSeconds = parsed;
  }
  const slowTestModeRaw = (input.slowTestMode ?? "").trim() || "fail";
  if (slowTestModeRaw !== "warn" && slowTestModeRaw !== "fail") {
    throw new Error(`slow-test-mode must be warn or fail, not '${slowTestModeRaw}'`);
  }
  /** @type {"warn" | "fail"} */
  const slowTestMode = slowTestModeRaw;
  const slowTestAllowlist = (input.slowTestAllowlist ?? "").trim();
  return {
    kind,
    suite,
    jobId,
    attempt,
    retentionDays,
    maxTestSeconds,
    slowTestAllowlist,
    slowTestMode,
    name: `${kind}-${suite}-attempt-${attempt}`,
    patterns: input.patterns,
  };
}

/**
 * Returns the deepest common directory for paths, comparing whole path segments.
 * Returns "" when paths do not share a filesystem root (for example C:\ and D:\).
 * @param {string[]} paths
 * @param {typeof path.posix | typeof path.win32} [p]
 */
export function commonAncestor(paths, p = path) {
  if (paths.length === 0) return "";
  const isWin = p === path.win32;
  const parsed = paths.map((entry) => {
    const normalized = p.normalize(entry);
    const { root } = p.parse(normalized);
    const rest = normalized.slice(root.length);
    const segments = rest === "" ? [] : rest.split(p.sep).filter(Boolean);
    return { root, segments };
  });
  const firstRoot = parsed[0]?.root ?? "";
  const sameRoot = (/** @type {string} */ a, /** @type {string} */ b) =>
    isWin ? a.toLowerCase() === b.toLowerCase() : a === b;
  if (parsed.some((item) => !sameRoot(item.root, firstRoot))) return "";
  const shortest = Math.min(...parsed.map((item) => item.segments.length));
  /** @type {string[]} */
  const common = [];
  for (let index = 0; index < shortest; index++) {
    const segment = parsed[0]?.segments[index] ?? "";
    const sameSegment = (/** @type {string} */ value) =>
      isWin ? value.toLowerCase() === segment.toLowerCase() : value === segment;
    if (parsed.some((item) => !sameSegment(item.segments[index] ?? ""))) break;
    common.push(segment);
  }
  return common.length === 0 ? firstRoot : p.join(firstRoot, ...common);
}

/**
 * @param {string} dir
 * @param {string} target
 * @param {typeof path.posix | typeof path.win32} p
 */
function isInside(dir, target, p) {
  if (dir === "") return false;
  const rel = p.relative(dir, target);
  return rel !== "" && !rel.startsWith("..") && !p.isAbsolute(rel);
}

/**
 * Formats an absolute path on a non-shared root (such as C:\a\b.json vs D:\c.json)
 * as a clean relative archive path (C/a/b.json).
 * @param {string} file
 * @param {typeof path.posix | typeof path.win32} p
 */
function rootPrefixedArchivePath(file, p) {
  const normalized = p.normalize(file);
  const { root } = p.parse(normalized);
  const rest = normalized.slice(root.length);
  const rootPrefix = root
    .replaceAll(":", "")
    .split(/[\\/]+/)
    .filter(Boolean);
  const restParts = rest.split(/[\\/]+/).filter(Boolean);
  return p.join(...rootPrefix, ...restParts);
}

/**
 * Maps matched files to relative paths inside the artifact archive.
 * Mirrors upload-artifact's root calculation for matched search paths, while
 * remaining safe when files span `/` or different Windows drives.
 * @param {string[]} files
 * @param {string[]} searchPaths
 * @param {typeof path.posix | typeof path.win32} [p]
 * @returns {Array<{ source: string, relativePath: string }>}
 */
export function planArchiveEntries(files, searchPaths, p = path) {
  const isWin = p === path.win32;
  const samePath = (/** @type {string} */ a, /** @type {string} */ b) =>
    isWin ? a.toLowerCase() === b.toLowerCase() : a === b;
  const normalizedFiles = Array.from(new Set(files.map((f) => p.normalize(f)))).sort();
  if (normalizedFiles.length === 0) return [];

  /** @type {string[]} */
  const candidateRoots = [];
  for (const rawSearchPath of searchPaths) {
    const sp = p.normalize(rawSearchPath);
    if (normalizedFiles.some((f) => samePath(f, sp))) {
      candidateRoots.push(p.dirname(sp));
    } else if (normalizedFiles.some((f) => isInside(sp, f, p))) {
      candidateRoots.push(sp);
    }
  }
  // Ensure every matched file is covered even if searchPaths did not list its ancestor.
  for (const file of normalizedFiles) {
    if (!candidateRoots.some((root) => isInside(root, file, p))) {
      candidateRoots.push(p.dirname(file));
    }
  }

  const root = commonAncestor(candidateRoots, p);
  const useCommonRoot = root !== "" && normalizedFiles.every((f) => isInside(root, f, p));

  /** @type {Array<{ source: string, relativePath: string }>} */
  const entries = [];
  /** @type {Set<string>} */
  const seenArchivePaths = new Set();
  for (const source of normalizedFiles) {
    const relativePath = useCommonRoot ? p.relative(root, source) : rootPrefixedArchivePath(source, p);
    if (relativePath === "" || relativePath.startsWith("..") || p.isAbsolute(relativePath)) {
      throw new Error(`cannot compute safe archive path for '${source}'`);
    }
    if (p.basename(relativePath).toLowerCase() === META_FILE) {
      throw new Error(`matched report '${source}' conflicts with reserved metadata file '${META_FILE}'`);
    }
    const archiveKey = relativePath.split(p.sep).join("/");
    if (seenArchivePaths.has(archiveKey)) {
      throw new Error(`multiple matched reports map to the same archive path '${archiveKey}'`);
    }
    seenArchivePaths.add(archiveKey);
    entries.push({ source, relativePath });
  }
  return entries;
}

/**
 * Finds the files actions/upload-artifact would upload for patterns, using the
 * same @actions/glob options (directories expanded, ! exclusions, hidden files skipped).
 * @param {string} patterns
 * @returns {Promise<{ files: string[], searchPaths: string[] }>}
 */
export async function findReports(patterns) {
  const globber = await glob.create(patterns, {
    followSymbolicLinks: true,
    implicitDescendants: true,
    omitBrokenSymbolicLinks: true,
    excludeHiddenFiles: true,
  });
  /** @type {string[]} */
  const files = [];
  for (const found of await globber.glob()) {
    if (!(await stat(found)).isDirectory()) {
      files.push(found);
    }
  }
  return { files, searchPaths: globber.getSearchPaths() };
}

/**
 * Finds reports, stages them with kenn-test-report.meta in a temporary
 * directory, uploads the artifact, removes the staging directory, and then
 * enforces any configured per-test duration ceiling.
 * @param {ReportInput} input
 * @param {{
 *   uploader: ArtifactUploader,
 *   tempRoot?: string,
 *   workspaceRoot?: string,
 *   info?: (message: string) => void,
 *   warning?: (message: string) => void,
 *   writeSummary?: (markdown: string) => Promise<void> | void,
 *   onUploaded?: (artifact: { name: string, id: string }) => void,
 * }} options
 * @returns {Promise<{ uploaded: boolean, name: string, id: string, fileCount: number }>}
 */
export async function uploadTestReport(
  input,
  { uploader, tempRoot, workspaceRoot, info = () => {}, warning = () => {}, writeSummary, onUploaded }
) {
  const validated = validateInputs(input);
  const { files, searchPaths } = await findReports(validated.patterns);
  if (files.length === 0) {
    info(`No ${validated.kind} report matched; nothing to upload for ${validated.name}.`);
    return { uploaded: false, name: "", id: "", fileCount: 0 };
  }

  const entries = planArchiveEntries(files, searchPaths);
  const baseTemp = tempRoot || process.env.RUNNER_TEMP || tmpdir();
  await mkdir(baseTemp, { recursive: true });
  const stageDir = await mkdtemp(path.join(baseTemp, "kenn-test-report-"));

  let id = "";
  try {
    /** @type {string[]} */
    const stagedFiles = [];
    for (const entry of entries) {
      const destination = path.join(stageDir, entry.relativePath);
      await mkdir(path.dirname(destination), { recursive: true });
      await copyFile(entry.source, destination);
      stagedFiles.push(destination);
    }

    const metaPath = path.join(stageDir, META_FILE);
    const record = {
      version: 1,
      kind: validated.kind,
      suite: validated.suite,
      job_id: validated.jobId,
      run_attempt: validated.attempt,
    };
    await writeFile(metaPath, `${JSON.stringify(record)}\n`);
    stagedFiles.push(metaPath);

    /** @type {{ retentionDays?: number }} */
    const uploadOptions = {};
    if (validated.retentionDays !== undefined) {
      uploadOptions.retentionDays = validated.retentionDays;
    }

    const response = await uploader.uploadArtifact(validated.name, stagedFiles, stageDir, uploadOptions);
    id = response.id !== undefined ? String(response.id) : "";
    info(
      `Uploaded ${validated.name} (${entries.length} report file${entries.length === 1 ? "" : "s"}, artifact ID ${id || "unknown"}).`
    );
    onUploaded?.({ name: validated.name, id });
  } finally {
    await rm(stageDir, { recursive: true, force: true });
  }

  if (validated.maxTestSeconds !== undefined) {
    const resolvedWorkspaceRoot = workspaceRoot ?? process.env.GITHUB_WORKSPACE ?? process.cwd();
    const allowlistPath =
      validated.slowTestAllowlist !== ""
        ? path.isAbsolute(validated.slowTestAllowlist)
          ? validated.slowTestAllowlist
          : path.resolve(resolvedWorkspaceRoot, validated.slowTestAllowlist)
        : "";
    const allowlistPatterns = allowlistPath !== "" ? await loadAllowlist(allowlistPath) : [];
    const tests = await parseReportFiles(
      validated.kind,
      entries.map((entry) => entry.source),
      { workspaceRoot: resolvedWorkspaceRoot }
    );
    const evaluation = evaluateSlowTests(tests, {
      maxTestSeconds: validated.maxTestSeconds,
      allowlistPatterns,
    });
    if (evaluation.violations.length === 0) {
      const noun = evaluation.totalTests === 1 ? "test" : "tests";
      const allowNote =
        evaluation.allowlistedCount > 0 ? `, ${evaluation.allowlistedCount} allowlisted` : "";
      info(
        `Checked ${evaluation.totalTests} ${noun} against ${validated.maxTestSeconds}s ceiling (0 violations${allowNote}).`
      );
    } else {
      const { message, summary } = formatSlowTestReport({
        suite: validated.suite,
        maxTestSeconds: validated.maxTestSeconds,
        mode: validated.slowTestMode,
        violations: evaluation.violations,
        allowlistedCount: evaluation.allowlistedCount,
      });
      if (writeSummary) {
        await writeSummary(summary);
      }
      if (validated.slowTestMode === "warn") {
        warning(message);
      } else {
        throw new Error(message);
      }
    }
  }

  return { uploaded: true, name: validated.name, id, fileCount: entries.length };
}
