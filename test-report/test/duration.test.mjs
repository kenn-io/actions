// @ts-check
import assert from "node:assert/strict";
import { access, mkdir, mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import path from "node:path";
import { test } from "node:test";
import {
  SLOW_TEST_GUIDANCE,
  evaluateSlowTests,
  formatSlowTestReport,
  loadAllowlist,
  normalizeLocation,
  parseGotestsumReport,
  parsePlaywrightReport,
  parseReportFiles,
  parseVitestReport,
} from "../duration.mjs";
import { META_FILE, uploadTestReport, validateInputs } from "../report.mjs";

const baseInput = {
  kind: "gotestsum",
  suite: "unit",
  jobId: "42",
  attempt: "1",
  retentionDays: "30",
};

/** @param {Record<string, string>} files */
async function createFixture(files) {
  const dir = await mkdtemp(path.join(tmpdir(), "test-report-duration-"));
  for (const [rel, content] of Object.entries(files)) {
    const full = path.join(dir, rel);
    await mkdir(path.dirname(full), { recursive: true });
    await writeFile(full, content);
  }
  return dir;
}

function fakeUploader(id = 4242) {
  /** @type {Array<{ name: string, rootDirectory: string, files: Record<string, string> }>} */
  const calls = [];
  return {
    calls,
    /** @type {import("../report.mjs").ArtifactUploader} */
    uploader: {
      async uploadArtifact(name, files, rootDirectory) {
        /** @type {Record<string, string>} */
        const snapshot = {};
        for (const file of files) {
          const rel = path.relative(rootDirectory, file).split(path.sep).join("/");
          snapshot[rel] = await readFile(file, "utf8");
        }
        calls.push({ name, rootDirectory, files: snapshot });
        return { id, size: 64 };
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

test("parseGotestsumReport extracts per-test durations and ignores package summaries and non-terminal events", () => {
  const ndjson = [
    '{"Action":"start","Package":"example.com/pkg"}',
    '{"Action":"run","Package":"example.com/pkg","Test":"TestFast"}',
    '{"Action":"output","Package":"example.com/pkg","Test":"TestFast","Output":"ok\\n"}',
    '{"Action":"pass","Package":"example.com/pkg","Test":"TestFast","Elapsed":0.25}',
    '{"Action":"fail","Package":"example.com/pkg","Test":"TestSlow/batch","Elapsed":6.4}',
    '{"Action":"skip","Package":"example.com/pkg","Test":"TestSkipped","Elapsed":0.01}',
    '{"Action":"pass","Package":"example.com/pkg","Elapsed":25.0}',
  ].join("\n");

  const parsed = parseGotestsumReport(ndjson, "report.json");
  assert.deepEqual(parsed, [
    { location: "example.com/pkg", name: "TestFast", elapsedSeconds: 0.25 },
    { location: "example.com/pkg", name: "TestSlow/batch", elapsedSeconds: 6.4 },
    { location: "example.com/pkg", name: "TestSkipped", elapsedSeconds: 0.01 },
  ]);
});

test("parseGotestsumReport rejects malformed JSON lines with file path and line number", () => {
  assert.throws(
    () => parseGotestsumReport('{"Action":"pass"}\nnot-json\n', "gotestsum/unit.json"),
    /gotestsum\/unit\.json.*line 2/
  );
  assert.throws(
    () => parseGotestsumReport("[]\n", "gotestsum/unit.json"),
    /expected JSON object.*line 1/
  );
});

test("parseVitestReport converts ms durations, normalizes paths, and builds nested titles", () => {
  const report = JSON.stringify({
    testResults: [
      {
        name: "/work/repo/src/parser.test.ts",
        assertionResults: [
          {
            ancestorTitles: ["Parser", "large input"],
            title: "handles fixture",
            fullName: "Parser large input handles fixture",
            status: "passed",
            duration: 6250,
          },
          {
            ancestorTitles: [],
            title: "",
            fullName: " fallback title ",
            status: "failed",
            duration: 1500,
          },
          {
            ancestorTitles: ["Parser"],
            title: "skipped case",
            status: "pending",
            duration: null,
          },
        ],
      },
      {
        name: "C:\\work\\repo\\src\\win.test.ts",
        assertionResults: [
          {
            ancestorTitles: [],
            title: "windows path",
            status: "passed",
            duration: 500,
          },
        ],
      },
    ],
  });

  const posixParsed = parseVitestReport(report, "vitest.json", "/work/repo");
  assert.deepEqual(posixParsed, [
    { location: "src/parser.test.ts", name: "Parser > large input > handles fixture", elapsedSeconds: 6.25 },
    { location: "src/parser.test.ts", name: "fallback title", elapsedSeconds: 1.5 },
    { location: "C:/work/repo/src/win.test.ts", name: "windows path", elapsedSeconds: 0.5 },
  ]);

  assert.equal(normalizeLocation("C:\\work\\repo\\src\\win.test.ts", "C:\\work\\repo"), "src/win.test.ts");
  assert.equal(normalizeLocation("./tests/a.test.ts", "/work/repo"), "tests/a.test.ts");
});

test("parseVitestReport rejects invalid report structure", () => {
  assert.throws(() => parseVitestReport("{", "vitest.json"), /invalid JSON in vitest report/);
  assert.throws(() => parseVitestReport("{}", "vitest.json"), /'testResults' array/);
});

test("parsePlaywrightReport walks nested suites, skips file-suite title duplication, and handles projects and retries", () => {
  const report = JSON.stringify({
    suites: [
      {
        title: "e2e/auth.spec.ts",
        file: "e2e/auth.spec.ts",
        specs: [
          {
            title: "signs in",
            file: "e2e/auth.spec.ts",
            tests: [
              {
                projectName: "chromium",
                results: [
                  { status: "failed", duration: 1200 },
                  { status: "passed", duration: 7300 },
                ],
              },
              {
                projectName: "",
                results: [{ status: "passed", duration: 400 }],
              },
            ],
          },
        ],
        suites: [
          {
            title: "session expiry",
            file: "e2e/auth.spec.ts",
            specs: [
              {
                title: "redirects to login",
                tests: [
                  {
                    projectName: "webkit",
                    results: [{ status: "passed", duration: 5100 }],
                  },
                ],
              },
            ],
          },
        ],
      },
    ],
  });

  const parsed = parsePlaywrightReport(report, "playwright.json", "/work/repo");
  assert.deepEqual(parsed, [
    { location: "e2e/auth.spec.ts", name: "signs in [chromium]", elapsedSeconds: 1.2 },
    { location: "e2e/auth.spec.ts", name: "signs in [chromium]", elapsedSeconds: 7.3 },
    { location: "e2e/auth.spec.ts", name: "signs in", elapsedSeconds: 0.4 },
    { location: "e2e/auth.spec.ts", name: "session expiry > redirects to login [webkit]", elapsedSeconds: 5.1 },
  ]);
});

test("parsePlaywrightReport rejects invalid report structure", () => {
  assert.throws(() => parsePlaywrightReport("not json", "pw.json"), /invalid JSON in playwright report/);
  assert.throws(() => parsePlaywrightReport("{}", "pw.json"), /'suites' array/);
});

test("parseReportFiles keeps maximum elapsed duration across retries and multiple report files", async () => {
  const dir = await createFixture({
    "part1.json": [
      '{"Action":"fail","Package":"example.com/a","Test":"TestRetry","Elapsed":0.3}',
      '{"Action":"fail","Package":"example.com/a","Test":"TestRetry","Elapsed":6.0}',
      '{"Action":"pass","Package":"example.com/a","Test":"TestRetry","Elapsed":0.2}',
      '{"Action":"fail","Package":"example.com/a","Test":"TestSingleFileRetry","Elapsed":0.3}',
      '{"Action":"fail","Package":"example.com/a","Test":"TestSingleFileRetry","Elapsed":6.0}',
      '{"Action":"pass","Package":"example.com/a","Test":"TestSingleFileRetry","Elapsed":0.2}',
    ].join("\n"),
    "part2.json": [
      '{"Action":"fail","Package":"example.com/a","Test":"TestRetry","Elapsed":8.5}',
      '{"Action":"pass","Package":"example.com/a","Test":"TestRetry","Elapsed":1.2}',
    ].join("\n"),
  });
  try {
    const tests = await parseReportFiles("gotestsum", [
      path.join(dir, "part1.json"),
      path.join(dir, "part2.json"),
    ]);
    assert.deepEqual(tests, [
      { location: "example.com/a", name: "TestRetry", elapsedSeconds: 8.5 },
      { location: "example.com/a", name: "TestSingleFileRetry", elapsedSeconds: 6.0 },
    ]);
  } finally {
    await rm(dir, { recursive: true, force: true });
  }
});

test("loadAllowlist reads line-based text and JSON allowlists and rejects malformed files", async () => {
  const dir = await createFixture({
    "allow.txt": [
      "# Legacy slow tests",
      "",
      "  example.com/pkg::TestLegacy  ",
      "src/parser.test.ts::Parser > handles #42",
      "e2e/auth.spec.ts::signs in [chromium]",
    ].join("\n"),
    "allow.json": JSON.stringify(["example.com/pkg::TestA*", "src/b.test.ts"]),
    "bad-type.json": JSON.stringify({ patterns: ["a"] }),
    "bad-entry.json": JSON.stringify(["ok", ""]),
  });
  try {
    assert.deepEqual(await loadAllowlist(path.join(dir, "allow.txt")), [
      "example.com/pkg::TestLegacy",
      "src/parser.test.ts::Parser > handles #42",
      "e2e/auth.spec.ts::signs in [chromium]",
    ]);
    assert.deepEqual(await loadAllowlist(path.join(dir, "allow.json")), [
      "example.com/pkg::TestA*",
      "src/b.test.ts",
    ]);
    await assert.rejects(loadAllowlist(path.join(dir, "bad-type.json")), /must be an array/);
    await assert.rejects(loadAllowlist(path.join(dir, "bad-entry.json")), /entry 1 must be a non-empty string/);
    await assert.rejects(loadAllowlist(path.join(dir, "missing.txt")), /failed to read slow-test-allowlist/);
  } finally {
    await rm(dir, { recursive: true, force: true });
  }
});

test("evaluateSlowTests applies anchored wildcard allowlists, strict > ceiling, and slowest-first sorting", () => {
  const tests = [
    { location: "example.com/a", name: "TestExactBoundary", elapsedSeconds: 5.0 },
    { location: "example.com/a", name: "TestJustOver", elapsedSeconds: 5.001 },
    { location: "example.com/a", name: "TestLegacy", elapsedSeconds: 12.0 },
    { location: "example.com/a", name: "TestLegacyExtra", elapsedSeconds: 9.0 },
    { location: "example.com/b", name: "TestLegacy", elapsedSeconds: 11.0 },
    { location: "example.com/a", name: "TestSub/case1", elapsedSeconds: 7.0 },
    { location: "example.com/legacy", name: "TestAnything", elapsedSeconds: 20.0 },
    { location: "example.com/legacy2", name: "TestAnything", elapsedSeconds: 6.0 },
    { location: "e2e/auth.spec.ts", name: "signs in [chromium]", elapsedSeconds: 8.0 },
    { location: "e2e/auth.spec.ts", name: "signs in [webkit]", elapsedSeconds: 8.5 },
  ];

  const evaluation = evaluateSlowTests(tests, {
    maxTestSeconds: 5,
    allowlistPatterns: [
      "example.com/a::TestLegacy",
      "example.com/a::TestSub/*",
      "example.com/legacy",
      "e2e/auth.spec.ts::signs in [chromium]",
    ],
  });

  assert.equal(evaluation.totalTests, 10);
  assert.equal(evaluation.allowlistedCount, 4);
  assert.deepEqual(evaluation.violations, [
    { location: "example.com/b", name: "TestLegacy", elapsedSeconds: 11.0 },
    { location: "example.com/a", name: "TestLegacyExtra", elapsedSeconds: 9.0 },
    { location: "e2e/auth.spec.ts", name: "signs in [webkit]", elapsedSeconds: 8.5 },
    { location: "example.com/legacy2", name: "TestAnything", elapsedSeconds: 6.0 },
    { location: "example.com/a", name: "TestJustOver", elapsedSeconds: 5.001 },
  ]);

  const report = formatSlowTestReport({
    suite: "unit",
    maxTestSeconds: 5,
    mode: "fail",
    violations: evaluation.violations,
    allowlistedCount: evaluation.allowlistedCount,
  });
  assert.match(report.message, /TestJustOver \(5\.001s\)/);
  assert.match(report.message, new RegExp(SLOW_TEST_GUIDANCE.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")));
  assert.match(report.summary, /\| `example\.com\/b` \| `TestLegacy` \| 11\.00s \|/);
  assert.match(report.summary, /\| `example\.com\/a` \| `TestJustOver` \| 5\.001s \|/);
  assert.match(report.summary, /4 allowlisted slow tests ignored/);
});

test("uploadTestReport in fail mode uploads artifact and sets outputs before failing with summary and guidance", async () => {
  const dir = await createFixture({
    "gotestsum/unit.json": [
      '{"Action":"pass","Package":"example.com/fast","Test":"TestQuick","Elapsed":0.2}',
      '{"Action":"pass","Package":"example.com/slow","Test":"TestHugeFixture","Elapsed":9.75}',
      '{"Action":"pass","Package":"example.com/slow","Test":"TestLegacySlow","Elapsed":14.0}',
      '{"Action":"pass","Package":"example.com/slow","Elapsed":24.0}',
    ].join("\n"),
    ".github/slow-tests.txt": "# tracked legacy test\nexample.com/slow::TestLegacySlow\n",
  });
  const { calls, uploader } = fakeUploader(555);
  /** @type {Array<{ name: string, id: string }>} */
  const uploadedEvents = [];
  /** @type {string[]} */
  const summaries = [];
  /** @type {string[]} */
  const warnings = [];

  try {
    await assert.rejects(
      uploadTestReport(
        {
          ...baseInput,
          patterns: path.join(dir, "gotestsum/unit.json"),
          maxTestSeconds: "5",
          slowTestAllowlist: ".github/slow-tests.txt",
        },
        {
          uploader,
          workspaceRoot: dir,
          warning: (msg) => warnings.push(msg),
          writeSummary: (md) => {
            summaries.push(md);
          },
          onUploaded: (meta) => uploadedEvents.push(meta),
        }
      ),
      (error) => {
        assert.ok(error instanceof Error);
        assert.match(error.message, /1 test in suite 'unit' exceeded max-test-seconds \(5s\)/);
        assert.match(error.message, /example\.com\/slow::TestHugeFixture \(9\.75s\)/);
        assert.doesNotMatch(error.message, /TestLegacySlow/);
        assert.match(error.message, /shrink the fixture, inject a smaller page\/batch size, use virtual time, or move performance measurements to a benchmark/);
        return true;
      }
    );

    assert.equal(calls.length, 1, "artifact upload must still happen before failing");
    assert.deepEqual(uploadedEvents, [{ name: "gotestsum-unit-attempt-1", id: "555" }]);
    assert.equal(await exists(calls[0]?.rootDirectory ?? ""), false, "staging dir cleaned up");
    assert.ok(calls[0]?.files[META_FILE], "metadata file uploaded with report");
    assert.ok(calls[0]?.files["unit.json"], "raw JSON report uploaded");
    assert.equal(warnings.length, 0);
    assert.equal(summaries.length, 1);
    assert.match(summaries[0] ?? "", /### Slow tests in `unit` \(ceiling: 5s, mode: fail\)/);
    assert.match(summaries[0] ?? "", /example\.com\/slow/);
    assert.match(summaries[0] ?? "", /TestHugeFixture/);
    assert.match(summaries[0] ?? "", /9\.75s/);
    assert.match(summaries[0] ?? "", /1 allowlisted slow test ignored/);
  } finally {
    await rm(dir, { recursive: true, force: true });
  }
});

test("uploadTestReport in warn mode uploads artifact, writes summary and warning, and succeeds", async () => {
  const dir = await mkdtemp(path.join(tmpdir(), "test-report-duration-"));
  await mkdir(path.join(dir, "vitest"), { recursive: true });
  await writeFile(
    path.join(dir, "vitest/report.json"),
    JSON.stringify({
      testResults: [
        {
          name: path.join(dir, "src/heavy.test.ts"),
          assertionResults: [
            {
              ancestorTitles: ["Heavy"],
              title: "scans `large` | dataset",
              duration: 4200,
              status: "passed",
            },
          ],
        },
      ],
    })
  );

  const { calls, uploader } = fakeUploader(888);
  /** @type {string[]} */
  const warnings = [];
  /** @type {string[]} */
  const summaries = [];

  try {
    const result = await uploadTestReport(
      {
        ...baseInput,
        kind: "vitest",
        suite: "web-unit",
        patterns: path.join(dir, "vitest/report.json"),
        maxTestSeconds: "3",
        slowTestMode: "warn",
      },
      {
        uploader,
        workspaceRoot: dir,
        warning: (msg) => warnings.push(msg),
        writeSummary: (md) => {
          summaries.push(md);
        },
      }
    );

    assert.deepEqual(result, {
      uploaded: true,
      name: "vitest-web-unit-attempt-1",
      id: "888",
      fileCount: 1,
    });
    assert.equal(calls.length, 1);
    assert.equal(warnings.length, 1);
    assert.match(warnings[0] ?? "", /src\/heavy\.test\.ts::Heavy > scans `large` \| dataset \(4\.20s\)/);
    assert.match(warnings[0] ?? "", /move performance measurements to a benchmark/);
    assert.equal(summaries.length, 1);
    assert.match(summaries[0] ?? "", /mode: warn/);
    assert.match(summaries[0] ?? "", /``Heavy > scans `large` \\\| dataset``/);
  } finally {
    await rm(dir, { recursive: true, force: true });
  }
});

test("uploadTestReport passes when playwright slow tests are covered by JSON allowlist", async () => {
  const dir = await createFixture({
    "pw/report.json": JSON.stringify({
      suites: [
        {
          title: "checkout.spec.ts",
          file: "checkout.spec.ts",
          specs: [
            {
              title: "completes flow",
              file: "checkout.spec.ts",
              tests: [
                {
                  projectName: "chromium",
                  results: [{ status: "passed", duration: 12500 }],
                },
              ],
            },
          ],
        },
      ],
    }),
    "slow-allowlist.json": JSON.stringify(["checkout.spec.ts::completes flow [chromium]"]),
  });

  const { calls, uploader } = fakeUploader(999);
  /** @type {string[]} */
  const infos = [];
  /** @type {string[]} */
  const warnings = [];
  /** @type {string[]} */
  const summaries = [];

  try {
    const result = await uploadTestReport(
      {
        ...baseInput,
        kind: "playwright",
        suite: "e2e",
        patterns: path.join(dir, "pw/report.json"),
        maxTestSeconds: "5",
        slowTestAllowlist: "slow-allowlist.json",
        slowTestMode: "fail",
      },
      {
        uploader,
        workspaceRoot: dir,
        info: (msg) => infos.push(msg),
        warning: (msg) => warnings.push(msg),
        writeSummary: (md) => {
          summaries.push(md);
        },
      }
    );

    assert.equal(result.uploaded, true);
    assert.equal(calls.length, 1);
    assert.equal(warnings.length, 0);
    assert.equal(summaries.length, 0);
    assert.ok(infos.some((line) => /Checked 1 test against 5s ceiling \(0 violations, 1 allowlisted\)/.test(line)));
  } finally {
    await rm(dir, { recursive: true, force: true });
  }
});

test("validateInputs validates max-test-seconds and slow-test-mode", () => {
  const defaultValidated = validateInputs({ ...baseInput, patterns: "a.json" });
  assert.equal(defaultValidated.maxTestSeconds, undefined);
  assert.equal(defaultValidated.slowTestMode, "fail");
  assert.equal(defaultValidated.slowTestAllowlist, "");

  assert.equal(
    validateInputs({ ...baseInput, patterns: "a.json", maxTestSeconds: "0.5", slowTestMode: "warn" })
      .maxTestSeconds,
    0.5
  );
  assert.equal(
    validateInputs({ ...baseInput, patterns: "a.json", maxTestSeconds: ".25" }).maxTestSeconds,
    0.25
  );

  for (const badSeconds of ["0", "-1", "5s", "abc", "Infinity", "1e2"]) {
    assert.throws(
      () => validateInputs({ ...baseInput, patterns: "a.json", maxTestSeconds: badSeconds }),
      /max-test-seconds/,
      badSeconds
    );
  }
  for (const badMode of ["error", "off", "WARN"]) {
    assert.throws(
      () => validateInputs({ ...baseInput, patterns: "a.json", slowTestMode: badMode }),
      /slow-test-mode/,
      badMode
    );
  }
});

test("uploadTestReport skips duration check and allowlist read when max-test-seconds is empty", async () => {
  const dir = await createFixture({
    "vitest/not-a-vitest-report.json": '{"arbitrary":true}\n',
  });
  const { calls, uploader } = fakeUploader(321);
  try {
    const result = await uploadTestReport(
      {
        ...baseInput,
        kind: "vitest",
        patterns: path.join(dir, "vitest/not-a-vitest-report.json"),
        maxTestSeconds: "",
        slowTestAllowlist: "does-not-exist.txt",
      },
      { uploader, workspaceRoot: dir }
    );
    assert.equal(result.uploaded, true);
    assert.equal(calls.length, 1);
  } finally {
    await rm(dir, { recursive: true, force: true });
  }
});
