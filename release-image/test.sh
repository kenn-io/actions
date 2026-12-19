#!/usr/bin/env bash
set -euo pipefail

root=$(cd "$(dirname "$0")" && pwd)
workspace=$(mktemp -d)
trap 'rm -rf -- "$workspace"' EXIT
cd "$workspace"

# Exercise the same driver as the action on a caller's Bake file.
reject() {
  local message
  sed "$1" "$fixture" > docker-bake.hcl
  if message=$(bash "$root/check.sh" 2>&1) || [[ "$message" != *"$2"* ]]; then
    echo "Expected $1 to fail with '$2', got: $message" >&2
    exit 1
  fi
}

fixture="$root/testdata/platform/docker-bake.hcl"
export VERSION_FORMAT=bare COMMIT_FORMAT=full
cp "$fixture" docker-bake.hcl
bash "$root/check.sh"
sed 's/"bundles"/"default"/g' "$fixture" > docker-bake.hcl
bash "$root/check.sh"
reject 's/trimprefix(VERSION, "v")/VERSION/' 'oci-amd64.args.VERSION'
reject '/targets =/s/"bundles"/"bundles", "base"/' 'group.oci.targets'
reject '/targets =/s/"bundles"/"bundles", "other"/
/target "base"/a\
group "other" { targets = [] }\
target "other" { output = [{ type = "registry" }] }' 'group.oci.targets'

fixture="$root/testdata/inherited/docker-bake.hcl"
export VERSION_FORMAT=tagged COMMIT_FORMAT=full
# A label sourced from COMMIT is correct only when the caller supplies the full SHA.
sed 's/ = REVISION$/ = COMMIT/' "$fixture" > docker-bake.hcl
bash "$root/check.sh"
export COMMIT_FORMAT=short
reject 's/ = REVISION$/ = COMMIT/' 'org.opencontainers.image.revision'
VERSION_FORMAT=invalid reject '' 'version-format'
COMMIT_FORMAT=invalid reject '' 'commit-format'
reject 's/, "arm64"//' 'group.oci.targets'
reject '/call /s/"build"/"check"/' 'oci-amd64.call'
reject 's|linux/[$]{arch}|linux/amd64|' 'oci-arm64.platforms'
reject '/output /d' 'oci-amd64.output count'
reject 's/type = "oci"/type = "registry" }, { type = "oci"/' 'oci-amd64.output count'
reject 's/type = "oci"/type = "docker"/' 'oci-amd64.output[0].type'
reject 's|[$]{OCI_OUTPUT_DIR}|/runner/oci|' 'oci-amd64.output[0].dest'
reject "s|[$]{OCI_OUTPUT_DIR}|/out/\${VERSION}|" 'oci-amd64.output[0].dest'
reject 's|[$]{arch}.oci.tar|amd64.oci.tar|' 'oci-arm64.output[0].dest'
reject 's/VERSION = VERSION/VERSION = "v1.2.3"/' 'oci-amd64.args.VERSION'
reject 's/VERSION = VERSION/VERSION = "v9.8.7"/' 'oci-amd64.args.VERSION'
reject 's/ = OCI_VERSION$/ = "1.2.3"/' 'org.opencontainers.image.version'
reject 's/ = BUILD_DATE$/ = "2026-01-02T03:04:05Z"/' 'org.opencontainers.image.created'
reject 's/ = REVISION$/ = "0123456789abcdef0123456789abcdef01234567"/' 'org.opencontainers.image.revision'
reject 's|https://github.com/example/inherited| |' 'org.opencontainers.image.source'

for key in tar oci-mediatypes; do
  for value in false not-a-boolean; do
    reject "s/\"oci-mediatypes\" = true/\"$key\" = \"$value\"/" "oci-amd64.output[0].$key"
  done
done
reject 's/"oci-mediatypes" = true/"oci-mediatypes" = ""/' 'oci-amd64.output[0].oci-mediatypes'
# BuildKit treats archive as metadata and accepts an empty tar option.
sed 's/"oci-mediatypes" = true/archive = false, tar = "", "oci-mediatypes" = "1"/' "$fixture" > docker-bake.hcl
bash "$root/check.sh"
