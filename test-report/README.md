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
