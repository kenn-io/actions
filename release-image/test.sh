#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"

export VERSION=v1.2.3 OCI_VERSION=1.2.3 OCI_OUTPUT_DIR=/test-out
export BUILD_DATE=2026-01-02T03:04:05Z COMMIT=0123456789abcdef0123456789abcdef01234567
export REVISION="$COMMIT"

for layout in inherited platform; do
  plan=$(cd "testdata/$layout" && docker buildx bake --print oci)
  jq -er -f check.jq <<< "$plan"
done

# Change one field at a time in the printed plan. Expect a diagnostic for that field.
reject() {
  local broken message
  broken=$(jq "$1" <<< "$plan")
  if message=$(jq -er -f check.jq <<< "$broken" 2>&1) || [[ "$message" != *"$2"* ]]; then
    echo "Expected $1 to fail with '$2', got: $message" >&2
    exit 1
  fi
}

reject '.group.oci.targets = ["oci-amd64"]' 'oci.targets'
reject '.group.oci.targets += ["oci-extra"]' 'oci.targets'
reject 'del(.target["oci-arm64"])' 'oci-arm64'
reject '.target["oci-amd64"].platforms = ["linux/arm64"]' 'oci-amd64.platforms'
reject '.target["oci-arm64"].output = []' 'oci-arm64.output'
reject '.target["oci-amd64"].output += [{"type":"registry"}]' 'oci-amd64.output'
reject '.target["oci-amd64"].output[0].type = "docker"' 'oci-amd64.output'
reject '.target["oci-arm64"].output[0].archive = "false"' 'oci-arm64.output'
reject '.target["oci-amd64"].output[0].tar = "false"' 'oci-amd64.output'
reject '.target["oci-arm64"].output[0].tar = false' 'oci-arm64.output'
reject '.target["oci-arm64"].output[0].dest = "./dist/arm64.oci.tar"' 'oci-arm64.output'
reject '.target["oci-arm64"].output[0].dest = env.OCI_OUTPUT_DIR + "/amd64.oci.tar"' 'oci-arm64.output'
reject '.target["oci-amd64"].args.VERSION = "v9.8.7"' 'oci-amd64.args.VERSION'
reject '.target["oci-arm64"].labels["org.opencontainers.image.version"] = "9.8.7"' 'org.opencontainers.image.version'
reject '.target["oci-arm64"].labels["org.opencontainers.image.version"] = env.VERSION' 'org.opencontainers.image.version'
reject 'del(.target["oci-amd64"].labels["org.opencontainers.image.created"])' 'org.opencontainers.image.created'
reject '.target["oci-arm64"].labels["org.opencontainers.image.revision"] = "unknown"' 'org.opencontainers.image.revision'
reject '.target["oci-amd64"].labels["org.opencontainers.image.source"] = " "' 'org.opencontainers.image.source'
