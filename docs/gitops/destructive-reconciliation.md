# Destructive Reconciliation Design

This page explains why Octostate's GitOps reconciliation does not delete or
remove resources today, which designs could make removal safe later, and where
the work stands. Direct CLI commands such as `repo delete` and
`team members remove` are separate and out of scope here. It is
a design page, not a usage reference: exact command behavior lives in the
[config commands](../cli/config.md) and [config schema](config-schema.md).

## Status

As of the current `main`, no GitOps reconciliation step deletes or removes
anything:

- `config plan` and `config apply --dry-run` compare live state; offline
  `audit diff` compares a stored snapshot (see [audit commands](../cli/audit.md)).
  They report state that the desired config does not declare as `delete` or
  `remove` actions with `executable: false`.
- `config apply` executes only `create` and `update` actions and reports
  `delete` / `remove` drift as skipped.
- `--require-executable` fails on desired creates or updates that cannot run,
  or desired team memberships whose actual origin is unknown. Unknown-origin
  actual rows produce no create, update or remove action. The flag cannot be
  combined with `--dry-run`, and it never turns unsupported `delete` / `remove`
  drift into a failure. See [config commands](../cli/config.md).

Removal of an explicitly declared absence is under research in
[#352](https://github.com/orang-gaboets/octostate/issues/352). Earlier research
rounds there reached a no-go; the revised requirements make a narrow slice
conditionally feasible. Neither is approval to implement, and no release is
promised. Nothing in the
[Proposed first slice](#proposed-first-slice-explicit-absence) section below is
shipped or approved for implementation.

## Why Omission Is Report-Only

Leaving a resource out of `organization.yaml` does not mean "delete it":

- **Configs are partial by design.** Octostate supports incremental adoption:
  an organization can manage a few repositories and teams first. A partial
  config is not an inventory, so an omission is usually "not managed yet", not
  "should not exist".
- **Neither a snapshot nor a plan records ownership.** A snapshot shows what
  existed at `pulled_at`; it does not say which resources Octostate created or
  is responsible for. Inferring ownership from "it was in the last snapshot"
  would claim resources that an administrator or another tool manages.
- **Removals can be irreversible.** Removing a team membership can remove
  repository access, and losing the last access path to a private repository
  can delete that member's private forks. Removed access cannot be restored to
  exactly its previous state from Octostate's evidence.
- **Other systems may own the same edge.** GitHub team synchronization,
  identity-provider groups and other state managers can add or remove the same
  memberships. Reconciling by omission would fight them.

Reporting omission as non-executable drift keeps the discrepancy visible and
leaves the destructive decision to a person.

## Approaches Compared

| | Explicit absence | Managed inventory | Pruning from live state |
|---|---|---|---|
| What triggers a removal | A desired-config entry that declares the edge must not exist, pinned to GitHub IDs | An edge Octostate recorded as managed that is no longer declared | Any live edge not declared |
| Ownership evidence | The reviewed config names the exact target | A persistent record of what Octostate manages | None |
| Behavior for partial configs | Safe: undeclared state is untouched | Safe for unmanaged state; needs adoption and relinquishment rules | Unsafe: everything undeclared is removed |
| New state to store | None beyond pinned IDs in the config | An inventory with storage, migration and concurrency rules | None |
| Main risk | Declaration drift (stale pins) | Inventory corruption or divergence from reality | Removing resources Octostate never managed |
| Status | Candidate first slice (#352) | Open design question for a later release | Not planned |

Explicit absence is the smallest step: the person reviewing the config sees
and approves each removal target, and no new persistent state is introduced. A
managed inventory could later support removal by omission, but it needs
decisions that are still open (below). Pruning from live state conflicts with
incremental adoption and is not planned.

## Proposed First Slice: Explicit Absence

This section summarizes the research contract in
[#352](https://github.com/orang-gaboets/octostate/issues/352) and its
[consolidated maintainer decisions](https://github.com/orang-gaboets/octostate/issues/352#issuecomment-7362493923).
It is a proposal under validation, not shipped behavior. #352 remains the
source of truth.

**Scope.** Removing an active, direct team membership with role `member` from
a standalone team (no parent, no children). Owners, maintainers, pending,
inherited-only and unknown-origin memberships are excluded. Every other
destructive operation stays deferred.

**Eligibility, checked before any write.** The exact evidence contract is in
#352; in summary:

- The organization is pinned by numeric ID. The team is identified by its
  canonical slug and pinned ID, is owned by that organization, has no parent
  and a complete, empty child list.
- The user is pinned by numeric ID and is an active, ordinary organization
  member. Immediately before the write, the login is rechecked against the
  pinned user ID.
- The full team member list is read, plus targeted evidence that the
  membership is direct (REST `inherited: false` or GraphQL `IMMEDIATE`) and
  active with role `member`.
- Writes use the numeric organization and team IDs, and redirects are
  rejected.
- **External management is not assumed absent.** Known externally managed or
  synchronized teams are rejected during whole-batch preflight, before any
  destructive write. For unknown external-management status, removal requires
  documented server-side enforcement established for each supported credential
  and environment, distinguishing GitHub's native team synchronization from
  third-party managers. A missing, denied or unsupported read, or a generic
  403, is not proof that a team is manually managed or that synchronization
  will reject the write. Unproven cases are unsupported, and the pass stops
  without trying another route or credential.
- Repository visibility is not an eligibility gate. Octostate cannot show every
  downstream access path, so warnings must say that repository and access
  visibility may be incomplete, and the administrator owns the downstream
  consequences, including possible private-fork deletion.

**Execution contract.**

- `config plan`, `config apply --dry-run` and `config apply --check` stay
  read-only.
- Ordinary `config apply` fails before any write while a declared absence is
  still outstanding or unresolved.
- `--positive-only` runs create and update work and reports absences as
  deferred.
- `--allow-destructive` runs a separate removal pass. It requires trusted
  `--expected-org`, the full reviewed `--expected-config-identity` and no
  outstanding positive work. The whole removal batch is preflighted before the
  first write.
- **Fixed execution credential.** The pass uses one verified credential bound
  to the pinned target organization for all its reads and writes: for a GitHub
  App, a single installation token whose permissions, repository selection and
  expiry were checked, with enough expiry runway for preflight plus the batch.
  It is never refreshed or substituted during the pass. A new token requires
  a fresh complete preflight and acknowledgment
  ([decision 5](https://github.com/orang-gaboets/octostate/issues/352#issuecomment-7362493923)).
- **Plan-bound acknowledgment from a trusted source**, across the CLI, CI and
  the Go API. It binds the organization ID, the full reviewed config identity,
  the canonical sorted removal action set or its digest, and the
  warning-policy version. A missing, stale, replayed or mismatched
  acknowledgment is rejected before any write. A generic `--yes` or default
  boolean is not enough: the CLI shows the full batch and takes an
  organization-bound acknowledgment, and CI and Go API callers need a
  verifiable approval receipt
  ([decision 6](https://github.com/orang-gaboets/octostate/issues/352#issuecomment-7362493923)).
  The receipt format is still a design proposal.
- **Serialized, latest-approved config.** The caller serializes every mutating
  apply per stable organization identity, never cancels an apply in progress,
  acquires the coordination slot before live collection and planning, and
  holds it through execution and result handling. After acquiring the slot,
  verify that the config is still the latest approved one; skip or fail safely
  if superseded or freshness cannot be established
  ([#405](https://github.com/orang-gaboets/octostate/issues/405#issuecomment-7396364308)).
  Target revalidation alone can't catch a stale queued run: it would remove a
  membership that a newer config re-declared. A repository-scoped Actions
  concurrency group cannot coordinate several control repositories.
- Each removal revalidates its target immediately before writing. GitHub documents
  no conditional `DELETE` for this endpoint, so a short read-to-write race
  remains and is accepted.
- The first failed or uncertain write stops the pass. The result lists
  completed, failed or uncertain, and unattempted removals in deterministic
  order. Retries start from fresh reads.

**Cleanup.** After a removal is verified, the absence declaration can be
removed from the config by a normal reviewed change. Config writers
(`sync-from-live` adopt and materialize, proposal workflows) must preserve
absence declarations and their pins or refuse to write. Adoption must not
recreate a membership declared absent, materialization keeps the absence
intent, and a rejected config edit leaves the original file intact.

**Credential release gates.** App installation with all repositories, App
installation with selected repositories, and a classic PAT capped at
`write:org` are conditional feasibility candidates, not supported today. Each
needs its own offline fault suite and its own separately authorized live
result, and none inherits another's evidence. Offline fault tests establish
client behavior, not GitHub server-side enforcement; live evidence is required
independently for each supported credential and environment. Repository
`Metadata: read` is added to a test App only if the fixture requires it.
Fine-grained PATs are unsupported. Paid Enterprise, EMU and GHES are deferred
and unverified, and fail closed. Hosting on GitHub.com alone does not
establish that an organization is not EMU, and an unverified environment
classification fails closed. A credential that has not passed is rejected
before any write.

**Validation infrastructure and authorization.** Provisioning the disposable
test organization ([#407](https://github.com/orang-gaboets/octostate/issues/407))
and building the offline feasibility harness
([#408](https://github.com/orang-gaboets/octostate/issues/408)) are separate
from implementing the feature. Neither authorizes destructive live testing:
each live removal needs its own written, target-specific authorization.

**Pending proposals.** The additions in
[this #352 comment](https://github.com/orang-gaboets/octostate/issues/352#issuecomment-7386762680)
are proposals, not approved requirements, except where #405 approved them
(serialization and the latest-approved-config check above). Still proposed: the
receipt format, an approval digest that includes the observed membership
evidence, property tests landing with the feature, and a post-`DELETE`
read-back in the live gates.

## Open Questions for Removal by Omission

These are intentionally undecided:

- **Storage:** where a managed inventory lives and how it is protected.
- **Adoption and relinquishment:** how an existing resource becomes managed,
  and how it stops being managed without being deleted.
- **Migration:** how existing configs and snapshots map onto an inventory.
- **Concurrent runs:** how overlapping applies interact with an inventory
  (see [#405](https://github.com/orang-gaboets/octostate/issues/405)).

## Engine and Workflow Boundary

Octostate provides the engine checks: pinned identities, eligibility
preflight, reviewed config identity binding, deterministic plans and partial
results. The caller owns approvals, who may acknowledge a destructive pass,
Git operations, branch protection, per-organization serialization, the
latest-approved-config check, and when commands run.

Operational recommendations, not eligibility gates: keep one authoritative
config per organization, give the credential enough repository read visibility
without unnecessary write permissions, and avoid having several managers own
the same membership. See
[Control-repo integration](control-repo-integration.md) for that boundary.
The newcomer-facing rationale for the overall design is tracked in
[#238](https://github.com/orang-gaboets/octostate/issues/238).

## Related Docs

- [GitOps architecture](architecture.md)
- [Design decisions](../design-decisions.md#7-conservative-reconciliation)
- [Config commands](../cli/config.md)
- [Config schema](config-schema.md)
- [Control-repo integration](control-repo-integration.md)
