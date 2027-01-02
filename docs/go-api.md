# Go API and Consumer Guide

Octostate is both a command-line tool and a reusable GitOps engine. This guide
explains how Go developers should consume the module, which package surfaces are
recommended, and how compatibility is handled for the stable `v1` module.

## Choose the right consumption path

Octostate has three different Go and repository workflows. They should not be
treated as interchangeable:

| Goal | Use | Result |
| --- | --- | --- |
| Install the CLI from source | `go install github.com/orang-gaboets/octostate/cmd/octostate@v<version>` | Builds and installs the `octostate` executable |
| Embed Octostate in another Go program | `go get github.com/orang-gaboets/octostate@v<version>` | Adds or updates the Octostate module dependency |
| Develop Octostate itself | `git clone https://github.com/orang-gaboets/octostate.git` | Obtains the repository for contributor development |

The v1.3.0 module declares a minimum of Go 1.26.11; current repository
revisions declare Go 1.26.12. These module minimums are compatibility
requirements, not guarantees that the toolchain contains current security
fixes. For all current source builds, including v1.3.0, use Go 1.26.12 or
later in the 1.26 series, or Go 1.27.5 or later in the 1.27 series, to address
the standard-library findings GO-2026-7049, GO-2026-7051, and GO-2026-7052.
Go 1.27.0 through 1.27.4 meet the current module minimum but remain affected
by those advisories. The latter two advisories also cover separately versioned
`golang.org/x/net` packages, which must be updated independently when affected.
See the [v1.3.0 compatibility notes](maintainers/v1.3.0-compatibility.md) for
release-specific and current-revision upgrade guidance. Prebuilt CLI archives
do not require a Go installation.

### Use Octostate as a CLI

For releases with prebuilt archives, follow the installation instructions in
the [project README](../README.md). When a Go-native installation from source
is appropriate, use the version-qualified command:

```bash
go install github.com/orang-gaboets/octostate/cmd/octostate@v<version>
```

This installs the CLI command. It does not add Octostate as a library
dependency to the current Go module. Automation should pin an explicit release
version rather than using `@latest`.

### Embed Octostate in another Go program

Add the module as a dependency:

```bash
go get github.com/orang-gaboets/octostate@v<version>
```

Then import only packages identified below as appropriate for external use.
`go get` manages a dependency in the consuming module; it is not the command
installation path for `octostate`.

### Develop Octostate itself

Clone the repository and follow the [development guide](maintainers/development.md)
for setup, testing, and contributor checks. Cloning obtains the development
source; it does not install a released CLI or add a dependency to another
module.

## What Go makes importable

Go applies a language-enforced import boundary to directories named `internal`.
An external module cannot import an `internal` package unless it is within the
allowed parent tree. This rule is enforced by the Go toolchain.

The `pkg` directory has no special meaning to the Go language. It is a
repository convention. An exported identifier in a package outside an
`internal` directory can generally be imported by another module, whether or
not Octostate recommends that package as a stable consumer surface.

Package placement alone therefore does not create or remove a compatibility
promise. Existing externally importable APIs must be considered before they
are changed, even when their package is implementation-oriented or has not yet
been documented as a recommended API.

## Current package surface

The current module was audited by package family. The classifications below
describe intended use; they do not move or hide any existing package.

| Current packages | Visibility | Support status and intended role |
| --- | --- | --- |
| `pkg/gitops/config`, `pkg/gitops/state`, `pkg/gitops/plan`, `pkg/gitops/diff`, `pkg/gitops/snapshot` | Externally importable | Supported reusable API: recommended building blocks for loading desired state, representing state, planning, and offline analysis |
| `pkg/github` (including `client`, `logging`, and resource services); `pkg/gitops/collector`, `pkg/gitops/apply`, `pkg/gitops/syncfromlive` | Externally importable | Implementation-oriented and not the primary stable SDK surface; existing exported APIs remain compatibility-sensitive |
| Non-`internal` packages under `cmd/**`, including `cmd/octostate/*` | Importable according to normal Go package rules, except executable `main` packages | CLI-only implementation surface; install `cmd/octostate` rather than importing command packages |
| `internal/**`, `cmd/octostate/internal/**`, `pkg/gitops/internal/**` | Non-importable from external modules | Implementation details protected by Go's `internal` import rule |

The supported reusable API list is intentionally focused. A package being
implementation-oriented does not make its existing exported API safe to break
casually; it means only that new consumers should prefer the documented
supported packages when possible. If a package should eventually move behind
an `internal` boundary, track that migration separately and choose a compatible
transition rather than moving it as unrelated cleanup.

## Structured file size limits

The supported config API accepts desired-state YAML files up to 16 MiB
(16 × 1024 × 1024 bytes), 1,100,000 YAML source-complexity units, and 500,000
effective YAML nodes, inclusive. The source preflight bounds parser work
before construction of the YAML node tree. Source-complexity units are a
conservative weighted count of YAML marker bytes; marker-like bytes in
comments, quoted scalars, plain scalars, and block scalars count too. This
context-free scan can reject punctuation-heavy content even when those bytes
are not YAML syntax. Effective node count includes the document, its content,
and each alias target expansion. The node cap is aggregate, not a resource-row
quota; config capacity depends on how much nested structure each record uses.
`config.LoadDir` and `config.LoadFile` reject inputs above any limit before
decoding them into the config model. `config.EncodeYAML` applies the same byte,
source-complexity, and node caps to generated YAML.

The snapshot API accepts JSON snapshots up to 128 MiB (128 × 1024 × 1024
bytes), 12,000,000 JSON decoder tokens, 1,000,000 total array elements, and
250,000 members per object, inclusive. Tokens count object keys, scalar values,
and delimiters. `snapshot.ReadActual` rejects inputs above any limit before
decoding into the snapshot model; array and object budgets bound slice and map
allocations during decoding and normalization. `snapshot.WriteActual` enforces
the same limits on generated JSON before replacing or creating the destination
file. The array-element budget is aggregate across all snapshot arrays, not a
per-field allowance: 1,000 teams with 1,000 repository permissions each exceed
the 1,000,000-element budget by themselves once the team entries are included.
Other arrays need additional headroom, and actual record capacity depends on
the record mix. These limits are fixed API contracts; they have no command-line
or environment-variable override.

## Bind a live GitOps target

For credentials that can access multiple organizations, obtain an expected
GitHub organization login from trusted caller configuration, independently of
the desired-state file. Before collecting live state using
`collector.CollectOrganization`, call
`config.CheckExpectedOrganization(desired.Organization, expectedOrg)`. The
check requires both values to be valid GitHub logins and compares trimmed
values without regard to case; an invalid or mismatched value must stop the
invocation before live reads. On failure, it returns a
`*config.ExpectedOrganizationError`; use `errors.As` and inspect its `Kind`
field to distinguish missing expected/configured values, invalid logins, and
mismatches.

For subsequent operations, use `plan.BuildForOrganization(ctx, options,
expectedOrg)`, `apply.CheckForOrganization(ctx, options, expectedOrg)`, and
`apply.ExecuteForOrganization(ctx, options, expectedOrg)`. Each repeats the
target check before using GitHub services. Existing `plan.Build`, `apply.Check`,
and `apply.Execute` remain available with their previous signatures and are
unbound; callers that need this boundary must migrate to the bound functions.
No expected-organization field belongs in desired configuration. Cross-org
repository templates remain supported as references, while managed repository
owners remain subject to organization-local validation.

## Bind apply to a reviewed desired configuration

During review, compute and retain the identity of the validated desired state:

```go
reviewedIdentity, err := config.DesiredStateIdentity(desired)
if err != nil {
	return err
}
```

`DesiredStateIdentity` validates the config and hashes the exact canonical
`config.EncodeYAML` bytes, including their final newline, prefixed by the bytes
`octostate-config-v1` and one NUL byte. The returned format is
`octostate-config-v1:sha256:<lowercase hex>`. YAML formatting, comments, and key
order do not affect identity; list order and presence-aware managed fields do.
The identity does not include file paths, timestamps, or other filesystem
metadata.

For a later apply, check the currently loaded desired config before
authenticating or collecting remote state. Then collect current actual state
for that invocation and use the reviewed API:

```go
if err := config.CheckExpectedDesiredStateIdentity(desired, reviewedIdentity); err != nil {
	return err
}

// Authenticate and collect current actual state after the local check.
options := apply.ReviewedOptions{
	Desired:                desired,
	Actual:                 actual, // collected for this invocation
	ExpectedConfigIdentity: reviewedIdentity,
	OrganizationService:    client.Organizations(),
	RepositoryService:      client.Repositories(),
	TeamService:            client.Teams(),
	UserService:            client.Users(),
}

result, err := apply.ExecuteReviewed(ctx, options)
if err != nil {
	return err
}
```

`CheckReviewed` and `ExecuteReviewed` verify the expected identity again before
planning, accept no caller-supplied plan, and build a fresh plan from the same
`Desired` and supplied `Actual`. The local precheck lets Go callers reject a
changed desired config before authentication or remote collection; the reviewed
API's second check protects the planning and mutation boundary. Go callers are
responsible for collecting `Actual` immediately before the reviewed operation.
The optional `ExpectedOrganization` field can also bind the target
organization. Empty, malformed, unsupported-version, and mismatched identities
return `*config.ExpectedDesiredStateIdentityError`; inspect `Kind` for a stable
reason.
If a caller runs `CheckReviewed` before a later `ExecuteReviewed`, it must
collect `Actual` again for the execution call.
The existing `apply.Check` and `apply.Execute` APIs retain their previous
unbound behavior and signatures.

## Recover from a partial apply

`apply.Execute` and `apply.ExecuteReviewed` keep their existing signatures.
When execution fails after the result has been initialized, they return the
redacted partial `*apply.Result` together with an `*apply.ExecutionError`.
Validation, identity, preflight, and other failures before execution starts
keep their existing behavior and return no partial result. `v1.4.0` adds
fields to `apply.Result`; see the
[v1.4.0 compatibility notes](maintainers/v1.4.0-compatibility.md).

Use `errors.As` to read the safe report while preserving the original failure
for `errors.Is` and `errors.As` checks:

```go
import (
	"errors"

	"github.com/orang-gaboets/octostate/pkg/gitops/apply"
)

result, err := apply.Execute(ctx, options)
if err != nil {
	var executionErr *apply.ExecutionError
	if errors.As(err, &executionErr) {
		report := executionErr.Report()
		// Inspect report and the redacted partial result before recovery.
		_ = result
		_ = report
	}
	return err
}
```

Always check `err` before treating `result` as successful. An execution failure
can return a non-nil partial result, but it is still a failure. The original
cause remains available through `Unwrap` for `errors.Is` and `errors.As`; it may
contain sensitive API details, so do not log it without redaction.

## GitHub error presentation

`pkg/github.WrapError` is the service-layer formatter for GitHub client
failures. `APIError.Error()` prints the HTTP status and reviewed validation
details only. Rate-limit, transport, and GitHub App installation-token mint
failures use the same rule: default `Error()` text keeps the operation context
and reviewed structured fields, and it omits request URLs, query strings,
credentials, authorization headers, response bodies, and unreviewed upstream
text.

Primary rate-limit errors report `primary rate limit exceeded`, the status when
one is present, and the reset time when the `X-RateLimit-Reset` header is a
positive Unix timestamp that formats as RFC 3339. Otherwise they report
`reset time unavailable`. Secondary rate-limit errors report `retry after`
only when the SDK-selected `Retry-After` or `X-RateLimit-Reset` header is a
positive, non-overflowing value. Missing, malformed, negative, or overflowing
timing is reported as `retry timing unavailable`. SDK local cooldown errors
are identified from the synthetic response the pinned client builds, not from
the response message. Those synthetic responses do not carry the original
timing headers. A secondary cooldown therefore reports
`SDK cooldown remaining` with the cached duration and
`server timing unverified`, not the remote `retry after` wording. The SDK may
cache a duration derived from a malformed or overflowing header, so that
remaining time is not validated server retry guidance. These diagnostics do
not promise that a later request will succeed.

Transport failures report `network request failed` or
`network request timed out`. GitHub App installation-token mint failures report
`GitHub App installation token mint failed` and a status or network detail when
those structured fields are available. A mint response is not reclassified as
a rate limit or as an ordinary API authorization sentinel.

The original `*github.RateLimitError`, `*github.AbuseRateLimitError`,
`*url.Error`, and `*ghinstallation.HTTPError` values remain available through
`errors.As`. Apply execution still classifies those typed causes and still
treats an entered mutation failure as an uncertain outcome. This presentation
change does not add retries, change timeouts or concurrency, or alter JSON
stdout contracts. Callers that inspect raw SDK fields can still see upstream
text; default CLI stderr, verbose operation logs, and apply failure reports do
not print those fields.

`ExecutionError.Error()` gives a safe action or batch summary and does not
include raw API response text.
`ExecutionError.Report()` returns a copy of an `ExecutionReport` with a
zero-based failed action index and one `ActionOutcome` for each action in the
plan used for the current execution. `ExecuteReviewed` builds that plan from
the supplied current `Actual` state, so an intervening live-state change can
shift its indexes even when the desired-state identity is unchanged. Indexes
are not stable resource identifiers: a prior check, reviewed plan, or later
reconciliation plan cannot reliably correlate an outcome to an action by index
alone. Do not use the report as a replay or resume cursor. An outcome identifies
its resource type and operation, then reports one of these statuses:
`completed`, `failed_before_write`,
`outcome_unknown`, `partially_completed`, `skipped`, or `not_attempted`.
When a failure is not attributable to one action, `FailedActionIndex` is `-1`
and `FailurePhase` identifies the batch phase. For example,
`invite_username_resolution` means cancellation interrupted username lookups
before invitation writes began; `team_create_dependency_resolution` means a
group of team creates is blocked by unresolved parent dependencies.
Unsupported caller-supplied resource types and operations appear as `unknown`
in redacted failure reports and partial results; this is a reporting
placeholder, not a supported planner action category.
Each outcome includes a safely formatted `ResourceID` only when it matches an
identifier derived from the validated desired configuration or actual state
supplied to that invocation, for the same resource type. The JSON `resource_id`
field is always present and is an empty string when no matching ID is available
or the resource type or operation is unknown. Any `email:`-prefixed ID is
redacted as `email:<redacted>`, even for an unknown type or operation; control
characters are escaped. Other recognized IDs, including usernames and numeric
invitation user IDs, remain visible for correlation with the current plan.
`FailureCause` contains one of `unauthorized`, `forbidden`, `not_found`,
`validation_failed`, `rate_limited`, `canceled`, `deadline_exceeded`, `network`,
or `other`; this safe classification does not change the conservative mutation
outcome statuses.
`ConfirmedSteps` lists mutation calls that returned successfully;
`UncertainStep` identifies a mutation call that returned an error. The report
omits action messages, field values, and error text. The partial `Result` also
clears resource IDs, messages, changes, and unresolved member identities from
its action data. Successful results and their JSON remain unchanged.

After an execution error, collect fresh live state and build a new plan before
reconciling again. Do not replay the old plan: an entered mutation call that
returns an error has an unknown remote outcome.

## Compatibility policy for the `v1` module

Octostate uses one Go module and one release version stream for both its CLI and
its Go packages. Go API compatibility is therefore a release concern alongside
CLI compatibility; there is no separate SDK version or package release stream.

For the current `v1` module, the normal release boundaries are:

| Release | Go API expectation |
| --- | --- |
| Patch release, such as `v1.3.1` | Preserve source compatibility; limit changes to compatible fixes, documentation, and internal implementation updates. |
| Minor release, such as `v1.4.0` | Preserve source compatibility; additive APIs and deprecations are allowed. |
| Major release, such as `v2.0.0` | May introduce source-incompatible changes. The Go module path becomes `github.com/orang-gaboets/octostate/v2`, and migration notes must describe the break. |

An exceptional source-incompatible change within `v1` requires an explicit
maintainer decision, a tracked compatibility rationale, and release notes that
explain the impact. It is not the normal alternative to a major release.

### Approved exception: team membership origin in #372

Issue [#372](https://github.com/orang-gaboets/octostate/issues/372) approves a
source-incompatible change to the optional team-member listing API within `v1`.
The former `TeamMemberWithInheritance` boolean could not distinguish
`inherited: false` from a missing or null API field, so callers could mistake
unknown evidence for confirmed direct membership. The replacement uses
`TeamMemberWithOrigin` and `github.TeamMembershipOrigin` values `direct`,
`inherited`, and `unknown`.

Consumers implementing the optional team-member listing capability should
replace `TeamMemberInheritanceLister.ListTeamMembersBySlugWithInheritance`
with `TeamMemberOriginLister.ListTeamMembersBySlugWithOrigin`. Set origin to
`direct` only when the API explicitly confirms direct membership, to
`inherited` when it explicitly confirms inherited membership, and to `unknown`
when the field is absent, null, or the service only provides role-filtered
member rows. `ListDirectTeamMembersBySlugWithRoles` now returns
`github.ErrValidationFailed` if any returned row has unknown origin; callers
that need all evidence should use `ListTeamMembersBySlugWithOrigin`.

There are two distinct compatibility cases:

- A Go consumer that refers to the removed `TeamMemberWithInheritance` type,
  `TeamMemberInheritanceLister` interface, or
  `ListTeamMembersBySlugWithInheritance` method must update its source to use
  the new API. Implementations of the old optional interface are in this
  source-incompatible case because their method signature uses the removed
  result type.
- A service that implements only the base `teams.Service` interface remains
  source-compatible; origin reporting is a separate optional capability. If
  it does not implement `TeamMemberOriginLister`, Octostate uses its
  role-aware or role-filtered fallback and marks those rows `unknown`. A
  similarly named method does not provide origin unless its full signature
  implements `TeamMemberOriginLister`. Consequently,
  `ListDirectTeamMembersBySlugWithRoles` returns `github.ErrValidationFailed`
  when such a fallback returns unknown rows. Implement `TeamMemberOriginLister`
  and return explicit origin evidence when the service can provide it.

The bounded GitHub code-search pass queried the removed type, interface, and
method names in accessible `orang-gaboets` repositories. Each query returned
zero matches with `incomplete_results: true`, and the repository search
metadata reported `orang-gaboets/octostate` as not indexed for code search.
These results are inconclusive and are not evidence that no downstream
consumers exist; the search did not establish coverage of private or external
repositories, forks, unindexed repositories, non-default branches or tags, or
vendored and downloaded module copies. The separate control repository is a
known CLI consumer pinned to v1.2.0 as of 2026-11-26. That confirms CLI use, not
consumption of Octostate's Go API; the search did not verify code in that
repository.

`state.TeamMember` now has an `Origin` field. Its zero value and snapshots that
omit the field normalize to `unknown`. Snapshot writers emit the field; strict
external snapshot readers must accept it. No snapshot migration layer is
provided. Plan, audit diff, and apply outputs add `unresolved_team_memberships`
and summary fields `has_unresolved` and `unresolved_memberships`.
`has_changes` remains action-only. Automation using `audit diff
--fail-on-drift` must treat exit code `2` as either planned action drift or
unresolved-only membership evidence. See [audit command compatibility notes](cli/audit.md)
and [config command output](cli/config.md) for the full CLI contract.

### Approved exception: apply.Result fields in v1.4.0

Maintainer review of pull request
[#422](https://github.com/orang-gaboets/octostate/pull/422) approves one
narrowly scoped source-incompatible change in `v1.4.0`. Exported `apply.Result`
gains two fields that `v1.3.0` did not have:

- `UnresolvedTeamMemberships`, added by
  [#373](https://github.com/orang-gaboets/octostate/pull/373)
- `MembershipStates`, added for
  [#418](https://github.com/orang-gaboets/octostate/issues/418)

An unkeyed composite literal supplies values by position. A `v1.3.0` literal
such as `apply.Result{org, summary, executed, skipped}` fails to compile
against `v1.4.0` with `too few values in struct literal of type apply.Result`.
Name the fields instead:

```go
result := apply.Result{
	Organization: org,
	PlanSummary:  summary,
	Executed:     executed,
	SkippedDrift: skipped,
}
```

A keyed literal that omits the new fields still compiles, and those fields
keep their zero values. `encoding/json` still decodes a `v1.3.0` apply payload
into `apply.Result`. `MembershipStates` is omitted from JSON when empty. The
apply CLI fields are documented in [config command output](cli/config.md).

`apply.ActionOutcome`, including `ObservedState`, belongs to the execution
report added after `v1.3.0` by
[#394](https://github.com/orang-gaboets/octostate/pull/394). That type has not
been released, so `ObservedState` is outside this released-API exception. The
compatibility policy in this document stays as written above.

This module builds `apply.Result` with field names. `Execute` assigns the
fields directly, and the config package tests use keyed literals in
`cmd/octostate/config/apply_test.go` and
`cmd/octostate/config/require_executable_test.go`. `go test ./...` compiles
those call sites.

The release note is the
[v1.4.0 compatibility and migration notes](maintainers/v1.4.0-compatibility.md).

### Existing importable APIs

For an existing `v1` package outside an `internal` directory, an exported
identifier is compatibility-sensitive. Source-incompatible changes include
removing an exported identifier, changing an exported function or method
signature, or changing an exported type in a way that breaks consumers.

Such changes must be evaluated against the project's semantic-versioning and
release policy. They must not be introduced casually in a patch or minor
release merely because the package was previously described as implementation-
oriented or because its API was undocumented.

If the project decides that an importable package should no longer be public,
the package migration must be tracked separately and handled at an appropriate
compatibility boundary. This document does not authorize moving or removing
existing packages.

The compatibility contract also covers externally importable types, interfaces,
constants, variables, or other API elements that form part of the exported
contract of a supported package, even when they are declared in an otherwise
implementation-oriented package.

### Supported reusable packages

For the supported reusable API:

- preserve source compatibility within the documented `v1` contract;
- prefer additive changes where practical;
- deprecate obsolete APIs before removal where feasible;
- document a supported replacement and migration steps; and
- reserve source-incompatible removal for a major-version boundary or another
  explicitly justified compatibility boundary.

New implementation-only code should use an appropriate `internal` package so
that it does not become externally importable accidentally.

### Deprecation and removal

Use a Go `Deprecated:` documentation comment when an exported API is obsolete.
The comment should identify the supported replacement when one exists. Release
or compatibility notes should describe the migration and the planned removal
boundary.

When feasible, allow at least one subsequent minor release after deprecation
before removing an API. A security, correctness, or other exceptional case may
require a different schedule, but the exception and its compatibility impact
should be stated in the relevant release notes. Deprecated APIs do not need to
be retained permanently.

This policy makes #259 actionable: `pkg/github/client.New` is a deprecated,
source-compatible constructor retained for existing consumers. It should remain
until the project selects an appropriate removal boundary and completes the
required migration communication. This documentation work does not remove it;
consumers needing construction errors should use `NewPAT`, as recommended by the
`New` deprecation comment.

### Automated compatibility check

The advisory CI job `Go API compatibility (advisory)` runs a pinned
[`gorelease`](https://pkg.go.dev/golang.org/x/exp/cmd/gorelease) against the
latest stable release in the module's major line. To reproduce it locally:

```bash
(
  set -euo pipefail
  module_path=$(go list -m)
  major=v1
  if [[ "$module_path" =~ /(v[0-9]+)$ ]]; then
    major="${BASH_REMATCH[1]}"
  fi
  baseline=$(
    gh release list --repo orang-gaboets/octostate --exclude-drafts --exclude-pre-releases \
      --limit 1000 --json tagName --jq '.[].tagName' |
      bash .github/scripts/select-api-baseline.sh "$major"
  )
  go run golang.org/x/exp/cmd/gorelease@v0.0.0-20261109185158-a52e3aef5920 -base="$baseline"
)
```

- **Baseline:** the highest canonical `vMAJOR.MINOR.PATCH` tag (no leading
  zeros) among published releases, excluding drafts and prereleases, sorted
  semantically. The major comes from
  the module path (`v1` today). If no release qualifies or the release list
  cannot be read, the job fails with a distinct error instead of comparing
  against nothing. `gorelease` downloads the baseline through the normal Go
  module mechanism (`GOPROXY`).
- **Coverage:** `gorelease` automatically discovers packages in both module
  versions, pruning dot- and underscore-prefixed directories and `testdata`.
  It reports removed discovered non-internal packages, and compares matched
  non-internal packages when neither is named `main`. This includes ordinary
  library packages under `cmd/**`; no package list is maintained. A library
  becoming `main` at the same path can escape API comparison, while removing
  a discovered executable package can produce a package-removal diagnostic.
- **Limits:** The underlying `apidiff` analyzer approximates source API
  compatibility and cannot detect every source-breaking change. It does not
  check behavior, CLI, JSON, or snapshot compatibility. Type-checking uses
  the runner's platform and build constraints, so other declarations may
  not be compared. The public API policy still applies to undetected changes.
  `gorelease` also reports module metadata, dependency, package-loading,
  and release-version diagnostics. Newer module-visible same-major versions,
  including prereleases or tags for unpublished draft releases, can affect
  version suggestions even when the selected baseline and APIs are compatible.
  An advisory failure does not necessarily indicate an API incompatibility.
- **Advisory:** the job uses `continue-on-error`, so a failure is visible on
  the PR without failing the workflow. It also runs on Release Please PRs.
  The release auto-merge gate excludes only this exact CI job
  (`.github/scripts/release-relevant-checks.sh`); every other failed,
  cancelled or pending check still blocks, and the job alone does not satisfy
  the gate's required-CI presence check. Approved incompatibilities, such as
  #372 above, are reported until a release containing them becomes the
  baseline. Reviewers acknowledge them in the PR; there is no allowlist or bypass. Any other
  incompatibility needs investigation. Making the check blocking, and how it
  treats an intentional major-version change (new module path, so a new major
  line with no baseline yet), are separate maintainer decisions.

## Module downloads and source archives

Normal Go module management may place downloaded module source, documentation,
and tests in the consumer's shared module cache. That cache behavior is an
implementation detail of Go dependency management, not a reason to redesign
Octostate.

This policy does not require pruning GitHub source archives, adding
`.gitattributes export-ignore` rules, splitting the repository into multiple
modules, or copying individual packages into consumer repositories. Those
would require separate design and compatibility decisions.
