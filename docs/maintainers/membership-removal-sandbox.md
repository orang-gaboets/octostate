# Membership removal sandbox

This document is the non-secret fixture manifest and runbook for the
isolated membership-removal environment in
[#407](https://github.com/orang-gaboets/octostate/issues/407).
It records agreed facts, open checks, and procedures. It does not authorize
a membership removal, a feature change, or a release.

Live destructive tests stay under
[#352](https://github.com/orang-gaboets/octostate/issues/352).
The `octostate-test` sandbox in
[live-integration-sandbox.md](live-integration-sandbox.md) is a different
organization. Do not reuse its App, installation, fixture, or credentials
for this work.

This file is not an Octostate desired-state configuration. No Octostate
code reads it.

## Boundary

Use only the organization `octostate-integration-sandbox`.

Do not target these organizations or repositories:

- production `orang-gaboets`.
- `octostate-test` and `octostate-test/octostate-fixture-repo`. See
  [#247](https://github.com/orang-gaboets/octostate/issues/247).
- `orang-gaboets-test` and `orang-gaboets-test/octostate-control-test`.

Paid GitHub Enterprise Cloud, Enterprise Managed Users, and GitHub
Enterprise Server are deferred. A fine-grained personal access token is
unsupported. Do not add a paid plan or a trial to this organization.

#407 performs no membership removal, including an expected-failure
DELETE. A live destructive test needs the offline safety gate and a
separate target-specific authorization under #352. Name the organization
ID, team ID, user ID, expected effect, window, and recovery plan in that
authorization.

## Ownership

| Role | Login | Numeric ID |
| --- | --- | --- |
| Primary owner | `FerdiHS` | `92571864` |
| Backup owner | `hansenidden18` | `62301187` |

The organization has exactly these two owners. An App, a bot, or a test
identity must not hold the owner role.

An owner-side read on 2026-12-09 recorded the Free plan, organization ID
`364924275`, these owner IDs, and no pending invitations. See the
[owner-side baseline](https://github.com/orang-gaboets/octostate/issues/352#issuecomment-7554352001).
That read is an administrative baseline. It is not execution-token
evidence.

## Fixture manifest

An unknown ID stays `TODO`. Do not invent an ID. Replace a `TODO` only
with a numeric ID you read from GitHub.

Pin numeric user IDs only. Do not write the login or the name of a
private person. The owner logins in the ownership table are the public
maintainer accounts. They are not removal targets.

Record consent for the removal target privately with the provisioning
maintainer. That consent covers addition to and removal from the two App
teams during an authorized window, including restoration. It also states
that no credential of the participant is used. Consent remains private
and pending confirmation. Do not copy the consent record into this
repository, an issue, or a pull request.

### Organization

| Field | Value |
| --- | --- |
| Login | `octostate-integration-sandbox` |
| Numeric ID | `364924275` |
| Plan | GitHub Free |

### Repositories

Both repositories are private and empty. A read-only pass on 2026-12-08
confirmed that.

| Name | Role | Numeric ID |
| --- | --- | --- |
| `fixture-selected` | Selected by `octostate-test-selected` | `1483782143` |
| `fixture-excluded` | Excluded from that installation | `1483782546` |

Public-fixture testing is deferred. Keep both repositories private.

### Teams

The teams are standalone. Team privacy is secret. No team has a parent.
No team has a child.

| Slug | Credential cohort | Team ID | Control member user ID |
| --- | --- | --- | --- |
| `fixture-app-all` | `octostate-test-all` | `21011467` | `92571864` |
| `fixture-app-selected` | `octostate-test-selected` | `21011477` | `92571864` |
| `fixture-classic-pat` | Classic PAT, deferred | `21011479` | deferred |

The removal-target user ID is `156521721`.

That ID is an active ordinary organization member. On 2026-12-09 it was
an active member of `fixture-app-all` and `fixture-app-selected`. The
classic PAT team returned only `92571864`. Leave that team unchanged.
Do not write a login or a name for `156521721`.

`92571864` is the protected retained control for both App cohorts. Never
use `92571864` as a removal target. That ID was an active maintainer of
both App teams. Owner ID `62301187` was absent from the team lists.
Targeted reads for that ID in the App teams returned 404.

Explicit raw `inherited: false`, or verified GraphQL `IMMEDIATE`
evidence, remains outstanding. Do not treat the active-member result as
that evidence.

When consent is withdrawn, remove that person from the organization and
replace the pinned user ID. The manifest edit is the only repository
record. Do not write the login or the name. That exit is not a
membership-removal test.

Organization-membership removal is otherwise out of scope. The only
removal in scope is a team-membership removal of `156521721` from the
two App teams. That removal still needs separate authorization under
#352. `fixture-classic-pat` stays unchanged.

### Apps

Both installations are present per owner UI inspection on 2026-12-09.
That inspection is not execution-token evidence.

| App | Repository selection | App ID | Installation ID |
| --- | --- | --- | --- |
| `octostate-test-all` | All | `6061540` | `189197055` |
| `octostate-test-selected` | `fixture-selected` only | `6061550` | `189197145` |

Both installations have organization Members read and write, and
repository Metadata read. Record Metadata read as an observed
configuration deviation. Necessity has not been established. No
permission expansion is authorized.

## ID allowlist

The allowlist is the numeric IDs in the fixture manifest. Those IDs are
pinned. The classic PAT actor has no ID. That cohort is deferred. Add an
ID only by editing this manifest.

Do not put a token, a private key, a client secret, a private-person
login, or a consent note in the manifest.

## Credential cohorts

Three cohorts are independent. Run one at a time. See
[Serial execution](#serial-execution).

### All-repositories App

Use an installation token for `octostate-test-all` after that App is
installed. The token is not generated yet.

### Selected-repositories App

Use an installation token for `octostate-test-selected` after that App
is installed. The token is not generated yet. The installation excludes
`fixture-excluded`.

### Classic PAT

The classic PAT cohort is deferred. Leave the actor ID, the control ID,
and the membership role unresolved. Those gaps do not block the two App
cohorts. Do not generate this token under #407.

Unblock the cohort only with a dedicated identity. That identity has no
access to production `orang-gaboets` and no membership in any other
organization. Pin the actor's numeric user ID before any PAT check. The
role is team maintainer of `fixture-classic-pat` only. The token is a
classic personal access token with exactly the `write:org` scope. The
token expires in 30 days or fewer. When the cohort is unblocked, read
the `X-OAuth-Scopes` response header and require the value `write:org`.

Do not substitute a personal owner token. Do not use `FerdiHS` or
`hansenidden18` for this cohort. An owner produces owner-level results.
A classic token is not limited to this organization. Do not widen the
scope to `admin:org` or `repo` when the minimum scope is insufficient.
Record the gap on #352 instead.

This identity must not be an owner. It must not maintain `fixture-app-all`
or `fixture-app-selected`.

## Credential storage

Store App private keys and tokens only in a maintainer-controlled
operating-system credential store.

Do not put a secret in a repository file, an issue comment, a pull
request, a log, a report, a shell history entry, or a command argument.

### Rotation

1. Create the replacement key or token in GitHub.
2. Store the replacement in the credential store.
3. Confirm the replacement with a read-only check.
4. Revoke the previous key or token in GitHub.
5. Delete the previous value from the credential store.
6. Record the cohort and the date. Do not record the secret.

### Revocation

1. Revoke the key or token in GitHub.
2. Delete the value from the credential store.
3. Record the cohort, the date, and the reason. Do not record the secret.

The backup owner revokes the credential when the primary owner cannot.

### Recovery

1. Treat a missing secret as gone. Do not search logs, shell history, or
   reports for the old value.
2. When a secret may have leaked, revoke it before you create a
   replacement.
3. Create a new key or token, then follow the rotation steps.
4. Repeat the remaining credential checks for that cohort.

## Serial execution

One maintainer runs one credential cohort at a time.

1. Finish the cohort, or stop it.
2. Return the fixtures to the pinned baseline.
3. Record the redacted result.
4. Start another cohort only after that reset.

The two App cohorts have no required order relative to each other. Do
not run them in parallel. Do not start the classic PAT cohort while it
is deferred. Do not run a cohort while a reset is unfinished.

#407 adds no Actions workflow for this environment.

## Fixture reset

#407 does not remove a membership, so do not run this reset as a #407
test. Use it after an authorized removal under #352, or when a read
shows drift from the pinned baseline.

Do not reset or clean up automatically after an uncertain write. Stop.
Investigate. Obtain explicit recovery authorization before you restore
anything. Restore only the exact pinned removal target, and only after
the result is confirmed. Recheck consent before that restoration. When
consent is withdrawn, invalidate the cohort. Do not restore that
membership.

The pinned baseline, after the membership IDs are filled in, is:

- Keep `fixture-selected` and `fixture-excluded` empty and private.
- Keep the three teams secret, with no parent and no child.
- Keep user ID `156521721` as an active member of the two App teams.
- Keep user ID `92571864` as the retained control on both App teams.
- Leave `fixture-classic-pat` unchanged.
- Keep the owners exactly `FerdiHS` and `hansenidden18`.
- Keep the removal target as an ordinary organization member.

Reset the fixtures in this order:

1. Stop. Do not start another cohort.
2. Read the live owners, repositories, and team memberships.
3. When the prior result is confirmed and consent still stands, re-add
   the pinned removal-target user ID as a direct member where the
   baseline requires that membership.
4. Confirm each control-member user ID is still on its team.
5. When consent still stands, confirm the removal target's organization
   membership is unchanged.
6. Confirm team privacy, parent, and children still match this manifest.
7. When the live state does not match, stop. Add a row under
   [Deviations and blocked decisions](#deviations-and-blocked-decisions).

Do not delete a repository, change visibility, or invite a new person
during a reset.

## Setup order

Use this order:

1. Confirm the owners and the removal target's consent.
2. Pin the organization ID and verify the Free plan.
3. Install both Apps. Verify repository selection and permissions.
4. Populate the fixtures and pin the numeric IDs.
5. Generate credentials into the credential store.
6. Complete the remaining owner-side credential checks and link the
   redacted evidence to #352.

| Step | State |
| --- | --- |
| Owners | Pinned. Primary `92571864`. Backup `62301187`. |
| Consent | Private, and pending confirmation. |
| Organization ID and plan | Pinned. ID `364924275`, GitHub Free. |
| App installation | Present per owner UI. Execution-token binding is still open. |
| Fixture population and IDs | Pinned. Directness evidence is still outstanding. Public-fixture testing is deferred. |
| Credentials | App execution tokens are not yet verified. The classic PAT cohort stays deferred. |
| Read-only readiness evidence | Partial. The owner baseline is on #352. Execution-token evidence is open. |

## Remaining owner-side credential checks

Run this once for the two App cohorts. Do one cohort at a time, App-all
then App-selected. This pass is read-only. It is not a go decision and
it does not authorize a membership write, including an expected-failure
DELETE.

Keep credentials in the credential store. Do not pass a secret on the
command line. Do not print a JWT or a token. Do not use a fallback
credential. Do not expand permissions. Fail closed when a result is
missing, conflicting, or expired.

| Cohort | App ID | Installation ID | Repository selection |
| --- | --- | --- | --- |
| App-all | `6061540` | `189197055` | all. Include `1483782143` and `1483782546`. |
| App-selected | `6061550` | `189197145` | selected. Include `1483782143`. Exclude `1483782546`. |

### Either owner, without the App key

These checks do not need Ferdi's private key or the consent record.

1. Read the organization, both repositories, and both App teams with
   your own owner login.
2. Expect the pinned IDs, private empty repositories, secret team
   privacy, a null parent, and no children.
3. Record the date, the operator, and the observed IDs. Stop on a
   mismatch. Do not repair it.

This read does not prove installation binding, token permissions,
directness, or secret-team eligibility.

### App key holder

These checks need the App private key from Ferdi's credential store.
Repeat them for each row in the table above. Send
`X-GitHub-Api-Version: 2022-11-28` on every read.

1. Build an App JWT from that private key.
2. `GET /orgs/octostate-integration-sandbox/installation` with the JWT.
   Expect `id`, `app_id`, and `account.id` to match the row and
   `364924275`. Expect `suspended` false and `repository_selection` to
   match the row. Stop on any other result. Do not mint a token after a
   mismatch.
3. Mint one installation token for that installation. Do not refresh it
   during the pass. Expect members write and metadata read, and no other
   permission. Expect `expires_at` to cover the whole pass. Stop if a
   permission is missing or extra, or if the runway is too short. Do not
   mint a replacement in this pass.
4. `GET /installation/repositories` with that same token. Expect the
   repository IDs in the row, including an exclusion where the row names
   one. Stop on any other set.
5. With that same token, list the members of team `21011467` for App-all
   or team `21011477` for App-selected. Then read the membership for user
   `156521721`. Resolve the login only in the private session, and do
   not record it. Expect role `member`, state `active`, and raw
   `inherited` false. Expect a null parent, no children, and privacy
   `secret`. Expect `92571864` still present. Stop if `inherited` is
   missing, null, or true, if a page is incomplete, or if the control is
   absent.
6. Record privacy `secret` and leave secret-team eligibility unresolved.
   The offline harness rejects secret teams. A successful read does not
   make a secret team eligible for a write.

### Consent

The provisioning maintainer confirms, in private, that consent covers
removal and restoration in an authorized window and that no participant
credential is used. Do not copy that confirmation into the repository,
the log, or #352. The App-key reads do not require it. Any later write
does.

### Evidence

Post only these fields on #352: date, operator, cohort, App ID,
installation ID, account ID, `repository_selection`, permission names,
`expires_at`, repository IDs, team ID, user ID `156521721`, role, raw
`inherited`, parent, child count, privacy, and the sentence
`no membership removal performed`.

### Offline gate

[#414](https://github.com/orang-gaboets/octostate/pull/414) is merged.
It does not complete
[#408](https://github.com/orang-gaboets/octostate/issues/408). From a
checkout of `main` that contains that merge, run:

```bash
go run ./cmd/team-membership-harness \
  --manifest testdata/team-membership-harness/v1/manifest.json
```

Expect exit 0. The command does not contact GitHub. Its synthetic
manifest is not this sandbox. An offline pass does not clear the
secret-team conflict above and does not authorize a live write.

A later DELETE still needs a separate target-specific authorization
under #352. This checklist does not include one.

## Deviations and blocked decisions

Add a row when a setup fact changes or a decision stays blocked. Do not
put a secret or a private-person login in the row.

| Date | Item | Record |
| --- | --- | --- |
| 2026-12-09 | Offline safety gate | #414 is merged. It does not complete #408. |
| 2026-12-09 | Classic PAT gaps | Actor ID, control ID, and membership role stay unresolved. They do not block the two App cohorts. |
| 2026-12-09 | Owner-side baseline | Administrative read only. Metadata read is an observed deviation. Necessity has not been established. No permission expansion. `92571864` is the protected retained control for both App cohorts. Directness evidence remains outstanding. See the [owner-side baseline](https://github.com/orang-gaboets/octostate/issues/352#issuecomment-7554352001). |
| 2026-12-09 | Classic PAT cohort | Deferred. Leave `fixture-classic-pat` unchanged. |
| 2026-12-09 | Public fixture | Deferred. Keep both repositories private. |
| 2026-12-08 | Partial readiness read | Repo IDs and repo access verified. See the [partial readiness comment](https://github.com/orang-gaboets/octostate/issues/352#issuecomment-7535964342). |
| 2026-12-05 | Classic PAT cohort | Deferred. Record the deferral on #352. |
| 2026-12-03 | Paid Enterprise, Enterprise Managed Users, and GitHub Enterprise Server | Deferred. |
| 2026-12-03 | Fine-grained personal access token | Unsupported. |
| 2026-12-03 | Membership removal under #407 | Not authorized. |
