# Development

## Setup

1. Clone the repository:

   ```bash
   git clone https://github.com/orang-gaboets/octostate.git
   cd octostate
   ```

2. Install Go 1.26.12 or later in the 1.26 series, or Go 1.27.5 or later:

   ```bash
   go version
   ```

   The module's `go 1.26.12` directive implies the `go1.26.12` toolchain.
   Go commands automatically select it when toolchain switching is enabled.

3. Install module dependencies:

   ```bash
   go mod tidy
   ```

4. Optionally install `pre-commit` for the recommended local hook workflow.
   It is not required to build, test, or contribute; CI remains authoritative
   for required checks:

   ```bash
   pip install pre-commit
   pre-commit install
   ```

5. Build the project if you want a local binary:

   ```bash
   go build -o bin/octostate ./cmd/octostate
   ```

## Common Commands

Use these examples when working from source during development. User-facing
CLI docs prefer the installed `octostate` binary.

```bash
# Build
go build -o bin/octostate ./cmd/octostate

# Run help / smoke check
go run ./cmd/octostate --help

# Format (check / write)
gofmt -l .
gofmt -w <files>

# Static checks
go vet ./...
golangci-lint run --timeout=5m
go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.12
ruby .github/scripts/check-doc-links.rb
ruby .github/scripts/check-doc-links.test.rb
ruby .github/scripts/check-external-doc-links.test.rb
go run golang.org/x/vuln/cmd/govulncheck@v1.5.0 ./...
go test -race ./pkg/gitops/...

# Tests
go test ./...
go test ./... -cover -coverprofile=coverage.out

# Pre-commit hooks
pre-commit install
pre-commit run --all-files
pre-commit run govulncheck --hook-stage manual --all-files
```

The `actionlint` hook runs automatically for workflow files in the local
pre-commit setup. The first `go run ...actionlint...` invocation downloads the
tool if it is not already cached.

`ruby .github/scripts/check-doc-links.rb` checks relative documentation links
and heading anchors offline. It runs in the CI `actionlint` job. The weekly
external monitor is separate and is not a pull-request check. See
[Documentation links](documentation-links.md).

The `govulncheck` hook is manual so you can run it on demand without slowing
every commit.

The dedicated `.github/workflows/govulncheck.yml` workflow runs on pull
requests, pushes to `main`, a daily schedule, and manual
dispatch. It is detection-only: it queries the normal Go vulnerability
database and fails visibly when reachable vulnerabilities are found. Handle
remediation separately through the normal issue and pull-request workflow; the
monitoring workflow does not modify dependencies or the Go toolchain.

The separate `.github/workflows/go-toolchain-remediation.yml` workflow is the
only repository automation that may propose Go toolchain remediation. It does
not change #223's detection-only contract. The workflow runs on its daily
schedule and `workflow_dispatch`; the remediation job runs only on
`refs/heads/main`. A manual dispatch runs the normal remediation flow.
The remediation job checks out trusted `main`, fetches `origin/main`, and
switches to the exact detached `origin/main` commit before it runs the
classifier or mints any write-capable token.

`go.mod` remains the source of truth for the selected toolchain, and
this development guide is the designated duplicate maintainer reference for
that value. The remediation workflow updates only `go.mod` and this file's
setup section when it proposes a patch-line toolchain bump; it must leave the
`go` language-version directive unchanged. When no explicit `toolchain`
directive exists, the helper reads the implicit version from `go` and adds a
`toolchain` directive for the newer patch. The initial pinned `actions/setup-go`
step exports `GOTOOLCHAIN=local`. With that setting, the pinned action reads
the `go` directive rather than a newer `toolchain` directive when using
`go-version-file`. This caused candidate validation to run with the old Go
version and fail its exact-version guard. Candidate setup therefore passes the
classified target explicitly via `go-version`; the guard still runs before
tests, vet, the post-update scan, and verification.

The remediation workflow pins the vulnerability scanner to
`golang.org/x/vuln/cmd/govulncheck@v1.5.0` for both the initial and
post-update structured scans. Its write-capable token step uses the pinned
[`actions/create-github-app-token` action](../../.github/workflows/go-toolchain-remediation.yml)
with only `contents: write` and `pull-requests: write`. Organization-level
Actions configuration for the maintenance App stays external to this
repository. The workflow declares the protected `go-toolchain-remediation`
environment with deployment record creation disabled because the environment
is used for credential scoping and access control rather than application
deployment. It expects the organization Client ID variable
`GO_TOOLCHAIN_REMEDIATION_APP_CLIENT_ID` plus the
`GO_TOOLCHAIN_REMEDIATION_APP_PRIVATE_KEY` secret in that environment. Configure
the environment's branch policy to allow `main` only, and remove any old
organization-level copy of the private-key secret after the environment secret
is populated. This documentation does not claim that the environment, App
installation, secret values, or branch ruleset configuration have already been
verified. The maintenance App must not be a `main` branch or ruleset bypass
actor.

The remediation workflow sources `.github/scripts/git-remote-auth.sh` for its
three authenticated branch-existence checks. The helper reads the App token
from `GH_TOKEN`, builds GitHub's `x-access-token` Basic authorization header,
and supplies the header through Git's environment-backed configuration. It
keeps the token and encoded header out of child process arguments, clears
inherited credential helpers and extra headers, disables redirects and Git
tracing, validates the effective origin, and matches the returned full ref
name before deciding whether a branch exists. Authentication, permission,
network, and malformed-response failures all stop remediation and are reported
as safe result labels with the Git exit status.

When the classifier finds an eligible same-minor Go patch upgrade, the
remediation workflow proposes a draft PR from a deterministic branch named
`ci/go-toolchain-X.Y.Z`. The generated commit and PR title are both
`ci: bump Go toolchain to X.Y.Z`. Duplicate detection recognizes the stable PR
marker `<!-- octostate-go-toolchain-remediation:v1 -->` or the deterministic
`ci/go-toolchain-` branch prefix. Exact duplicates additionally require the
expected repository, `main` base, App bot, head, and current/target metadata.
The pinned-base metadata comment is recorded for audit/recovery context only; it
is not used as the duplicate-match predicate. A matching existing PR causes a
no-op exit; a different recognized remediation PR, an unexpected branch
collision, changed `main`, invalid classifier output, failed validation, or any
GitHub API/authentication problem fails closed without rewriting existing
remediation work.

If the workflow creates the remote branch but cannot open the draft PR, it
fails and leaves orphan-branch recovery to a maintainer: confirm whether a
matching draft PR already exists, then either create the draft PR manually
with the same marker or delete the orphan branch after verifying that no PR is
attached to it. The automation never force-pushes, approves, marks ready,
merges, deletes, or rewrites remediation branches or PRs; human review starts
only after the draft PR exists.

The race-detector check stays scoped to `pkg/gitops/...` because that tree
contains the bounded-concurrency collector, planner, and apply packages. That
keeps the check focused on the code most likely to hide shared-memory races
while avoiding a slower full-repository `-race` pass on every PR.

For config replacement changes, run the targeted Windows-oriented coverage
used by CI:

```bash
go test ./internal/filereplace ./internal/contributors ./pkg/gitops/config ./pkg/gitops/snapshot ./cmd/octostate/internal/configproposal ./cmd/octostate/config
```

GitHub Actions runs that check on `windows-latest`.

## Optional local mutation testing

Use Gremlins for a bounded local check when changing safety behavior in
`pkg/gitops/plan`, `pkg/gitops/diff`, `pkg/gitops/apply`, or
`internal/teamorigin`. It probes Go-level mutations in changed files; it does
not replace semantic checks for removing a whole guard or changing a default.
This remains an optional workflow with no `go.mod` dependency. The shared
runner is [`.github/scripts/mutation-diff.sh`](../../.github/scripts/mutation-diff.sh).
Routine pull-request CI does not run mutation testing.

Use this workflow only against trusted revisions and for cached-dependency unit
test runs. Gremlins and package tests execute Go code. Removing the usual token
environment variables only removes Octostate's normal environment-based token
source; it does not remove credentials stored on disk. Disabling module
downloads also does not sandbox the code or block its network access. A
disposable checkout isolates source changes only. Use an OS-level sandbox with
outbound network access blocked when actual network isolation is required.

Cache the required Go toolchain and module dependencies before the offline test
phase. The script installs Gremlins v0.6.0 into a temporary directory for this
run and may download the tool and its dependencies. The baseline and mutation
phase set `GOPROXY=off GONOPROXY=none` so missing modules fail instead of being
downloaded. From the root of a clean disposable checkout, make sure the
reviewed head's base ref is available and the package tests pass with module
downloads disabled.

The script clears inherited `GREMLINS_*` variables and uses an explicit
temporary configuration so user or repository settings cannot change the
selected operators or execution parameters. The default comparison base is
`origin/main`. From the root of a checkout that contains the runner:

```bash
bash .github/scripts/mutation-diff.sh
```

For an exact replay of PR #373, keep the current checkout's runner and point
it at a detached worktree of the reviewed head. Historical revisions do not
contain `.github/scripts/mutation-diff.sh`.

```bash
runner="$(pwd)/.github/scripts/mutation-diff.sh"
git worktree add --detach /tmp/octostate-pr373 \
  4f3c27acedbe951a0f8a600650a5406181bc3e20
MUTATION_DIFF_REPO=/tmp/octostate-pr373 \
  bash "$runner" 7c84699e7f4194195f4cc6ad898c105e22542abb
```

After the replay, remove the worktree with
`git worktree remove /tmp/octostate-pr373`.

The script skips packages with no diff because Gremlins v0.6.0 treats an empty
diff as if every file changed.

The dry run lists runnable and uncovered mutations. Gremlins v0.6.0 reports
process outcomes: exit code 1 is `KILLED`, exit code 2 is `NOT VIABLE`, a test
timeout is `TIMED OUT`, and exit code 0, other exit codes, or failure to start
the test command is `LIVED`. It records status and location but discards test
output, so these statuses do not prove an expected assertion ran. For example,
compilation or harness failures can be labeled `KILLED` when `go test` exits 1.
Reproduce safety-relevant mutations in a disposable copy and run the owning
test; count a regression detection only after observing the expected assertion.
`NOT COVERED` means no tests cover the mutated location, and `SKIPPED` falls
outside the selected diff. Neither is a kill. Keep `--test-cpu` at its default:
v0.6.0 passes nonzero values as one malformed `go test` argument. Use
`GOMAXPROCS=1` to limit test parallelism instead. Stop a pilot after 15 minutes
and record it as incomplete if it has not finished; this is a manually enforced
wall-clock budget, while Gremlins' timeout applies to each mutation execution.
Keep manual semantic checks for unknown-origin role mismatches, empty-origin
normalization, deterministic duplicate selection, and apply's no-write
rejection.

## Optional hosted mutation testing

Maintainers can dispatch
[`.github/workflows/mutation-testing.yml`](../../.github/workflows/mutation-testing.yml)
from `main` when a safety-sensitive GitOps change needs a hosted replay of the
same runner. The workflow is manual only: it has no push, pull-request, or
schedule trigger, it is not a required check, and it does not run hosted
fuzzing. Surviving mutants do not fail the job.

Dispatch inputs:

- `tested_sha` and `base_sha`: required full 40-character lowercase commit
  SHAs. Every hosted run is diff-scoped against that immutable base.
- `targets`: one of `pkg/gitops/plan`, `pkg/gitops/diff`, `pkg/gitops/apply`,
  `internal/teamorigin`, or `all-four`.

Example controlled experiment inputs from #375, using the explicitly reviewed
#373 control SHAs rather than the later squash commit on `main`:

```text
tested_sha=71e9ff5b4627fab5a9691bc3dd6b076ffa7ea8c7
base_sha=7c84699e7f4194195f4cc6ad898c105e22542abb
targets=pkg/gitops/plan
```

```text
tested_sha=bab6ff7ce9310d2a4e69dace59d9c286bebf4025
base_sha=7c84699e7f4194195f4cc6ad898c105e22542abb
targets=pkg/gitops/plan
```

The job summary records the workflow SHA, tested SHA, base SHA, Gremlins
version, and Go version. Go comes from the tested revision's `go.mod`.
Gremlins is installed at pinned `v0.6.0` and checked through the Go checksum
database. The trusted runner script is checked out from the workflow revision
separately from the tested revision, so historical commits do not need to
contain the current tooling.

Result classification:

- Tool, setup, fetch, baseline-test, timeout, or malformed-result failures fail
  the job as infrastructure or incomplete. Those runs are not mutation-testing
  evidence.
- Zero selected mutations succeed with the notice
  `empty run, no mutation-testing evidence`.
- A non-empty run succeeds and reports per-package selected, process-level
  `KILLED`, lived, not viable, timed out, and not covered counts. Lived mutants
  become warning annotations with file and line. Process-level `KILLED` is
  Gremlins' exit-code classification, not a verified assertion failure.

Raw Gremlins JSON is uploaded as an artifact with 14-day retention.

The approved hosted budget is the standard `ubuntu-latest` runner, a 20-minute
job cap, a 15-minute mutation-phase cap enforced with `timeout 15m`, and
serialized manual runs in the `mutation-testing` concurrency group. A timeout
is incomplete, not a kill. This repository is public, so the remaining cost is
queue time and maintainer review rather than billed minutes. Expect a handful
of manual runs on safety-sensitive changes, not routine pull-request use.

Trust boundary:

- Dispatch is accepted only from `refs/heads/main`, and the workflow verifies
  that the checked-out workflow commit is on trusted `main`.
- Commit reachability is checked first: both SHAs must resolve to commit
  objects from this repository. Fetchability alone is not authorization.
- By default, `tested_sha` and `base_sha` must be reachable from trusted
  `origin/main`. Same-repository feature branches are not treated as reviewed
  history.
- The only exceptional historical revisions currently authorized are the two
  #373 control commits listed in
  [`.github/mutation-testing-reviewed-shas.txt`](../../.github/mutation-testing-reviewed-shas.txt):
  `71e9ff5b4627fab5a9691bc3dd6b076ffa7ea8c7` and
  `bab6ff7ce9310d2a4e69dace59d9c286bebf4025`.
- Permissions are `contents: read`. The workflow uses no secrets, does not
  persist checkout credentials, pins every Action by commit SHA, and disables
  the shared Go cache for this job. Baseline tests and `go` invocations from
  Gremlins run as an unprivileged user with `GOPROXY=off`. That user cannot
  write the tested checkout, trusted scripts, the Gremlins binary, or the
  scratch and protected results directories. After baseline execution, the
  workflow restores and verifies the pinned tested SHA before mutation.
  Gremlins itself runs as the runner user and writes the original reports.
  After the phase, leftover unprivileged processes are killed and scratch
  results are copied into the protected directory for classification.

Residual limitations: the unprivileged user is a filesystem permission
boundary, not a virtual machine or network sandbox; tested code can still
read world-readable files; `GOPROXY=off` only prevents module downloads;
the runner user and workflow steps still have sudo; Gremlins remains the
trusted report producer, so a compromised Gremlins binary would still be
able to write reports; adding another historical SHA requires a reviewed
allowlist change; and Gremlins still reports process outcomes rather than
assertion-level proof.

## Optional local planner fuzzing

`FuzzPlanProperties` in `pkg/gitops/plan/property_test.go` checks planner
properties against an oracle written from the planning contract:

- P1: executable actions match the oracle.
- P2: omission never yields an executable delete or remove.
- P3: unknown-origin memberships are reported as unresolved and never acted
  on.
- P4: permuting equivalent input gives an identical report.
- P5: after the modeled apply, a fresh plan has no executable actions, while
  unknown-origin memberships stay unresolved. Zero executable actions is not
  full convergence, and the modeled apply is not evidence of GitHub API
  behavior.

Plain `go test ./...` and CI run only the checked-in seed corpus. To fuzz
locally for a bounded time (about 65,000 executions per second on an Apple M3
Pro with Go 1.26.11):

```bash
go test ./pkg/gitops/plan -run '^$' -fuzz '^FuzzPlanProperties$' -fuzztime 60s
```

A failure saves its input under
`pkg/gitops/plan/testdata/fuzz/FuzzPlanProperties/<name>`. Reproduce it with:

```bash
go test ./pkg/gitops/plan -run 'FuzzPlanProperties/<name>' -v
```

Commit that file with the fix so the case joins the seed corpus.

The generator covers one organization with four users, two existing closed
teams and two existing repositories, and every user is a live member. It
varies organization roles, direct, inherited and unknown-origin team
memberships, and team repository permissions. It does not generate team or
repository creates, invites or team hierarchy.
`TestPlanPropertyGeneratorCoverage` fails if the generator stops producing
valid configs or stops reaching executable, unresolved and inherited cases.

## Optional Graphify

Graphify is an optional local workflow for repo exploration, not a required
development dependency.

Install the CLI first if needed:

```bash
uv tool install graphifyy
```

The PyPI distribution is `graphifyy`; it installs the `graphify` CLI.

Recommended extraction flow:

```bash
graphify extract . --code-only
```

That writes the local graph into `graphify-out/`, which stays untracked. From
there, use `graphify query`, `graphify path`, or `graphify affected` when you
need architecture, dependency, or impact analysis.

## Documentation Assets

Update `docs/assets/diagrams/gitops-flow.mmd` first, then regenerate the
committed SVG from the repository root:

```bash
npx --yes --package @mermaid-js/mermaid-cli@11.12.0 mmdc \
  -i docs/assets/diagrams/gitops-flow.mmd \
  -o docs/assets/diagrams/gitops-flow.svg \
  --backgroundColor transparent
```

## Testing

Run the full test suite:

```bash
go test ./...
```

### Generated-output serialization memory observations

The generated YAML and snapshot JSON writers were measured on Go 1.26.11,
macOS 26.6.2 (build 25G83), Darwin arm64. The same host was recorded as an
Apple M4 Pro with 24 GiB of memory in the Issue #349 benchmark. The base was
`b7f53e9f9beefa3f3e0ac7d30544eacb7722ffdc`; the measured implementation
revision was `a59d9543acdaa27bb9d070045a74ca47b659d7cc`, not the current PR
head. Two later serializer changes are not represented: `5bf2337` skips
sorting maps already above the JSON object-entry limit, and `e34a996` preserves
indentation after YAML line breaks. The measured near-limit and over-limit JSON
fixtures use an empty ID map and exercise the byte limit via repository
descriptions, so the JSON change does not affect these measurements. These
results describe the measured revision and were not rerun on the current head.

Each case used one warm-up and five measured pairs of fresh serial processes,
with base/final order alternated by pair. The model-only process constructed
the same fixture and seeded snapshot destination without calling the writer.
Paired RSS is API-process peak RSS minus its matching model-only peak RSS;
sampled heap is the maximum API-process heap above retained heap after setup
and GC; `TotalAlloc` and elapsed time cover the API call. Values below are
medians with the full five-run range in brackets. The fixtures reproduce the
published repository counts and exact output sizes from #349, but the original
#349 harness and complete record layouts were not available in this checkout;
these are deterministic local reconstructions, not a byte-for-byte rerun of
that unavailable harness.

| Fixture | Variant | Expected output | Model peak RSS | API peak RSS | Paired RSS increase | Sampled heap increase | `TotalAlloc` | Elapsed |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| YAML, 20,000 repositories | Base | 4,754,668 B | 19.38 [19.28–19.47] MiB | 456.84 [428.39–505.73] MiB | 437.56 [409.02–486.44] MiB | 360.29 [360.28–360.29] MiB | 708.67 [708.66–708.67] MiB | 162.68 [161.62–164.70] ms |
| YAML, 20,000 repositories | Final | 4,754,668 B | 19.39 [19.30–19.62] MiB | 54.55 [48.95–55.30] MiB | 34.92 [29.56–35.92] MiB | 32.25 [24.41–32.95] MiB | 435.80 [435.79–435.80] MiB | 113.29 [110.31–113.64] ms |
| JSON, 256 repositories, accepted | Base | 134,217,727 B | 140.78 [140.70–140.84] MiB | 657.41 [656.48–658.12] MiB | 516.56 [515.77–517.42] MiB | 514.45 [514.45–514.45] MiB | 773.56 [773.56–773.56] MiB | 858.04 [852.54–883.08] ms |
| JSON, 256 repositories, accepted | Final | 134,217,727 B | 140.86 [140.77–140.91] MiB | 141.50 [141.38–141.52] MiB | 0.61 [0.53–0.73] MiB | 0.39 [0.39–0.39] MiB | 0.39 [0.39–0.39] MiB | 345.92 [344.49–360.32] ms |
| JSON, 256 repositories, rejected | Base | 134,217,729 B | 140.75 [140.67–140.78] MiB | 656.75 [529.05–656.94] MiB | 516.02 [388.36–516.19] MiB | 383.92 [383.91–383.92] MiB | 643.03 [643.03–643.03] MiB | 422.80 [419.45–423.90] ms |
| JSON, 256 repositories, rejected | Final | 134,217,729 B | 140.83 [140.75–140.98] MiB | 141.59 [141.44–141.69] MiB | 0.62 [0.61–0.94] MiB | 0.40 [0.40–0.40] MiB | 0.40 [0.40–0.40] MiB | 333.41 [332.61–343.82] ms |

The near-limit JSON case succeeded and the over-limit case returned the
existing 128 MiB error; both implementations preserved the destination on
rejection. Separate final diagnostics also accepted the 16 MiB-minus-one-byte
YAML output and rejected the YAML byte, node, and oversized-scalar cases plus
the JSON object-entry and oversized-scalar cases. The JSON rejection cases
preserved the seeded destination. The fixture generator, raw process
measurements, and aggregation data remain in the ignored local `out/` directory
and are not part of the repository.

### Structured-input memory observations

The public `config.LoadFile` and `snapshot.ReadActual` paths were measured on
Go 1.26.10, macOS arm64, Apple M4 Pro using the previously reported adversarial
fixture shapes plus the empty-block-scalar YAML variant. Each fixture was
padded with valid whitespace to its documented byte limit; peak RSS includes
the Go runtime and input buffer. All cases were rejected during YAML
source-complexity or JSON array-element preflight, before typed decoding. Peak
RSS was read in-process with `getrusage`.

| Fixture shape | Input size | Rejection | Peak RSS |
| --- | ---: | --- | ---: |
| YAML with 400,000 member entries | 16 MiB | 1.1 million source-complexity units | 46.6 MiB |
| YAML with one repository and a large topics flow sequence | 16 MiB | 1.1 million source-complexity units | 46.5 MiB |
| YAML with one team and a large members flow sequence | 16 MiB | 1.1 million source-complexity units | 46.4 MiB |
| YAML with an empty block scalar before sibling topic entries | 16 MiB | 1.1 million source-complexity units | 46.5 MiB |
| JSON with one repository and a large topics array | 128 MiB | 1 million total array elements | 284.8 MiB |
| JSON with an array of empty member objects | 128 MiB | 1 million total array elements | 280.9 MiB |

These are observations for this Go and host version, not portable upper-bound
guarantees. Re-measure after changing input budgets, parser implementations,
or supported Go versions.

Generate a coverage report:

```bash
go test ./... -cover -coverprofile=coverage.out
```

## Command Output Conventions

When developing or reviewing commands, remember:
- diagnostic logs belong on stderr
- command results belong on stdout, with JSON as the default for most commands
- documented exceptions may use a different stdout format; for example, `octostate config sync-from-live` outputs YAML by default unless `--write` is used
- query/list/get commands return resource payloads
- mutating commands return an operation envelope with `status`, `message`, and `data`
