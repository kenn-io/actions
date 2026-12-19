#!/usr/bin/env bash
set -euo pipefail

check=$(cd "$(dirname "$0")" && pwd)/check.sh
repo=$(mktemp -d)
trap 'rm -rf "$repo"' EXIT
cd -P "$repo"
git init -q
git config user.name fixture
git config user.email fixture@example.org

commit() {
  git add -- "*.md" index.ts
  git commit -qm fixture
}

reject() {
  if bash "$check" > result 2>&1; then
    echo "Expected failure for $1" >&2
    exit 1
  fi
  grep -F -- "$1" result || {
    cat result; exit 1
  }
}

echo 'export const version = 1' > index.ts
touch README.md
echo '# Legacy' > legacy.md
mkdir docs
cat > 'docs/My guide.md' << 'GUIDE'
---
type: Guide
title: My guide
description: Learn how to start the server.
generated: { by: human:test, at: "2026-01-01T00:00:00Z" }
---

# My guide

Start the server.
GUIDE
commit
export FRONTMATTER_BASE
FRONTMATTER_BASE=$(git rev-parse HEAD)
bash "$check"
echo '# Project' > README.md
cp 'docs/My guide.md' docs/new.md
echo >> 'docs/My guide.md'
commit
bash "$check"

echo 'Stop the server.' >> 'docs/My guide.md'
commit
reject 'docs/My guide.md'
grep -F 'content changed without a later generated.at' result
sed 's/2026-01-01/2026-01-02/' 'docs/My guide.md' > updated
mv updated 'docs/My guide.md'
commit
bash "$check"

echo '# Missing' > ./-missing.md
commit
reject '-missing.md: missing opening'
grep -F 'frontmatter -fix' result
rm ./-missing.md
commit
bash "$check"
FRONTMATTER_BASE=0000000000000000000000000000000000000000 reject 'Cannot read the PR base'
