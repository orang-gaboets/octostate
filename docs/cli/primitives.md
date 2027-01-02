# Primitive Commands

Live invocations of these commands operate directly on GitHub resources
instead of going through the desired-state file (`config/organization.yaml` in
the common layout).

Live primitive operations require GitHub authentication. Supply exactly one of:
- `OCTOSTATE_GITHUB_TOKEN` for the preferred non-argv PAT path
- `--token` for compatibility with existing callers
- `--app-id`, `--installation-id`, and `--app-key-path`

Set `OCTOSTATE_GITHUB_TOKEN` in the environment before a PAT-authenticated
command. The `--token` flag remains supported, but its value may be visible
through process inspection.

When `--token` is supplied, including as `--token=`, it takes precedence over
`OCTOSTATE_GITHUB_TOKEN`. Octostate intentionally ignores `GH_TOKEN` and
`GITHUB_TOKEN`.

Failed live commands print `Error: ...` on stderr and exit `1`. GitHub
rate-limit, transport, and App installation-token failures include the
operation and reviewed status or timing fields when those fields are
available. They omit request URLs, query strings, credentials, response
bodies, and unreviewed upstream text. Missing or malformed rate-limit timing
is reported as unavailable rather than replaced with a guessed retry deadline.
A later SDK local cooldown reports cached remaining time as unverified server
timing, because the synthetic response does not include the original headers.
`--verbose` adds operation logs on stderr; those logs still omit the raw
GitHub error text.

Mutating commands support `--dry-run` where noted. Live destructive delete
commands require GitHub authentication and explicit `--yes`; delete proposal
and `--dry-run` modes require neither. `--to-config` and `--dry-run` are
mutually exclusive.

The command examples in this page intentionally show GitHub App auth directly so
that the non-token path stays visible in the reference.

This reference uses canonical command names. Common aliases such as `org`,
`repo create`, `team delete`, and `team get` also work.

## Proposal mode

The repository, topic, team, team membership, team repository permission,
organization invite, and organization membership mutation commands documented
below also support `--to-config <organization.yaml>`. Proposal mode updates the existing local
configuration instead of calling GitHub, so GitHub authentication is not
required for these operations.

Proposal mode requires an existing regular file (not a directory or symbolic
link) whose `organization:` value matches `--org` case-insensitively. It loads
and validates the file before mutation, validates the mutated config again, and
replaces the file atomically only when the canonical YAML bytes change.

Proposal mode does not authenticate, construct or call a GitHub client, make
GitHub API requests, resolve usernames, create a branch, open a pull request,
run `config plan`, or run `config apply`. It only records the requested
mutation in the local organization YAML file.

Failures leave the original file unchanged. Semantic no-ops report
`changed: false` and leave the file bytes unchanged. Successful changes are
written as canonical YAML, so formatting may be normalized and comments may be
dropped. `--to-config` and `--dry-run` are mutually exclusive. Live destructive
deletes require `--yes`; proposal deletes and dry-runs do not require `--yes`.

For example, this offline proposal needs no GitHub credentials:

```bash
octostate repo edit --org proposal-org --name api --desc "Updated API description" --to-config organization.yaml
```

Delete proposals add command-specific safety checks. `repo delete` refuses to
remove a repository while any team repository permissions still reference it.
`team delete-by-slug` refuses to remove a team while child teams or invites
still reference the slug. The child-team block preserves the config
validator's `parent_slug` invariant; it is not a live-delete preflight.

Team proposals follow the desired-state schema rules: `team create` derives
the team slug from the normalized team name and rejects a slug that collides
with an existing team; `team edit` rejects name changes that would change the
team slug; and any supplied parent team must already exist in desired state.

Team membership proposals require the target team to exist in desired state.
`team members add` also requires the username to already be declared in
top-level `members:`, and updates the role in place when the member is already
on the team. `team members remove` drops only the targeted membership and
leaves the top-level `members:` entry in place; removing a member who is not on
the team is a no-op.

Team repository permission proposals also require the target team to exist in
desired state. `team repo permissions add` updates the permission in place when
the team already has an entry for the repository, and `remove` drops only the
targeted entry; a repository the team has no entry for is a no-op. `--repo-org`
is compatibility-only: omitted values default to `--org`, explicit same-org
values are accepted after trimming and case-insensitive comparison, canonical
YAML omits same-org owners, and cross-org values are rejected before proposal
mutation.

The repository itself does not need to be declared under top-level
`repositories:` — `config validate` does not cross-check permission entries
against declared repositories, so this is valid proposal state. Be aware of what
that means downstream: `config plan` marks a team repository permission
executable only once the repository exists in live state or is created earlier
in the same plan, and `config apply` skips actions that are not executable. A
permission proposed against a repository that is neither declared nor live is
therefore valid, reviewable config that stays pending until the repository
exists.

`organization invite` proposals record the invite locally instead of sending
it. The command accepts a `username`, `user_id`, or `email` identity, plus the
invitation role and team slugs. The username form is written trimmed without the
live user-ID lookup, and team slugs are recorded directly, so each must
reference a team the config declares or validation rejects the write. An
invitation that omits `role:` resolves to `direct_member`, matching what GitHub
applies when the live path sends no explicit role.

Matching remains identity-only. If the same invitation identity is already
declared, proposal mode is a semantic no-op and reports the retained role and
team assignments rather than claiming newly supplied metadata was applied, since
`config apply` sends the retained values. Note that identity matching cannot
span forms: a `username:` invite and a `user_id:` invite for the same person are
not recognised as duplicates, because resolving one to the other would require a
live lookup.

`organization membership set` proposals upsert the matching top-level `members:`
entry: a missing member is added, an existing member's role is updated, and an
identical entry is a deterministic no-op. Membership is durable desired state,
distinct from the transitional invitation above.

A *username* invite that duplicates a declared top-level member is rejected by
the existing config validation. That check applies to username invites only:
`email:` and `user_id:` invites are not compared against `members:`.

## Organization

### `octostate organization get-by-name`

```bash
octostate organization get-by-name --app-id <app-id> --installation-id <installation-id> --app-key-path <path-to-app-key> --org <org>
```

Flags:
- `--token`: Optional explicit GitHub personal access token; prefer `OCTOSTATE_GITHUB_TOKEN` for PAT authentication
- `--app-id`: GitHub App ID (required if using GitHub App authentication)
- `--installation-id`: GitHub App installation ID (required if using GitHub App authentication)
- `--app-key-path`: Path to the GitHub App's private key file (required if using GitHub App authentication)
- `--org` (required): GitHub organization name

### `octostate organization list-repos`

```bash
octostate organization list-repos --app-id <app-id> --installation-id <installation-id> --app-key-path <path-to-app-key> --org <org> [--type <all|public|private|forks|sources|member>]
```

Flags:
- `--token`: Optional explicit GitHub personal access token; prefer `OCTOSTATE_GITHUB_TOKEN` for PAT authentication
- `--app-id`: GitHub App ID (required if using GitHub App authentication)
- `--installation-id`: GitHub App installation ID (required if using GitHub App authentication)
- `--app-key-path`: Path to the GitHub App's private key file (required if using GitHub App authentication)
- `--org` (required): GitHub organization name
- `--type` (optional): Type of repositories to list (default is `all`)

### `octostate organization list-members`

```bash
octostate organization list-members --app-id <app-id> --installation-id <installation-id> --app-key-path <path-to-app-key> --org <org> [--role <all|admin|member>]
```

Flags:
- `--token`: Optional explicit GitHub personal access token; prefer `OCTOSTATE_GITHUB_TOKEN` for PAT authentication
- `--app-id`: GitHub App ID (required if using GitHub App authentication)
- `--installation-id`: GitHub App installation ID (required if using GitHub App authentication)
- `--app-key-path`: Path to the GitHub App's private key file (required if using GitHub App authentication)
- `--org` (required): GitHub organization name
- `--role` (optional): Role of members to list (default is `all`)

### `octostate organization list-teams`

```bash
octostate organization list-teams --app-id <app-id> --installation-id <installation-id> --app-key-path <path-to-app-key> --org <org>
```

Flags:
- `--token`: Optional explicit GitHub personal access token; prefer `OCTOSTATE_GITHUB_TOKEN` for PAT authentication
- `--app-id`: GitHub App ID (required if using GitHub App authentication)
- `--installation-id`: GitHub App installation ID (required if using GitHub App authentication)
- `--app-key-path`: Path to the GitHub App's private key file (required if using GitHub App authentication)
- `--org` (required): GitHub organization name

### `octostate organization list-invitations`

```bash
octostate organization list-invitations --app-id <app-id> --installation-id <installation-id> --app-key-path <path-to-app-key> --org <org>
```

Flags:
- `--token`: Optional explicit GitHub personal access token; prefer `OCTOSTATE_GITHUB_TOKEN` for PAT authentication
- `--app-id`: GitHub App ID (required if using GitHub App authentication)
- `--installation-id`: GitHub App installation ID (required if using GitHub App authentication)
- `--app-key-path`: Path to the GitHub App's private key file (required if using GitHub App authentication)
- `--org` (required): GitHub organization name

### `octostate organization invite`

```bash
octostate organization invite --app-id <app-id> --installation-id <installation-id> --app-key-path <path-to-app-key> --org <org> (--id <user-id> | --username <username> | --email <email>) [--role <role>] [--team-slug <slug>]... [--to-config <organization.yaml> | --dry-run]
```

Flags:
- `--token`: Optional explicit GitHub personal access token; prefer `OCTOSTATE_GITHUB_TOKEN` for PAT authentication
- `--app-id`: GitHub App ID (required if using GitHub App authentication)
- `--installation-id`: GitHub App installation ID (required if using GitHub App authentication)
- `--app-key-path`: Path to the GitHub App's private key file (required if using GitHub App authentication)
- `--org` (required): GitHub organization name
- `--id`, `--username`, `--email`: the invitation identity; provide exactly one
- `--role` (optional): `admin`, `direct_member`, or `billing_manager`; defaults to `direct_member`
- `--team-slug` (optional, repeatable): team slug to assign the invitation to. Live mode resolves each slug to its team ID and fails if a slug cannot be resolved, rather than sending an invitation without the requested team
- `--to-config` (optional): Record the invite in an existing local organization config instead of creating it in GitHub; the username form is stored trimmed, with no user-ID lookup. Team slugs are written to `invites[].team_slugs` with no GitHub lookup, so each slug must reference a team the config declares or validation rejects the write
- `--dry-run` (optional): Preview the invitation request, including role and team slugs, without creating it (username lookups are skipped in dry-run mode)

An invite is the transitional resource that precedes membership. To set durable
`members:` state, use `organization membership set` below.

### `octostate organization membership set`

```bash
octostate organization membership set --org <org> --username <username> [--role <role>] [--to-config <organization.yaml> | --dry-run]
```

Sets durable organization membership, the resource represented by top-level
`members:` in desired state. This is deliberately separate from
`organization invite`: an invitation is transitional, while membership is the
state GitOps reconciles.

Flags:
- `--token`: Optional explicit GitHub personal access token; prefer `OCTOSTATE_GITHUB_TOKEN` for PAT authentication
- `--app-id`, `--installation-id`, `--app-key-path`: GitHub App authentication
- `--org` (required): GitHub organization name
- `--username` (required): GitHub username whose membership is being set
- `--role` (optional): `admin` or `member`; defaults to `member`. Invitation-only roles such as `direct_member` and `billing_manager` are rejected here
- `--to-config` (optional): Add or update the matching top-level `members:` entry instead of calling GitHub; an identical entry is a deterministic no-op
- `--dry-run` (optional): Preview the requested membership without mutating

Live mode reports what was requested rather than claiming the user is already an
active member: for a user who is not yet a member, GitHub records a pending
membership the user must accept.

## Repository

### `octostate repo get`

```bash
octostate repo get --app-id <app-id> --installation-id <installation-id> --app-key-path <path-to-app-key> --org <org> --name <repo-name>
```

Flags:
- `--token`: Optional explicit GitHub personal access token; prefer `OCTOSTATE_GITHUB_TOKEN` for PAT authentication
- `--app-id`: GitHub App ID (required if using GitHub App authentication)
- `--installation-id`: GitHub App installation ID (required if using GitHub App authentication)
- `--app-key-path`: Path to the GitHub App's private key file (required if using GitHub App authentication)
- `--org` (required): GitHub organization name
- `--name` (required): Repository name

### `octostate repo create-from-template`

```bash
octostate repo create-from-template --app-id <app-id> --installation-id <installation-id> --app-key-path <path-to-app-key> [--template-org <template-org>] --template-name <template-name> --org <org> --name <repo-name> [--desc <description>] [--topics <t1,t2>] [--private true|false | --visibility public|private|internal] [--include-all-branches true|false] [--to-config <organization.yaml> | --dry-run]
```

Flags:
- `--token`: Optional explicit GitHub personal access token; prefer `OCTOSTATE_GITHUB_TOKEN` for PAT authentication
- `--app-id`: GitHub App ID (required if using GitHub App authentication)
- `--installation-id`: GitHub App installation ID (required if using GitHub App authentication)
- `--app-key-path`: Path to the GitHub App's private key file (required if using GitHub App authentication)
- `--org` (required): GitHub organization name
- `--template-org` (optional): Organization that owns the template repository (defaults to `--org`)
- `--template-name` (required): Name of the template repository
- `--name` (required): New repository name
- `--desc` (optional): Repository description
- `--topics` (optional): Comma-separated list of repository topics
- `--private` (optional): Create a private repository (default is public)
- `--visibility` (optional): Select `public`, `private`, or `internal`; cannot be combined with `--private`. Live template creation with `internal` is unsupported, but `--to-config` may record it for later planning.
- `--include-all-branches` (optional): Include all branches from the template repository (default is false)
- `--to-config` (optional): Add the repository proposal to an existing local organization config
- `--dry-run` (optional): Preview repository creation without creating it

### `octostate repo create`

`repo create` (alias `repo new`) creates an ordinary organization repository
when `--template-name` is omitted. Supplying `--template-name` selects the
template-based path; `--template-org` defaults to `--org`. It supports the
same live, `--dry-run`, and `--to-config` modes. `--include-all-branches` is
valid only with a template. Existing `repo create-from-template` invocations
remain available for explicit template creation. For ordinary creation, use
`--visibility public|private|internal`. Live template creation with `internal`
is unsupported; `--to-config` may still record an internal template-backed
desired state, which planning marks non-executable while the repository is
missing.

### `octostate repo delete`

```bash
# Proposal mode (no auth or --yes; cannot be combined with --dry-run)
octostate repo delete --org <org> --name <repo-name> --to-config <organization.yaml>

# Live mode (GitHub auth required; --yes required)
octostate repo delete --app-id <app-id> --installation-id <installation-id> --app-key-path <path-to-app-key> --org <org> --name <repo-name> --yes

# Dry-run mode (no auth or --yes; cannot be combined with --to-config)
octostate repo delete --org <org> --name <repo-name> --dry-run
```

Flags:
- `--token`: Optional explicit GitHub personal access token; prefer `OCTOSTATE_GITHUB_TOKEN` for PAT authentication
- `--app-id`: GitHub App ID (required if using GitHub App authentication)
- `--installation-id`: GitHub App installation ID (required if using GitHub App authentication)
- `--app-key-path`: Path to the GitHub App's private key file (required if using GitHub App authentication)
- `--org` (required): GitHub organization name
- `--name` (required): Repository name
- `--yes` (optional): Required only for live deletion against GitHub
- `--dry-run` (optional): Preview repository deletion without deleting it; does not require auth or `--yes`; cannot be combined with `--to-config`
- `--to-config` (optional): Apply the repository deletion proposal to an existing local organization config instead of GitHub; does not require auth or `--yes`; cannot be combined with `--dry-run`; the repository must exist in desired state and any team repository permissions that still reference it block deletion

### `octostate repo edit`

```bash
octostate repo edit --app-id <app-id> --installation-id <installation-id> --app-key-path <path-to-app-key> --org <org> --name <repo-name> [--desc <description>] [--homepage <homepage-url>] [--private true|false | --visibility public|private|internal] [--is-template true|false] [--archived true|false] [--allow-forking true|false] [--to-config <organization.yaml> | --dry-run]
```

Flags:
- `--token`: Optional explicit GitHub personal access token; prefer `OCTOSTATE_GITHUB_TOKEN` for PAT authentication
- `--app-id`: GitHub App ID (required if using GitHub App authentication)
- `--installation-id`: GitHub App installation ID (required if using GitHub App authentication)
- `--app-key-path`: Path to the GitHub App's private key file (required if using GitHub App authentication)
- `--org` (required): GitHub organization name
- `--name` (required): Repository name
- `--desc` (optional): Repository description
- `--homepage` (optional): Repository homepage URL
- `--private` (optional): Set repository to private/public
- `--visibility` (optional): Set repository visibility to `public`, `private`, or `internal`; cannot be combined with `--private`
- `--is-template` (optional): Set or unset repository as a template
- `--archived` (optional): Archive/unarchive the repository
- `--allow-forking` (optional): Allow/disallow forking of a private or internal repository
- `--to-config` (optional): Apply the repository proposal to an existing local organization config
- `--dry-run` (optional): Preview repository edits without updating the repository

## Topic

### `octostate topic add`

```bash
octostate topic add --app-id <app-id> --installation-id <installation-id> --app-key-path <path-to-app-key> --org <org> --name <repo-name> --topics <t1,t2> [--to-config <organization.yaml> | --dry-run]
```

Flags:
- `--token`: Optional explicit GitHub personal access token; prefer `OCTOSTATE_GITHUB_TOKEN` for PAT authentication
- `--app-id`: GitHub App ID (required if using GitHub App authentication)
- `--installation-id`: GitHub App installation ID (required if using GitHub App authentication)
- `--app-key-path`: Path to the GitHub App's private key file (required if using GitHub App authentication)
- `--org` (required): GitHub organization name
- `--name` (required): Repository name
- `--topics` (required): Comma-separated list of topics to add
- `--to-config` (optional): Apply the topic proposal to an existing local organization config
- `--dry-run` (optional): Preview topic additions without updating the repository

### `octostate topic list`

```bash
octostate topic list --app-id <app-id> --installation-id <installation-id> --app-key-path <path-to-app-key> --org <org> --name <repo-name>
```

Flags:
- `--token`: Optional explicit GitHub personal access token; prefer `OCTOSTATE_GITHUB_TOKEN` for PAT authentication
- `--app-id`: GitHub App ID (required if using GitHub App authentication)
- `--installation-id`: GitHub App installation ID (required if using GitHub App authentication)
- `--app-key-path`: Path to the GitHub App's private key file (required if using GitHub App authentication)
- `--org` (required): GitHub organization name
- `--name` (required): Repository name

### `octostate topic replace`

```bash
octostate topic replace --app-id <app-id> --installation-id <installation-id> --app-key-path <path-to-app-key> --org <org> --name <repo-name> --topics <t1,t2> [--to-config <organization.yaml> | --dry-run]
```

Flags:
- `--token`: Optional explicit GitHub personal access token; prefer `OCTOSTATE_GITHUB_TOKEN` for PAT authentication
- `--app-id`: GitHub App ID (required if using GitHub App authentication)
- `--installation-id`: GitHub App installation ID (required if using GitHub App authentication)
- `--app-key-path`: Path to the GitHub App's private key file (required if using GitHub App authentication)
- `--org` (required): GitHub organization name
- `--name` (required): Repository name
- `--topics` (required): Comma-separated list of topics to set
- `--to-config` (optional): Apply the topic replacement to an existing local organization config
- `--dry-run` (optional): Preview topic replacement without updating the repository

## Team

### `octostate team create`

```bash
octostate team create --app-id <app-id> --installation-id <installation-id> --app-key-path <path-to-app-key> --org <org> --name <team-name> [--desc <description>] [--secret true|false] [--parent <parent-team-slug>] [--to-config <organization.yaml> | --dry-run]
```

Flags:
- `--token`: Optional explicit GitHub personal access token; prefer `OCTOSTATE_GITHUB_TOKEN` for PAT authentication
- `--app-id`: GitHub App ID (required if using GitHub App authentication)
- `--installation-id`: GitHub App installation ID (required if using GitHub App authentication)
- `--app-key-path`: Path to the GitHub App's private key file (required if using GitHub App authentication)
- `--org` (required): GitHub organization name
- `--name` (required): Team name
- `--desc` (optional): Team description
- `--secret` (optional): Create a secret team (default is false)
- `--parent` (optional): Parent team slug (if creating a child team); the parent must already exist in desired state when using `--to-config`
- `--to-config` (optional): Add the team proposal to an existing local organization config instead of creating the team in GitHub; the slug is derived from the normalized team name and must not collide with an existing team
- `--dry-run` (optional): Preview team creation without creating the team

### `octostate team edit`

```bash
octostate team edit --app-id <app-id> --installation-id <installation-id> --app-key-path <path-to-app-key> --org <org> --slug <team-slug> [--name <new-team-name>] [--desc <description>] [--secret true|false] [--parent <parent-team-slug> | --clear-parent] [--to-config <organization.yaml> | --dry-run]
```

Flags:
- `--token`: Optional explicit GitHub personal access token; prefer `OCTOSTATE_GITHUB_TOKEN` for PAT authentication
- `--app-id`: GitHub App ID (required if using GitHub App authentication)
- `--installation-id`: GitHub App installation ID (required if using GitHub App authentication)
- `--app-key-path`: Path to the GitHub App's private key file (required if using GitHub App authentication)
- `--org` (required): GitHub organization name
- `--slug` (required): Team slug (URL-friendly name)
- `--name` (optional): New team name
- `--desc` (optional): New team description (pass an empty string to clear)
- `--secret` (optional): Set privacy to secret (`true`) or closed (`false`) when provided
- `--parent` (optional): Parent team slug to assign
- `--clear-parent` (optional): Remove the parent team relationship
- `--to-config` (optional): Apply the team edit proposal to an existing local organization config instead of GitHub; name edits that would change the normalized team slug are rejected, and a supplied parent must already exist in desired state
- `--dry-run` (optional): Preview team edits without updating the team

### `octostate team delete-by-slug`

```bash
# Proposal mode (no auth or --yes; cannot be combined with --dry-run)
octostate team delete-by-slug --org <org> --slug <team-slug> --to-config <organization.yaml>

# Live mode (GitHub auth required; --yes required)
octostate team delete-by-slug --app-id <app-id> --installation-id <installation-id> --app-key-path <path-to-app-key> --org <org> --slug <team-slug> --yes

# Dry-run mode (no auth or --yes; cannot be combined with --to-config)
octostate team delete-by-slug --org <org> --slug <team-slug> --dry-run
```

Flags:
- `--token`: Optional explicit GitHub personal access token; prefer `OCTOSTATE_GITHUB_TOKEN` for PAT authentication
- `--app-id`: GitHub App ID (required if using GitHub App authentication)
- `--installation-id`: GitHub App installation ID (required if using GitHub App authentication)
- `--app-key-path`: Path to the GitHub App's private key file (required if using GitHub App authentication)
- `--org` (required): GitHub organization name
- `--slug` (required): Team slug (URL-friendly name)
- `--yes` (optional): Required only for live deletion against GitHub
- `--dry-run` (optional): Preview team deletion without deleting the team; does not require auth or `--yes`; cannot be combined with `--to-config`
- `--to-config` (optional): Apply the team deletion proposal to an existing local organization config instead of GitHub; does not require auth or `--yes`; cannot be combined with `--dry-run`; the team must exist in desired state and child teams or invites that still reference the slug block deletion to preserve valid desired-state references

### `octostate team get-by-slug`

```bash
octostate team get-by-slug --app-id <app-id> --installation-id <installation-id> --app-key-path <path-to-app-key> --org <org> --slug <team-slug>
```

Flags:
- `--token`: Optional explicit GitHub personal access token; prefer `OCTOSTATE_GITHUB_TOKEN` for PAT authentication
- `--app-id`: GitHub App ID (required if using GitHub App authentication)
- `--installation-id`: GitHub App installation ID (required if using GitHub App authentication)
- `--app-key-path`: Path to the GitHub App's private key file (required if using GitHub App authentication)
- `--org` (required): GitHub organization name
- `--slug` (required): Team slug (URL-friendly name)

### `octostate team members list`

```bash
octostate team members list --app-id <app-id> --installation-id <installation-id> --app-key-path <path-to-app-key> --org <org> --slug <team-slug> [--role <all|member|maintainer>]
```

Flags:
- `--token`: Optional explicit GitHub personal access token; prefer `OCTOSTATE_GITHUB_TOKEN` for PAT authentication
- `--app-id`: GitHub App ID (required if using GitHub App authentication)
- `--installation-id`: GitHub App installation ID (required if using GitHub App authentication)
- `--app-key-path`: Path to the GitHub App's private key file (required if using GitHub App authentication)
- `--org` (required): GitHub organization name
- `--slug` (required): Team slug (URL-friendly name)
- `--role` (optional): Team member role filter (`all`, `member`, or `maintainer`; default is `all`)

`team members add` and `team members remove` emit the standard
`{status, message, data}` operation envelope in all three modes. Live and
proposal results use `status: "success"` and dry-run uses `status: "dry-run"`.
`data` always carries `organization`, `slug`, and `username`, plus `role` for
`add`. A successful live `add` additionally returns the GitHub membership
response under `data.membership`.

### `octostate team members add`

```bash
octostate team members add --app-id <app-id> --installation-id <installation-id> --app-key-path <path-to-app-key> --org <org> --slug <team-slug> --username <username> [--role <member|maintainer>] [--to-config <organization.yaml> | --dry-run]
```

Flags:
- `--token`: Optional explicit GitHub personal access token; prefer `OCTOSTATE_GITHUB_TOKEN` for PAT authentication
- `--app-id`: GitHub App ID (required if using GitHub App authentication)
- `--installation-id`: GitHub App installation ID (required if using GitHub App authentication)
- `--app-key-path`: Path to the GitHub App's private key file (required if using GitHub App authentication)
- `--org` (required): GitHub organization name
- `--slug` (required): Team slug (URL-friendly name)
- `--username` (required): GitHub username to add/update in the team
- `--role` (optional): Team membership role (`member` or `maintainer`; default is `member`); when updating an existing maintainer, omitting this flag changes that membership to `member`
- `--to-config` (optional): Apply the membership proposal to an existing local organization config instead of GitHub; the team must exist in desired state and the username must already be declared in top-level `members:`
- `--dry-run` (optional): Preview the membership change without calling GitHub

### `octostate team members remove`

```bash
octostate team members remove --app-id <app-id> --installation-id <installation-id> --app-key-path <path-to-app-key> --org <org> --slug <team-slug> --username <username> [--to-config <organization.yaml> | --dry-run]
```

Flags:
- `--token`: Optional explicit GitHub personal access token; prefer `OCTOSTATE_GITHUB_TOKEN` for PAT authentication
- `--app-id`: GitHub App ID (required if using GitHub App authentication)
- `--installation-id`: GitHub App installation ID (required if using GitHub App authentication)
- `--app-key-path`: Path to the GitHub App's private key file (required if using GitHub App authentication)
- `--org` (required): GitHub organization name
- `--slug` (required): Team slug (URL-friendly name)
- `--username` (required): GitHub username to remove from the team
- `--to-config` (optional): Remove the membership from an existing local organization config instead of GitHub; the top-level `members:` entry is preserved
- `--dry-run` (optional): Preview the membership removal without calling GitHub

### `octostate team repo permissions list`

```bash
octostate team repo permissions list --app-id <app-id> --installation-id <installation-id> --app-key-path <path-to-app-key> --org <org> --slug <team-slug>
```

Flags:
- `--token`: Optional explicit GitHub personal access token; prefer `OCTOSTATE_GITHUB_TOKEN` for PAT authentication
- `--app-id`: GitHub App ID (required if using GitHub App authentication)
- `--installation-id`: GitHub App installation ID (required if using GitHub App authentication)
- `--app-key-path`: Path to the GitHub App's private key file (required if using GitHub App authentication)
- `--org` (required): GitHub organization name
- `--slug` (required): Team slug (URL-friendly name)

### `octostate team repo permissions add`

```bash
octostate team repo permissions add --app-id <app-id> --installation-id <installation-id> --app-key-path <path-to-app-key> --org <org> --slug <team-slug> --repo <repo-name> [--repo-org <repo-org>] [--permission <pull|push|admin|maintain|triage>] [--to-config <organization.yaml> | --dry-run]
```

Flags:
- `--token`: Optional explicit GitHub personal access token; prefer `OCTOSTATE_GITHUB_TOKEN` for PAT authentication
- `--app-id`: GitHub App ID (required if using GitHub App authentication)
- `--installation-id`: GitHub App installation ID (required if using GitHub App authentication)
- `--app-key-path`: Path to the GitHub App's private key file (required if using GitHub App authentication)
- `--org` (required): GitHub organization name
- `--slug` (required): Team slug (URL-friendly name)
- `--repo` (required): Repository name
- `--repo-org` (optional): Owner organization of the repository (defaults to `--org`); surrounding whitespace is ignored, case-only differences still count as the same organization, and a different organization is rejected before dry-run output, proposal changes, authentication, or GitHub calls
- `--permission` (optional): Permission to grant (`pull`, `push`, `admin`, `maintain`, `triage`; default is `pull`)
- `--to-config` (optional): Apply the permission proposal to an existing local organization config instead of GitHub; the team must exist in desired state and an existing entry for the repository is updated in place
- `--dry-run` (optional): Preview the permission change without calling GitHub

### `octostate team repo permissions remove`

```bash
octostate team repo permissions remove --app-id <app-id> --installation-id <installation-id> --app-key-path <path-to-app-key> --org <org> --slug <team-slug> --repo <repo-name> [--repo-org <repo-org>] [--to-config <organization.yaml> | --dry-run]
```

Flags:
- `--token`: Optional explicit GitHub personal access token; prefer `OCTOSTATE_GITHUB_TOKEN` for PAT authentication
- `--app-id`: GitHub App ID (required if using GitHub App authentication)
- `--installation-id`: GitHub App installation ID (required if using GitHub App authentication)
- `--app-key-path`: Path to the GitHub App's private key file (required if using GitHub App authentication)
- `--org` (required): GitHub organization name
- `--slug` (required): Team slug (URL-friendly name)
- `--repo` (required): Repository name
- `--repo-org` (optional): Owner organization of the repository (defaults to `--org`); surrounding whitespace is ignored, case-only differences still count as the same organization, and a different organization is rejected before dry-run output, proposal changes, authentication, or GitHub calls
- `--to-config` (optional): Remove the permission entry from an existing local organization config instead of GitHub; an entry that does not exist is a no-op
- `--dry-run` (optional): Preview the permission removal without calling GitHub

## User

### `octostate user get-by-id`

```bash
octostate user get-by-id --app-id <app-id> --installation-id <installation-id> --app-key-path <path-to-app-key> --id <user-id>
```

Flags:
- `--token`: Optional explicit GitHub personal access token; prefer `OCTOSTATE_GITHUB_TOKEN` for PAT authentication
- `--app-id`: GitHub App ID (required if using GitHub App authentication)
- `--installation-id`: GitHub App installation ID (required if using GitHub App authentication)
- `--app-key-path`: Path to the GitHub App's private key file (required if using GitHub App authentication)
- `--id` (required): User ID

### `octostate user get-by-username`

```bash
octostate user get-by-username --app-id <app-id> --installation-id <installation-id> --app-key-path <path-to-app-key> --username <username>
```

Flags:
- `--token`: Optional explicit GitHub personal access token; prefer `OCTOSTATE_GITHUB_TOKEN` for PAT authentication
- `--app-id`: GitHub App ID (required if using GitHub App authentication)
- `--installation-id`: GitHub App installation ID (required if using GitHub App authentication)
- `--app-key-path`: Path to the GitHub App's private key file (required if using GitHub App authentication)
- `--username` (required): GitHub username
