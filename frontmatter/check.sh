#!/usr/bin/env bash
set -euo pipefail

if [[ ! ${FRONTMATTER_BASE:-} =~ ^[0-9a-f]{40}$ ]] ||
  ! git cat-file -e "$FRONTMATTER_BASE^{commit}" 2> /dev/null; then
  echo 'Cannot read the PR base commit. Pass github.event.pull_request.base.sha and check out with fetch-depth: 0.' >&2
  exit 1
fi

# Keep git failures visible and preserve filenames containing whitespace.
list=$(mktemp)
trap 'rm -f "$list"' EXIT
git diff --name-only -z --diff-filter=ACMRT "$FRONTMATTER_BASE" HEAD -- ':(icase)*.md' > "$list"
files=()
while IFS= read -r -d '' file; do
  files+=("$file")
done < "$list"
if ((${#files[@]} == 0)); then
  echo 'No changed Markdown files.'
  exit 0
fi

checker=go.kenn.io/kit/cmd/kennlint@v0.71.0
if ! GOWORK=off go run "$checker" frontmatter -changed "$FRONTMATTER_BASE" -- "${files[@]}"; then
  echo "To fill missing fields locally, run go run $checker frontmatter -fix -by '<actor>' -- '<path>'" >&2
  echo 'Choose the actual author and review generated.at. Advance it manually for substantive edits.' >&2
  exit 1
fi
