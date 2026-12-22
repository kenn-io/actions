# Affected tests

This action picks the Go packages whose tests a pull request can affect, and
says in the job log why each one was picked. It starts in report-only mode,
where every test still runs.

It compares the pull request with the exact base it is merged into, then
follows imports, including the imports of tests, from each changed file to
every package that can reach it. It reads source files directly, so it needs no
module downloads and works out Linux, Windows, and macOS from one Linux job.

## What runs

| Changed file | Tests that run |
| --- | --- |
| Go source, or a data file in a package directory | The package and everything that imports it |
| `_test.go` file, or a file under `testdata` | That package only |
| Embedded file | The packages that embed it |
| File or package listed under `inputs` | The packages that declare it |
| File matching `ignore` | None, unless a package embeds or declares it |
| `go.mod`, `go.sum`, vendored code, workflows, local actions, `mise` files, Makefiles, this action's configuration, or a file matching `full` | Everything |
| Any other file | Everything |

Everything also runs outside pull requests, when the base commit is missing, and
when the pull request has the `full-tests` label or its last commit message has
the line `Full-Tests: true`. A label applies from the next push, because a rerun
reuses the original event.

A package that does not parse, or an `inputs` entry that matches no package,
fails the action. Callers must treat a failed action as "run everything".

## Use it

Check out two commits, so that the merge commit's parents are present:

```yaml
jobs:
  affected:
    runs-on: ubuntu-latest
    timeout-minutes: 5
    outputs:
      all: ${{ steps.affected.outputs.all }}
      packages: ${{ steps.affected.outputs.packages }}
      skipped: ${{ steps.affected.outputs.skipped }}
    steps:
      - uses: actions/checkout@v7
        with:
          fetch-depth: 2
          persist-credentials: false
      - uses: kenn-io/actions/affected-tests@main
        id: affected
        with:
          mode: report
```

Describe the builds CI tests in `.github/affected-tests.json`:

```json
{
  "variants": [
    {"name": "linux", "goos": "linux", "tags": ["fts5"], "cgo": true},
    {"name": "windows", "goos": "windows", "tags": ["fts5"], "cgo": true}
  ],
  "ignore": ["docs/**", "*.md"],
  "inputs": {
    "e2e": {"packages": ["cmd/app"]},
    "internal/report": {"files": ["schema/*.sql"]}
  }
}
```

`goarch` defaults to `amd64`. Patterns are relative to the module root and
support `**` and `{a,b}`. `ignore` never hides a Go file.

### Report-only mode

After a job that ran every test, compare its results with the choice:

```yaml
      - uses: kenn-io/actions/affected-tests/check@main
        if: ${{ !cancelled() && needs.affected.outputs.skipped != '' }}
        with:
          variant: linux
          skipped: ${{ needs.affected.outputs.skipped }}
          reports: gotestsum/*.json
          suite: linux
```

It warns about each failed test that selection would have skipped, and reports
how much test time selection would have saved. A test that failed and then
passed on a rerun in the same report does not count.

With `suite` set, it also saves the comparison as an artifact for 30 days. Give
each test job its own suite name. Add up a trial with:

```bash
affected-tests gather --repo OWNER/NAME --since 2026-01-01 ~/.cache/affected-tests
```

This makes one GitHub API request for each new artifact and each page of
artifacts. It keeps what it downloads and still counts it after GitHub deletes
the artifact, so run it at least once a month during a longer trial. Check every missed failure by hand: a
flaky test looks the same as a real miss.

### Skipping tests

With `mode: select`, skip a job only when the action succeeded and said so:

```yaml
  test-store:
    needs: affected
    if: ${{ !cancelled() && (needs.affected.outputs.all != 'false' || contains(fromJSON(needs.affected.outputs.packages).linux, 'example.com/app/internal/store')) }}
```

Keep full runs on `main`. They catch what selection misses.

## Inputs that imports do not show

Tests can read another package's files, or build and run a command. Neither
shows up as an import, so `inputs` must list them. The audit finds them by
recording what a full test run opens:

```bash
cat > /tmp/record.sh <<'SH'
#!/bin/bash
name=$(pwd | sed "s#^$REPO/\?##; s#/#%#g")
exec strace -f -y -qq -e trace=openat,execve -o "$LOGS/${name:-ROOT}.$$.st" \
  "$@" "-test.testlogfile=$LOGS/${name:-ROOT}.$$.tl"
SH
chmod +x /tmp/record.sh
export REPO=$PWD LOGS=$(mktemp -d)
go test -count=1 -exec /tmp/record.sh ./...
affected-tests audit --variant linux "$LOGS"
```

It treats every recorded read as a one-file change and lists the packages that
change would have skipped. `strace` covers child processes and needs Linux.
Elsewhere, drop it and keep `-test.testlogfile`, which covers only what the test
process opens itself.

Audit again after every change to `inputs`. A file that belongs to no package
runs everything until one entry matches it; from then on, only the packages that
declare it run. A broad pattern for one package can therefore hide another
package's read.

A file that a test only writes also counts as read, which can cause a false
alarm but never hides a read.

Listing a package directory can appear as a missed
`affected-tests-new-entry` when a test runs `go build`. Ignore it if the
package is already a dependency.

The audit cannot see files that git reads for a test, environment variables,
network services, or tests that were skipped during the run.
