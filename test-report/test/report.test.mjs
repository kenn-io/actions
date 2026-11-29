// @ts-check
import assert from "node:assert/strict";
import { access, mkdir, mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import path from "node:path";
import { test } from "node:test";
import {
  META_FILE,
  commonAncestor,
  planArchiveEntries,
  uploadTestReport,
  validateInputs,
} from "../report.mjs";

const baseInput = {
  kind: "gotestsum",
  suite: "linux",
  jobId: "42",
  attempt: "2",
  retentionDays: "30",
};

/** @param {Record<string, string>} files */
async function createFixture(files) {
  const dir = await mkdtemp(path.join(tmpdir(), "test-report-fixture-"));
  for (const [rel, content] of Object.entries(files)) {
    const full = path.join(dir, rel);
    await mkdir(path.dirname(full), { recursive: true });
    await writeFile(full, content);
  }
  return dir;
}

/**
 * Captures the exact files and contents staged during uploadArtifact.
 * @param {{ id?: number, fail?: Error }} [behavior]
 */
function fakeUploader(behavior = {}) {
  /** @type {Array<{
   *   name: string,
   *   rootDirectory: string,
   *   options?: { retentionDays?: number },
   *   files: Record<string, string>,
   * }>} */
  const calls = [];
  return {
    calls,
    /** @type {import("../report.mjs").ArtifactUploader} */
    uploader: {
      async uploadArtifact(name, files, rootDirectory, options) {
        /** @type {Record<string, string>} */
        const snapshot = {};
        for (const file of files) {
          const rel = path.relative(rootDirectory, file).split(path.sep).join("/");
          snapshot[rel] = await readFile(file, "utf8");
        }
        calls.push({ name, rootDirectory, options, files: snapshot });
        if (behavior.fail) throw behavior.fail;
        return { id: behavior.id ?? 9001, size: 123 };
      },
    },
  };
}

/** @param {string} target */
async function exists(target) {
  try {
    await access(target);
    return true;
  } catch {
    return false;
  }
}

test("stages matched reports with metadata in a temp dir, leaves caller dir untouched, and cleans up", async () => {
  const dir = await createFixture({
    "gotestsum/a.json": '{"a":1}\n',
    "gotestsum/sub/b.json": '{"b":2}\n',
  });
  const tempRoot = await mkdtemp(path.join(tmpdir(), "test-report-stage-"));
  const { calls, uploader } = fakeUploader({ id: 777 });
  try {
    const result = await uploadTestReport(
      { ...baseInput, patterns: path.join(dir, "gotestsum/**/*.json") },
      { uploader, tempRoot }
    );
    assert.deepEqual(result, {
      uploaded: true,
      name: "gotestsum-linux-attempt-2",
      id: "777",
      fileCount: 2,
    });
    assert.equal(calls.length, 1);
    const call = calls[0];
    assert.ok(call);
    assert.equal(call.name, "gotestsum-linux-attempt-2");
    assert.deepEqual(call.options, { retentionDays: 30 });
    assert.equal(call.files["a.json"], '{"a":1}\n');
    assert.equal(call.files["sub/b.json"], '{"b":2}\n');
    assert.deepEqual(JSON.parse(call.files[META_FILE] ?? ""), {
      version: 1,
      kind: "gotestsum",
      suite: "linux",
      job_id: 42,
      run_attempt: 2,
    });
    assert.equal(await exists(path.join(dir, "gotestsum", META_FILE)), false, "caller dir stays clean");
    assert.equal(await exists(call.rootDirectory), false, "staging dir is removed after upload");
  } finally {
    await rm(dir, { recursive: true, force: true });
    await rm(tempRoot, { recursive: true, force: true });
  }
});

test("directory input expands nested reports and preserves relative layout", async () => {
  const dir = await createFixture({ "reports/nested/a.json": "{}\n" });
  const { calls, uploader } = fakeUploader();
  try {
    const result = await uploadTestReport(
      { ...baseInput, patterns: path.join(dir, "reports") },
      { uploader }
    );
    assert.equal(result.uploaded, true);
    assert.deepEqual(Object.keys(calls[0]?.files ?? {}).sort(), [META_FILE, "nested/a.json"]);
  } finally {
    await rm(dir, { recursive: true, force: true });
  }
});

test("single file input archives at root of artifact", async () => {
  const dir = await createFixture({ "gotestsum/a.json": "{}\n" });
  const { calls, uploader } = fakeUploader();
  try {
    await uploadTestReport(
      { ...baseInput, patterns: path.join(dir, "gotestsum/a.json") },
      { uploader }
    );
    assert.deepEqual(Object.keys(calls[0]?.files ?? {}).sort(), ["a.json", META_FILE]);
  } finally {
    await rm(dir, { recursive: true, force: true });
  }
});

test("multiple patterns with an unmatched optional glob keep clean layout", async () => {
  const dir = await createFixture({ "gotestsum/linux.json": "{}\n" });
  const { calls, uploader } = fakeUploader();
  try {
    const patterns = [
      path.join(dir, "gotestsum/linux.json"),
      path.join(dir, "gotestsum/linux-cli-*.json"),
    ].join("\n");
    await uploadTestReport({ ...baseInput, patterns }, { uploader });
    assert.deepEqual(Object.keys(calls[0]?.files ?? {}).sort(), [META_FILE, "linux.json"]);
  } finally {
    await rm(dir, { recursive: true, force: true });
  }
});

test("uploads nothing when no report matches, including excluded and hidden files", async () => {
  const dir = await createFixture({
    "gotestsum/a.json": "{}\n",
    "gotestsum/.hidden/b.json": "{}\n",
  });
  const { calls, uploader } = fakeUploader();
  try {
    for (const patterns of [
      path.join(dir, "absent/*.json"),
      `${path.join(dir, "gotestsum/*.json")}\n!${path.join(dir, "gotestsum/a.json")}`,
      path.join(dir, "gotestsum/.hidden/*.json"),
    ]) {
      const result = await uploadTestReport({ ...baseInput, patterns }, { uploader });
      assert.deepEqual(result, { uploaded: false, name: "", id: "", fileCount: 0 }, patterns);
    }
    assert.equal(calls.length, 0);
  } finally {
    await rm(dir, { recursive: true, force: true });
  }
});

test("cleans up staging directory even when upload fails", async () => {
  const dir = await createFixture({ "gotestsum/a.json": "{}\n" });
  const { calls, uploader } = fakeUploader({ fail: new Error("duplicate artifact") });
  try {
    await assert.rejects(
      uploadTestReport({ ...baseInput, patterns: path.join(dir, "gotestsum/a.json") }, { uploader }),
      /duplicate artifact/
    );
    assert.equal(calls.length, 1);
    assert.equal(await exists(calls[0]?.rootDirectory ?? ""), false, "staging dir removed on failure");
  } finally {
    await rm(dir, { recursive: true, force: true });
  }
});

test("retention-days 0 omits explicit retention option to use repository default", async () => {
  const dir = await createFixture({ "gotestsum/a.json": "{}\n" });
  const { calls, uploader } = fakeUploader();
  try {
    await uploadTestReport(
      { ...baseInput, retentionDays: "0", patterns: path.join(dir, "gotestsum/a.json") },
      { uploader }
    );
    assert.deepEqual(calls[0]?.options, {});
  } finally {
    await rm(dir, { recursive: true, force: true });
  }
});

test("rejects matched file that collides with reserved metadata filename", async () => {
  for (const metaRel of [`reports/${META_FILE}`, `reports/nested/${META_FILE}`]) {
    const dir = await createFixture({
      "reports/a.json": "{}\n",
      [metaRel]: "{}\n",
    });
    const { calls, uploader } = fakeUploader();
    try {
      await assert.rejects(
        uploadTestReport({ ...baseInput, patterns: path.join(dir, "reports") }, { uploader }),
        /conflicts with reserved metadata file/,
        metaRel
      );
      assert.equal(calls.length, 0);
    } finally {
      await rm(dir, { recursive: true, force: true });
    }
  }
});

test("validates kind, suite, jobId, attempt, and retention-days", () => {
  assert.throws(() => validateInputs({ ...baseInput, kind: "junit", patterns: "a.json" }), /kind must be/);
  for (const suite of ["", "   ", "bad/suite", 'quote"', "line\nbreak"]) {
    assert.throws(
      () => validateInputs({ ...baseInput, suite, patterns: "a.json" }),
      /suite must be/,
      JSON.stringify(suite)
    );
  }
  assert.equal(
    validateInputs({ ...baseInput, suite: "with space", patterns: "a.json" }).name,
    "gotestsum-with space-attempt-2"
  );
  assert.throws(
    () => validateInputs({ ...baseInput, jobId: "", patterns: "a.json" }),
    /check_run_id is unavailable/
  );
  assert.throws(
    () => validateInputs({ ...baseInput, attempt: "0", patterns: "a.json" }),
    /GITHUB_RUN_ATTEMPT/
  );
  for (const bad of ["-1", "1.5", "abc"]) {
    assert.throws(
      () => validateInputs({ ...baseInput, retentionDays: bad, patterns: "a.json" }),
      /retention-days/
    );
  }
});

test("commonAncestor compares whole path segments on POSIX and Windows", () => {
  assert.equal(commonAncestor(["/a/bc/x", "/a/b/y"], path.posix), "/a");
  assert.equal(commonAncestor(["/a/b", "/a/b/c"], path.posix), "/a/b");
  assert.equal(commonAncestor(["/tmp/a", "/home/runner/b"], path.posix), "/");
  assert.equal(commonAncestor(["C:\\tmp\\a", "C:\\work\\b"], path.win32), "C:\\");
  assert.equal(commonAncestor(["c:\\Foo\\x", "C:\\foo\\y"], path.win32), "c:\\Foo");
  assert.equal(commonAncestor(["C:\\tmp\\a", "D:\\work\\b"], path.win32), "");
});

test("planArchiveEntries handles POSIX / root and Windows cross-drive paths safely", () => {
  const posixRoot = planArchiveEntries(
    ["/tmp/a.json", "/home/runner/work/b.json"],
    ["/tmp", "/home/runner/work"],
    path.posix
  );
  assert.deepEqual(posixRoot, [
    { source: "/home/runner/work/b.json", relativePath: "home/runner/work/b.json" },
    { source: "/tmp/a.json", relativePath: "tmp/a.json" },
  ]);

  const winCrossDrive = planArchiveEntries(
    ["C:\\tmp\\a.json", "D:\\work\\b.json"],
    ["C:\\tmp", "D:\\work"],
    path.win32
  );
  assert.deepEqual(winCrossDrive, [
    { source: "C:\\tmp\\a.json", relativePath: "C\\tmp\\a.json" },
    { source: "D:\\work\\b.json", relativePath: "D\\work\\b.json" },
  ]);
});
