# Membership removal sandbox

This document is the non-secret fixture manifest and runbook for the
isolated membership-removal environment in
[#407](https://github.com/orang-gaboets/octostate/issues/407).
It records agreed facts, TODO pins, and procedures. It does not authorize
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

| Role | Login |
| --- | --- |
| Primary owner | `FerdiHS` |
| Backup owner | `hansenidden18` |

The organization has exactly these two owners. An App, a bot, or a test
identity must not hold the owner role.

A read-only check on 2026-12-05 recorded the Free plan, organization ID
`364924275`, and these two owners. See the
[2026-12-05 check](https://github.com/orang-gaboets/octostate/issues/407#issuecomment-7443281835).
Repeat the same checks during the readiness pass.

## Fixture manifest

An unknown ID stays `TODO`. Do not invent an ID. Replace a `TODO` only
with a numeric ID you read from GitHub.

Pin numeric user IDs only. Do not write the login or the name of a
private person. The owner logins in the ownership table are the public
maintainer accounts. They are not removal targets.

Record consent for the removal target privately with the provisioning
maintainer. That consent covers addition to and removal from the fixture
teams during an authorized window. It also states that no credential of
the participant is used. Do not copy the consent record into this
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

Public-fixture validation from #352 is unresolved. Do not add a public
repository until #352 records that decision. The decision is TODO.

### Teams

The teams are standalone. Team privacy is secret. No team has a parent.
No team has a child.

| Slug | Credential cohort | Team ID | Control member user ID |
| --- | --- | --- | --- |
| `fixture-app-all` | `octostate-test-all` | TODO | TODO |
| `fixture-app-selected` | `octostate-test-selected` | TODO | TODO |
| `fixture-classic-pat` | Classic PAT, deferred | TODO | TODO |

The removal-target user ID is TODO.

The removal target is one consenting ordinary organization member. That
person is not an owner and is not a team maintainer. That person is a
direct member of the fixture teams only. Each team keeps its own retained
control member. The control member is not the removal target.

When consent is withdrawn, remove that person from the organization and
replace the pinned user ID. The manifest edit is the only repository
record. Do not write the login or the name. That exit is not a
membership-removal test.

Organization-membership removal is otherwise out of scope. The only
removal in scope is a team-membership removal of the pinned user from
the fixture teams. That removal still needs separate authorization under
#352.

### Apps

The Apps are created. Installation is not done.

| App | Intended installation | App ID | Installation ID |
| --- | --- | --- | --- |
| `octostate-test-all` | All repositories | TODO | TODO |
| `octostate-test-selected` | Selected repositories | TODO | TODO |

Both Apps have organization Members read and write. No other explicit
permission is granted. Do not grant repository write.

Add repository Metadata read only when you cannot verify repository
selection without it. Record that grant under
[Deviations and blocked decisions](#deviations-and-blocked-decisions)
before the readiness pass.

`octostate-test-selected` includes `fixture-selected` and excludes
`fixture-excluded`. `octostate-test-all` covers every repository in this
organization.

## ID allowlist

The allowlist is the numeric IDs in the fixture manifest. Pinned values
are organization ID `364924275`, repository `1483782143`, and repository
`1483782546`. Every other ID is `TODO`. Add an ID only by editing that
manifest.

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

The classic PAT cohort is deferred. Record that deferral on #352. Do not
generate this token under #407.

Unblock the cohort only with a dedicated identity. That identity has no
access to production `orang-gaboets` and no membership in any other
organization. Pin the actor's numeric user ID before any PAT check. The
role is team maintainer of `fixture-classic-pat` only. The token is a
classic personal access token with exactly the `write:org` scope. The
token expires in 30 days or fewer. On the readiness pass, read the
`X-OAuth-Scopes` response header and require the value `write:org`.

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
4. Repeat the read-only readiness pass for that cohort.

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
- Keep the removal-target user ID as a direct member, role `member`, of
  each fixture team that is in use.
- Keep each control-member user ID on its own team.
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
6. Run the read-only readiness pass and link redacted evidence to #352.

| Step | State |
| --- | --- |
| Owners | Confirmed. Primary `FerdiHS`. Backup `hansenidden18`. |
| Consent | TODO. Private record with the provisioning maintainer. |
| Organization ID and plan | Pinned. ID `364924275`, GitHub Free. Repeat the check at readiness. |
| App installation | TODO. The Apps exist. The installations do not. |
| Fixture population and IDs | Repo IDs pinned. Team IDs, members, and the public fixture are TODO. |
| Credentials | TODO. The classic PAT cohort stays deferred. |
| Read-only readiness evidence | TODO. Link the redacted result to #352 when it exists. |

## App credential verification

Pin each App ID and installation ID in the fixture manifest before you
treat that cohort as ready.

Verify the installation binding with App authentication. The installation
must be on `octostate-integration-sandbox` and on no other organization.
Then verify the actual execution token. Confirm its organization
permissions, repository scope, and expiry. `octostate-test-all` must
cover every repository in this organization. `octostate-test-selected`
must include `fixture-selected` and exclude `fixture-excluded`. Fail
closed when any of those facts is missing, conflicting, or expired.

An owner may collect separately authorized administrative read-only
evidence. That evidence does not replace execution-token evidence. Do
not add permissions to the execution credential in order to collect
evidence.

## Read-only readiness pass

Run this pass only as a read. Do not DELETE a membership. The pass does
not authorize a membership write, including an expected-failure DELETE.

1. Read credentials from the credential store. Do not pass a secret on
   the command line.
2. Confirm the login `octostate-integration-sandbox`, the ID
   `364924275`, and the GitHub Free plan.
3. Confirm the owners are exactly `FerdiHS` and `hansenidden18`.
4. Confirm both repositories are private and empty. Record their numeric
   IDs in this manifest.
5. Confirm each team slug, numeric ID, secret privacy, empty parent, and
   empty child list.
6. Confirm the removal-target user ID is an ordinary direct member with
   role `member`. Confirm that ID is not an owner and not a team
   maintainer.
7. Confirm each control-member user ID is on its own team and is not the
   removal target.
8. Confirm `octostate-test-all` is installed on all repositories.
9. Confirm `octostate-test-selected` includes `fixture-selected` and
   excludes `fixture-excluded`.
10. Confirm both installations grant organization Members read and write,
    and no other explicit permission, unless a recorded deviation added
    Metadata read.
11. After the classic PAT cohort is unblocked, confirm the
    `X-OAuth-Scopes` header is exactly `write:org`.
12. Post redacted evidence on #352. Include the date, the operator, the
    observed IDs, the permission and scope results, and the sentence
    `no membership removal performed`.

Stop when a value disagrees with this manifest. Record the expected
value, the observed value, and the time in the deviations section. Do
not repair a disagreement by deleting a member.

## Deviations and blocked decisions

Add a row when a setup fact changes or a decision stays blocked. Do not
put a secret or a private-person login in the row.

| Date | Item | Record |
| --- | --- | --- |
| 2026-12-09 | Remaining fixture IDs | Team, user, App, and installation IDs are still TODO. |
| 2026-12-08 | Partial readiness read | Repo IDs and repo access verified. Team, App, and installation items stay blocked pending owner and App-authenticated reads. See the [partial readiness comment](https://github.com/orang-gaboets/octostate/issues/352#issuecomment-7535964342). |
| 2026-12-05 | Classic PAT cohort | Deferred. Record the deferral on #352. |
| 2026-12-05 | Public fixture | TODO. Both repositories stay private. |
| 2026-12-03 | Paid Enterprise, Enterprise Managed Users, and GitHub Enterprise Server | Deferred. |
| 2026-12-03 | Fine-grained personal access token | Unsupported. |
| 2026-12-03 | Membership removal under #407 | Not authorized. |
