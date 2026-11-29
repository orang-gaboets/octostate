# Getting started with Octostate

This guide takes a first-time user from a small desired-state file through
offline validation, a live reconciliation plan, non-mutating preflight, and
optional apply and audit steps.

The example values are fictional. `config validate` works with them as written,
but live commands must not be run until the target organization and member
values have been replaced with values appropriate for the organization you
intend to inspect.

## What you need

- Go 1.26.11 or later in the 1.26 series, or Go 1.27.4 or later, if you build
  from source, embed Octostate, or develop the repository. A Go installation is
  not required for normal CLI use from a prebuilt archive.
  The repository’s `go.mod` is the source of truth for the language version;
  the [development guide](maintainers/development.md) explains toolchain
  selection.
- A GitHub organization you are authorized to inspect; you also need
  authorization to modify it before running `config apply`.
- A GitHub token held in an environment variable for the shortest path through
  this guide.

For automation, GitHub App authentication is also supported. The complete
authentication flags are documented in the [config reference](cli/config.md).

The shell snippets below use Bash/POSIX syntax. On Windows, use the equivalent
PowerShell commands for `PATH` and environment variables.

## Install and verify the CLI

For releases that provide prebuilt artifacts (starting with v1.3.0), normal CLI
users should download the archive for their platform from the
[GitHub Release](https://github.com/orang-gaboets/octostate/releases), verify
the archive against `checksums.txt`, extract it, and put the executable on
`PATH`. Release archives contain only the executable, `LICENSE`, `README.md`,
and `CHANGELOG.md`.

To verify one downloaded archive, replace the placeholder with its filename:

```bash
archive='octostate_<version>_<platform-archive>'
entry=$(grep -F "  $archive" checksums.txt) || { echo "checksum entry not found: $archive" >&2; exit 1; }
if command -v sha256sum >/dev/null 2>&1; then
  printf '%s\n' "$entry" | sha256sum -c -
else
  printf '%s\n' "$entry" | shasum -a 256 -c -
fi
```

On Windows PowerShell, verify the Windows archive with:

```powershell
$archive = "octostate_<version>_windows_amd64.zip"
$expected = ((Select-String -Path checksums.txt -SimpleMatch "  $archive").Line -split '\s+')[0]
$actual = (Get-FileHash $archive -Algorithm SHA256).Hash.ToLowerInvariant()
if ($actual -ne $expected) { throw "checksum mismatch for $archive" }
```

Releases built after build provenance was added also carry a signed GitHub
build attestation for each archive. These checks need GitHub CLI v2.102.0 or
later, which fixes known weaknesses in attestation identity matching. Replace
the placeholders:

```bash
(
set -euo pipefail
tag='v<version>'
archive='octostate_<version>_<platform-archive>'
# Release identity: the immutable release binds the tag to its commit and assets.
gh release verify "$tag" --repo orang-gaboets/octostate
# Downloaded asset integrity against that immutable release.
gh release verify-asset "$tag" "$archive" --repo orang-gaboets/octostate
# Build provenance: built by the release workflow on main, from the tag's commit.
commit=$(gh api "repos/orang-gaboets/octostate/commits/refs/tags/$tag" --jq .sha)
[[ "$commit" =~ ^[0-9a-f]{40}$ ]] || {
  echo "could not resolve the commit for $tag" >&2
  exit 1
}
gh attestation verify "$archive" \
  --repo orang-gaboets/octostate \
  --cert-identity https://github.com/orang-gaboets/octostate/.github/workflows/release-please.yml@refs/heads/main \
  --source-ref refs/heads/main \
  --source-digest "$commit" \
  --deny-self-hosted-runners
echo "verified $archive"
)
```

The block runs in a subshell with `set -euo pipefail`, so any failed check
stops it without printing `verified`. The commit check matters: GitHub CLI
skips the source digest comparison when `--source-digest` is empty.

Each check answers a different question. The checksum shows the archive
matches `checksums.txt`. `gh release verify` and `gh release verify-asset` show
that the immutable release binds the tag to its commit and that the downloaded
archive is one of its assets. The build attestation shows that Octostate's
release workflow, running from `main` on a GitHub-hosted runner, built the
archive. The release workflow refuses to package any commit other than the
one it runs on, so the attested source digest is the release tag's commit. An
attestation does not prove that the build is reproducible or free of
vulnerabilities. Earlier releases, including v1.3.0, have no build
attestation.

If you prefer to build from source, install a pinned release with Go:

```bash
go install github.com/orang-gaboets/octostate/cmd/octostate@v<version>
```

Ensure Go's install directory is on `PATH`: use `$(go env GOBIN)` when it is
non-empty; otherwise use `$(go env GOPATH)/bin`.

```bash
go_bin="$(go env GOBIN)"
[ -n "$go_bin" ] || go_bin="$(go env GOPATH)/bin"
export PATH="$go_bin:$PATH"
```

For automation or a control repository, use an explicitly selected release
archive or `@v<version>` so the workflow is reproducible. Go programs embedding
Octostate should use the module imports; contributors should clone the
repository and use the development workflow.

Verify that the binary is available:

```bash
octostate --help
```

Create a working directory:

```text
.
├── config/
│   └── organization.yaml
└── state/
```

The `state/` directory is used by the optional snapshot workflow.

## Create desired state

Create `config/organization.yaml` with this small fictional example:

```yaml
organization: example-org
members:
  - username: alice
    role: member
teams:
  - slug: platform
    name: Platform
    privacy: closed
    members:
      - username: alice
        role: maintainer
```

The example is valid against the current schema. `alice` is also declared in
top-level `members` before being assigned to the `platform` team.

## Understand the operation boundaries

| Command | GitHub access | Mutates GitHub | Local effect |
| --- | --- | --- | --- |
| `config validate` | No | No | Reads desired state |
| `config plan` | Yes | No | Prints a live reconciliation plan |
| `config apply --check` | Yes | No | Runs read-only apply preflight |
| `config apply` | Yes | Yes | Executes supported create/update actions |
| `audit pull` | Yes | No | Writes `state/actual/snapshot.json` |
| `audit diff` | No | No | Reads the stored snapshot and prints drift |

The [CLI reference](cli/config.md), [audit reference](cli/audit.md), and
[GitOps overview](gitops/overview.md) remain authoritative for exact behavior
and limitations.

## Validate offline

Validation does not contact GitHub and is safe to run with the fictional sample:

```bash
octostate config validate --config-dir ./config
```

It checks the YAML structure and semantic rules before any live operation.

## Prepare the live example

Stop before running a live command. The plan, apply, and `audit pull` commands
below derive the target organization from `config/organization.yaml`; they do
not accept a separate `--org` flag. Their optional `--expected-org` assertion
binds that target to a caller-authorized organization. The separate
`sync-from-live` workflows use `--org` and are documented in the
[config reference](cli/config.md).

Replace:

- `organization: example-org` with the organization you intend to inspect;
- `username: alice` with the intended GitHub username; and
- any other fictional desired-state values with values appropriate to that
  organization.

Set a token without placing it in the configuration file:

```bash
printf 'GitHub token: '
read -r -s OCTOSTATE_GITHUB_TOKEN
printf '\n'
export OCTOSTATE_GITHUB_TOKEN
# Set this independently of organization.yaml to the organization you authorize
expected_org="<your-org>"
```

The commands below use the environment-backed token source, so the token is
not placed in the Octostate process arguments. Use a short-lived,
least-privilege credential and avoid running these commands on shared systems.
The supported `--token` flag remains available for compatibility, but its value
may be visible to process inspection or diagnostics.

Run validation again after replacing the fictional values:

```bash
octostate config validate --config-dir ./config
```

The live commands below are read-only against GitHub until the optional
`config apply` step; `audit pull` still writes the local snapshot.

## Inspect the live plan

Build a deterministic reconciliation preview:

```bash
octostate config plan \
  --config-dir ./config \
  --expected-org "$expected_org"
```

Review the executable actions and skipped drift. A plan is a preview; it does
not change GitHub.

## Run non-mutating apply preflight

Run the supported apply-path checks before considering any write:

```bash
octostate config apply \
  --config-dir ./config \
  --expected-org "$expected_org" \
  --check
```

`--check` is best-effort, non-mutating preflight. It is not a transactional
GitHub dry run and cannot guarantee that a later apply will succeed because
permissions, organization policy, rate limits, races, and GitHub-side
validation can change afterward.

Review the preflight result before proceeding.

## Optional: intentionally apply changes

The following command mutates GitHub. Run it only after reviewing the plan and
preflight result and confirming that the target organization and desired state
are correct:

```bash
octostate config apply \
  --config-dir ./config \
  --expected-org "$expected_org"
```

`config apply` executes the supported create/update portion of the plan. It does
not automatically execute unsupported delete/remove drift.

## Optional: pull and diff actual state

Pull a normalized actual-state snapshot:

```bash
octostate audit pull \
  --config-dir ./config \
  --state-dir ./state \
  --expected-org "$expected_org"
```

This reads GitHub without mutating it and writes:

```text
state/actual/snapshot.json
```

Snapshots contain organization-sensitive data such as members, invitations,
teams, repositories, and related metadata. Keep them in a private control
repository and do not publish them unintentionally.

Compare desired state with that snapshot offline:

```bash
octostate audit diff \
  --config-dir ./config \
  --state-dir ./state
```

If a command fails or you stop it with Ctrl-C, remove the token before
continuing. When finished, remove the token from the environment:

```bash
unset OCTOSTATE_GITHUB_TOKEN
```

The audit path can run after an intentional apply or independently to inspect
current drift. `audit diff` requires an existing snapshot from `audit pull`.
If apply was skipped, drift is expected whenever the live organization differs
from the desired state.

## Already have an existing organization?

If the organization already has live state that you want to bring into desired
state, see [`config sync-from-live`](cli/config.md) for bootstrap, adopt, and
materialize workflows. Those workflows are intentionally outside this main
walkthrough.

## Where to go next

- Review the [config schema](gitops/config-schema.md) for every supported field.
- Read the [GitOps overview](gitops/overview.md) for reconciliation and drift
  semantics.
- See the [primitive CLI reference](cli/primitives.md) for direct organization,
  repository, topic, team, and user commands.
- Read [control-repository integration](gitops/control-repo-integration.md) if
  automation, approval, or branch policy belongs in a separate control repo.
- See the [documentation index](README.md) for maintainer and security docs.
