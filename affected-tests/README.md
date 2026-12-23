# Affected tests

This action works out which Go packages' tests a pull request can affect, and
says in the job log why it picked each one. **It only reports.** Every test
still runs, and a companion action compares the results with the choice, so a
repository can see what selection would save and miss before it skips anything.

It compares the pull request with the exact base it is merged into, then
follows imports, including the imports of tests, from each changed file to
every package that can reach it. It reads source files directly, so it needs no
module downloads and works out Linux, Windows, and macOS from one Linux job.

## What selection would run

| Changed file | Packages |
| --- | --- |
| Go source, C source, or a file under a package's `testdata` | The package and everything that imports it |
| `_test.go` file | That package |
| Embedded file, or a file or package listed under `inputs` | The packages that embed or list it, and everything that imports them |
| Other file matching `ignore` | None |
| **Anything else** | **Everything** |

Module files, vendored code, workflows, local actions, `mise` files, Makefiles,
and this action's configuration always mean everything, whatever `ignore` says.
So do a Go file that no configured variant builds, a `go.work` file, and a
`go.mod` that replaces a module with a local directory.

Everything also runs outside pull requests, when the checkout is not GitHub's
merge commit with both parents, and when the pull request has the `full-tests`
label or its last commit message has the line `Full-Tests: true`. A label
applies from the next push, because a rerun reuses the original event.

The action fails when a package does not parse or an `inputs` entry matches
nothing.

## Use it

Check out two commits, so that the merge commit's parents are present:

```yaml
jobs:
  affected:
    runs-on: ubuntu-latest
    timeout-minutes: 5
    outputs:
      packages: ${{ steps.affected.outputs.packages }}
    steps:
      - uses: actions/checkout@v7
        with:
          fetch-depth: 2
          persist-credentials: false
      - uses: kenn-io/actions/affected-tests@main
        id: affected
```

Describe the builds CI tests in `.github/affected-tests.json`:

```json
{
  "variants": [
    {"name": "linux", "goos": "linux", "tags": ["fts5"], "cgo": true},
    {"name": "windows", "goos": "windows", "tags": ["fts5"], "cgo": true}
  ],
  "ignore": ["docs/**", "**/*.md"],
  "inputs": {
    "e2e": {"packages": ["cmd/app"]},
    "internal/report": {"files": ["schema/*.sql"]}
  }
}
```

`goarch` defaults to `amd64`. Patterns are relative to the module root and
support `**` and `{a,b}`, except that `inputs` names each package on its own, so
a stale name cannot hide. `goos` is `linux`, `windows`, or `darwin`. `ignore`
never hides Go files, embedded files, `inputs`, or the `testdata` of a package.

After each job that ran every test, compare its results with the choice:

```yaml
      - uses: kenn-io/actions/affected-tests/check@main
        if: ${{ !cancelled() && needs.affected.outputs.packages != '' }}
        with:
          variant: linux
          packages: ${{ needs.affected.outputs.packages }}
          reports: gotestsum/*.json
          suite: linux
```

It warns about each failed test that selection would have skipped, and reports
how much test time selection would have saved. A test that failed and then
passed on a rerun in the same report does not count. A missing report, or one that
stops early, is marked incomplete, because it says nothing about failures.

With `suite` set, it also saves the comparison as an artifact named
`affected-tests-<suite>-attempt-<n>` for 30 days, so a trial can be added up
across runs. Give each test job its own suite name. Check every missed failure
by hand: a flaky test looks the same as a real miss.

## What the configuration must say

The action cannot see these, so a mistake here can skip a test that should run:

- **Files and commands used at run time.** Tests can read another package's
  files, or build and run a command. List both under `inputs`. Once one package
  embeds or lists a file, list every other package that uses it too. For a
  program under `testdata`, list the packages it imports.
- **Build tags.** Give each variant exactly the tags its CI job uses. An import
  or embed behind a missing tag is invisible.
- **Go programs that CI runs.** List them under `full`.
- **Go version.** Files are chosen by the version rules of the Go release this
  action uses. A file limited to an older release, such as `//go:build !go1.27`,
  is invisible.
- **Environment variables, network services, symlinked directories, and files
  git reads.** Nothing tracks these.
