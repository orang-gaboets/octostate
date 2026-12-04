# Destructive Reconciliation Design

This page explains why Octostate does not delete or remove anything today,
which designs could make removal safe later, and where the work stands. It is
a design page, not a usage reference: exact command behavior lives in the
[config commands](../cli/config.md) and [config schema](config-schema.md).

## Status

As of the current `main`, no destructive operation is executable:

- `config plan`, `config apply --dry-run` and offline `audit diff` report live
  state that the desired config does not declare as `delete` or `remove`
  actions with `executable: false`.
- `config apply` executes only `create` and `update` actions and reports
  `delete` / `remove` drift as skipped.
- `--require-executable` fails on desired creates or updates that cannot run.
  It never turns unsupported `delete` / `remove` drift into a failure.

Removal of an explicitly declared absence is under research in
[#352](https://github.com/orang-gaboets/octostate/issues/352). Nothing in the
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

**Eligibility, checked before any write.**

- Organization, team and user are pinned by numeric ID, and the credential
  that will perform the removal is verified against the organization.
- The membership is verified as direct and active from authoritative reads.
- Known externally synchronized teams are rejected. A missing, denied or
  unsupported external-management read does not prove a team is manually
  managed; if GitHub rejects the removal, the pass stops and Octostate never
  tries another route or credential.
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
  `--expected-org`, the full reviewed `--expected-config-identity`, no
  outstanding positive work, and a plan-bound acknowledgment from a trusted
  source; the whole removal batch is preflighted before the first write.
- Each removal revalidates its target immediately before writing. GitHub documents
  no conditional `DELETE` for this endpoint, so a short read-to-write race
  remains and is accepted.
- The first failed or uncertain write stops the pass. The result lists
  completed, failed or uncertain, and unattempted removals in deterministic
  order. Retries start from fresh reads.

**Cleanup.** After a removal is verified, the absence declaration can be
removed from the config by a normal reviewed change. Config writers
(`sync-from-live` adopt and materialize, proposal workflows) must preserve
absence declarations and their pins or refuse to write.

**Validation.** Each credential type (App installation with all or selected
repositories, classic PAT) needs its own offline fault suite and separately
authorized live test in a disposable organization
([#407](https://github.com/orang-gaboets/octostate/issues/407),
[#408](https://github.com/orang-gaboets/octostate/issues/408)). A credential
that has not passed is not supported.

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
Git operations, branch protection, and when commands run. See
[Control-repo integration](control-repo-integration.md) for that boundary.
The newcomer-facing rationale for the overall design is tracked in
[#238](https://github.com/orang-gaboets/octostate/issues/238).

## Related Docs

- [GitOps architecture](architecture.md)
- [Design decisions](../design-decisions.md#7-conservative-reconciliation)
- [Config commands](../cli/config.md)
- [Config schema](config-schema.md)
- [Control-repo integration](control-repo-integration.md)
