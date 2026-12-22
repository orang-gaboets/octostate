# Team membership removal offline harness

## Purpose and boundary

The Phase 1 harness exercises membership-removal preflight, fail-stop behavior,
result reporting, and an independently authorized reset using synthetic,
versioned evidence. It is a local safety harness, not a live integration test or
a production removal command. It does not contact GitHub, accept credential
material, mint or refresh tokens, or infer that a live GitHub action is safe.

The command accepts only a local `--manifest` path. The API host and numeric
membership route are fixed in code. Every mutation request is sent through an
explicit in-memory transport that rejects other hosts, routes, and methods; no
default HTTP transport is available as a fallback. The checked-in manifest
contains separate synthetic team, target, and control IDs plus approval
receipts for each cohort: GitHub App with all repositories, GitHub App with
selected repositories, and a classic PAT. They share only the synthetic test
organization ID, as the eventual disposable environment will.

The manifest is evidence for exercising the harness. Its synthetic approval
receipts are not real approvals, and its credential fields do not contain
tokens, keys, or secret values. Do not copy production or #247 evidence into
this fixture. The parser rejects unknown fields and repeated properties within
an object, including case variants of the same field. It requires synthetic
identifiers for App and PAT `token_ref` and `execution_token_ref` fields and
for both removal and reset authorization `credential_ref` fields.
The offline command accepts only the fixture's code-pinned synthetic
organization ID; the manifest cannot expand that allowlist.

## Run the offline fixture

From the repository root:

```bash
go run ./cmd/team-membership-harness \
  --manifest testdata/team-membership-harness/v1/manifest.json
```

The command writes a deterministic JSON report to stdout and diagnostics to
stderr. The report labels its read evidence as
`predecoded_offline_fixture`. It exits 0 when all cohort cases pass or are
already verified absent, 1 when the report includes an ineligible, unresolved,
failed, uncertain, or unattempted case, and 2 for invalid arguments, an
unreadable or invalid manifest, cancellation, or a report-write error. On
Ctrl+C, a canceled run writes its partial report, including completed cases,
any interrupted-case outcome, and remaining unattempted cases, before the
cancellation diagnostic. The report identifies targets by numeric user ID and
returns fixed status and reason codes. It omits credential and authorization
values.

## Safety checks modeled

Each case has a numeric organization, team, and user identity; a local
allowlist; a complete membership listing; a targeted membership read; and an
immediate pre-mutation revalidation record. A mutation is eligible only when
the team is standalone and non-secret, visibility and pagination are complete,
and the target is an active ordinary member with explicit
`inherited: false`. Missing or null origin, incomplete visibility, conflicting
reads, unknown external management, or changed revalidation evidence fails
closed. Revalidation of a standalone team requires an explicit null
`parent_id`. Known external management, inherited membership, and elevated target
roles are ineligible.

The App cohorts bind the actual App and installation identities to pinned IDs,
check the organization account, require explicit `suspended: false` and
effective `members: write`, enforce the repository selection, and bind both
operation receipts to the same synthetic token reference and App principal. The
App-selected case requires matching nonempty selected and pinned repository
lists and a nonempty excluded list disjoint from the selected list. Each list
contains only positive, unique repository IDs.

The classic PAT case binds both receipts to a synthetic token reference and actor,
checks the verified organization role and role on the exact team, requires both
`sso_required` and `sso_authorized`, and checks expiry and the exact
`write:org` scope ceiling. Only a verified team maintainer or organization
owner is eligible for the PAT case, matching
GitHub's [team membership guidance](https://docs.github.com/en/organizations/organizing-members-into-teams#removing-organization-members-from-a-team)
and [REST endpoint requirements](https://docs.github.com/en/rest/teams/members?apiVersion=2022-11-28#remove-team-membership-for-a-user).
Every case must have enough credential and authorization runway to cover its
synthetic operation window.

The runner preflights the entire target batch before the first simulated
mutation. Before each DELETE, it rechecks the target's membership and hierarchy
against the revalidation snapshot and resolves the login to the pinned numeric
user ID. It builds the numeric-ID route, refuses redirects, and stops on failed
or uncertain outcomes without retries, alternate routes, or automatic cleanup.
In this offline model, it derives postconditions from the simulator's in-memory
state: that the target was removed, the control membership was preserved, and a
repeated preflight is a no-op. It restores only under the separate synthetic
reset authorization. Before each restore, it freshly resolves the login to a
numeric user ID and requires that ID to match the pinned target. After each
successful restore response, the model checks the target and retained controls
before attempting another reset. A mismatch or uncertain postcondition stops
the remaining resets. A complete, consistent absence is reported as satisfied
without a DELETE; a generic 404 or incomplete view remains unresolved. Removal
and reset outcomes are recorded per target so a partial reset identifies
completed, failed or uncertain, and unattempted targets.

The manifest supplies already-decoded evidence for member lists, targeted
membership reads, hierarchy, pagination, revalidation, and credentials. The
harness does not implement readers for those GitHub responses or parse Link
headers. The in-memory transport simulates write responses and the identity
lookup before restore. The runner parses that synthetic identity response to
verify the pinned user ID. A live path requires an independently reviewed read
adapter and offline tests for raw responses and pagination, including
malformed pages, permission failures, and changed remote state.

The transport can simulate 403, SSO-required 403, generic 404, redirect, 422,
429, an unexpected DELETE success status, and timeout before or after a
synthetic commit. These results describe only the offline model. In particular,
an `offline_http_403`
or `offline_sso_required` result does not establish GitHub synchronization,
server behavior, or the cause of a live authorization failure. Visibility or
identity evidence missing from the manifest remains unresolved; the harness
does not query GitHub to fill gaps. Environment availability, real App
installation configuration, secret provisioning, and live membership
visibility remain unverified by these offline results.

## Gates before any live work

Phase 1 provides no live path. A future phase must remain blocked until all of
the following are reviewed and satisfied:

- Issue #407 provisions and independently verifies a dedicated synthetic test
  organization and fixture, with no production or #247 overlap.
- Maintainers review the authorization and credential-scope decisions in
  Issue #352 and approve the specific live test design.
- Every individual live operation has an explicit, exact authorization bound
  to the organization, team, user, operation, and time window.
- A live implementation uses a trusted clock for authorization-window and
  credential-expiry checks; the manifest's `evaluation_time` is only a
  deterministic offline input.
- The live design includes cross-process serialization, immediate live
  revalidation, and a read-back after every successful DELETE and restore to
  verify the target and retained controls before another write. It also
  requires fail-stop handling and explicit recovery for uncertain or partial
  outcomes.
- Issue #407 currently defers the classic PAT cohort. The synthetic
  `write:org` evidence does not establish the real `X-OAuth-Scopes` response or
  endpoint acceptance; verify the exact scope, actor, role, and SSO behavior
  before any live PAT test.
- The offline gate rejects secret teams as required by Issue #408's negative
  cases. Issue #407's proposed secret fixture teams must be reconciled with
  that eligibility rule before live testing.

Offline simulation provides feasibility evidence only. It cannot clear these
gates or authorize a live mutation. Issue #352 remains the go/no-go decision
for eligibility and implementation. An offline pass grants no release approval.
The live integration guidance remains separate in
[the live integration sandbox guide](live-integration-sandbox.md); the
user-facing removal command contract remains in
[the primitive CLI guide](../cli/primitives.md).
