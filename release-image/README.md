# Release image

Check the release targets in a repository's `docker-bake.hcl` with
`docker buildx bake --print oci`. The action reads the resolved plan. It never
builds, pushes, or signs an image. The external release process handles those
steps. Keep separate checks for the Dockerfile, archive contents, and startup.

## Add the check

```yaml
name: Release image
on:
  pull_request: {}
  merge_group: {types: [checks_requested]}
permissions:
  contents: read
jobs:
  release-image:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7.0.1
        with:
          persist-credentials: false
      - uses: kenn-io/actions/release-image@main
```

Check out the repository at the workspace root. The action takes no inputs
and needs Bash, Docker Buildx, and `jq`. Pin `@main` with the calling
repository's `actions.lock`.

## Bake contract

The `oci` group must resolve to exactly these two targets, in either order.
Each target declares one platform and one output of type `oci`.
Keep the default tar export. The check rejects both `tar=false` and
`archive=false`, even when the destination ends in `.oci.tar`.

| Target | Platform | Output destination |
| --- | --- | --- |
| `oci-amd64` | `linux/amd64` | `${OCI_OUTPUT_DIR}/amd64.oci.tar` |
| `oci-arm64` | `linux/arm64` | `${OCI_OUTPUT_DIR}/arm64.oci.tar` |

The action sets `VERSION=v1.2.3` and `OCI_VERSION=1.2.3` for the same release.
It supplies the same full commit ID for `COMMIT` and `REVISION`. Each product
chooses how to pass the commit ID to its binary.

| Field on each target | Expected value |
| --- | --- |
| Build argument `VERSION` | `VERSION`, with or without the tag's leading `v` |
| Label `org.opencontainers.image.version` | `OCI_VERSION` |
| Label `org.opencontainers.image.created` | `BUILD_DATE` |
| Label `org.opencontainers.image.revision` | `REVISION` |
| Label `org.opencontainers.image.source` | A nonblank source string. The action does not verify the URL. |

Additional labels are welcome. See the [inherited target](testdata/inherited/docker-bake.hcl)
and [platform matrix](testdata/platform/docker-bake.hcl) examples. Both produce
the same release layout. Run `bash release-image/test.sh` in this repository
to check both examples and the malformed plans.
