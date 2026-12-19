#!/usr/bin/env bash
set -euo pipefail

check_release() {
  local expected
  export VERSION="$1" OCI_VERSION="${1#v}" REVISION="$2" BUILD_DATE="$3"
  export OCI_OUTPUT_DIR="$4"
  case "$VERSION_FORMAT" in
    tagged) expected="$VERSION" ;;
    bare) expected="$OCI_VERSION" ;;
    *)
      echo "version-format must be tagged or bare" >&2
      exit 1
      ;;
  esac
  case "$COMMIT_FORMAT" in
    full) export COMMIT="$REVISION" ;;
    short) export COMMIT="${REVISION:0:8}" ;;
    *)
      echo "commit-format must be full or short" >&2
      exit 1
      ;;
  esac
  docker buildx bake --print oci | jq -er --arg version "$expected" -f "$(dirname "$0")/check.jq"
}

# A plan pinned to the first release must fail on the second.
check_release v1.2.3 0123456789abcdef0123456789abcdef01234567 2026-01-02T03:04:05Z /runner/oci
check_release v2.4.6 fedcba9876543210fedcba9876543210fedcba98 2026-07-08T09:10:11Z /tmp/release
