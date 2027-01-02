# kenn-io actions

Shared GitHub Actions for kenn-io repositories.

| Action | Purpose |
| --- | --- |
| [`affected-tests`](affected-tests/README.md) | Picks the Go packages whose tests a pull request can affect. |
| [`changes`](changes/README.md) | Runs jobs for changed path groups, with full coverage for unknown paths. |
| [`first-paint`](first-paint/README.md) | Fails when a page can paint before its stylesheets or fonts are in place. |
| [`release-commands`](release-commands/README.md) | Checks documented commands and flags against the latest release. |
| [`test-report`](test-report/README.md) | Saves a test run's JSON report as an artifact named for its suite and job. |
| [`sibling-pins`](sibling-pins/README.md) | Blocks a merge that pins a kenn-io sibling at a revision off that sibling's `main`. |

Reference each action at `@main`. The calling repository's
`.github/workflows/actions.lock` pins it to a commit; run `gh actions-lock` to
move that pin to the current `main`.

## Shared Renovate preset

[`renovate/default.json`](renovate/default.json) holds the Renovate settings
that every kenn-io repository shares. It sets how long a release waits, which
updates share a pull request, how container images are pinned, where Renovate
looks for versions, and which versions it skips. Extend it from a repository's
Renovate config:

```json
{
  "extends": ["config:recommended", "github>kenn-io/actions//renovate/default"]
}
```

`renovate/release-age` is the old name. It works until every repository has moved.

The preset does the following:

- Sets `minimumReleaseAge` to 7 days with `internalChecksFilter: "strict"`, so
  Renovate creates no branch until a release has aged.
- Counts a passed release-age check as success (`internalChecksAsSuccess`), so a
  repository with `prCreation: "not-pending"` gets a pull request for a branch
  that has no CI. Renovate ignores its own checks by default, and such a branch
  stayed pending forever. A release-age check that has not passed still counts
  as pending.
- Keeps a branch with a pending release-age check from getting a pull request
  (`prNotPendingHours`). Renovate's default opens one after 25 hours, which
  starts CI before the 7 days are up. Renovate cannot turn the timeout off, so
  the preset sets it to 10 years. A branch whose update has no release
  timestamp, such as some Docker digests, waits until someone updates it by
  hand.
- Requires a release timestamp. Renovate holds a release whose registry gives no
  publish date until someone updates it by hand.
  [Container images](#container-images) describes how images get their dates.
- Exempts kenn-io releases (`kenn-io/*` actions and tools, `go.kenn.io/*` and
  `github.com/kenn-io/*` modules, `@kenn-io/*` packages, and
  `ghcr.io/kenn-io/*` images) from the wait and from the repository's schedule.
- Opens kenn-io-only pull requests when Renovate creates their update branches
  and bypasses the concurrent PR and branch limits for those updates. A mixed
  group can inherit PR-opening timing from a third-party package, often the
  alphabetically first. Keep kenn-io updates in a separate group. Their PRs
  and branches still count toward the shared limits for other groups. When a
  group includes a kenn-io update, its whole branch bypasses both limits,
  including its other updates.
- Exempts security fixes from the wait and the schedule. They also open for a
  package that a repository rule disables. To keep a fix from opening, the rule
  must also set `overridePackageName` to a name that no package has, because
  Renovate matches security fixes by package name.
- Gives every pull request the usual title, branch name, and body, whichever
  rule opened it.
- Lets a lock file refresh (`lockFileMaintenance`) for npm, pnpm, Yarn, or Bun
  open without a release timestamp. A refresh has no timestamp of its own, so
  with the timestamp requirement it would sit on a pending check forever. The
  package manager holds the refresh to the wait instead, as
  [Package manager release age](#package-manager-release-age) describes.
- Turns off the Dependency Dashboard. Its "Pending Status Checks" checkboxes
  open a pull request for an unaged release right away, which defeats the wait.
- Removes the hourly limit on new Renovate pull requests (`prHourlyLimit`).
  Renovate's default of 2 an hour stops it from creating a new branch once 2
  Renovate pull requests have opened that hour. A weekly schedule gets about
  one run in its window, so a repository with more than 2 groups to update
  opened only 2 a week, and the same groups lost every week. One pull request
  per group already keeps the count small.
- Excludes TypeScript `7.0.x`, including prereleases, because it lacks the
  compiler API that `svelte-check` needs. Later `7.x` versions remain eligible.
  The rule matches both the dependency name and package name `typescript`, so
  explicit aliases such as `"@typescript/native": "npm:typescript@7.0.2"` remain
  eligible for updates.
- Turns off updates for HashiCorp's OpenTofu and Terraform providers, and caps
  `aws`, `azurerm`, `google`, `google-beta`, and `hcp` at a fixed version. The
  rules in the preset say why, and when to remove them.
- Tracks `minimum_prek_version` in `prek.toml` and `.pre-commit-config.yaml`
  and `prek-version` in GitHub workflows alongside the mise pin. Repositories
  with an `enabledManagers` list need `custom.regex` and, for mise pins, `mise`.
- Groups updates from Renovate's `npm` manager, which covers npm, pnpm, and
  Yarn, with updates from its `bun` manager into one "JavaScript dependencies"
  pull request. A repository that switches package managers keeps the same
  group. `@kenn-io/*` and `kenn-io/*` packages stay out of it, so they keep
  their own timing. A repository rule that sets another `groupName` for these
  packages wins, because Renovate applies repository rules after preset rules.
  The preset cannot turn on a manager: a repository that sets
  `enabledManagers` replaces the whole list, so it must list `bun` itself to
  get Bun updates.

Repositories extending this preset from `main` automatically inherit the
constraint on their next Renovate run after it merges. Equivalent local
`7.0.x` exclusions can then be removed. Stricter local `<7` overrides remain
valid and should stay in place.

Keep the release-age settings in this preset. A repository does not override
them, and it does not turn the Dependency Dashboard back on. When Renovate
cannot finish an update, such as a version with a checksum it cannot update,
the repository keeps the update enabled and says in the rule's `description`
what to fix on the branch before merging.

### Container images

The preset keeps container images on the same 7-day wait:

- It pins every image in a Dockerfile, Compose file, or workflow `container` or
  `services` entry to a digest, and in Kubernetes manifests where a repository
  turns on that manager. A bare tag such as
  `golang:1.27` pulls whatever was pushed last, so it skips the wait.
- It finds images in other places when they are written as
  `name:tag@sha256:digest`: anywhere in `.github/` YAML, and in shell scripts,
  makefiles, TOML, and Go files other than tests. An image without a digest is
  invisible there.
- It finds a push date for images outside Docker Hub. `gcr.io/distroless`,
  `mcr.microsoft.com`, and `quay.io/pypa/manylinux*` dates come from those
  registries' own APIs. `mirror.gcr.io`, uv, and gitleaks dates come from Docker
  Hub, which has the same digests. Other images outside Docker Hub, such as
  those on `ghcr.io`, stay on hold until the preset has a date source for them.
- It never proposes a new Postgres major version.

A rule in a repository that matches the `docker` datasource does not match the
images that get dates from a registry's own API. Match those by package name. A
rule that matches a `mirror.gcr.io`, uv, or gitleaks image needs `matchDepNames`,
because the preset changes the package name. A repository that sets
`enabledManagers` must list `custom.regex`, `dockerfile`, and `docker-compose`
to get all of this.

### Tool versions

Put a new tool in `mise.toml` and commit `mise.lock`. Renovate updates both
without extra rules.

The preset also tracks tool versions that Renovate's own managers do not read.
A repository that sets `enabledManagers` must list `custom.regex` to get this,
and `mise` for the tools in `mise.toml`.

- The golangci-lint version and the plugins in `.custom-gcl.yml`, and
  `FASTGCL_VERSION` in a Makefile. golangci-lint and fastgcl share one pull
  request, because each fastgcl release supports one golangci-lint version. After
  a kit plugin update, run `kennlint config` and commit `.golangci.yml`.
- `go:go.kenn.io/fastgcl` in `mise.toml` joins the same pull request. A
  repository rule that groups the `mise` manager would take it out again, so add
  `"matchDepNames": ["!go:go.kenn.io/fastgcl"]` to that rule.
- Go tools at a release, such as
  `go run go.kenn.io/kit/cmd/kennlint@v0.82.0`, in workflows, makefiles, shell
  scripts, Dockerfiles, hook configs, and `go:generate` lines. Pin a release. A
  commit has no version, so Renovate cannot update it.
- npm packages in `npx`, `bunx`, and `npm install` commands, and Python packages
  written as `name==1.2.3`, in the same kinds of file.
- The `version` input of the jactionlint and arbitre actions, the `bun-version`
  input of `step-security/setup-bun`, and hook repositories in `prek.toml`.
- Versions in GitHub release download addresses in workflows, makefiles, shell
  scripts, and Dockerfiles.

For any other version, put a comment on the line above it:

```make
# renovate: datasource=go depName=go.kenn.io/kit
KIT_VERSION := v0.82.0
```

The comment also takes `packageName`, `versioning`, and `extractVersion`, in that
order. Use `extractVersion=^v(?<version>.+)$` when the release tag starts with
`v` and the file does not.

When the line after the version holds the SHA-256 of a GitHub release file, use
`datasource=github-release-attachments`. Renovate then updates the version and
the checksum together:

```sh
# renovate: datasource=github-release-attachments depName=docker/compose
COMPOSE_VERSION=v5.8.0
COMPOSE_SHA256=b8840f5008c447f41fce0a57ae3adeab42c89b1eb6e6012524bcabbfb4ffbaf6
```

### Package manager release age

Renovate's wait covers the versions it proposes. It does not cover the
transitive packages a package manager picks while it rewrites a lock file, or
anything a person installs by hand. Every JavaScript project sets its package
manager's own 7-day limit next to its lock file:

| Package manager | File | Setting |
| --- | --- | --- |
| npm 11.10 or later | `.npmrc` | `min-release-age=7` (days) |
| Bun | `bunfig.toml` | `minimumReleaseAge = 604800` under `[install]` (seconds) |
| pnpm 10.16 or later | `pnpm-workspace.yaml` | `minimumReleaseAge: 10080` (minutes) |

Renovate gives npm a `--before` date of its own, but it drops that date without
failing when an exact pin is too young. With `min-release-age` in `.npmrc`,
Renovate leaves the limit to npm. Renovate gives Bun and pnpm no limit at all.

The limit applies only when the package manager picks versions. A frozen
install, such as `npm ci` or `bun install --frozen-lockfile`, installs the
locked versions as they are.

A security fix younger than 7 days needs an exclusion for the fixed package,
removed once the release is 7 days old: `min-release-age-exclude[]=<name>` in
`.npmrc` (npm 11.17 or later), `minimumReleaseAgeExcludes` in `bunfig.toml`, or
`minimumReleaseAgeExclude` in `pnpm-workspace.yaml`. A project that installs a
`@kenn-io/*` package from a registry excludes those packages the same way, or
the package manager refuses a kenn-io release the preset exempts.

## Development

Build and test with `-trimpath` so every checkout and git worktree shares one
Go build cache instead of compiling its own copy of every package. CI sets
`GOFLAGS=-trimpath`. Run `go env -w GOFLAGS=-trimpath` once to get the same
behavior locally, and use `GOFLAGS=-trimpath=false` to opt out for one command.

A trimmed binary does not record where its source files live, so Delve needs
help finding them:

- `dlv debug` and `dlv test` inherit `GOFLAGS`. Pass
  `--build-flags=-trimpath=false` so the debug build records real paths. Debug
  builds disable optimizations, so they never shared cache entries anyway.
- `dlv exec` and `dlv attach` on a trimmed binary: start Delve from the module
  directory and run `config substitute-path -guess` (Delve 1.24 or later). It
  maps the module path to your checkout, the standard library to `GOROOT`, and
  dependencies to the module cache.

## Contributing

We welcome bug reports and feature requests from everyone. To protect our users'
security, we accept pull requests only from trusted collaborators, so please do
not send unsolicited ones. See [CONTRIBUTING.md](CONTRIBUTING.md) for how to
report a problem, request a feature, or become a collaborator.
