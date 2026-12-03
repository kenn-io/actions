// @ts-check
import { readFile } from "node:fs/promises";
import path from "node:path";

export const SLOW_TEST_GUIDANCE =
  "To fix a slow test, shrink the fixture, inject a smaller page/batch size, use virtual time, or move performance measurements to a benchmark.";

/**
 * @typedef {{
 *   location: string,
 *   name: string,
 *   elapsedSeconds: number,
 * }} TestDuration
 *
 * @typedef {{
 *   totalTests: number,
 *   violations: TestDuration[],
 *   allowlistedCount: number,
 * }} SlowTestEvaluation
 */

/**
 * Formats a test's canonical identifier (`<location>::<name>`, or `<name>` when
 * no package/file location is present).
 * @param {{ location: string, name: string }} entry
 */
export function formatTestId(entry) {
  return entry.location !== "" ? `${entry.location}::${entry.name}` : entry.name;
}

/**
 * Normalizes a test file path to a workspace-relative POSIX path when it falls
 * inside workspaceRoot, otherwise normalizes slashes and strips leading `./`.
 * @param {string} rawPath
 * @param {string} [workspaceRoot]
 */
export function normalizeLocation(rawPath, workspaceRoot) {
  const trimmed = rawPath.trim();
  if (trimmed === "") return "";

  const isWinAbs = /^[A-Za-z]:[\\/]/.test(trimmed) || trimmed.startsWith("\\\\");
  const isPosixAbs = trimmed.startsWith("/") && !trimmed.startsWith("//");

  if (workspaceRoot) {
    const rootTrimmed = workspaceRoot.trim();
    const rootIsWinAbs = /^[A-Za-z]:[\\/]/.test(rootTrimmed) || rootTrimmed.startsWith("\\\\");
    const rootIsPosixAbs = rootTrimmed.startsWith("/") && !rootTrimmed.startsWith("//");

    if (isWinAbs && rootIsWinAbs) {
      const rel = path.win32.relative(rootTrimmed, trimmed);
      if (rel !== "" && !rel.startsWith("..") && !path.win32.isAbsolute(rel)) {
        return rel.replaceAll("\\", "/");
      }
    } else if (isPosixAbs && rootIsPosixAbs) {
      const rel = path.posix.relative(rootTrimmed, trimmed);
      if (rel !== "" && !rel.startsWith("..") && !path.posix.isAbsolute(rel)) {
        return rel;
      }
    }
  }

  let normalized = trimmed.replaceAll("\\", "/");
  while (normalized.startsWith("./")) {
    normalized = normalized.slice(2);
  }
  return normalized;
}

/**
 * Parses per-test durations from a `go test -json` / `gotestsum --jsonfile` NDJSON report.
 * Package-level summary events (without a `Test` field) are ignored.
 * @param {string} content
 * @param {string} filePath
 * @returns {TestDuration[]}
 */
export function parseGotestsumReport(content, filePath) {
  /** @type {TestDuration[]} */
  const results = [];
  const lines = content.split(/\r?\n/);
  for (let index = 0; index < lines.length; index++) {
    const line = (lines[index] ?? "").trim();
    if (line === "") continue;
    /** @type {unknown} */
    let event;
    try {
      event = JSON.parse(line);
    } catch (error) {
      const detail = error instanceof Error ? error.message : String(error);
      throw new Error(`invalid JSON in gotestsum report '${filePath}' at line ${index + 1}: ${detail}`);
    }
    if (typeof event !== "object" || event === null || Array.isArray(event)) {
      throw new Error(`expected JSON object in gotestsum report '${filePath}' at line ${index + 1}`);
    }
    const record = /** @type {Record<string, unknown>} */ (event);
    const action = record.Action;
    if (action !== "pass" && action !== "fail" && action !== "skip") continue;
    const testName = typeof record.Test === "string" ? record.Test.trim() : "";
    if (testName === "") continue;
    const elapsed = record.Elapsed;
    if (typeof elapsed !== "number" || !Number.isFinite(elapsed) || elapsed < 0) continue;
    const pkg = typeof record.Package === "string" ? record.Package.trim() : "";
    results.push({ location: pkg, name: testName, elapsedSeconds: elapsed });
  }
  return results;
}

/**
 * Parses per-test durations from a Vitest JSON reporter output file.
 * @param {string} content
 * @param {string} filePath
 * @param {string} [workspaceRoot]
 * @returns {TestDuration[]}
 */
export function parseVitestReport(content, filePath, workspaceRoot) {
  /** @type {unknown} */
  let parsed;
  try {
    parsed = JSON.parse(content);
  } catch (error) {
    const detail = error instanceof Error ? error.message : String(error);
    throw new Error(`invalid JSON in vitest report '${filePath}': ${detail}`);
  }
  if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed)) {
    throw new Error(`vitest report '${filePath}' must be a JSON object with a 'testResults' array`);
  }
  const root = /** @type {Record<string, unknown>} */ (parsed);
  if (!Array.isArray(root.testResults)) {
    throw new Error(`vitest report '${filePath}' must be a JSON object with a 'testResults' array`);
  }

  /** @type {TestDuration[]} */
  const results = [];
  for (const fileEntry of root.testResults) {
    if (typeof fileEntry !== "object" || fileEntry === null || Array.isArray(fileEntry)) continue;
    const fileRecord = /** @type {Record<string, unknown>} */ (fileEntry);
    const location =
      typeof fileRecord.name === "string" ? normalizeLocation(fileRecord.name, workspaceRoot) : "";
    if (!Array.isArray(fileRecord.assertionResults)) continue;

    for (const assertion of fileRecord.assertionResults) {
      if (typeof assertion !== "object" || assertion === null || Array.isArray(assertion)) continue;
      const item = /** @type {Record<string, unknown>} */ (assertion);
      const duration = item.duration;
      if (typeof duration !== "number" || !Number.isFinite(duration) || duration < 0) continue;

      const title = typeof item.title === "string" ? item.title.trim() : "";
      const ancestors = Array.isArray(item.ancestorTitles)
        ? item.ancestorTitles
            .filter((part) => typeof part === "string" && part.trim() !== "")
            .map((part) => part.trim())
        : [];
      const fallback = typeof item.fullName === "string" ? item.fullName.trim() : "";
      const name = title !== "" ? [...ancestors, title].join(" > ") : fallback;
      if (name === "") continue;

      results.push({ location, name, elapsedSeconds: duration / 1000 });
    }
  }
  return results;
}

/**
 * Parses per-test durations from a Playwright JSON reporter output file.
 * @param {string} content
 * @param {string} filePath
 * @param {string} [workspaceRoot]
 * @returns {TestDuration[]}
 */
export function parsePlaywrightReport(content, filePath, workspaceRoot) {
  /** @type {unknown} */
  let parsed;
  try {
    parsed = JSON.parse(content);
  } catch (error) {
    const detail = error instanceof Error ? error.message : String(error);
    throw new Error(`invalid JSON in playwright report '${filePath}': ${detail}`);
  }
  if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed)) {
    throw new Error(`playwright report '${filePath}' must be a JSON object with a 'suites' array`);
  }
  const root = /** @type {Record<string, unknown>} */ (parsed);
  if (!Array.isArray(root.suites)) {
    throw new Error(`playwright report '${filePath}' must be a JSON object with a 'suites' array`);
  }

  /** @type {TestDuration[]} */
  const results = [];

  /**
   * @param {unknown[]} suites
   * @param {string[]} ancestors
   * @param {string} inheritedFile
   */
  function walkSuites(suites, ancestors, inheritedFile) {
    for (const suiteEntry of suites) {
      if (typeof suiteEntry !== "object" || suiteEntry === null || Array.isArray(suiteEntry)) continue;
      const suite = /** @type {Record<string, unknown>} */ (suiteEntry);
      const suiteFile =
        typeof suite.file === "string" && suite.file.trim() !== "" ? suite.file.trim() : inheritedFile;
      const suiteTitle = typeof suite.title === "string" ? suite.title.trim() : "";
      const isFileSuiteTitle =
        ancestors.length === 0 &&
        suiteFile !== "" &&
        suiteTitle.replaceAll("\\", "/") === suiteFile.replaceAll("\\", "/");
      const nextAncestors =
        suiteTitle !== "" && !isFileSuiteTitle ? [...ancestors, suiteTitle] : ancestors;

      if (Array.isArray(suite.specs)) {
        for (const specEntry of suite.specs) {
          if (typeof specEntry !== "object" || specEntry === null || Array.isArray(specEntry)) continue;
          const spec = /** @type {Record<string, unknown>} */ (specEntry);
          const specFile =
            typeof spec.file === "string" && spec.file.trim() !== "" ? spec.file.trim() : suiteFile;
          const location = normalizeLocation(specFile, workspaceRoot);
          const specTitle = typeof spec.title === "string" ? spec.title.trim() : "";
          const baseName = [...nextAncestors, specTitle].filter(Boolean).join(" > ");
          if (baseName === "" || !Array.isArray(spec.tests)) continue;

          for (const testEntry of spec.tests) {
            if (typeof testEntry !== "object" || testEntry === null || Array.isArray(testEntry)) continue;
            const testRecord = /** @type {Record<string, unknown>} */ (testEntry);
            if (!Array.isArray(testRecord.results)) continue;
            const projectName =
              typeof testRecord.projectName === "string" ? testRecord.projectName.trim() : "";
            const name = projectName !== "" ? `${baseName} [${projectName}]` : baseName;

            for (const runResult of testRecord.results) {
              if (typeof runResult !== "object" || runResult === null || Array.isArray(runResult)) continue;
              const resultRecord = /** @type {Record<string, unknown>} */ (runResult);
              const duration = resultRecord.duration;
              if (typeof duration !== "number" || !Number.isFinite(duration) || duration < 0) continue;
              results.push({ location, name, elapsedSeconds: duration / 1000 });
            }
          }
        }
      }

      if (Array.isArray(suite.suites)) {
        walkSuites(suite.suites, nextAncestors, suiteFile);
      }
    }
  }

  walkSuites(root.suites, [], "");
  return results;
}

/**
 * Reads and parses all matched report files for the given format, keeping the
 * longest observed elapsed duration per `(location, name)` across retries or
 * split report files.
 * @param {string} kind
 * @param {string[]} files
 * @param {{ workspaceRoot?: string }} [options]
 * @returns {Promise<TestDuration[]>}
 */
export async function parseReportFiles(kind, files, options = {}) {
  /** @type {Map<string, TestDuration>} */
  const maxById = new Map();
  for (const filePath of files) {
    const content = await readFile(filePath, "utf8");
    /** @type {TestDuration[]} */
    let entries;
    if (kind === "gotestsum") {
      entries = parseGotestsumReport(content, filePath);
    } else if (kind === "vitest") {
      entries = parseVitestReport(content, filePath, options.workspaceRoot);
    } else if (kind === "playwright") {
      entries = parsePlaywrightReport(content, filePath, options.workspaceRoot);
    } else {
      throw new Error(`unsupported report kind '${kind}'`);
    }

    for (const entry of entries) {
      const key = formatTestId(entry);
      const existing = maxById.get(key);
      if (!existing || entry.elapsedSeconds > existing.elapsedSeconds) {
        maxById.set(key, entry);
      }
    }
  }
  return Array.from(maxById.values());
}

/**
 * Loads allowlist patterns from a line-based text file (skipping blank lines
 * and `#` comments) or a `.json` file containing a JSON array of pattern strings.
 * @param {string} filePath
 * @returns {Promise<string[]>}
 */
export async function loadAllowlist(filePath) {
  let content;
  try {
    content = await readFile(filePath, "utf8");
  } catch (error) {
    const detail = error instanceof Error ? error.message : String(error);
    throw new Error(`failed to read slow-test-allowlist '${filePath}': ${detail}`);
  }

  if (filePath.toLowerCase().endsWith(".json")) {
    /** @type {unknown} */
    let parsed;
    try {
      parsed = JSON.parse(content);
    } catch (error) {
      const detail = error instanceof Error ? error.message : String(error);
      throw new Error(`invalid JSON in slow-test-allowlist '${filePath}': ${detail}`);
    }
    if (!Array.isArray(parsed)) {
      throw new Error(`slow-test-allowlist JSON file '${filePath}' must be an array of pattern strings`);
    }
    /** @type {string[]} */
    const patterns = [];
    for (let index = 0; index < parsed.length; index++) {
      const item = parsed[index];
      if (typeof item !== "string" || item.trim() === "") {
        throw new Error(
          `slow-test-allowlist JSON file '${filePath}' entry ${index} must be a non-empty string`
        );
      }
      patterns.push(item.trim());
    }
    return patterns;
  }

  return content
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter((line) => line !== "" && !line.startsWith("#"));
}

/**
 * Compiles a wildcard pattern supporting `*` and `?` into an anchored RegExp.
 * @param {string} pattern
 */
function compileWildcard(pattern) {
  const collapsed = pattern.replace(/\*+/g, "*");
  const escaped = collapsed.replace(/[.+^${}()|[\]\\]/g, "\\$&");
  const regexBody = escaped.replaceAll("*", ".*").replaceAll("?", ".");
  return new RegExp(`^${regexBody}$`);
}

/**
 * Evaluates parsed test durations against the ceiling and allowlist patterns.
 * @param {TestDuration[]} tests
 * @param {{ maxTestSeconds: number, allowlistPatterns?: string[] }} options
 * @returns {SlowTestEvaluation}
 */
export function evaluateSlowTests(tests, { maxTestSeconds, allowlistPatterns = [] }) {
  const matchers = allowlistPatterns.map(compileWildcard);
  /** @type {TestDuration[]} */
  const violations = [];
  let allowlistedCount = 0;

  for (const entry of tests) {
    if (entry.elapsedSeconds <= maxTestSeconds) continue;
    const id = formatTestId(entry);
    const allowed = matchers.some(
      (re) => re.test(id) || re.test(entry.name) || (entry.location !== "" && re.test(entry.location))
    );
    if (allowed) {
      allowlistedCount++;
    } else {
      violations.push(entry);
    }
  }

  violations.sort(
    (a, b) =>
      b.elapsedSeconds - a.elapsedSeconds ||
      a.location.localeCompare(b.location) ||
      a.name.localeCompare(b.name)
  );

  return {
    totalTests: tests.length,
    violations,
    allowlistedCount,
  };
}

/**
 * Formats an elapsed duration in seconds, adding decimal places when rounding
 * to two places would appear equal to or below the ceiling.
 * @param {number} seconds
 * @param {number} [ceilingSeconds]
 */
function formatSeconds(seconds, ceilingSeconds) {
  for (const decimals of [2, 3, 4, 5, 6]) {
    const formatted = seconds.toFixed(decimals);
    if (ceilingSeconds === undefined || seconds <= ceilingSeconds || Number(formatted) > ceilingSeconds) {
      return `${formatted}s`;
    }
  }
  return `${seconds}s`;
}

/**
 * Formats a value as an inline Markdown code span safe inside a table cell.
 * @param {string} value
 */
function markdownCodeCell(value) {
  const clean = value.replace(/\r?\n/g, " ").replaceAll("|", "\\|");
  if (!clean.includes("`")) return `\`${clean}\``;
  const longest = Math.max(...(clean.match(/`+/g) ?? [""]).map((run) => run.length));
  const fence = "`".repeat(longest + 1);
  const pad = clean.startsWith("`") || clean.endsWith("`") ? " " : "";
  return `${fence}${pad}${clean}${pad}${fence}`;
}

/**
 * Builds both a plain-text log/error message and a GitHub step summary table
 * for tests that exceeded `max-test-seconds`.
 * @param {{
 *   suite: string,
 *   maxTestSeconds: number,
 *   mode: "warn" | "fail",
 *   violations: TestDuration[],
 *   allowlistedCount: number,
 * }} params
 */
export function formatSlowTestReport({ suite, maxTestSeconds, mode, violations, allowlistedCount }) {
  const count = violations.length;
  const noun = count === 1 ? "test" : "tests";
  const ceiling = `${maxTestSeconds}s`;

  const lines = [`${count} ${noun} in suite '${suite}' exceeded max-test-seconds (${ceiling}):`];
  for (const entry of violations) {
    lines.push(`  - ${formatTestId(entry)} (${formatSeconds(entry.elapsedSeconds, maxTestSeconds)})`);
  }
  lines.push(SLOW_TEST_GUIDANCE);
  const message = lines.join("\n");

  const summaryLines = [
    `### Slow tests in ${markdownCodeCell(suite)} (ceiling: ${ceiling}, mode: ${mode})`,
    "",
    `${count} ${noun} exceeded \`max-test-seconds\` (${ceiling})${
      allowlistedCount > 0
        ? ` (${allowlistedCount} allowlisted slow ${allowlistedCount === 1 ? "test" : "tests"} ignored)`
        : ""
    }.`,
    "",
    "| Package / File | Test | Elapsed |",
    "| --- | --- | ---: |",
  ];
  for (const entry of violations) {
    const locCell = entry.location !== "" ? markdownCodeCell(entry.location) : "-";
    summaryLines.push(
      `| ${locCell} | ${markdownCodeCell(entry.name)} | ${formatSeconds(entry.elapsedSeconds, maxTestSeconds)} |`
    );
  }
  summaryLines.push("", SLOW_TEST_GUIDANCE, "");

  return { message, summary: summaryLines.join("\n") };
}
