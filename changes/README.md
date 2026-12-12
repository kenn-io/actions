# Changes

Select CI lanes from changed paths. Each filter lists paths safe to skip in one
negated brace pattern. Positive exceptions keep inputs a lane still consumes.
An unknown path matches every lane whose skip set leaves it out.

`filters` must be a named YAML mapping in [paths-filter syntax](https://github.com/step-security/paths-filter).
Without `:` or a newline, paths-filter reads a bare string as a filter-file path.
Reserve `changes`, which paths-filter uses for its output. A name collision returns
`groups=[]` and `all=true`. `groups` is a JSON array of
matching names. Filtering runs for pull requests under 3,000 changed files,
manual runs with valid comparison commits, and non-forced push runs with valid
comparison commits. Other events, forced pushes, and manual or push runs
without a valid `base` set `all=true`.

Reference it at `@main`; the lockfile pins the commit. Grant `pull-requests: read`,
and `contents: read` when the job also checks out code.

```yaml
jobs:
  changes:
    runs-on: ubuntu-latest
    timeout-minutes: 5
    permissions:
      pull-requests: read
    outputs:
      groups: ${{ steps.changes.outputs.groups }}
      all: ${{ steps.changes.outputs.all }}
    steps:
      - uses: kenn-io/actions/changes@main
        id: changes
        with:
          filters: |
            go: ['!{frontend/**,docs/**,*.md}', 'docs/embedded.md']
  test:
    needs: changes
    if: ${{ !cancelled() && (needs.changes.result != 'success' || needs.changes.outputs.all == 'true' || contains(fromJSON(needs.changes.outputs.groups), 'go')) }}
    runs-on: ubuntu-latest
    steps:
      - run: echo 'Run Go checks here'
```

Use one combined negated pattern per lane. With the default `some` quantifier,
separate negated patterns also match paths skipped by another pattern.
For one path, use `!docs/**`; a one-entry brace such as `!{docs/**}` does not expand.
Detector failure, including missing `pull-requests: read` permission or invalid
filters, sets `all=true` and runs every lane.

## Manual and push runs

Check out the repository with full history and grant `contents: read`. Set
`base` to a full 40-character lowercase commit SHA. The optional `ref` also
accepts a full lowercase commit SHA and defaults to the triggered commit.
The action compares the two commits directly, including changes on either side.
Forced pushes always skip filtering and set `all=true`.
To compare changes since a branch diverged, use its merge-base commit as `base`.
For a baseline run, pass that same `base` and set `ref` to the candidate commit
SHA so both runs compare the same changes. Ensure both commits are included in
the fetched refs; full history covers branches and tags fetched by the checkout.
Invalid or unavailable commits set `all=true`.

```yaml
jobs:
  changes:
    runs-on: ubuntu-latest
    permissions:
      contents: read
    steps:
      - uses: actions/checkout@v7
        with:
          fetch-depth: 0
      - id: base
        run: echo "sha=$(git merge-base origin/main "$GITHUB_SHA")" >> "$GITHUB_OUTPUT"
      - uses: kenn-io/actions/changes@main
        id: changes
        with:
          base: ${{ steps.base.outputs.sha }}
          filters: |
            go: ['go/**']
```

GitHub lists at most 3,000 changed files. At that count or above, this action
skips filtering and sets `all=true` so a partial file list cannot skip a lane.
