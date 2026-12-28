# Control-Repo Integration

This repository is the GitOps **engine**. A separate admin or control
repository should own the organization-specific automation, review process,
and policy around that engine.

This page documents the engine-facing integration contract only: what a
control repo is expected to provide, what `octostate` reads and writes, and
when the main GitOps commands are intended to run.

## Boundary

`octostate` owns:
- the CLI
- the desired-state schema
- validation, planning, apply, snapshot, and offline diff behavior
- deterministic output contracts for plans, applies, and snapshots

A control repo should own:
- change intake and issue templates
- PR policy and approvals
- branch protection and merge strategy
- workflow orchestration and notifications
- organization-specific automation around when engine commands run

If detailed approval or branching workflow docs are needed, they should live in
that control repo rather than in this engine repository.

## Expected Inputs

The canonical desired-state input is:

```text
config/
  organization.yaml
```

The control repo should treat `config/organization.yaml` as the source of truth for
supported GitOps state such as:
- members
- invites
- repositories
- teams
- team memberships
- team repository permissions

For live commands, a control repo can independently supply the organization it
authorizes as `--expected-org`. Keep that value in trusted workflow configuration,
not in `organization.yaml` or a value read from that file. A mismatch fails
before Octostate authenticates or contacts GitHub. This assertion is opt-in so
existing integrations retain their previous behavior.

For review-to-apply binding, capture `desired_config_identity` from the
reviewed `config plan` output and carry it with the reviewed change through the
control repo's approval process. Pass that same value to post-merge
`config apply --expected-config-identity`. The caller owns how the identity is
stored and associated with approval; Octostate does not persist approvals or
review records. The identity covers desired configuration only; it does not
attest to Octostate's planner semantics. Pin compatible Octostate versions for
review and post-merge apply, and handle engine upgrades as reviewed integration
changes.

## Expected Outputs

The engine works with a state directory that can hold actual-state snapshots
and later derived artifacts:

```text
state/
  actual/
    snapshot.json
```

Current shipped behavior:
- `audit pull` writes `state/actual/snapshot.json`
- `audit diff` reads `state/actual/snapshot.json`
- `config plan` and `config apply --dry-run` print deterministic JSON to stdout
- `config plan` includes `desired_config_identity` for the validated effective desired configuration
- `config apply --check` prints a preflight JSON envelope to stdout
- `config apply` prints an apply result envelope to stdout, including the loaded desired configuration identity

A control repo may choose to persist additional plan, diff, or event artifacts,
but that storage policy belongs to the control repo, not this engine.

## Recommended PR Workflow

A typical control-repo PR workflow is:

1. `octostate config validate`
   - Run on every desired-state change
   - Fully offline
   - Catches schema and semantic issues before any live GitHub calls
2. `octostate config plan`
   - Run on PR creation or update
   - Uses live GitHub state
   - Produces deterministic executable/skipped actions and `desired_config_identity` for review
3. `octostate config apply --check`
   - Run after validation and planning, before human approval
   - Uses live GitHub state and read-only probes
   - Validates the supported apply path without mutating GitHub
   - May receive the identity from the same plan output with `--expected-config-identity`
4. Human review
   - Review the config diff, plan output, and check output
   - Approve or reject the PR using the control repo's normal policy
5. Merge to `main`
   - The merged config becomes desired state
   - The control repo carries forward the identity associated with the approved change
6. `octostate config apply`
   - Run after the PR is merged
   - Pass the carried value with `--expected-config-identity` so changed desired state is rejected before authentication or collection
   - Executes only supported create/update actions against live GitHub
   - Follow it with a fresh `config plan` to check convergence, as described in
     [Checking convergence after apply](#checking-convergence-after-apply)
7. `octostate audit pull`
   - Run when the control repo wants to refresh the stored actual-state snapshot
8. `octostate audit diff`
   - Run when the control repo wants offline drift detection against the stored snapshot

## Example CI Sequence

The examples below use `OCTOSTATE_GITHUB_TOKEN` for a token with the required
organization, repository, and team permissions. In CI, map the appropriate
short-lived PAT or GitHub App installation token into that environment variable
instead of passing the secret through a command-line flag. The source may be a
PAT stored as a secret rather than the default Actions `GITHUB_TOKEN`.

For pull requests that change `config/organization.yaml`, a control repo can run:

```bash
set -euo pipefail
export OCTOSTATE_GITHUB_TOKEN="<token>"
expected_org="<trusted-control-repo-organization>"
octostate config validate --config-dir ./config
plan_output="$(octostate config plan --config-dir ./config --expected-org "$expected_org")"
printf '%s\n' "$plan_output"
reviewed_config_identity="$(jq -er '.desired_config_identity' <<<"$plan_output")"
octostate config apply --config-dir ./config --expected-org "$expected_org" \
  --expected-config-identity "$reviewed_config_identity" --check
# Store reviewed_config_identity with this reviewed change using caller policy.
```

After the PR is approved and merged, a post-merge workflow can run:

```bash
expected_org="<trusted-control-repo-organization>"
reviewed_config_identity="<identity carried from the approved review>"
octostate config apply --config-dir ./config --expected-org "$expected_org" \
  --expected-config-identity "$reviewed_config_identity"
```

Apply reloads and verifies the current desired configuration, then collects
current GitHub state and builds a fresh plan. It does not require the control
repo to execute a saved plan, and it does not prevent GitHub state from changing
after collection. `config apply --check` remains best-effort, non-mutating
preflight rather than a transaction guarantee.

### Checking convergence after apply

A successful apply means every executed GitHub call returned without error.
Octostate does not read the results back. To check what GitHub now holds, run
a fresh live `config plan` with the same approved configuration after apply:

```bash
set -euo pipefail
plan_output="$(octostate config plan --config-dir ./config --expected-org "$expected_org")"
jq -e '.desired_config_identity == $id' --arg id "$reviewed_config_identity" \
  <<<"$plan_output" >/dev/null || exit 1
jq '{plan_summary, executable_actions, skipped_actions, unresolved_team_memberships}' \
  <<<"$plan_output"
```

The identity check stops the script on a mismatch even if the shell doesn't
run with `-e`. A failed `config plan` also stops it, and is not evidence of
convergence.

Read the result as follows:

- **Executable actions remaining** (`plan_summary.executable_actions`, listed
  in `executable_actions`) are supported desired-state differences observed by
  the fresh live plan. They may reflect unapplied changes, delayed visibility,
  pending operations, changed prerequisites or other writers. Their presence
  alone doesn't prove that the earlier apply failed.
- **Non-executable desired actions** (`plan_summary.non_executable_actions`,
  listed in `skipped_actions`) are creates or updates Octostate can't
  perform, such as a repository create whose template is unavailable. They
  stay until the config or the live prerequisites change.
- **Unresolved memberships** (`plan_summary.unresolved_memberships` count,
  `plan_summary.has_unresolved` boolean) are team memberships whose origin
  couldn't be determined. Inspect top-level `unresolved_team_memberships` for
  the individual entries. Octostate doesn't act on them.
- **Pending state:** an organization invitation stays pending until the user
  accepts it, and a team membership GitHub accepted as pending can be planned
  again until it becomes active.

Zero executable actions alone doesn't establish convergence: check the
non-executable and unresolved counts as well. Unsupported delete and remove
drift is reported in the same plan and is expected to remain. This check is a
read-only observation of the desired state Octostate manages, not an audit of
the whole organization and not a guarantee, since other writers can change the
organization at any time.

## Serializing Mutating Applies

Octostate does not coordinate concurrent invocations. Each live
`config apply` collects state once, plans in memory and then writes, so two
applies against the same organization can interleave. The result can be
failed writes, silent last-writer-wins, or a mix of both configs. Applying
the current approved config again reconciles supported create and update
drift, but delete and remove drift is skipped: a team, membership,
invitation, permission or repository that an older run created and the
current config omits is left in place and needs separately reviewed cleanup.
The caller should prevent the interleaving instead.

Run at most one mutating apply per target organization at a time:

- **Acquire coordination before collection,** and hold it through planning,
  execution and result handling. Acquiring it only around the writes leaves
  the plan built from stale state.
- **Key it on a stable target identity:** the GitHub host and the immutable
  organization ID where available. Don't key it on the token, the checkout or
  the workflow name, which can differ between runs against the same
  organization.
- **Keep read-only work outside it.** `config validate`, `config plan`,
  `config apply --check`, `audit pull` and `audit diff` don't need it.

In GitHub Actions, put every mutating apply job in the control repository in
one concurrency group with `cancel-in-progress: false`, so a running apply is
never cancelled partway through its writes. By default a group holds one
running and one pending run: a newer queued run replaces the older pending
one, and runs don't necessarily start in commit order. Concurrency alone
therefore doesn't guarantee that the newest approved config is applied last.

Once the run holds the group, confirm it is still applying the latest
approved desired state before calling apply. Keep `--expected-org` and
`--expected-config-identity` as well. If a newer approved change has
superseded the run, or its approval can't be established, skip or fail
without applying.

An illustrative post-merge job:

```yaml
jobs:
  apply:
    runs-on: ubuntu-latest
    concurrency:
      # One group per target organization: host and organization ID.
      group: octostate-apply-github.com-<organization-id>
      cancel-in-progress: false
    steps:
      - uses: actions/checkout@<pinned-sha>
        with:
          fetch-depth: 0
      - name: Skip superseded runs
        run: |
          git fetch origin main
          if [[ "$(git rev-parse origin/main)" != "$GITHUB_SHA" ]]; then
            echo "main has moved past $GITHUB_SHA; skipping superseded apply"
            exit 0
          fi
          echo "current=true" >> "$GITHUB_OUTPUT"
        id: freshness
      - name: Apply
        if: steps.freshness.outputs.current == 'true'
        env:
          OCTOSTATE_GITHUB_TOKEN: ${{ secrets.OCTOSTATE_GITHUB_TOKEN }}
        run: |
          octostate config apply --config-dir ./config \
            --expected-org "<trusted-control-repo-organization>" \
            --expected-config-identity "<identity carried from the approved review>"
```

The freshness check assumes every merge to `main` is an approved change and
triggers this job. Adapt it to how the control repository records approval.

Serialization and the freshness check are safety gates, not a delivery
guarantee. If the latest approved run fails, is cancelled or is displaced from
the queue, nothing applies that config automatically. Monitor apply runs and
re-run the latest approved one when needed.

Limits of this approach:

- A concurrency group covers one repository. Other control repositories,
  local CLI or Go API callers, administrators editing in the GitHub UI and
  other tools are outside it. Keep a single coordinated mutating path per
  organization.
- Changes made outside that path can still land between collection and a
  write. Apply plans from fresh observations and `config apply --check` runs
  a preflight, but neither is a transaction.
- A failed or interrupted apply can leave partial results. Review the result
  and run a fresh `config plan`. Applying the current approved config again
  reconciles supported create and update drift, but the plan reports
  delete and remove drift as non-executable and apply skips it. Extra
  memberships, invitations, permissions or resources then need separately
  reviewed cleanup.
- Nothing here gives transactional writes or organization-wide mutual
  exclusion.

## Optional Reusable Configuration-Review Workflow

Octostate publishes
`.github/workflows/config-review.yml` as optional convenience infrastructure
for the common pre-merge review sequence. It is a public integration contract,
not a replacement for the control repository's workflow policy.

The called workflow runs these steps in order:

1. `config validate`
2. `config plan`
3. `config apply --check`

It never runs live `config apply`, creates repository objects, or emits
workflow artifacts or custom outputs. The existing Octostate stdout, stderr,
and exit-code behavior remains visible in the individual workflow steps.

### Caller example

The caller chooses when the review runs and pins both the workflow
implementation and the CLI version:

```yaml
name: Configuration review

on:
  pull_request:
    paths:
      - config/**

jobs:
  config-review:
    uses: orang-gaboets/octostate/.github/workflows/config-review.yml@<reviewed-workflow-commit-with-expected-org>
    permissions:
      contents: read
    with:
      config_dir: ./config
      octostate_version: <reviewed-40-character-cli-commit-with-expected-org>
      bind_expected_org: true
      expected_org: ${{ vars.OCTOSTATE_EXPECTED_ORG }}
    secrets:
      octostate_token: ${{ secrets.OCTOSTATE_TOKEN }}
```

Replace the two revision placeholders with trusted, compatible pins before
using this example. Set `OCTOSTATE_EXPECTED_ORG` as a trusted organization or
repository configuration variable, independently of the desired-state file. An
unset variable supplies an empty string and causes the
live review steps to fail. The immutable commit reference selects the reusable
workflow file. The `octostate_version` input selects the CLI installed by that
workflow; the two pins are independent and must be kept at compatible, trusted
revisions. The input accepts only a full 40-character lowercase hexadecimal
commit SHA. Release tags, branches, abbreviated SHAs, and `latest` are rejected.
The caller must review and trust the selected commit; immutability identifies
the source and does not establish that its code is trustworthy.

The workflow fetches that commit from the fixed Octostate repository into a
fresh runner temporary directory, verifies the detached Git checkout, and
builds the CLI there with caller Go workspaces disabled. Before exposing the
binary through `PATH`, it checks that the binary's embedded Git revision
matches the input and that its source tree was unmodified. The verified SHA
and build metadata are printed as diagnostics. Fetch, build, or identity
verification failures stop the job before live review operations.
The selected CLI revision must build with Go `1.26.12`; the workflow sets
`GOTOOLCHAIN=local`, so an incompatible revision fails during installation
instead of downloading a newer toolchain automatically.

### Migrating existing workflow callers

This narrows the earlier tag-or-SHA input contract. When upgrading the workflow
pin, replace a tag-valued `octostate_version` with the full commit SHA of the
release you intend to use, review that commit, and pin it explicitly. Existing
full-SHA callers keep the same input shape. Callers pinned to an earlier
workflow commit retain that revision's contract until they upgrade.

The reusable workflow was introduced after v1.2.0 and has not yet appeared in a
published release. This migration also applies to consumers already using an
unreleased workflow commit. Workflow and CLI pins remain independent; choose
compatible revisions for both.

The selected CLI commit must support `OCTOSTATE_GITHUB_TOKEN` authentication,
introduced in commit `3aa4a21b4851d38c64eb9160b467e427aac5c2c2`. Older
revisions requiring `--token` are incompatible with the updated workflow.

### Contract and safety boundaries

- `config_dir` is optional and defaults to `./config`; it must contain the
  desired-state `organization.yaml` required by Octostate.
- `bind_expected_org` defaults to `false` for existing callers. Set it to
  `true` to forward `expected_org` to both live commands. The expected and
  configured organizations must be valid GitHub logins; empty, invalid, or
  mismatched values fail before GitHub authentication or collection. A nonempty
  `expected_org` without the binding switch fails instead of silently running
  unbound. The CLI revision selected by
  `octostate_version` must support `--expected-org` when binding is enabled.
- `octostate_token` remains the required caller secret. It is mapped to
  `OCTOSTATE_GITHUB_TOKEN` only in the live plan and preflight steps; it is
  absent during installation and offline validation and is never expanded into
  Octostate's command arguments. It may be a PAT or a pre-created GitHub App
  installation token; this workflow does not mint credentials or accept a
  private key.
- The caller-supplied token must have the organization, repository, team, and
  other read/preflight capabilities needed by the declared configuration.
- The caller must grant `contents: read` so the reusable workflow can check out
  the control repository. Reusable workflows cannot elevate a more restrictive
  `GITHUB_TOKEN` permission set supplied by the caller.
- The workflow's `contents: read` permission controls its automatic repository
  token and does not reduce or expand the separate caller-supplied token.
- Use a short-lived, least-privilege token. Environment authentication removes
  the token from process arguments, but a compromised runner can still read or
  use the credential. The workflow does not print it or persist it in artifacts
  or repository files.
- The caller owns triggers, trusted refs, fork-PR handling, approvals, branch
  protection, environments, notifications, and any later live apply. Do not
  check out an untrusted pull-request head while exposing
  `octostate_token` to the job.
- `config apply --check` is best-effort, non-mutating preflight. It is not a
  transactional dry run and does not guarantee that a later `config apply`
  will succeed.

Advanced consumers may continue invoking the CLI directly when they need
custom triggers, authentication handling, output persistence, approval policy,
or command sequences. This workflow is intentionally one common Octostate
automation pattern; it does not establish a reusable wrapper for every CLI
command or flag combination.

This reusable consumer workflow is limited to non-mutating configuration review
and is not a substitute for Octostate's maintainer-operated live-integration
testing.

## Optional Policy Enforcement

Octostate's own validation and safety gates stay authoritative. A caller that
also wants organization-specific rules, such as "no public repositories", can
enforce them on the exported config. Octostate ships no policy engine and no
rule catalog; the policy and its tooling are owned by the caller.

1. **Evaluate the exported config, not the raw YAML.** Run
   `octostate config export --config-dir ./config` during review and evaluate
   its `config` object. Values there are trimmed and validated exactly as plan
   and apply will use them.
2. **Take the policy from a trusted source.** Load the policy from a location a
   config proposal cannot modify or disable, such as the default branch of a
   separate repository or a pinned, reviewed revision. Policy files changed in
   the same PR must not be the ones that judge it. The enforcement workflow,
   policy evaluator, Octostate executable, and approval verification must also
   come from trusted, reviewed sources that the proposal cannot modify or
   bypass. Restrict privileged apply to that trusted workflow and fail closed if
   the policy result or approval evidence cannot be verified.
3. **Bind both identities to the approval.** Record the export's
   `desired_config_identity` and an identity of the policy you evaluated, such
   as its commit SHA or content digest, with the review result.
4. **Recheck before live apply.** Re-export, confirm that
   `desired_config_identity` and the policy identity still match the approved
   values, and re-evaluate the policy. Then pass the same identity to
   `config apply --expected-config-identity`. If either identity changed or
   cannot be verified, fail without applying and require a fresh approval.
5. **Serialize applies** per organization, as described in issue
   [#405](https://github.com/orang-gaboets/octostate/issues/405). Use a single
   coordinated mutating path keyed by the target's stable organization identity
   (host and immutable organization ID where applicable). Acquire coordination
   before live collection and planning and hold it through execution and result
   handling, without canceling an in-progress apply. In GitHub Actions, share
   one repository-scoped concurrency group across mutating apply workflows.
   This group does not coordinate other control repositories, local CLI or Go
   API callers, or manual administrators; do not assume global mutual exclusion.
   After acquiring the slot, verify against a trusted source that the run still
   targets the latest approved configuration. Skip or fail without applying if
   superseded or freshness cannot be verified. Perform the final checks in
   step 4 inside the slot before applying.

Limits:
- The export describes desired state only. Policies on planned changes, such as
  "no repository deletions in this plan", need plan output and are tracked in
  [#402](https://github.com/orang-gaboets/octostate/issues/402).
- Rechecking narrows but does not remove the window between the last check and
  the apply. Live state can still change in between, and the plan built at
  apply time reflects that live state.
- A policy is only as strong as the trust boundary around it. A caller that
  lets a proposal choose its own policy has no policy.

## Example Layout

A control repo could use a layout like this:

```text
config/
  organization.yaml
state/
  actual/
```

That layout is intentionally minimal. The engine does not require a particular
PR structure, notification model, or deployment workflow around those files.

## Engine Assumptions

When integrating this CLI into automation, it helps to assume:
- `config validate` and `config export` are fully offline
- `config plan`, `config apply`, `config apply --check`, and `audit pull` need GitHub authentication
- `audit diff` is offline once the snapshot exists
- plan, apply, and snapshot outputs are normalized for deterministic ordering
- `invites` are transitional desired state; long-term membership should move to stable membership declarations once invites are accepted
- `config apply --check` is a preflight, not a transactional GitHub dry-run; a later apply can still fail because of permission changes, organization policy, rate limits, live state changes after preflight, unsupported validation gaps, or GitHub server-side write validation

## Related Docs

- [GitOps Overview](./overview.md)
- [GitOps Architecture](./architecture.md)
- [Config Commands](../cli/config.md)
- [Audit Commands](../cli/audit.md)
