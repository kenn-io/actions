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

Check out the repository at the workspace root. The action needs Bash,
Docker Buildx, and `jq`. Pin `@main` with the calling repository's `actions.lock`.

Match the inputs to the product's release process.

| Input | Default | When to change it |
| --- | --- | --- |
| `version-format` | `tagged` expects `v1.2.3` | Use `bare` for a binary stamped with `1.2.3`, as in Docbank. |
| `commit-format` | `full` supplies a 40-character `COMMIT` | Use `short` for the first eight characters, as in Kata. |

Docbank can require a bare version in the build argument with this step.

```yaml
- uses: kenn-io/actions/release-image@main
  with:
    version-format: bare
```

## Bake contract

The `oci` group must resolve to exactly these two targets, in either order.
Nested groups work. Linked build contexts do not count as group members.
Each target must use the default build operation or `call = "build"`.
A call such as `check` skips export even if the plan lists an output.
Each target declares one platform and one output of type `oci`.

| Target | Platform | Output destination |
| --- | --- | --- |
| `oci-amd64` | `linux/amd64` | `${OCI_OUTPUT_DIR}/amd64.oci.tar` |
| `oci-arm64` | `linux/arm64` | `${OCI_OUTPUT_DIR}/arm64.oci.tar` |

Keep the default tar export and OCI media types. If set, `tar` and
`oci-mediatypes` must be true (`1`, `t`, `T`, `true`, `True`, or `TRUE`).
Only `tar` also accepts an empty string. The
[BuildKit OCI exporter](https://github.com/moby/buildkit/blob/v0.34.0/exporter/oci/export.go#L63-L100)
uses `tar` to select archive output and treats `archive` as metadata.

The action prints plans for two sample releases with different versions,
commit IDs, dates, and output directories. This catches a target frozen at
the first sample. Each plan uses a tagged `VERSION`, a bare `OCI_VERSION`,
and the full commit ID for `REVISION`, even with `commit-format: short`.

| Field on each target | Expected value |
| --- | --- |
| Build argument `VERSION` | `VERSION` for `tagged` or `OCI_VERSION` for `bare` |
| Label `org.opencontainers.image.version` | `OCI_VERSION` |
| Label `org.opencontainers.image.created` | `BUILD_DATE` |
| Label `org.opencontainers.image.revision` | `REVISION` |
| Label `org.opencontainers.image.source` | A nonblank source string. The action does not verify the URL. |

Additional labels are welcome. See the [inherited target](testdata/inherited/docker-bake.hcl)
and [platform matrix](testdata/platform/docker-bake.hcl) examples. Both produce
the same release layout. Run `bash release-image/test.sh` in this repository
to check both examples and the malformed plans.
