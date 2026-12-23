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
| Go source, or a file under a package's `testdata` | The package and everything that imports it |
| `_test.go` file | That package only |
| Embedded file, or a file or package listed under `inputs` | The packages that embed or list it, and everything that imports them |
| Other file matching `ignore` | None |
| **Anything else** | **Everything** |

Module files, vendored code, workflows, local actions, `mise` files, Makefiles,
and this action's configuration always run everything, whatever `ignore` says.
So does a Go file that no configured variant builds.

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
support `**` and `{a,b}`. `goos` is `linux`, `windows`, or `darwin`. `ignore`
never hides Go files, embedded files, `testdata`, or `inputs`.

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

With `suite` set, it also saves the comparison as an artifact named
`affected-tests-<suite>-attempt-<n>` for 30 days, so a trial can be added up
across runs. Give each test job its own suite name. Check every missed failure
by hand: a flaky test looks the same as a real miss.

### Skipping tests

With `mode: select`, skip a job only when the action succeeded and said so:

```yaml
  test-store:
    needs: affected
    if: ${{ !cancelled() && (needs.affected.outputs.all != 'false' || contains(fromJSON(needs.affected.outputs.packages).linux, 'example.com/app/internal/store')) }}
```

Keep full runs on `main`. They catch what selection misses.

## What the configuration must say

The action cannot see these, so a mistake here can skip a test that should run:

- **Files and commands used at run time.** Tests can read another package's
  files, or build and run a command. List both under `inputs`. Once one package
  lists a file, list every other package that uses it too.
- **Build tags.** Give each variant exactly the tags its CI job uses. An import
  behind a missing tag is invisible.
- **Go programs that CI runs.** List them under `full`.
- **Environment variables, network services, and files git reads.** Nothing
  tracks these.
