# Config Commands

The `config` command group drives the live GitOps workflow against an
`organization.yaml` desired-state file, typically `config/organization.yaml`.

Use these commands when you want to validate desired state, generate or update
that desired state from live GitHub, preview reconciliation, or apply the
supported portion of the plan.

For the canonical field-by-field schema, see
[Config schema](../gitops/config-schema.md).

Authentication rules:
- `octostate config validate` and `octostate config export` are fully offline and do not require GitHub auth.
- The other `config` commands require exactly one auth method:
  - `OCTOSTATE_GITHUB_TOKEN` (preferred for PAT authentication)
  - `--token` (supported for compatibility)
  - `--app-id`, `--installation-id`, and `--app-key-path`

Set `OCTOSTATE_GITHUB_TOKEN` before the PAT-authenticated examples below. The
same live commands also support GitHub App authentication with `--app-id`,
`--installation-id`, and `--app-key-path`.

When `--token` is supplied, including as `--token=`, it takes precedence over
`OCTOSTATE_GITHUB_TOKEN`. Octostate intentionally ignores `GH_TOKEN` and
`GITHUB_TOKEN`.

`config plan` and every `config apply` mode support optional `--expected-org`.
Supply this value independently from `organization.yaml`, such as from a trusted
control-repository setting. Octostate trims whitespace, requires both values to
be valid GitHub logins, and compares them without regard to case. An empty,
invalid, or mismatched value fails before authentication, collection, preflight,
or GitHub writes; the command prints no success result and returns exit code
`2`. Omitting the flag preserves the previous unbound behavior for compatibility.
This is a runtime assertion, not a desired-state schema field.

`config plan` also prints `desired_config_identity`, a versioned identity of the
validated effective configuration. Pass the identity captured from the
reviewed plan to `config apply --expected-config-identity` to require that the
loaded configuration is still the one reviewed. The identity ignores YAML
formatting, comments, and key order after loading and normalization; list order
and presence-aware field values remain significant.
Its format is `octostate-config-v1:sha256:<64 lowercase hex>` and it hashes the
canonical bytes emitted by the config encoder with a versioned domain prefix.
When the flag is explicitly supplied, blank, malformed, unsupported-version,
or mismatched values fail with exit code `2`, a stderr diagnostic, and no
success JSON on stdout.
`sync-from-live` already selects its live target through caller-supplied `--org`;
offline validation and snapshot comparison do not authenticate to a live
organization.

## Command Comparison

Use these commands at different points in the GitOps workflow:

| Command | Live GitHub access | Mutates GitHub | Primary use |
| --- | --- | --- | --- |
| `octostate config validate` | No | No | Validate `organization.yaml` before any live calls |
| `octostate config export` | No | No | Emit the normalized desired state as JSON for caller-owned policy checks |
| `octostate config sync-from-live` | Yes | No | Bootstrap, adopt, or materialize desired state from live GitHub; `--write` can save `organization.yaml` locally |
| `octostate config plan` | Yes | No | Build the live reconciliation preview for review |
| `octostate config apply --dry-run` | Yes | No | Show the executable/skipped apply view without preflight probes or writes |
| `octostate config apply --check` | Yes | No | Validate the supported apply path with read-only probes before review or merge |
| `octostate config apply` | Yes | Yes | Execute supported create/update actions after approval |

## `octostate config validate`

Validate desired-state configuration.

```bash
octostate config validate --config-dir ./config
```

Flags:
- `--config-dir` (required): Path to a directory containing `organization.yaml`

Behavior:
- Loads `<config-dir>/organization.yaml`
- Uses strict YAML decoding (unknown fields are rejected)
- Runs semantic validation (duplicates, enum checks, references, parent cycles, invite identity rules)
- Prints a JSON validation report to stdout
- Does not call GitHub APIs (fully offline)

For the canonical schema details behind these validation rules, including
invite identities, repository field semantics, and supported enum values, see
[Config schema](../gitops/config-schema.md).

Exit codes:
- `0`: valid configuration
- `2`: configuration loaded, but semantic validation failed
- `1`: load/decode/runtime failure (for example missing file or malformed YAML)

Example `organization.yaml`:

```yaml
organization: orang-gaboets
members:
  - username: alice
    role: member

invites:
  - username: octocat
    role: direct_member
    team_slugs:
      - platform

repositories:
  - name: octostate
    visibility: private
    template:
      owner: orang-gaboets
      name: repo-template

teams:
  - slug: platform
    name: Platform
    privacy: closed
    members:
      - username: alice
        role: maintainer
    repositories:
      - name: octostate
        permission: push
```

## `octostate config export`

Write the validated, normalized desired state as deterministic JSON on stdout,
for policy tools that need to evaluate exactly what Octostate will reconcile.
Octostate trims string values before validating, so a rule over raw YAML can
disagree with the effective config: `visibility: " public "` is applied as
`public`.

```bash
octostate config export --config-dir ./config --format json > desired.json
```

Behavior:
- Loads and validates the directory exactly like `config validate`. If loading
  or validation fails, it writes the same validation report to stderr, writes
  nothing to stdout, and exits with the same code (`1` for a load error, `2`
  for an invalid config)
- Offline: it reads no GitHub credentials, makes no network requests, and
  writes no files
- `--format` defaults to `json`, the only supported format

Output contract (`format_version: 1`):

```json
{
  "format_version": 1,
  "desired_config_identity": "octostate-config-v1:sha256:<64 lowercase hex>",
  "config": { "organization": "orang-gaboets", "members": [] }
}
```

- `desired_config_identity` equals the value `config plan` reports for the
  same directory, so a policy result can be bound to the identity later passed
  to `config apply --expected-config-identity`
- `config` is a direct translation of the canonical encoding that identity
  hashes. Field names match `organization.yaml`, and key order, list order and
  field presence follow that encoding. The output is byte-identical for
  configs that differ only in formatting, comments, key order or surrounding
  whitespace in values; reordering a list changes both the output and the
  identity
- An omitted optional repository field (`description`, `homepage`,
  `allow_forking`, `archived`, `is_template`) or invite identity field
  (`username`, `email`, `user_id`) is absent; an explicit `is_template: null`
  is JSON `null`
- A repository `owner` that equals the organization is omitted, as in the
  canonical encoding
- An omitted team `privacy` is exported as `""`, which leaves privacy unmanaged
  on existing teams and blocks creating the team
- Additive fields may appear within a format version; a removal or a change of
  meaning increments `format_version`

## `octostate config sync-from-live`

Build or update desired state from live GitHub.

Pending invitations are transitional onboarding state rather than durable
organization policy, so sync-from-live excludes them by default. Use
`--include-pending-invites` only when intentionally capturing current in-flight
access requests for review or bootstrap adoption.

**Upgrade note for generated configs:** Configurations generated before
octostate distinguished direct from inherited team memberships may contain
inherited-only parent-team members as explicit `members:` entries. After
upgrading, those entries are treated as desired direct memberships and can
produce executable `create` actions in `config plan` and `config apply`.
Before applying a post-upgrade plan, review and remove inherited-only parent
entries, or generate a fresh config with `sync-from-live --mode bootstrap` and
review it before replacing the old file. `sync-from-live --mode adopt` preserves
existing declarations and will not remove those entries.

### Bootstrap desired-state config from live GitHub state

```bash
export OCTOSTATE_GITHUB_TOKEN="<token>"
octostate config sync-from-live --mode bootstrap --org orang-gaboets --config-dir ./config
octostate config sync-from-live --mode bootstrap --org orang-gaboets --config-dir ./config --write
octostate config sync-from-live --mode bootstrap --org orang-gaboets --config-dir ./config --include-pending-invites
```

Flags:
- `--mode` (required): Sync mode to run (`bootstrap`, `adopt`, or `materialize`)
- `--org` (required): GitHub organization to read from live state
- `--config-dir` (required): Path to the config directory containing or receiving `organization.yaml`
- `--write`: Write the generated `organization.yaml` into `--config-dir` instead of printing YAML to stdout
- `--include-pending-invites`: Include current pending organization invitations in bootstrap or adopt output; rejected for materialize
- `--token`: Optional explicit GitHub personal access token; prefer `OCTOSTATE_GITHUB_TOKEN` for PAT authentication
- `--app-id`: GitHub App ID (required if using GitHub App authentication)
- `--installation-id`: GitHub App installation ID (required if using GitHub App authentication)
- `--app-key-path`: Path to the GitHub App's private key file (required if using GitHub App authentication)

Behavior:
- Collects live GitHub organization state required for bootstrap generation
- Builds a canonical `organization.yaml` proposal from:
  - organization members
  - repositories
  - teams
  - team memberships
  - team repository permissions
- Prints the generated YAML to stdout by default
- Validates the generated config before printing or writing it
- With `--write`, writes `<config-dir>/organization.yaml`
- Pending invitations with roles not supported by octostate, such as `hiring_manager`, fail explicitly instead of generating non-recreatable desired state

Bootstrap rules:
- Pending invites are excluded by default
- `--include-pending-invites` opts into collecting pending invites for the generated `invites:` section
- Opted-in invites use the live username when available, otherwise the live email; invitation record IDs are never emitted as `user_id`
- Opted-in invites preserve the live role and attached team slugs, and are ordered deterministically
- Team `members:` contain direct memberships only; inherited memberships are omitted
- Unknown-origin memberships fail bootstrap before YAML is printed or written
- Username invites that conflict with durable top-level members are omitted so the generated config remains valid
- Top-level `members:` are emitted for collected durable organization membership
- Stable repository settings are emitted as an explicit baseline, including presence-aware optional repository fields
- `allow_forking` is included for private or internal repositories and omitted for public repositories
- Direct organization members outside teams are represented through top-level `members:`

Write behavior:
- `--write` fails if `<config-dir>/organization.yaml` already exists, including symlinks and dangling symlinks
- Writes are atomic: the file is written to a temp file, hard-linked into place at `<config-dir>/organization.yaml`, and then the temp file is removed
- Existing-target checks happen before GitHub authentication and live collection

Example print-to-stdout use:

```bash
octostate config sync-from-live --mode bootstrap --org orang-gaboets --config-dir ./config
```

Example write use:

```bash
octostate config sync-from-live --mode bootstrap --org orang-gaboets --config-dir ./config --write
```

### Adopt supported live state into an existing desired config

```bash
octostate config sync-from-live --mode adopt --org orang-gaboets --config-dir ./config
octostate config sync-from-live --mode adopt --org orang-gaboets --config-dir ./config --write
```

Behavior:
- Loads and validates the existing `<config-dir>/organization.yaml` before contacting GitHub
- Collects live GitHub organization state required for adoption generation
- Merges supported live state back into config for:
  - top-level `members`
  - repositories
  - teams
  - team memberships
  - team repository permissions
- Preserves existing invites that are still transitional; removes invites already satisfied by live org membership
- Preserves existing config-only declarations; `adopt` does not auto-remove config that is missing from live state
- Only direct live team memberships are added; inherited-only memberships are not materialized as explicit team `members:` entries
- Unknown-origin memberships fail adopt before YAML is printed or written
- Prints the adopted YAML to stdout by default
- Validates the merged config before printing or writing it
- With `--write`, atomically replaces `<config-dir>/organization.yaml`
- `--write` requires `<config-dir>/organization.yaml` to directly reference an existing regular file; symbolic links and other non-regular targets are rejected before GitHub authentication or live collection

Adopt rules:
- Pending invites are excluded by default
- `--include-pending-invites` merges live pending invites into `invites:`; matching identities are refreshed in their existing positions and new identities append deterministically
- Unrelated config-only invites remain; adopt does not perform additional live cross-kind resolution, but username and email aliases carried by the same collected invitation are treated as one invitation
- Top-level durable org membership is adopted into `members:`
- Presence-aware repository fields are only updated from live when they are already explicitly managed in config
- Newly adopted repositories leave presence-aware repository fields unmanaged; add those fields manually to `organization.yaml` if you want them explicit today
- Existing config order is preserved where possible; newly adopted entries append deterministically

Example print-to-stdout use:

```bash
octostate config sync-from-live --mode adopt --org orang-gaboets --config-dir ./config
```

Example write use:

```bash
octostate config sync-from-live --mode adopt --org orang-gaboets --config-dir ./config --write
```

### Materialize unmanaged repository fields in an existing desired config

`--include-pending-invites` is not supported with `--mode materialize`. Materialize remains repository-field-specific and does not collect or modify invitations.

```bash
octostate config sync-from-live --mode materialize --org orang-gaboets --config-dir ./config
octostate config sync-from-live --mode materialize --org orang-gaboets --config-dir ./config --write
```

Behavior:
- Loads and validates the existing `<config-dir>/organization.yaml` before contacting GitHub
- Collects only the live GitHub organization identity and repositories required for materialization
- Fills currently unmanaged optional repository fields from live state for already-declared repositories only
- Preserves `organization`, `members`, `invites`, `teams`, repository order, and already-managed repository fields
- Does not adopt live-only repositories or remove config-only declarations
- Prints the materialized YAML to stdout by default
- Validates the merged config before printing or writing it
- With `--write`, atomically replaces `<config-dir>/organization.yaml`
- `--write` requires `<config-dir>/organization.yaml` to directly reference an existing regular file; symbolic links and other non-regular targets are rejected before GitHub authentication or live collection

Materialize rules:
- Only these repository fields are materialized:
  - `description`
  - `homepage`
  - `allow_forking`
  - `archived`
  - `is_template`
- Empty live string values become explicit managed empty-string clears
- Boolean live values, including `false`, become explicit managed booleans
- `allow_forking` is materialized for desired private or internal repositories when it is unmanaged
- If a repository is not yet declared in config, adopt it first and then materialize optional fields afterward

Example print-to-stdout use:

```bash
octostate config sync-from-live --mode materialize --org orang-gaboets --config-dir ./config
```

Example write use:

```bash
octostate config sync-from-live --mode materialize --org orang-gaboets --config-dir ./config --write
```

## `octostate config plan`

Preview the live reconciliation plan.

```bash
octostate config plan --config-dir ./config
```

Flags:
- `--config-dir` (required): Path to a directory containing `organization.yaml`
- `--expected-org`: Independently expected organization for this live plan
- `--token`: Optional explicit GitHub personal access token; prefer `OCTOSTATE_GITHUB_TOKEN` for PAT authentication
- `--app-id`: GitHub App ID (required if using GitHub App authentication)
- `--installation-id`: GitHub App installation ID (required if using GitHub App authentication)
- `--app-key-path`: Path to the GitHub App's private key file (required if using GitHub App authentication)

Behavior:
- Loads `<config-dir>/organization.yaml`
- Runs semantic validation before contacting GitHub
- Verifies `--expected-org`, when supplied, before authentication or live collection
- Collects current GitHub actual state using the bounded-concurrency GitOps collector layer
- Builds a deterministic, read-only reconciliation plan
- Prints a Terraform-style split JSON preview to stdout
- Does not mutate GitHub state
- Repository optional fields are only diffed when they are explicitly declared in config

Plan preview fields:
- `organization`
- `desired_config_identity`
- `plan_summary`
- `executable_actions`
- `skipped_actions`
- `unresolved_team_memberships`

Action behavior:
- `executable_actions` contains the supported changes that a later `config apply` command can carry out, such as `create` and `update`
- `skipped_actions` contains unsupported live drift that is detected but not automatically reconciled, such as `delete` and `remove`
- `unresolved_team_memberships` lists actual membership rows whose origin is unknown; these rows do not create, update, or remove actions
- `plan_summary.has_changes` counts planned actions only; `has_unresolved` and `unresolved_memberships` report unresolved membership evidence separately
- An inherited-only actual row is not a direct membership. Declaring it in desired `members:` keeps existing create semantics; an unknown-origin row is non-actionable
- Managed same-organization repository dependencies are emitted in deterministic dependency-safe topological order, using normalized repository identity to break ready-action ties, so a required source create or `is_template: true` enabling update precedes its consumers
- Existing sources use their explicit final `is_template` value, or retain live state when the field is omitted or null; new sources are usable only with `is_template: true`. Unavailable sources propagate diagnostics transitively, and cycles report stable `template dependency cycle: ...` messages
- External, cross-organization, live-only, and other non-managed template references are not managed plan dependencies and remain apply-preflight concerns
- Team repository permission create/update actions reuse repository availability: they are executable only when the target exists or is available earlier in the dependency-safe plan; otherwise they remain in `skipped_actions`. This does not relax the organization-only ownership rule for team repository permissions
- Dependency metadata is internal; the public plan JSON has no dependency field
- Both arrays keep deterministic action ordering so CI output and PR comments stay stable

Example use:

```bash
octostate config plan --config-dir ./config --expected-org orang-gaboets
```

## `octostate config apply`

Apply supported reconciliation changes.

```bash
octostate config apply --config-dir ./config --check
octostate config apply --config-dir ./config --dry-run
octostate config apply --config-dir ./config
```

Flags:
- `--config-dir` (required): Path to a directory containing `organization.yaml`
- `--expected-org`: Independently expected organization for check, dry-run, or live apply
- `--expected-config-identity`: Require the loaded desired configuration to match the identity captured during review
- `--check`: Run apply preflight validation without mutating GitHub
- `--require-executable`: Fail when a desired create or update cannot be executed or a desired team membership has unknown actual origin. Cannot be combined with `--dry-run`, which never evaluates the requirement
- `--dry-run`: Build the live plan and print the executable/skipped actions without mutating GitHub
- `--token`: Optional explicit GitHub personal access token; prefer `OCTOSTATE_GITHUB_TOKEN` for PAT authentication
- `--app-id`: GitHub App ID (required if using GitHub App authentication)
- `--installation-id`: GitHub App installation ID (required if using GitHub App authentication)
- `--app-key-path`: Path to the GitHub App's private key file (required if using GitHub App authentication)

Behavior:
- Loads `<config-dir>/organization.yaml`
- Runs semantic validation before contacting GitHub
- Computes the desired configuration identity and verifies `--expected-config-identity`, when supplied, before authentication or live collection. Blank, malformed, unsupported-version, or mismatched values stop before planning or GitHub writes. Omitting the flag preserves the prior behavior.
- Verifies `--expected-org`, when supplied, before authentication or live collection in all apply modes
- Collects current GitHub actual state using the bounded-concurrency GitOps collector layer
- Builds the deterministic reconciliation plan from current live state. Guarded check and live apply rebuild it internally from the same desired config whose identity was verified; apply does not execute a saved stale plan.
- `--check` runs apply preflight validation against the collected actual state without mutating GitHub
- `--check` uses read-only GitHub probes for supported apply targets, including template repositories, repository update targets, team update targets, username-based invites, invitation team slugs, and team repository permission targets
- `--check` inherits the same repository dependency gate for team repository permission targets, so a permission is only preflighted when its repository already exists or is created earlier in the same plan
- `--check` consumes the same dependency-safe action order as `config apply`, so final same-plan template state and newly created repositories are visible to later create preflight checks
- `--check` also uses normalized repository keys, so mixed-case same-plan repository references resolve to the same planned repository during preflight
- `--check` is a best-effort preflight: it continues through remaining executable actions and aggregates preflight failures deterministically. Repository-action failures are processed in plan order, while resource-specific dependency handling may defer other checks. It validates the supported apply executor inputs plus live read probes, but it is not a guaranteed GitHub transaction dry-run
- `--dry-run` prints the same split executable/skipped view as `config plan` without performing writes or read-only preflight probes
- `--check` does not pre-resolve top-level `members:` usernames, team-member changes, or email invites before apply; `user_id` invites can still trigger a login lookup during planning when they are matched against desired members or pending invitations, so `--check` and `--dry-run` can still fail before the live apply phase
- `--check` may still miss GitHub-side failures caused by permission changes, organization policy, rate limits, races after collection, live state changes after preflight, or other GitHub-side validation that only occurs during write-time execution
- `--check` and `--dry-run` are mutually exclusive
- Live apply executes only supported executable `create` / `update` actions
- Unknown-origin memberships remain visible in `unresolved_team_memberships` in check and apply output
- Unsupported live drift (`delete` / `remove`) is reported back as skipped drift and is not executed
- Repository creation uses ordinary organization creation when `template.owner` and `template.name` are omitted, and template creation when both are present
- Omitted optional repository fields are left unmanaged during apply
- Explicit empty `description` / `homepage` values are applied as clears
- Explicit boolean repository values are only applied when declared in config

Check output fields:
- `status`
- `message`
- `data.desired_config_identity`
- `data.organization`
- `data.plan_summary`
- `data.checked_actions`
- `data.skipped_actions`
- `data.unresolved_team_memberships`

Dry-run output fields:
- `status`
- `message`
- `data.desired_config_identity`
- `data.organization`
- `data.plan_summary`
- `data.executable_actions`
- `data.skipped_actions`
- `data.unresolved_team_memberships`

Live apply output fields:
- `status`
- `message`
- `data.desired_config_identity`
- `data.organization`
- `data.plan_summary`
- `data.executed_actions`
- `data.skipped_actions`
- `data.unresolved_team_memberships`
- `data.membership_states` (omitted when empty)

`data.membership_states` lists, in plan order, the membership `state` GitHub
returned from each executed organization or team membership write. Each entry
has `plan_index`, `resource_type`, `resource_id` (formatted like an execution
report `resource_id`) and `state`, which is `active` or `pending`. A write
whose response carries no recognized state has no entry. Apply makes no extra
requests to get this state.

A `pending` membership is a successful write that has not converged: the user
has not accepted the invitation yet. Apply still succeeds and the exit status
is unchanged.

When live execution stops after the apply result has been initialized, the
command writes a `status: "failure"` JSON envelope to stdout and exits with
code `1`. Its data contains only `desired_config_identity`, `organization`,
`plan_summary`, and `execution_report`; it omits action messages, field
values, unresolved member identities, and raw GitHub error details. Each
execution report action outcome includes a safely formatted `resource_id`
only when it matches an identifier derived from the validated desired config
or the actual state supplied to that invocation, for the same resource type.
The JSON `resource_id` field is always present and is an empty string when no
matching ID is available or the resource type or operation is unknown. Any
`email:`-prefixed ID is shown as `email:<redacted>`, even for an unknown type or
operation; control characters are escaped. Other recognized IDs, including
usernames and numeric invitation user IDs, remain visible to correlate partial
execution with the current plan.

An execution report action outcome also has `observed_state` (`active` or
`pending`) when its membership write completed and GitHub returned that state.
The field is omitted otherwise, including for the failed action.

`execution_report.failure_cause` contains one stable, safe category:
`unauthorized`, `forbidden`, `not_found`, `validation_failed`,
`rate_limited`, `canceled`, `deadline_exceeded`, `network`, or `other`.
When multiple typed causes are joined, classification precedence is canceled,
deadline exceeded, rate limited, unauthorized, forbidden, not found,
validation failed, network, then other. Rate limits take precedence over
forbidden because GitHub reports rate limits with HTTP 403. This category does
not change action outcome statuses. `deadline_exceeded` also covers the GitHub
HTTP client's per-request timeout (30 seconds by default), even when the caller
did not set a context deadline. An error from an entered mutation remains
uncertain, including for HTTP 4xx responses: the action is `outcome_unknown`
when no earlier mutation was confirmed, or `partially_completed` when an
earlier mutation succeeded.

The stderr diagnostic identifies the failed action using its zero-based plan
index, operation, resource type, safely quoted resource ID, and failure cause.
Batch failures use their `failure_phase` and cause. Neither the failure report
nor the diagnostic includes raw upstream error text, GitHub response bodies,
request URLs, or credentials. `--verbose` operation logs also omit that raw
GitHub error text. Failures that happen while collecting live state, before
apply execution starts, use the same safe GitHub diagnostics as the primitive
commands: rate-limit classification and valid reset or retry timing when
available, otherwise an explicit unavailable-timing note. An SDK local
cooldown reports cached remaining time as unverified server timing.

For example, an action failure can produce
`apply execution failed at plan index 1 (create organization_member, resource_id="bob"): forbidden`;
a batch cancellation can produce
`apply execution failed during invite_username_resolution: canceled`.

`execution_report.failed_action_index` and each action's `plan_index` are
zero-based indexes into the plan built for that invocation. CLI apply builds a
fresh plan from current live state, so indexes can shift after state changes;
they are not stable resource identifiers and cannot reliably correlate with a
previous check or reviewed plan. Do not use them as a replay or resume cursor.
When a batch failure cannot be assigned to one action, `failed_action_index`
is `-1` and `failure_phase` identifies the affected phase; for example,
`invite_username_resolution` means parent cancellation interrupted username
lookups before invitation writes began, and
`team_create_dependency_resolution` means grouped team creates are blocked by
unresolved parent dependencies.
Each action outcome contains its resource ID, resource type, operation,
status, confirmed step labels, and an optional uncertain step label. Statuses
are:

- `completed`: all writes for the action returned successfully
- `failed_before_write`: the action failed before a mutation call began
- `outcome_unknown`: the first mutation call returned an error, so GitHub's
  result is unknown
- `partially_completed`: at least one write returned successfully before the
  action failed; `uncertain_step` is present when a later write returned an
  error
- `skipped`: the action was non-executable
- `not_attempted`: execution stopped before the action was reached

The failure envelope is emitted only for execution errors after the executor
starts. Configuration, identity, organization, planning, and safety-guard
failures keep their existing behavior. Successful apply output is unchanged.
Automation should use the process exit code to determine success, not the
presence of a JSON result. The Go API may also return a non-nil partial result
alongside an error; callers must check the error before treating it as success.
After a failure, collect fresh live state and build a new reconciliation plan;
do not replay the old plan because a failed write may have reached GitHub even
when its response was lost.

### Unfulfillable desired actions versus unsupported drift

An action can be non-executable for two different reasons, and automation needs
to tell them apart:

- a `delete` or `remove` is drift Octostate intentionally declines to
  reconcile, and is expected to remain non-executable; and
- a `create` or `update` is a requested mutation that planning has already
  determined will not happen, such as a repository whose managed template
  dependency cannot be satisfied.

By default both are reported in `skipped_actions` and the command succeeds.
That default is unchanged.

`--require-executable` makes unfulfillable desired actions and desired team
memberships with unknown actual origin a failure. Unsupported destructive
drift still does not fail the command, so a workflow can tolerate drift it
does not reconcile while still requiring its own requested changes to be
achievable. The flag applies to `config apply` and to `config apply --check`,
so preflight and live apply share one policy.

With the flag set, live `config apply` refuses before performing any GitHub
write, so a stated requirement cannot leave a partially applied plan. The same
pre-write guard applies to `config apply --check`, reviewed Go APIs, and
caller-supplied plans. A caller-supplied team-membership action targeting an
unknown-origin actual row is rejected even when `--require-executable` is not
set.

`--check` remains best-effort preflight. The flag does not promise that a
later GitHub write will succeed; it reports what Octostate already knows during
planning.

Exit codes:
- `0`: apply, check, or dry-run completed successfully
- `2`: configuration semantic validation, expected-organization assertion, or expected-config-identity assertion failed, or mutually exclusive apply flags were used
- `1`: load/auth/collection/planning/check/apply failure

Example check:

```bash
octostate config apply --config-dir ./config --expected-org orang-gaboets --check
```

Guard a post-approval apply with the identity emitted by the reviewed plan:

```bash
octostate config apply --config-dir ./config \
  --expected-org orang-gaboets \
  --expected-config-identity "$reviewed_config_identity"
```

Example dry-run:

```bash
octostate config apply --config-dir ./config --expected-org orang-gaboets --dry-run
```

Example live apply:

```bash
octostate config apply --config-dir ./config --expected-org orang-gaboets
```
