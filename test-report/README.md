# Test report

This action saves a test run's JSON report as a workflow artifact. Monitoring
downloads these artifacts to find tests that failed and then passed on a retry,
and to follow how long each package's tests take. Use it after every test step,
whether the step passed or failed, so every run's timings are available.

## What it uploads

One artifact named `<kind>-<suite>-attempt-<run attempt>`, for example
`gotestsum-linux-race-attempt-1`. It holds:

- every file the `path` patterns match, laid out relative to their common
  directory (just as `actions/upload-artifact` lays them out);
- `kenn-test-report.meta` at the archive root, a one-line JSON file naming the
  job that ran the tests:

  ```json
  {"version":1,"kind":"gotestsum","suite":"linux-race","job_id":139201940086,"run_attempt":1}
  ```

  `job_id` is the job's check run ID, which is also its ID in the GitHub
  Actions REST API, so a reader can look up the job's runner labels and result.

Reports and metadata are staged in a temporary directory under `RUNNER_TEMP`
and removed after upload, so the action never writes into the caller's
workspace or report directories and works even when matched files only share
`/` or live on different Windows drives.

The action's `artifact-name` and `artifact-id` outputs name the upload. When no
pattern matches a file, as when the test step never ran, the action uploads
nothing and both outputs are empty. GitHub may not serve the artifact to the job
that uploaded it; download it from a later job.

## Use it

Run gotestsum with `--jsonfile`, then call the action with `if: always()`, so a
failed test step still uploads its report.

```yaml
      - name: Test
        run: |
          go tool gotestsum --format pkgname-and-test-fails \
            --jsonfile gotestsum/linux-race.json \
            --rerun-fails=2 --rerun-fails-report gotestsum/linux-race-reruns.txt \
            --packages ./... -- -race -shuffle=on
      - uses: kenn-io/actions/test-report@main
        if: always()
        with:
          suite: linux-race
          path: gotestsum/linux-race*.json
```

| Input | Default | Meaning |
| --- | --- | --- |
| `suite` | required | Names the tests this report covers. Keep it the same across runs and run attempts: history is kept per suite, and a retry is matched to its earlier attempt by suite. A matrix job needs a suite per matrix entry, such as `linux-${{ matrix.shard }}`. |
| `path` | required | Report files, one pattern per line. Patterns match with `@actions/glob` using the same options as `actions/upload-artifact`: a directory names every file in it, `!` excludes, and hidden files are skipped. |
| `kind` | `gotestsum` | Report format: `gotestsum` for `go test -json` events, `vitest` or `playwright` for their JSON reporters. |
| `retention-days` | `30` | Days to keep the artifact. Pass `0` to use the repository default. |
| `job-id` | `${{ job.check_run_id }}` | Job check run ID written into `kenn-test-report.meta`. Callers leave this unset. |
| `max-test-seconds` | empty (off) | Maximum elapsed seconds allowed for any single test case. Leave empty to disable the duration check. |
| `slow-test-allowlist` | empty | Path to a checked-in allowlist file of legacy slow tests excluded from the duration check. Ignored when `max-test-seconds` is empty. |
| `slow-test-mode` | `fail` | What to do when a non-allowlisted test exceeds `max-test-seconds`: `fail` fails the step, and `warn` emits a warning and succeeds. |

## Per-test duration ceiling

Set `max-test-seconds` to catch slow tests before they enter the default suite.
The action uploads the report artifact and sets `artifact-name` and
`artifact-id` first, then checks per-test durations from the matched report
files so monitoring and debugging keep the full JSON report even when the check
fails.

```yaml
      - uses: kenn-io/actions/test-report@main
        if: always()
        with:
          suite: linux-race
          path: gotestsum/linux-race*.json
          max-test-seconds: '5'
          slow-test-allowlist: .github/slow-tests.txt
```

Each format reports per-test durations as follows:

- `gotestsum` reads `Elapsed` seconds from `pass`, `fail`, and `skip` events
  that include `Test`, ignoring package-level summary events.
- `vitest` reads `duration` milliseconds from `testResults[].assertionResults[]`
  and normalizes absolute file paths inside the workspace to repository-relative
  `/` paths.
- `playwright` reads `duration` milliseconds from `results[]` across nested
  suites, omitting the file-level suite title when it matches the file path and
  appending `[<projectName>]` when a project name is set.

When a test runs more than once across retries or split report files, the check
uses its longest observed duration. If any non-allowlisted test exceeds
`max-test-seconds`, the action writes a Markdown table to the job summary
listing each offending package or file, test name, and elapsed seconds, along
with guidance on how to speed up the test.

### Allowlist format

Pass a repository-relative or absolute file path in `slow-test-allowlist` to
exempt legacy slow tests while still blocking new ones. A `.json` path must
contain a JSON array of non-empty pattern strings. Any other file is read one
pattern per line, skipping blank lines and lines starting with `#`.

```text
# Legacy slow tests tracked for cleanup
example.com/pkg/db::TestLargeMigration
example.com/pkg/sync::TestSync/*
src/parser.test.ts::Parser > handles huge fixture
e2e/checkout.spec.ts::completes flow [chromium]
```

Patterns support `*` (any characters) and `?` (one character) and match the full
canonical test ID (`<package or file>::<test name>`), the test name alone, or
the package or file path alone. All other punctuation is matched literally.

The action runs directly on the GitHub Actions runner's built-in `node24`
runtime with a bundled entrypoint, so it works on Linux, macOS, Windows, and
container jobs without installing dependencies at runtime or altering the
caller's `PATH`.

Each artifact name must be unique within a workflow run, so two calls with the
same kind and suite in one run fail. Remove any other upload step that uses the
same name.

The suite cannot contain `"`, `\`, `/`, `:`, `<`, `>`, `|`, `*`, `?`, or
control characters. Matched files cannot be named `kenn-test-report.meta`. The
action needs `job.check_run_id`, which GitHub Enterprise Server does not
provide.
