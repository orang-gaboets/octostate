# Releases

This repository uses [`release-please`](https://github.com/googleapis/release-please)
and the [`release-please-action`](https://github.com/googleapis/release-please-action)
to automate release PRs, changelog updates, Git tags, and GitHub Releases from
Conventional Commits on `main`.

Version updates for this project are performed by `release-please`,
preferably using a GitHub App installation token rather than a
user-owned personal access token. If app credentials are not configured,
the workflow falls back to `GITHUB_TOKEN`. Release configuration and version
state are tracked in:
- `release-please-config.json`
- `.release-please-manifest.json`

## Release Workflow Guidelines

- Use Conventional Commit subjects on the commits that land on `main`
- If you use squash merge, put the Conventional Commit prefix in the PR title
- `fix:` produces a patch release, `feat:` produces a minor release, and `!` or `BREAKING CHANGE:` produces a major release
- The workflow prefers a GitHub App installation token created with [`actions/create-github-app-token`](https://github.com/actions/create-github-app-token)
- If the app credentials are not configured, the workflow falls back to `GITHUB_TOKEN`
- In repository settings, enable **Allow GitHub Actions to create and approve pull requests** so the workflow can open release PRs
- Do not manually re-bootstrap historical releases in normal operation; update the manifest or config intentionally if release state ever needs repair
- Do not keep `last-release-sha` configured after a good release PR has merged; it is a repair override, not normal steady-state configuration

With the manifest baseline in place, future releasable commits on `main` will
cause `release-please` to open or update a release PR automatically from the
current anchored version.

## CLI Release Artifacts

Release Please remains the source of truth for the release version and tag.
After an approved release PR merges, it creates the matching tag and a draft
GitHub Release with immediate tag creation. The same workflow checks out that
exact tag, verifies that it points to the release commit reported by
`release-please` or the explicitly supplied retry commit, builds the five
supported CLI targets, uploads the archives and `checksums.txt` to that draft,
verifies the final assets and SHA-256 entries, and only then publishes the
Release.

Before uploading, the workflow also generates and verifies build provenance:

- **Source binding:** after resolving the release, the job fails unless the
  release commit equals the workflow commit (`github.sha`). Provenance records
  the workflow commit as its source, so this keeps the attested source digest
  equal to the compiled commit.
- **Attestation:** `actions/attest` signs SLSA build provenance for the five
  archives. This needs `id-token: write` and `attestations: write`. GitHub
  grants these to the whole `release-please` job, not just that step.
- **Verification:** `.github/scripts/verify-release-provenance.sh` requires
  GitHub CLI v2.102.0 or later and exactly five archives. Each archive must
  verify against the signer identity
  `.github/workflows/release-please.yml@refs/heads/main`, source ref
  `refs/heads/main`, the release commit as source digest, and a GitHub-hosted
  runner.
- **Failure behavior:** any failure stops the job before upload and
  publication, and the draft Release stays unpublished. Workflow dispatch is
  accepted only from `main`.
- **Credentials:** the job runs in the `release` environment, which only `main`
  may deploy to and which holds the release App's private key. The dispatch
  check in the workflow is defense in depth; the environment's branch
  restriction is what keeps the key away from other branches. Releases stay
  automatic: the environment has no required reviewers.

Rollout of the environment: create `release` restricted to `main`, add the App
key to it, and merge the workflow change. Both consumers of the key, this
workflow and the release auto-merge workflow, run in `release`. Confirm one
release run and one release PR auto-merge, then delete the repository-level
copy of the key and revoke any superseded key. An environment secret takes
precedence over a repository secret with the same name, so the order avoids a
gap.

The custom archives are named:

```text
octostate_<version>_darwin_amd64.tar.gz
octostate_<version>_darwin_arm64.tar.gz
octostate_<version>_linux_amd64.tar.gz
octostate_<version>_linux_arm64.tar.gz
octostate_<version>_windows_amd64.zip
```

Each contains only the executable, `LICENSE`, `README.md`, and `CHANGELOG.md`;
GitHub's generated source archives are not changed. Re-running packaging may
replace assets only on the same verified release tag and cannot silently target
another release.

### Recovering a failed release run

A rerun keeps the original run's commit (`github.sha`) and inputs, and GitHub
allows reruns for 30 days after the original run. A new dispatch runs on the
current `main` commit. The source-binding check accepts only runs whose commit
is the release commit, so recovery depends on where the run failed and whether
`main` has moved:

| Situation | Recovery |
|---|---|
| Failed before Release Please created the draft Release | Rerun the original run. It resolves the release normally. |
| Failed after the draft exists, `main` still at the release commit | Rerun the original push run, or dispatch a retry from `main` with `release_tag` and `release_commit` (below). |
| A retry dispatch failed, release still a draft | Rerun that retry run. It keeps its inputs and commit. |
| Failed after the draft exists, `main` has advanced | Rerun the original push run within 30 days. A new retry dispatch still fails the source-binding check. |
| Original push run is older than 30 days | GitHub no longer allows the rerun. Needs a maintainer decision. |
| Release already published | Not recoverable by the workflow. Packaging requires exactly one matching draft and fails closed. |

Release Please marks the release PR as tagged once it creates the release, so
a later attempt of the original push run returns no new tag. Recovery then
runs only when all of these hold:

- the event is a `push` to `refs/heads/main`
- `github.run_attempt` is greater than 1
- Release Please created no release on this attempt
- `.release-please-manifest.json` at `github.sha` names version `X.Y.Z`
- exactly one release exists for tag `vX.Y.Z`
- that release is still a draft
- the tag peels to `github.sha`

The recovered tag then goes through the same source-binding guard, exact-tag
checkout, provenance, upload, and identity rechecks as a normal release.
Release packaging stays serialized: the workflow concurrency group does not
cancel an in-progress run. A later overlapping attempt may wait, but GitHub
can replace a pending run with a newer one. If a recovery run is displaced,
rerun it again within the supported recovery window.

A successful recovery packages and publishes the draft. These outcomes are
different:

- **No-op rerun:** a first attempt, a dispatch, or a rerun whose manifest tag
  has no matching release succeeds with `should_package=false` and builds
  nothing. A later `main` commit can share the published version in the
  manifest; if that published tag belongs to another commit, the rerun is
  also a no-op.
- **Failed recovery:** more than one matching release, a published match whose
  tag peels to this commit, a leftover draft whose tag peels elsewhere, a
  missing tag, a manifest or API error, or a draft or tag identity change
  detected during recovery exits non-zero. Failures before upload leave the
  existing draft assets untouched; failures during or after upload can leave
  a partially replaced draft. The workflow refuses to publish when a required
  check fails.

A delayed ordinary run whose Release Please result is older than its own
commit still fails the source-binding check. The workflow tests cover the
resolution, recovery, and guard steps; Release Please's own rerun behavior
still needs hosted confirmation.

To retry, set `release_tag` to the draft tag and `release_commit` to the commit
that tag resolves to; both are required so the workflow cannot package another
commit:

```bash
gh workflow run release-please.yml --ref main \
  -f release_tag=v1.2.3 \
  -f release_commit=<tagged-commit-sha>
```

To check the workflow's authenticated Git access without creating or changing a
release, dispatch it from `main` with `verify_git_auth=true` and leave both
retry inputs empty:

```bash
gh workflow run release-please.yml --ref main -f verify_git_auth=true
```

This mode skips Release Please and artifact packaging, then performs only a
read-only `git ls-remote` check for `refs/heads/main`. It cannot upload assets or
publish a release.

GitHub recommends staging all assets on the draft Release before publication;
see the [immutable releases guidance][github-immutable-releases]. As verified
on 2026-09-15 with the read-only API checks below, the organization policy is
`none` and Octostate's repository-level **Enable release immutability** setting
is enabled without organization enforcement. Recheck both endpoints before
release operations because the effective policy can change:

```bash
gh api orgs/orang-gaboets/settings/immutable-releases \
  --jq '.enforced_repositories'
# none

gh api repos/orang-gaboets/octostate/immutable-releases \
  --jq '{enabled,enforced_by_owner}'
# {"enabled":true,"enforced_by_owner":false}
```

For the setting workflow, see GitHub's [preventing release changes
guidance][github-prevent-release-changes]. Immutable-release enforcement
applies to future releases only: after publication, GitHub protects release
assets from modification or deletion and locks the associated tag while the
release exists; if the release is deleted, its former tag name cannot be
reused. Release notes remain editable. Existing release history, including
v1.2.0, remains unchanged.

After the next normal Release Please publication, read back the release state
before considering the immutability check complete:

```bash
RELEASE_TAG=v1.3.0 # replace with the published release tag
gh api "repos/orang-gaboets/octostate/releases/tags/${RELEASE_TAG}" --jq '.immutable'
```

Require `true`. This read-only check confirms that GitHub applied immutable
release protection without attempting destructive tag or asset mutations.

## Compatibility Notes for Releases

When a release includes a concrete upgrade adaptation for existing
configuration, scripts, or consuming integrations, keep the detailed guidance
in a versioned compatibility document under `docs/maintainers/`. For `v1.2.0`,
the canonical example is
[`v1.2.0-compatibility.md`](v1.2.0-compatibility.md).

Only create one of these documents when an upgrading user must change released
configuration, a released script, or a consuming integration. Ordinary bug
fixes, internal implementation changes, and other user-invisible adjustments do
not need compatibility notes.

`release-please` remains the source of truth for generated changelog content,
but its commit-subject summaries are not enough to carry migration guidance on
their own. The release PR and published GitHub Release for a qualifying release
must each include a direct pointer to the versioned compatibility document so
the detailed notes are reachable from both release surfaces.

Keep the generated changelog entry itself short. Do not move the detailed
compatibility prose into `CHANGELOG.md`, and do not restore a permanent
free-floating `Unreleased` section for hand-maintained migration text. The
versioned compatibility document is the canonical detailed home; release
surfaces should link to it rather than duplicate it.

The pointer is applied in two stages. Before the release PR merges, the release
tag does not exist. After the merge, `release-please` creates the tag and draft
Release; the final published Release body is updated and verified separately.

### Stage 1: the release PR, before merge

Before an authorized publisher or maintainer applies the configured release
approval label (default `release: ready`) or otherwise merges a qualifying
generated release PR, add the compatibility-document pointer to the generated
release PR body and read the PR body back to confirm it persisted. If
`release-please` regenerates the PR body, repeat this checkpoint after the final
update.

At this stage the pointer may use `blob/main`, because the release tag is not
created until the release PR merges:

```text
Compatibility and migration notes: https://github.com/orang-gaboets/octostate/blob/main/docs/maintainers/v<version>-compatibility.md
```

Before applying the release approval label, confirm that the versioned
compatibility document is present on `main` and that the stage 1 URL resolves.
Do not publish a qualifying release until the document is present, because the
resulting release tag must contain it. This check belongs here rather than only
after publication: if the compatibility document is absent from the release
commit, the resulting release tag will not contain it, and editing the Release
body afterwards cannot add it to the tagged tree.

### Stage 2: the published GitHub Release, after publication

After the release PR merges, `release-please` creates the tag and draft Release.
Once that Release is published, its pointer must use the release tag rather than
`main`. Read back the published Release body and confirm it contains **exactly
one** direct pointer to the same versioned compatibility document, addressed
through the release tag:

```text
Compatibility and migration notes: https://github.com/orang-gaboets/octostate/blob/v<version>/docs/maintainers/v<version>-compatibility.md
```

A `blob/main` link keeps tracking the branch, so a later edit silently changes
what a reader of an old release sees. A tag-qualified link no longer follows
later changes to `main`.

This convention is about addressing the release tag; it does not by itself make
that tag immutable. The repository-level GitHub immutable-release setting above
provides the separate platform-level protection for future releases.

For a worked example of the tagged form, the v1.2.0 document resolves at its own
tag:
<https://github.com/orang-gaboets/octostate/blob/v1.2.0/docs/maintainers/v1.2.0-compatibility.md>.
That is the shape to reproduce; it is not the pointer the v1.2.0 Release body
carries, for the reason given below.

[github-immutable-releases]: https://docs.github.com/en/code-security/concepts/supply-chain-security/immutable-releases
[github-prevent-release-changes]: https://docs.github.com/en/code-security/how-tos/secure-your-supply-chain/establish-provenance-and-integrity/prevent-release-changes

If the published Release body does not contain exactly one correct
tag-qualified pointer - for example the pointer is missing, duplicated, points
at the wrong tag or path, or still carries the `blob/main` form from stage 1 -
an authorized publisher must correct it and read the body back before the
post-publication checkpoint is complete. Corrections **modify only the
compatibility-pointer line(s)**; the generated release notes must remain
intact. Confirm that the tagged URL resolves before considering the
checkpoint done, since a tagged link to a document that was never committed on
that tag is worse than no link at all.

Those remote writes and read-backs happen on GitHub rather than in this
repository and must be performed separately from any documentation change.

The `v1.2.0` Release is a documented historical exception: it carries the
`blob/main` form because it published before this convention existed, and it is
deliberately left unchanged. The convention applies to qualifying releases from
`v1.2.1` onward.

The release-please GitHub App installation also needs these permissions for the
release approval workflow:

- `Contents: write` so the app bot can update repository contents through PR
  merge operations
- `Pull requests: write` so the app bot can merge release PRs
- `Issues: write` so the app bot can remove approval labels and leave PR
  comments
- `Checks: read` and `Commit statuses: read` so the app bot can wait for
  required release checks before merging
- `Members: read` so the app bot can verify the approver team
- Repository or organization Actions Client ID variable:
  `RELEASE_PLEASE_APP_CLIENT_ID`
- Secret in the `release` environment: `RELEASE_PLEASE_APP_PRIVATE_KEY`

Unlike the release-please workflow above, the release approval auto-merge
workflow requires this GitHub App token and fails closed if the token cannot be
created. Its job runs in the `release` environment without creating deployment
records. GitHub evaluates environment branch rules for `pull_request_target`
against the default branch, so the main-only restriction admits it.

For future release validation, use
[`release-readiness.md`](release-readiness.md). That guide explains that patch
releases usually need only lightweight validation, risky patch releases need
targeted validation, meaningful minor releases should use standard readiness,
and major releases should always use full readiness. The historical
[`v1.0.0-readiness.md`](v1.0.0-readiness.md) file is retained as evidence for
the first stable release.

## Go Toolchain Remediation Automation

Go toolchain vulnerability remediation is separate from the release-please
automation above. The authoritative workflow file is
`.github/workflows/go-toolchain-remediation.yml`.

Keep the trust boundary from #223 intact:

- `.github/workflows/govulncheck.yml` stays detection-only and read-only.
- `.github/workflows/go-toolchain-remediation.yml` is the only workflow that
  may create a remediation branch and draft PR.
- The remediation workflow does not run on `pull_request`; it runs only on its
  schedule and on `workflow_dispatch`, and the remediation job itself is gated
  to `refs/heads/main`.

The remediation workflow checks out `main`, fetches `origin/main`, and pins the
candidate run to the exact detached `origin/main` SHA before any write-capable
GitHub App token is created. Its default workflow permissions remain
`contents: read`, checkout disables persisted credentials, and the maintenance
App token requests only `contents: write` and `pull-requests: write`.

Actions configuration for this automation remains external and must be
maintained separately. The workflow declares the protected
`go-toolchain-remediation` environment with deployment record creation
disabled because the environment is used for credential scoping and access
control rather than application deployment. Configure the environment's branch
policy to allow `main` only, and scope access to repositories approved to run
this workflow:

- Organization Actions Client ID variable: `GO_TOOLCHAIN_REMEDIATION_APP_CLIENT_ID`
- Environment secret in `go-toolchain-remediation`:
  `GO_TOOLCHAIN_REMEDIATION_APP_PRIVATE_KEY`

After populating the environment secret, remove any old organization-level copy
of the private key. This repository documentation does not certify that the
environment, App installation, variable, or secret is currently configured, or
that any branch ruleset is configured a particular way. The required contract
is negative: do not add the maintenance App as a branch or ruleset bypass
actor. The workflow is designed to open a draft PR and then stop behind the
normal review process rather than bypass it.

The mutable boundary is intentionally narrow:

- write-capable token minting is pinned to immutable
  `actions/create-github-app-token@bcd2ba49218906704ab6c1aa796996da409d3eb1`
- vulnerability scanning is pinned to
  `golang.org/x/vuln/cmd/govulncheck@v1.5.0`
- the candidate diff must stay limited to `go.mod` and
  `docs/maintainers/development.md`

For an eligible finding set, the workflow creates branch
`ci/go-toolchain-X.Y.Z`, commits `ci: bump Go toolchain to X.Y.Z`, and
opens a draft PR with the same title against `main`. The PR body includes the
stable marker `<!-- octostate-go-toolchain-remediation:v1 -->` together with
current-version, target-version, and pinned-base markers. Duplicate detection
recognizes the stable marker or the deterministic branch prefix, while an exact
duplicate still requires the expected repository, `main` base, App bot, head,
and current/target metadata. The pinned-base marker is recorded for
audit/recovery context, not used as the duplicate-match predicate.

Duplicate handling and failure behavior are fail-closed:

- a matching open remediation PR exits cleanly without new mutation
- a different open recognized remediation PR blocks new automation and
  requires maintainer review
- an existing target branch, changed `origin/main`, classifier/schema mismatch,
  failed candidate validation, or GitHub API/authentication failure aborts the
  run without force-updating existing remediation work

Recovery is also maintainer-driven. If the remote remediation branch is created
but `gh pr create --draft` fails, inspect the branch first, confirm that no
matching PR already exists, then either create the draft PR manually with the
same marker comments or delete the orphan branch after confirming it has no
associated PR. Do not force-push, rewrite, or recycle an older remediation
branch or PR automatically.

Human review begins at the draft PR. The automation never approves its own PR,
marks it ready for review, enables auto-merge, merges it, deletes it, or
rewrites it after maintainers have started reviewing.

## Release PR Merge

This repository also uses `.github/workflows/automerge-release-please.yml` to
merge `release-please` PRs after an explicit approval label has been applied by
an authorized maintainer.

- The approval label is configured by the `RELEASE_READY_LABEL` Actions
  variable, which defaults to `release: ready`; references to `release: ready`
  below describe that current/default value
- Only active members of `@orang-gaboets/octostate-publishers` may apply the configured approval label to approve a release
- The workflow only targets same-repository PRs into `main`
- The workflow only targets release branches created by `release-please` (`release-please--branches--*`)
- The workflow verifies the PR author is the configured GitHub App bot
- The workflow verifies the label actor against the `octostate-publishers` team
- Unauthorized configured approval labels are removed automatically
- Unauthorized approval attempts leave a PR comment from the release-please app bot
- If `release-please` updates the PR head after approval, the stale configured approval label is removed and must be re-applied
- The workflow requires both the configured approval label and `autorelease: pending` before merging
- After the required release checks finish, the workflow fetches the live PR again and validates its open state, base, head repository and branch, draft state, bot author, exact event head SHA, and both required labels
- Only a successful final validation finalizes publisher approval for that exact head SHA; the workflow records `authorization_finalized=true` and `authorized_head_sha` as step outputs
- The merge step requires the finalization output and passes `authorized_head_sha` to `gh pr merge --match-head-commit`
- The final live read and merge API request are separate operations; they do not provide atomic label revocation
- Approval removed before finalization prevents merge. After successful finalization, removing the approval label is not guaranteed to revoke an in-flight merge: the existing workflow concurrency policy may cancel the run before the merge step, or an already-started merge may complete
- If a live read confirms `autorelease: pending` is absent while the approval label remains, the workflow invalidates the stale approval. A retry performs a new live-state validation. Missing labels or changed PR state prevent finalization; API/read failures fail closed and preserve the approval label when invalidity cannot be confirmed
- Apply the configured approval label additively; do not replace existing labels or remove Release Please lifecycle labels
- Release Please owns the normal transition from `autorelease: pending` to its post-publication lifecycle state
- The workflow waits for the `CI`, `CodeQL Security`, and `Go vulnerability monitoring` release checks to complete before merging; see [Code scanning and Code Quality](code-scanning.md) for the ownership and identity guide
- The workflow uses the configured GitHub App token to merge the release PR directly
- Human-authored PRs are intentionally ignored

The configured release approval label belongs to this repository's approval
gate. The `autorelease:*` labels belong to `release-please` and should not be
manually edited during normal release flow:

- `autorelease: pending`
- `autorelease: tagged`
- `autorelease: snapshot`
- `autorelease: published`
- `autorelease: triggered`

Only edit `autorelease:*` labels, close generated release PRs, or delete
`release-please--branches--*` branches during an intentional release-state
repair. In normal operation, release-please manages those labels and generated
PR branches itself.

If the approval label ever changes, set the repository Actions variable
`RELEASE_READY_LABEL` to the new label name so runtime checks and workflow
concurrency cancellation use the same configured value.

The configured GitHub App must be able to:

- bypass the `main` branch ruleset for pull requests
- read checks and commit statuses so it can wait for required release checks
- read organization members so it can verify the release approver team
- write contents and pull requests so it can merge release PRs
- write issues so it can remove approval labels and leave PR comments

Keep the release-please app in the `main-protection` ruleset bypass list before
relying on this workflow; otherwise the direct merge can still fail with
`REVIEW_REQUIRED`.

### Actions event policy

The release auto-merge workflow uses `pull_request_target` so its workflow
definition and checked-out helpers come from the trusted base repository while
it evaluates PR lifecycle events and uses the Release Please GitHub App. Keep
the workflow's trusted checkout, token scope, actor and repository checks,
approval and lifecycle checks, live-state revalidation, and exact-head-SHA
merge guard intact.

GitHub's default Actions event policy blocks `pull_request_target` for affected
public repositories that do not have an applicable explicit event policy.
Runs continue while the default is in evaluation mode; see GitHub's linked
guidance for the current enforcement schedule. Check the effective settings
for this repository rather than assuming the default applies or that another
policy overrides it. See GitHub's guidance on the
[`pull_request_target` default](https://docs.github.com/en/actions/reference/security/securely-using-pull_request_target).

`pull_request` is not a safe drop-in replacement for this privileged workflow:
GitHub runs the workflow definition from the PR merge commit. A PR could change
that definition and alter how the App credential is handled before the release
actor check, which currently occurs after token generation. A `workflow_run`
design could separate unprivileged PR work from a trusted privileged consumer,
but it would need to relay the label action and actor, PR identity, and head
SHA, then re-read and validate live PR state before any merge. The relay and
untrusted event data add a second workflow boundary and state-transfer logic.
GitHub also warns that artifacts from an earlier workflow may contain
untrusted data, so the privileged consumer could not treat a relayed artifact
as authoritative approval or execute its contents.
For this workflow, retaining `pull_request_target` with a narrow event policy
is the simpler design that preserves the current release checks. Reconsider
this decision if the workflow's trust or credential model changes.

Keep an **active** repository Actions workflow execution policy with both of
these conditions:

- Workflow path: `.github/workflows/automerge-release-please.yml`
- Allowed event: `pull_request_target`

The exception must cover this workflow path only. Do not allow
`pull_request_target` organization-wide. Actions policies can also apply at
organization and enterprise levels, so verify the effective policy at every
applicable level. The repository policy list can include inherited policies
with `has_parents=true`; see the [Actions policies REST API](https://docs.github.com/en/rest/actions/policies#list-repository-actions-policies).

To verify the policy, open **Repository Settings → Actions → Policies** and
confirm that the rule is active, targets the workflow path above, and allows
`pull_request_target`. Review any applicable organization or enterprise rules
as well. GitHub runs workflow execution policies in layers; a higher-level
policy can still restrict the event. Also confirm the workflow still uses the
trusted checkout and release gates described above.

If a run is blocked, GitHub reports that the event is not allowed for the
workflow path. Identify which applicable policy scope blocks the event and
have an admin for that scope correct it. Keep any exception scoped to this
repository and workflow path; if the restricting scope cannot support a narrow
exception, keep auto-merge blocked and reassess the event design. After the
change, verify the effective policy across all applicable scopes. Do not
remove the workflow's release checks or broaden the event allowance to recover
auto-merge. Let the next legitimate release PR event exercise the corrected
policy. A policy change does not create a new event for an existing PR. If a
release PR was blocked, first confirm the effective policy and inspect the live
PR to ensure it remains eligible and still has `autorelease: pending`. Then an
authorized publisher can remove and reapply the configured approval label to
trigger a fresh `labeled` event and rerun the gate. Leave `autorelease: pending`
in place.

When Policy Insights is available, review whether this workflow is reported as
affected by an event policy. If Insights is unavailable, record that
limitation, the repository visibility, the effective repository and inherited
policy settings, and the workflow trigger. Use GitHub's documented default
policy to explain the impact, and label that conclusion as an inference rather
than a Policy Insights result. See GitHub's guidance on
[`pull_request_target`](https://docs.github.com/en/actions/reference/security/securely-using-pull_request_target)
and [workflow execution protections](https://docs.github.com/en/actions/how-tos/administer/control-workflow-execution).

## Release Approval Recovery

If the configured release approval label is applied by someone who is not in
[@orang-gaboets/octostate-publishers](https://github.com/orgs/orang-gaboets/teams/octostate-publishers),
the workflow removes the label and fails before merge. It also leaves a PR
comment explaining why the approval was rejected and what an authorized
publisher should do next.

The workflow does not leave comments when removing stale approvals after
`release-please` updates the PR, to avoid noisy release PR timelines.

If the release-please app cannot verify team membership, confirm that the app
installation has `Members: read` and that the
[`octostate-publishers`](https://github.com/orgs/orang-gaboets/teams/octostate-publishers)
team exists. Configuration or GitHub API failures fail closed without removing
the configured approval label, so maintainers can retry after fixing the setup.

## Release State Repair

If a release PR merges but the expected tag or GitHub Release is missing, repair
the release state before merging another release PR:

- Confirm `CHANGELOG.md` and `.release-please-manifest.json` already contain the
  intended version
- Create the missing GitHub Release and tag at the merged release PR commit,
  using the matching changelog section as release notes
- Remove or update any temporary `last-release-sha` override so future
  release-please runs use the latest valid release baseline
- Remove stale release-please lifecycle labels such as `autorelease: pending`
  and `autorelease: triggered` from the stale generated release PR
- Close any generated release PR that was created from stale release state
- Delete the generated `release-please--branches--*` branch after closing the
  stale release PR
- Re-run the `Release Please` workflow manually and confirm it does not recreate
  the stale release PR
