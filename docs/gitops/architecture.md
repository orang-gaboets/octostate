# GitOps Architecture

This page is the code-facing companion to the higher-level
[GitOps overview](./overview.md).

Use it when you want to understand how the shipped GitOps packages fit
together, which package owns which responsibility, and how the main CLI
commands move data through the engine.

## System Flow

```mermaid
flowchart LR
    A["config/organization.yaml"] --> B["pkg/gitops/config<br/>load + normalize"]
    B --> C["semantic validation"]

    C --> D["pkg/gitops/collector<br/>live GitHub reads"]
    C --> E["pkg/gitops/snapshot<br/>state/actual/snapshot.json"]

    D --> F["pkg/gitops/state<br/>normalized OrganizationState"]
    E --> F

    F --> G["pkg/gitops/plan<br/>live reconciliation report"]
    F --> H["pkg/gitops/diff<br/>offline drift report"]

    G --> I["config plan JSON"]
    G --> J["pkg/gitops/apply<br/>preflight validation"]
    J --> K["config apply --check JSON"]
    G --> L["pkg/gitops/apply<br/>execute supported create/update actions"]
    L --> M["config apply JSON"]

    D --> N["audit pull<br/>write snapshot.json"]
    H --> O["audit diff JSON"]
```

## Package Ownership

### `pkg/gitops/config`
- Loads `config/organization.yaml`
- Uses strict YAML decoding
- Applies safe load-time normalization
- Exposes `NormalizeDesiredState` so callers that build desired state in memory
  get the same canonical form without mutating their own value
- Leaves semantic validation as a separate step: normalization makes equivalent
  declarations compare equal, it never repairs an invalid one

### `pkg/gitops/state`
- Defines the normalized in-memory model of actual GitHub organization state
- Keeps slices non-nil where needed
- Sorts collections deterministically
- Stores team membership origin as `direct`, `inherited`, or `unknown`
- Canonicalizes membership keys case-insensitively and resolves duplicate rows
  by direct, unknown, then inherited precedence

### `pkg/gitops/collector`
- Reads live GitHub state into `state.OrganizationState`
- Uses bounded concurrency for read-only calls
- Assembles final state sequentially, then normalizes once
- Retains membership origin evidence from the existing member listing reads;
  role-only fallback results have unknown origin

Current collector concurrency limits:
- top-level fan-out: `4`
- organization member role reads: `2`
- invitation team lookups: `8`
- per-team member-role and repository-permission reads: `8`

### `pkg/gitops/plan`
- Compares desired config with live `OrganizationState`
- Produces the structured reconciliation report used by `config plan`
  and `config apply`
- Computes the repository and organization-member availability plans first,
  since later phases depend on them, then runs the four remaining action phases
  concurrently and appends every phase in fixed order before final action
  normalization
- Builds managed same-organization template dependency edges for missing
  repositories and emits them in deterministic dependency-safe topological
  order, using normalized repository identity to break ready-action ties
- Uses final template state for dependency availability: existing sources use
  an explicitly managed `is_template` value or retain live state when omitted;
  new sources require `is_template: true`
- Propagates unavailable-source diagnostics transitively, reports stable cycle
  paths, and shares repository availability with team repository permissions
- Applies the same availability model to organization members: a desired
  top-level member satisfies the prerequisite for a team membership in the same
  plan, and the member action is ordered before the membership that needs it
- Leaves external, cross-organization, live-only, and otherwise non-managed
  template references to apply
  preflight; dependency edges are internal and are not fields in public plan
  JSON

### `pkg/gitops/apply`
- Executes the supported executable subset of the plan
- Keeps writes ordered and controlled
- Reports unsupported `delete` / `remove` drift as skipped state (see
  [Destructive reconciliation design](./destructive-reconciliation.md))
- Distinguishes that intentionally unsupported drift from a desired
  `create` / `update` that planning determined cannot execute; callers can
  require the latter to be executable and receive a non-zero result otherwise

### `pkg/gitops/snapshot`
- Owns the JSON snapshot file contract
- Persists normalized actual-state snapshots for offline workflows
- Persists membership origin; legacy rows without it normalize to unknown

### `pkg/gitops/diff`
- Compares desired config with the stored snapshot offline
- Produces drift reports without live GitHub calls
- Reuses the same action vocabulary and deterministic reporting conventions as
  plan, with offline repository ordering appropriate to snapshot diff
- Gates team repository permission create/update actions on repository presence
  in the snapshot or a declared desired repository; managed template
  dependency resolution remains plan-only
- Uses the same organization-member availability rule as plan, so a desired
  member declared alongside a desired team membership is not reported as an
  unfulfillable prerequisite
- Reports unknown-origin memberships as unresolved without generating actions;
  unresolved-only reports set `has_unresolved` while `has_changes` remains
  action-only

### Plan/diff parity boundary

When both builders have equivalent normalized desired and actual-state
evidence, their reconciliation decisions should agree for team membership,
organization-member roles and availability, team repository permissions, and
invitation identity and satisfaction. The cross-package parity tests compare
`resource_type`, `operation`, `resource_id`, and `executable` as a multiset;
they also assert each builder's expected actions, relevant field changes, and
unresolved membership summary independently. Action ordering and diagnostic
messages remain package-specific.

Some differences are intentional because the builders have different inputs:
- `plan` resolves managed template dependencies from live state; offline `diff`
  does not reproduce that dependency graph or its ordering.
- `plan` resolves numeric invite user IDs through the live user service;
  `diff` uses the snapshot's `resolved_invite_user_ids_by_username` mapping.
- Team repository permission availability uses live repositories and the
  planned state of desired repositories in `plan`, including managed template
  dependency checks; offline `diff` uses snapshot presence or a desired
  repository declaration. Parity applies only to equivalent evidence both
  paths can determine, including the #217 presence and creatability cases.

Unexpected differences in cases with equivalent evidence should be reported
for maintainer review rather than hidden as an intentional exception or fixed
by changing production behavior in a parity-test change.

### `pkg/gitops/syncfromlive`
- Builds desired-state proposals from live GitHub state
- Powers bootstrap, adopt, and materialize flows

## Command Workflows

### `octostate config plan`
1. Load and normalize `config/organization.yaml`
2. Validate desired state semantically
3. Verify optional caller-supplied `--expected-org` before authentication
4. Collect live GitHub state through `collector`
5. Build the reconciliation report through `plan`
6. Normalize the final report and print JSON

### `octostate config apply`
1. Load and validate desired state
2. Verify optional caller-supplied `--expected-org` before authentication
3. Collect live GitHub state
4. Build the reconciliation report
5. Execute supported `create` / `update` actions through `apply`
6. Print executed and skipped actions as JSON

### `octostate config apply --check`
1. Load and validate desired state
2. Verify optional caller-supplied `--expected-org` before authentication
3. Collect live GitHub state
4. Build the reconciliation report
5. Run apply preflight validation without mutating GitHub
6. Print the preflight result as JSON

Check mode is best-effort. It consumes the same dependency-safe order as
`config apply`, validates supported executor inputs, and adds read-only probes
for supported apply targets. It continues through remaining executable actions
and aggregates preflight failures deterministically. Repository-action failures
are processed in plan order; resource-specific dependency handling may defer
some checks. It is not a guaranteed GitHub transaction dry-run and can miss
GitHub-side failures such as permission changes,
organization policy, rate limits, races after collection, live state changes
after preflight, or validation that only occurs during write-time execution.
Same-plan template updates and repository creations are visible to later
preflight checks; team repository permissions use the same repository
availability gate.

### `octostate audit pull`
1. Load desired state to determine the target organization
2. Collect live GitHub state
3. Normalize and persist `state/actual/snapshot.json`
4. Print the snapshot write result

### `octostate audit diff`
1. Load desired state
2. Load the stored snapshot
3. Compare desired vs stored actual state through `diff`
4. Print a deterministic offline drift report

## Determinism Rules

The GitOps engine relies on a few consistent rules to keep CI output and review
artifacts stable:
- normalize desired config at every reconciliation entry point, not only after
  loading, so configuration built in memory reconciles like configuration read
  from disk
- normalize actual state after collection
- normalize snapshots before writing
- normalize plan and diff outputs before printing
- append concurrent phase results back in a fixed order

Those rules are what make repeated runs produce stable JSON, even when live
reads or pure build phases use bounded concurrency internally.

## Control-Repo Boundary

This page is intentionally about the engine internals only. The control repo
should own:
- approval workflow
- issue intake
- branch policy
- notifications
- when these commands are run in CI or automation

For that engine-facing boundary, see
[Control-repo integration](./control-repo-integration.md).
