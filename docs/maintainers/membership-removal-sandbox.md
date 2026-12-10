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
that no credential of the participant is used. The provisioning
maintainer reports that this private prerequisite is handled. The
consent record is not published. Do not copy it into this repository,
an issue, or a pull request.

### Organization

| Field | Value |
| --- | --- |
| Login | `octostate-integration-sandbox` |
| Numeric ID | `364924275` |
| Plan | GitHub Free |

### Repositories

Both repositories are private. A read-only pass on 2026-12-08 confirmed
that they are empty. An owner read on 2026-12-10 reconfirmed that they
are private and not archived. That read did not repeat the empty check.

| Name | Role | Numeric ID |
| --- | --- | --- |
| `fixture-selected` | Selected by `octostate-test-selected` | `1483782143` |
| `fixture-excluded` | Excluded from that installation | `1483782546` |

Public-fixture testing is deferred. Keep both repositories private.

### Teams

The teams are standalone. `fixture-app-all` and `fixture-app-selected`
are visible. Their REST privacy is `closed`. `fixture-classic-pat`
stays secret. An owner read on 2026-12-10 reconfirmed `parent: null` for
the two App teams and for the classic PAT team. The empty child list is
the 2026-12-09 baseline. It was not a fresh child-list read on
2026-12-10.

| Slug | Credential cohort | Team ID | Control member user ID |
| --- | --- | --- | --- |
| `fixture-app-all` | `octostate-test-all` | `21011467` | `92571864` |
| `fixture-app-selected` | `octostate-test-selected` | `21011477` | `92571864` |
| `fixture-classic-pat` | Classic PAT, deferred | `21011479` | deferred |

The removal-target user ID is `156521721`.

An owner read on 2026-12-10 listed that ID as a member of
`fixture-app-all` and `fixture-app-selected`. The same read listed
`92571864` as maintainer of each App team. Do not infer directness from
those listings. The classic PAT team remains secret. Leave that team
unchanged. Do not write a login or a name for `156521721`.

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

Use an installation token for `octostate-test-all`. The provisioning
maintainer reports that this cohort's installation-token check was
completed before 2026-12-10. The sanitized App-JWT binding, permission,
selection, and expiry results were not reproduced in that update. Do
not treat the report as independent evidence.

### Selected-repositories App

Use an installation token for `octostate-test-selected`. The
provisioning maintainer reports that this cohort's installation-token
check was completed before 2026-12-10. The same limit on sanitized
evidence applies. The installation excludes `fixture-excluded`.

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
Investigate. Every restoration, including drift recovery and recovery
after a confirmed removal, needs its own target-specific authorization
under #352. Restore only the exact pinned removal target. When consent
is withdrawn, invalidate the cohort. Do not restore that membership.

The pinned baseline, after the membership IDs are filled in, is:

- Keep `fixture-selected` and `fixture-excluded` private.
- Keep `fixture-app-all` and `fixture-app-selected` visible, with REST
  privacy `closed`, and with `parent: null`.
- Keep `fixture-classic-pat` secret, with `parent: null`.
- Keep the 2026-12-09 result that the App teams have no children, unless
  a later child-list read replaces it.
- Keep user ID `156521721` as an active member of the two App teams.
- Keep user ID `92571864` as the retained control on both App teams.
- Leave `fixture-classic-pat` unchanged.
- Keep the owners exactly `FerdiHS` and `hansenidden18`.
- Keep the removal target as an ordinary organization member.

Reset the fixtures in this order:

1. Stop. Do not start another cohort.
2. Read the live owners, repositories, and team memberships.
3. Only after separate target-specific recovery authorization under
   #352, confirmation of the prior result, and renewed consent, re-add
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
6. Run tonight's App-cohort checklist and link the redacted evidence
   to #352.

| Step | State |
| --- | --- |
| Owners | Pinned. Primary `92571864`. Backup `62301187`. |
| Consent | Handled privately. The record is not published. |
| Organization ID and plan | Pinned. ID `364924275`, GitHub Free. |
| App installation | Present per owner UI. Token checks are maintainer-reported. Sanitized binding, permission, selection, and expiry were not reproduced on 2026-12-10. |
| Fixture population and IDs | Pinned. App teams are REST `closed`. Directness is not inferred from the member listing. Public-fixture testing is deferred. |
| Credentials | Maintainer reports prior App token checks. The classic PAT cohort stays deferred. |
| Read-only readiness evidence | 2026-12-10 owner read is on #352. It is administrative, not execution-token evidence. |

## Tonight's App-cohort checklist

Run App-all, then App-selected. This pass is read-only. It is not a go
decision and it does not authorize a membership write, including an
expected-failure DELETE. Do not pass a secret on the command line. Do
not print a JWT or a token. Do not create a new App, key, or PAT. Send
`X-GitHub-Api-Version: 2022-11-28` on every GitHub read.

A prior maintainer report says the App token checks were completed. That
report is not execution-token evidence. Reuse a sanitized record of
binding, permissions, selection, and expiry when one already exists.
When it does not, the steps below are the read that records it.

| Cohort | App ID | Installation ID | Team ID | Repository result |
| --- | --- | --- | --- | --- |
| App-all | `6061540` | `189197055` | `21011467` | Include `1483782143` and `1483782546`. |
| App-selected | `6061550` | `189197145` | `21011477` | Include `1483782143`. Exclude `1483782546`. |

1. Administrative baseline. Hansen can run this himself.
   Command: with your own owner login, read organization
   `364924275`, repositories `1483782143` and `1483782546`, and the two
   App team IDs in the table. Do not use the App key.
   Expect: the pinned IDs, private repositories, REST privacy `closed`,
   `parent: null`, user `156521721` as `member`, and user `92571864` as
   `maintainer`. `fixture-classic-pat` stays secret. The empty child
   list is the 2026-12-09 result, not this read.
   Record: date, operator, IDs, privacy, parent, and the two roles.
   Fail closed: stop on a mismatch. Do not repair it. This read is not
   execution-token evidence and it is not raw `inherited: false`.
2. Installation binding. This needs Ferdi's local credentials.
   Command: build an App JWT from the existing private key, then
   `GET /orgs/octostate-integration-sandbox/installation`.
   Expect: `id` and `app_id` match the row, `account.id` is
   `364924275`, `suspended` is false, and `repository_selection` is
   `all` or `selected` as the row says.
   Record: cohort, App ID, installation ID, account ID, `suspended`,
   and `repository_selection`.
   Fail closed: stop on any other result. Do not mint a token after a
   mismatch.
3. Execution-token permissions and expiry. This needs Ferdi's local
   credentials.
   Command: from that same JWT, create one short-lived installation
   token for the row's installation ID. Read its permission names and
   `expires_at`. Do not refresh it.
   Expect: members write, metadata read, and no other permission.
   `expires_at` covers the whole pass. Metadata read stays the recorded
   deviation.
   Record: cohort, permission names, and `expires_at`.
   Fail closed: stop if a permission is missing or extra, or if the
   runway is too short. Do not mint a replacement in this pass.
4. Repository scope. This needs Ferdi's local credentials.
   Command: `GET /installation/repositories` with that same token.
   Expect: the repository result in the row.
   Record: cohort and the repository IDs returned.
   Fail closed: stop when the set differs from the row.
5. Fresh #408 eligibility. This needs Ferdi's local credentials. It is
   not an additional live test under #407. Use the same installation
   token. Resolve each login only in the private session, and do not
   record it.
   Command, for the row's team ID:
   `GET /teams/{team_id}` for privacy and parent.
   `GET /teams/{team_id}/teams` for children. Follow every `Link` `next`
   page until that relation is absent.
   `GET /teams/{team_id}/memberships/{username}` twice, once for
   `156521721` and once for `92571864`.
   Expect: privacy `closed`, `parent` null, and zero children after the
   last page. For `156521721`, state `active`, role `member`, and raw
   `inherited: false` or GraphQL `IMMEDIATE`. For `92571864`, state
   `active` and role `maintainer`.
   Record: cohort, team ID, privacy, parent, child count, page count,
   both user IDs, both states, both roles, and the target directness
   value.
   Fail closed: stop when any of those fields is missing or mismatched,
   when a page is missing, or when `next` remains unread. Do not reuse
   the 2026-12-09 child list. Do not infer directness from a member
   listing.
6. Secret-team eligibility. Hansen can run the privacy read himself.
   The eligibility conclusion still needs the directness result from
   step 5.
   Command: read privacy for team `21011467` and team `21011477`.
   Expect: both are visible, with REST privacy `closed`. The
   secret-team configuration conflict is removed for these two teams.
   `fixture-classic-pat` stays secret and deferred.
   Record: both team IDs and both privacy values, plus the sentence
   that closed privacy does not establish live eligibility.
   Fail closed: stop if either App team is secret. Do not start a
   write.
7. Consent. This needs participant consent, confirmed in private by
   the provisioning maintainer.
   Command: none. Do not read or copy the consent record.
   Expect: the private prerequisite is already handled, and the record
   stays unpublished.
   Record: only that the confirmation was not copied.
   Fail closed: steps 1 through 6 do not require consent. Any later
   write does. Stop a write when consent is withdrawn.

### Three blocker groups

#407 provisioning. The sanitized App-JWT binding, token permissions,
repository selection, and expiry from the reported prior checks are not
in the 2026-12-10 update. Tonight's steps 2 through 4 record that gap
or close it. The empty child list remains the 2026-12-09 result. The
classic PAT actor ID, control ID, and role stay deferred and do not
block these two cohorts.

#408 offline gate. #408 stays open.
[#414](https://github.com/orang-gaboets/octostate/pull/414) is merged
and does not close #408. From a checkout of `main` that contains that
merge, run:

```bash
go run ./cmd/team-membership-harness \
  --manifest testdata/team-membership-harness/v1/manifest.json
```

Expect exit 0. The command does not contact GitHub. Its synthetic
manifest is not this sandbox. An offline pass does not establish live
eligibility.

Later DELETE work. A membership removal, and every restoration, needs
its own target-specific authorization under #352. Drift recovery is
included. This checklist does not perform either write.

## Deviations and blocked decisions

Add a row when a setup fact changes or a decision stays blocked. Do not
put a secret or a private-person login in the row.

| Date | Item | Record |
| --- | --- | --- |
| 2026-12-10 | App team privacy | `fixture-app-all` and `fixture-app-selected` are visible, REST privacy `closed`. `fixture-classic-pat` stays secret. The secret-team configuration conflict is removed for the two App fixtures. This does not establish live eligibility. See the [Dec 10 delta](https://github.com/orang-gaboets/octostate/issues/352#issuecomment-7588983461). |
| 2026-12-09 | Offline safety gate | #414 is merged. #408 stays open. |
| 2026-12-09 | Classic PAT gaps | Actor ID, control ID, and membership role stay unresolved. They do not block the two App cohorts. |
| 2026-12-09 | Owner-side baseline | Administrative read only. Metadata read is an observed deviation. Necessity has not been established. No permission expansion. `92571864` is the protected retained control for both App cohorts. Directness evidence remains outstanding. See the [owner-side baseline](https://github.com/orang-gaboets/octostate/issues/352#issuecomment-7554352001). |
| 2026-12-09 | Classic PAT cohort | Deferred. Leave `fixture-classic-pat` unchanged. |
| 2026-12-09 | Public fixture | Deferred. Keep both repositories private. |
| 2026-12-08 | Partial readiness read | Repo IDs and repo access verified. See the [partial readiness comment](https://github.com/orang-gaboets/octostate/issues/352#issuecomment-7535964342). |
| 2026-12-05 | Classic PAT cohort | Deferred. Record the deferral on #352. |
| 2026-12-03 | Paid Enterprise, Enterprise Managed Users, and GitHub Enterprise Server | Deferred. |
| 2026-12-03 | Fine-grained personal access token | Unsupported. |
| 2026-12-03 | Membership removal under #407 | Not authorized. |
