# `config/organization.yaml` Schema Reference

> Canonical reference for the desired-state file used by `octostate config
> validate`, `config plan`, `config apply`, and `config sync-from-live`.

`config/organization.yaml` is the declarative desired state for a GitHub
organization. It can describe:

- the organization itself
- durable organization members
- pending invitations
- repositories
- teams
- team memberships
- team repository permissions

## Top-Level Fields

- `organization` - required string
- `members` - optional list of durable organization members
- `invites` - optional list of transitional pending invites
- `repositories` - optional list of repositories to manage
- `teams` - optional list of teams to manage

Desired-state YAML files are limited to 16 MiB (16 × 1024 × 1024 bytes),
1,100,000 YAML source-complexity units, and 500,000 effective YAML nodes,
inclusive. The source preflight bounds parser work before the YAML node tree is
created. Source-complexity units are a conservative weighted count of YAML
marker bytes; marker-like bytes in comments, quoted scalars, plain scalars, and
block scalars count too. This context-free scan can reject punctuation-heavy
content even when those bytes are not YAML syntax. Effective node count includes
the document and its content; each alias reference counts the expanded target
nodes. The node cap is aggregate, not a resource-row quota; config capacity
depends on how much nested structure each record uses. Commands such as
`config validate`, planning, apply, audit pull, and others that load
`organization.yaml` reject inputs above any limit before
decoding them into the config model. `config.EncodeYAML` enforces the same byte,
source-complexity, and node limits on generated YAML before it is returned for
config proposal or `config sync-from-live` workflows.

## Advisory Editor Schema

The checked-in [`schema/organization.schema.json`](../../schema/organization.schema.json)
is a draft-07 schema for editor completion, field descriptions, and early
structural diagnostics on `config/organization.yaml`. It does not change the
YAML loader or define runtime behavior. Editor diagnostics are hints;
`octostate config validate --config-dir ./config` remains authoritative before
planning or applying a config.

The offline Go tests compare schema paths and keys with the config types,
compare canonical enums, and probe the current loader and validator. They do
not run a JSON Schema evaluator or prove complete schema and validator parity.

### Remote schema association

The [VS Code YAML extension](https://github.com/redhat-developer/vscode-yaml#associating-schemas)
supports either a modeline at the top of `config/organization.yaml`:

```yaml
# yaml-language-server: $schema=https://raw.githubusercontent.com/orang-gaboets/octostate/vX.Y.Z/schema/organization.schema.json
```

or a workspace setting in `.vscode/settings.json`:

```json
{
  "yaml.schemas": {
    "https://raw.githubusercontent.com/orang-gaboets/octostate/vX.Y.Z/schema/organization.schema.json": [
      "config/organization.yaml"
    ]
  }
}
```

Replace `vX.Y.Z` with the release tag for the Octostate version used by the
config. The schema is available only in Octostate versions that contain this
file. Keep the schema and CLI versions aligned so editor hints describe the
same config contract. A tag URL is stable only when that release tag is
immutable; do not assume tag immutability unless the repository's release
settings establish it.

### Offline use

Copy `schema/organization.schema.json` from the matching Octostate release into
the config repository, for example as
`schemas/octostate-organization.schema.json`. A modeline in
`config/organization.yaml` can use the relative path
`../schemas/octostate-organization.schema.json`. For a VS Code workspace rooted
at the config repository, use a local schema association:

```json
{
  "yaml.schemas": {
    "schemas/octostate-organization.schema.json": [
      "config/organization.yaml"
    ]
  }
}
```

Refresh the copied schema when upgrading Octostate, using the schema shipped by
the new matching version.

### What editor checks cannot establish

JSON Schema can describe local structure, but it cannot establish all of the
relationships checked by `config validate`. Validation still checks duplicate
member, repository, team, and invite identities; team-member and invite-team
references; team-parent references and cycles; and other cross-entry rules.
It also cannot determine whether a team exists on GitHub. In particular,
omitted team `privacy` is unmanaged for an existing team, but does not make a
new team creatable. Offline validation accepts omitted privacy because it
cannot know which case applies.

For invite email addresses, the schema checks that the value is a nonblank
string but does not reproduce the validator's email parser; for example,
`not-an-email` can pass the editor schema and still fail `config validate`.
The repository topic limit is 20 distinct normalized values, not 20 list
entries. The schema leaves this limit to `config validate` because a simple
`maxItems: 20` would also reject repeated topics that the validator accepts.

The loader also applies its YAML-specific single-document and input-size,
source-complexity, and node-count limits. Those checks are outside JSON Schema.
YAML scalar conversion can produce differences too: the current loader accepts
`repositories[].name: 123` by decoding the numeric scalar into a Go string,
while the schema expects a string and an editor may flag it. In the other
direction, `teams[].privacy: null` is normalized to an empty value and accepted
as omitted by `config validate`, while the schema describes privacy as a
string enum and an editor may flag `null`. Use `config validate` to resolve
these cases.

Optional invitation roles (`invites[].role`) and team membership roles
(`teams[].members[].role`) have a similar difference: the loader decodes
explicit `null` as an empty value and `config validate` accepts it as omitted,
while the schema's enum/string definitions may flag `null`.

## Members

Each top-level member entry requires:

- `username`
- `role`

Supported member roles:

- `admin`
- `member`

## Invites

Each invite must declare exactly one identity field:

- `username`
- `email`
- `user_id`

Other invite fields are optional:

- `role`
- `team_slugs`

Supported invite roles:

- `admin`
- `direct_member`
- `billing_manager`

Invite team assignments go in `team_slugs`. Each listed slug must already
match a declared team.

Validation rules:

- `username` values must be valid GitHub usernames
- `email` values must be valid email addresses
- `user_id` values must be greater than zero
- empty or whitespace-only `username` / `email` values are rejected
- explicit `null` is rejected for `username`, `email`, and `user_id`
- a `username` invite that duplicates a declared top-level member is rejected
- two invites must not declare the same identity

Duplicate invite identities are compared within a single identity kind, after
trimming:

- `username` against `username`, case-insensitively, matching how GitHub
  usernames are compared everywhere else in the schema
- `email` against `email`, case-insensitively over the whole address
- `user_id` against `user_id`, by numeric value

The later duplicate is reported and names the first declaration, so the error
is stable regardless of how many duplicates a file contains.

Comparison never spans identity kinds. A `username` invite, an `email` invite,
and a `user_id` invite are always independent, even when they refer to the same
GitHub account, because establishing that relationship would require a live
identity lookup that offline validation must not perform.

Case-insensitive email comparison is an intentional octostate desired-state
rule, not an assumption about how mail systems route messages. SMTP still
permits a case-sensitive local-part, so octostate defines equivalence for
itself: two invite emails that differ only by case are one desired-state
identity, handled deterministically and consistently with how every other
collection in this schema establishes identity.

An invite that does not declare exactly one identity is reported by the
identity rules above and takes no part in duplicate detection, so a malformed
entry never masks or manufactures a duplicate.

### Invitation reconciliation semantics

Organization invitations are transitional resources. `role` and `team_slugs`
are create-time intent: when no matching member or pending invitation exists,
they determine the role and teams sent with the new invitation. They are not
continuously managed fields of an invitation after GitHub has created it.

For plan, `config apply`, and `config apply --check`, a pending invitation
whose identity matches the desired `username`, `email`, or `user_id` invite
satisfies that transitional desired resource. This remains true when the
pending invitation's role or attached teams differ from the configured
`role` or `team_slugs`. Such differences produce no update action, skipped
action, or apply/check failure. The same identity-only rule is used by
offline `audit diff`; it does not perform live identity lookups or infer
equivalence across identity kinds.

When the invitation is missing, the configured `role` and `team_slugs` are
still used during creation. Existing pending invitations are never
automatically canceled and recreated to change these fields.

This contract follows the documented GitHub organization-invitation API:
GitHub documents [listing pending invitations](https://docs.github.com/en/rest/orgs/members#list-pending-organization-invitations),
[creating invitations](https://docs.github.com/en/rest/orgs/members#create-an-organization-invitation)
with role and team IDs, [canceling an invitation](https://docs.github.com/en/rest/orgs/members#cancel-an-organization-invitation),
and [listing invitation teams](https://docs.github.com/en/rest/orgs/members#list-organization-invitation-teams).
It does not document a safe update operation for the role or team assignments
of an existing organization invitation. The separate [membership role
endpoint](https://docs.github.com/en/rest/orgs/members#set-organization-membership-for-a-user)
does not provide invitation team assignments and is not documented as an
update operation for pending invitation metadata. Exact pending-invitation
reconciliation would therefore require a separate design for destructive
cancellation/recreation, including its policy, failure, acceptance-race, and
notification consequences; it is not part of the current contract.

## Repositories

Each repository entry requires:

- `name`
- `visibility`

Repository owner handling:

- `owner` is optional
- when omitted, it defaults to the top-level `organization`
- managed repository owners stay within the declared top-level organization
- explicit owners are compared after trimming surrounding whitespace and
  case-folding, so `Acme`, ` acme `, and `ACME` all match the same
  organization
- an explicit cross-organization managed owner is rejected with
  `repository_owner_scope`
- this boundary applies only to managed repository ownership in
  `repositories[].owner`; external `template.owner` references are separate
  create-time inputs and may still point at another organization

Supported visibility values:

- `public`
- `private`
- `internal`

`internal` is available for GitHub Enterprise organizations/accounts that
support internal repositories. GitHub may reject it during live preflight or
apply for unsupported targets. Template-based creation does not support
`internal`; declare an ordinary repository creation or use a supported target.

Repository template fields are create-time inputs and also define managed
same-organization dependency edges for repositories that are missing from live
state:

- `template.owner`
- `template.name`
- `template.include_all_branches`

`template.owner` and `template.name` are required together when creating a
repository from a template. Omitting the template selects ordinary
organization-repository creation. A reference to another missing repository is a
managed dependency only when the source is also a top-level desired repository
in the configured organization. External, cross-organization, or live-only
references remain reference-only and are checked during apply preflight
instead.

`config apply` creates repositories ordinarily when no template is declared and
uses the template path when both template fields are present.

Repository reconciliation semantics:

- `visibility` and `topics` are exact-reconcile fields
- `description`, `homepage`, `allow_forking`, `archived`, and `is_template`
  are presence-aware optional fields
- omitted optional fields are left unmanaged
- explicit empty strings for `description` or `homepage` clear those fields
- explicit boolean values manage the boolean fields
- explicit `null` is rejected for presence-aware fields by semantic validation,
  except for `is_template`, where it means unmanaged/preserve-live-state
- `allow_forking` is managed only for private or internal repositories when
  explicitly present; omitted values remain unmanaged and public values are
  ignored

Repository topics:

- omitted or empty `topics` means no topics
- leading and trailing whitespace is trimmed
- whitespace-only values fail validation
- valid topics contain only ASCII lowercase letters, numbers, and hyphens
- each topic is at most 50 characters
- each repository has at most 20 distinct non-empty normalized topics
- duplicate entries do not consume topic-limit capacity
- validation does not lowercase, reorder, or deduplicate config values
- invalid state is rejected before plan, apply, or proposal writes, and before
  `sync-from-live --write` writes generated config

These constraints follow the [GitHub repository topic constraints](https://docs.github.com/en/repositories/managing-your-repositorys-settings-and-features/customizing-your-repository/classifying-your-repository-with-topics).

Examples:

```yaml
# Valid
organization: octostate
repositories:
  - name: octostate
    visibility: public
    topics: [go, gitops-tools, octostate]

# Rejected by validation as written; values are not rewritten.
organization: octostate
repositories:
  - name: octostate
    visibility: public
    topics: [Go, go_lang, go/lang, "go lang"]
```

## Teams

Each team entry requires:

- `slug`
- `name`

Common team fields:

- `description` - managed as a normal string
- `privacy` - optional for a team that already exists, required to create one
  (see below)
- `parent_slug` - optional parent team reference
- `members` - optional list of team memberships
- `repositories` - optional list of team repository permissions

When both are declared, `slug` must match the normalized form of `name` used
by validation.

Supported team member roles:

- `member`
- `maintainer`

Team `members` declare direct membership on that team. Membership inherited
from child teams is effective membership and is not an explicit parent-team
`members` entry.

Supported team privacy values:

- `closed`
- `secret`

Omitting `privacy` means different things depending on whether the team
exists:

- **Existing team:** privacy is unmanaged. Octostate keeps the live value and
  plans no privacy change. Other changes to the team still apply.
- **New team:** Octostate does not choose a default. The team create is
  reported as not executable, along with everything that needs the team: its
  memberships and repository permissions, new child teams, existing teams
  moving under it, and invites into it. `config apply --require-executable`
  fails on it.

`config validate` accepts an omitted `privacy` because it can't tell whether
the team exists. It still rejects unsupported values.

Team members must also exist in top-level `members`.

## Team Repository Permissions

Team repository permission entries live under each team’s `repositories`
section.

Each entry requires:

- `name`
- `permission`

Repository owner handling:

- `owner` is optional
- when omitted, it defaults to the top-level `organization`
- managed team repository permission targets stay within the declared
  top-level organization
- explicit owners are compared after trimming surrounding whitespace and
  case-folding, matching the same normalization used for top-level
  repositories
- an explicit cross-organization managed owner is rejected with
  `repository_owner_scope`
- same-organization team targets may be declared here even when the same
  repository is omitted from the top-level `repositories:` collection; this
  grants team access without making the repository a top-level managed
  repository

Supported repository permissions:

- `pull`
- `triage`
- `push`
- `maintain`
- `admin`

## Ownership Boundary and Migration

Managed repository ownership in this schema is organization-local:

- `repositories[].owner` and `teams[].repositories[].owner` default to the
  top-level `organization` when omitted
- omitted owners and explicit same-organization owners are equivalent after
  trimming and case-folding
- explicit cross-organization managed owners are invalid and are reported as
  `repository_owner_scope`
- when the top-level `organization` is missing or blank, owner-scope
  diagnostics are suppressed and the missing-organization rule remains
  authoritative
- `template.owner` is not part of this managed-owner boundary and does not need
  to match the top-level `organization`

If you have existing config that relied on previously accepted explicit
cross-organization managed owners:

1. Run `octostate config validate --config-dir ./config` to surface each
   `repository_owner_scope` violation before plan, apply, diff, or
   `sync-from-live --write` continues.
2. For managed repositories or team repository permission targets that belong
   to the same organization, either remove the redundant `owner` field or
   normalize it to the top-level organization.
3. For intentionally cross-organization managed targets, remove them from
   managed desired state or move them to a desired config whose top-level
   `organization` matches the managed owner.
4. For external template sources, keep `template.owner` as written; no
   migration is required unless the template itself changed.

## Reconciliation Notes

- presence-aware repository fields only reconcile when they are explicitly
  declared in desired config
- repository template fields are create-time only
- for dependency resolution, an existing source uses an explicitly managed
  `is_template` value or its live value when `is_template` is omitted/null; a
  new source is usable only when `is_template: true`
- managed repository actions use deterministic dependency-safe topological
  ordering; unavailable sources propagate diagnostics transitively and cycles
  report a stable `template dependency cycle: ...` path
- team repository permissions reuse repository availability; external,
  cross-organization, live-only, and otherwise non-managed template references
  remain apply-preflight concerns
- the public plan JSON contains no dependency field
- `config apply --check` uses the same dependency-safe order as `config apply`,
  continues through remaining executable actions, and aggregates preflight
  failures deterministically; resource-specific dependency handling may defer
  some checks, so failures are not universally reported in plan order
