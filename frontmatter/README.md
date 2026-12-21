# Check Markdown frontmatter

Add a dedicated job to a workflow that runs on every pull request, including
docs-only changes. The action installs Go and runs Kit's kennlint v0.71.0.
The repository needs no Go module or secrets.

```yaml
name: Documentation
on:
  pull_request:
  merge_group:
    types: [checks_requested]

permissions:
  contents: read

jobs:
  frontmatter:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7.0.1
        with:
          fetch-depth: 0
          persist-credentials: false
      - uses: kenn-io/actions/frontmatter@main
        with:
          base: ${{ github.event.pull_request.base.sha || github.event.merge_group.base_sha }}
```

Run `gh actions-lock` in the calling repository to pin both actions and
`actions/setup-go`. Keep the default pull request merge checkout so the
diff against the base SHA contains the pull request's changes. The job
fails if it cannot read that commit.

Only changed Markdown paths go to `kennlint frontmatter -changed`.
Unchanged legacy files and deletions stay out of scope. Kit applies its
[documentation policy](https://github.com/kenn-io/kit/blob/v0.71.0/docs/adopting-docs.md),
including README exemptions.

For missing metadata, substitute the actual actor and reported path locally:

```sh
go run go.kenn.io/kit/cmd/kennlint@v0.71.0 frontmatter -fix \
  -by 'human:your-id' -- 'docs/guide.md'
```

Review the changes before committing. For substantive edits, set
`generated.by` to the editor and advance `generated.at` to the edit time.
Formatting alone needs no timestamp change. The action never edits files.
