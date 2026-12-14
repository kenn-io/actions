# Sibling pins on main

This action fails a pull request or merge queue entry when the repository pins a
kenn-io sibling at a revision that is not on that sibling's `main` branch.

Sibling repositories squash-merge, so a pull request head never reaches the
sibling's `main`. Go can download such a commit only while the module proxy
still caches it, and a later clean build fails with `unknown revision`. While a
change spans two repositories, a pull request may pin the sibling's open pull
request. This check only blocks the merge.

## What it checks

The action reads these files anywhere in the candidate checkout, except under
`node_modules`:

- `go.mod`: every `go.kenn.io/*` requirement, direct or indirect, and every
  replacement that points at a `go.kenn.io` module. A replacement that points a
  sibling module at a fork fails.
- `package.json` and `bun.lock`: `github:kenn-io/...` and
  `git+https://github.com/kenn-io/...` dependencies.
- `Makefile`: `go run` and `go install` of `go.kenn.io/...@VERSION`, including
  versions assigned to Makefile variables literally or read via
  `$(shell go list -m -f '{{.Version}}' <module>)` from `go.mod` or
  `$(shell sed -n 's/^ *version: "\(v[^"]*\)"/\1/p' .custom-gcl.yml)` from a
  single-plugin `.custom-gcl.yml`.
- `.custom-gcl.yml`: `go.kenn.io` golangci-lint plugin versions.
- `.github/workflows/*.yml`, `action.yml`, and `action.yaml`:
  `uses: kenn-io/...@REF` steps and reusable workflows, including this action's
  own pin.

A pseudo-version names a commit. Any other Go version names a tag. The check
asks GitHub to compare each revision with the sibling's `main` and fails when
the revision has commits that `main` does not.

## Use it

Add a workflow that runs on `pull_request` and `merge_group`, then make its job
a required status check for `main`.

```yaml
name: Sibling pins on main

on:
  pull_request:
    types: [opened, synchronize, reopened]
  merge_group:
    types: [checks_requested]

permissions:
  contents: read

jobs:
  sibling-pins:
    name: Sibling pins on main
    runs-on: ubuntu-latest
    timeout-minutes: 10
    steps:
      - uses: kenn-io/actions/sibling-pins@main
```

- `pull_request` runs with the same permissions as normal pull request CI,
  including for forks. The action checks out only the candidate's dependency
  files and never runs the candidate's code. Do not use `pull_request_target`.
- Reference the action at `@main`; the lockfile pins the commit.
- Keep the job name `Sibling pins on main`. The required status check matches
  that name.
- Leave out the `edited` type. GitHub sends it when someone edits the pull
  request's title or description, or changes its base branch. Each edit starts
  another run on the same commit, and GitHub reports the newest run's result.
  If that run is cancelled, for example by a concurrency group, the required
  check stays cancelled and the merge queue rejects the pull request.
- Don't skip the job with `if:` either. A skipped required job counts as
  passing, so a skipped run would replace a real failure.
- A base branch change does not rerun the check. The merge queue checks the
  merge group commit. Without a merge queue, push a commit or close and reopen
  the pull request to check it against the new base.
- Run the action in its own job. It installs its own Go version.
- A pull request with no merge ref fails with a merge-conflicts notice.
  Resolve the conflicts; that push runs the check, as does the merge queue.

### Private siblings

The job's own token can read public siblings only. A private sibling the token
cannot read fails with "has no revision ..., or this check cannot read the
repository". When a repository pins private siblings, pass a GitHub App token
with contents read access to them:

Fork pull request workflows do not receive repository secrets, so the App token
below is available only to same-repository pull requests and merge groups.

```yaml
    steps:
      - name: Read sibling repositories
        id: token
        uses: actions/create-github-app-token@v3.3.0
        with:
          app-id: ${{ vars.<APP_ID_VARIABLE> }}
          private-key: ${{ secrets.<APP_PRIVATE_KEY_SECRET> }}
          owner: kenn-io
          permission-contents: read
      - uses: kenn-io/actions/sibling-pins@main
        with:
          github-token: ${{ steps.token.outputs.token }}
```

## Fix a finding

Move the pin to the sibling's merged commit on `main`.

- For a Go module, run `go get go.kenn.io/<repo>@<commit>` and then
  `go mod tidy`. An indirect requirement counts; Go downloads it the same way.
- For a frontend package, change the `#<commit>` in `package.json` and reinstall
  to update `bun.lock`.

## Run it locally

From the repository root, with `GH_TOKEN` or `GITHUB_TOKEN` set to a token that
can read the pinned siblings:

```sh
GH_TOKEN="$(gh auth token)" go run go.kenn.io/actions/sibling-pins@<commit> --root .
```

Go programs can import `go.kenn.io/actions/sibling-pins/siblingpins`, call
`Collect`, and pass the pins to `GitHub.Check` for structured findings.
`GitHub.CheckResults` returns every pin with the revision compared.

## Limits

The checker reads only `go.mod`, `package.json`, `bun.lock`, `Makefile`,
`.custom-gcl.yml`, `action.yml`, `action.yaml`, and `.github/workflows/*.{yml,yaml}`
outside `node_modules` and `.git`. Pins in included `.mk` files, shell scripts,
or `go.work` are not read.

`Makefile` scanning is a static single-pass line scanner for ordinary Makefiles,
not a GNU Make evaluator:

- Variable resolution reads top-level (non-tab-indented) single-line assignments
  in file order, respects `?=` defaults and `override` precedence, marks `!=`,
  `+=` on an existing variable, and unrecognized multi-token values as
  unsupported, and uses each variable's final parsed assignment when expanding
  `$(VAR)` or `${VAR}` references (one level deep).
- It does not evaluate GNU Make conditionals (`ifeq`, `ifneq`, `ifdef`,
  `ifndef`), `:=` vs `=` expansion timing (including command variables assigned
  with `:=` before a later version reassignment), `include`/`-include`/`sinclude`,
  `define`/`endef` blocks, `$(eval ...)`, backslash line continuations,
  target-specific variable overrides (`target: VAR := ...`), single-character
  Make variables (`$X`), or environment and command-line overrides (`GOFLAGS`,
  `GOWORK`, `make VAR=...`).
- Module-path variable expansion resolves single-token `go.kenn.io/...`
  variables assigned directly (such as `KIT_MODULE := go.kenn.io/kit`); composed
  or multi-level module-path variables are not expanded.
- Only the two exact `$(shell ...)` forms listed above resolve automatically;
  any other `$(shell ...)` command fails as an unsupported revision. `go list -m`
  reads unreplaced root sibling requirements from `go.mod` in the same directory
  (submodules, replaced modules, `-modfile`, `-C`, and `go.work` are not
  resolved). `sed` resolves only single-plugin `.custom-gcl.yml` files under the
  Makefile's directory whose quoted `version:` line appears once with no
  trailing text or comments.
