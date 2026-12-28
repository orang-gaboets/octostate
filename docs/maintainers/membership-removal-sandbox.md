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
| `octostate-test-selected` | Selected (`fixture-selected` only) | `6061550` | `189197145` |

Both installations are reported to have organization Members read/write
and repository Metadata read. Record Metadata read as an observed
configuration deviation. The approved #352 decision says to start with
Members: write alone and permit only Metadata: read if a repository
permission is needed to configure the selected-repository fixture;
GitHub's installation flow offers all/selected repository selection only
when the App requests a repository permission. Metadata: read is the
smallest repository permission for that selection/read visibility and
does not provide membership-removal authority. This explains the
selected-App rationale; the necessity of Metadata: read, including on
App-all, remains unproven by the available evidence. Do not add any
other repository permission. The effective installation-token
permission response still needs independent verification. No permission
expansion is authorized.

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
5. Keep the existing App private keys in the maintainer-controlled
   operating-system credential store. A readiness pass must not create
   replacement keys; the verification checklist may mint only a
   short-lived installation token for inspection.
6. Complete the App-cohort verification checklist and link the redacted
   evidence to #352.

### #407 provisioning acceptance checklist — reviewed 2026-12-21 UTC

`PASS (owner attestation)` means the issue history records the result;
this review did not independently reproduce it. #408-only eligibility
checks are listed separately and are not #407 provisioning blockers.
This revision incorporates the sanitized owner-run App-cohort evidence
below; Hansen's independent review remains pending.

| Acceptance criterion | Status and evidence |
| --- | --- |
| Owner, backup, isolated GitHub Free organization, and pinned organization ID | `PASS (owner-side evidence)` — primary `92571864`, backup `62301187`; organization `364924275`, GitHub Free. Dedicated-org isolation is recorded by the owners, not independently rechecked with App credentials. |
| Private participant consent prerequisite | `PASS (owner attestation)` — reported handled privately; the consent record is not published or inspected here. |
| Two App identities/installations, all/selected scopes, effective permissions and expiry | `PASS (Ferdinand-run sanitized credential verification; Hansen review pending)` — both App IDs, one sandbox installation per App, active organization bindings, expected repository selection, exact effective permissions, expiry, and repository ID sets are recorded below. |
| Minimum-permission rationale for `metadata: read` | `BLOCKED (owner/maintainer review)` — the rationale for selected-repository setup/read visibility is documented below, but the need for `metadata: read` on App-all remains unproven. No permission changes are authorized. |
| Two harmless private repositories, selected/excluded separation | `PASS (owner-side reads and App credential evidence)` — IDs `1483782143` and `1483782546`; the Dec 8 read recorded both private and empty, and the Dec 10 owner read reconfirmed private/non-archived status. The App-specific accessible repository sets are recorded in the credential evidence below. |
| App team fixture IDs, target/control identities and roles | `PASS (owner-side baseline)` — App team IDs `21011467` and `21011477`, target ID `156521721`, retained control ID `92571864`; owner-side reads reported the target active as `member`, the control active as `maintainer`, and the teams visible/closed with `parent: null`. The no-child result is the Dec 9 owner read, not a fresh read. Directness and fresh child-list evidence belong to #408. |
| Classic PAT actor, control and role | `BLOCKED (explicitly deferred; nonblocking for the two App cohorts)` — no dedicated actor exists in the recorded evidence; personal owner PAT substitution is prohibited. |
| Secure storage and lifecycle for existing App credentials | `BLOCKED` for actual operating-system credential-store presence/access; `PASS (documentation)` for rotation, revocation and recovery steps below. No secret value was exposed or persisted in the report. |
| Non-secret manifest, allowlist, cohort boundaries, ownership, serial execution and reset plan | `PASS (documentation and owner-side IDs)` — recorded in this runbook; each restoration still requires separate target-specific authorization under #352. |
| Read-only provisioning evidence linked to #352 | `BLOCKED` — sanitized owner-run App credential results are now recorded in this draft PR; a direct link from #352 and Hansen's independent review remain outstanding. |
| Public-fixture validation | `BLOCKED (explicitly deferred in #352; nonblocking for current two-App provisioning scope)` — both repository fixtures remain private. |
| No membership removal under #407 | `PASS (issue-history review)` — #407 records no removal or destructive validation; live membership-removal validation remains outside this issue. |

### App-cohort verification evidence — 2026-12-21 UTC

Ferdinand supplied sanitized output from the documented credential
verification command. The exact execution time was not included. The
command read the supplied PEM files directly, constructed App JWTs in
memory, and minted one short-lived installation access token per cohort
without narrowing permissions or repositories. No key, JWT, or token
value was printed or persisted. This is owner-run evidence pending
Hansen's independent review. The actual operating-system credential-
store location and storage status remain unverified.

| Cohort | Owner-attested baseline | Sanitized credential verification | Status |
| --- | --- | --- | --- |
| App-all | App `6061540`; installation `189197055`; expected repository selection `all`. | `GET /app` matched App `6061540`; paginated `GET /app/installations` returned exactly one installation on one page; organization binding matched installation `189197055` and organization `364924275`, with `suspended_at: null` and selection `all`; token permissions were exactly `members: write` and `metadata: read`, expiring `2026-12-21T16:11:11Z`; paginated repository access returned IDs `1483782143` and `1483782546` on one page. | `PASS (Ferdinand-run; Hansen review pending)` |
| App-selected | App `6061550`; installation `189197145`; expected selected access to `fixture-selected` only. | `GET /app` matched App `6061550`; paginated `GET /app/installations` returned exactly one installation on one page; organization binding matched installation `189197145` and organization `364924275`, with `suspended_at: null` and selection `selected`; token permissions were exactly `members: write` and `metadata: read`, expiring `2026-12-21T16:11:13Z`; paginated repository access returned ID `1483782143` only on one page. | `PASS (Ferdinand-run; Hansen review pending)` |

The command's pass conditions also checked installation-inventory
`target_type: Organization` and `account.type: Organization`, plus
`account.type: Organization` for each organization binding; those values
were not printed in the supplied output. The exact execution timestamp
and REST `total_count` values were not captured. The returned repository
IDs and page counts are recorded above. Do not repeat credential checks
solely to recover these omitted values.

The prior Dec 10 token-check report did not include sanitized results.
The results above supersede the earlier transport-blocked attempt in
this evidence record. No additional credential calls are needed unless
Hansen identifies a specific evidence gap. The permission response
supports `members: write` and the recorded `metadata: read`, with no
extra permission in either installation token. Metadata access remains
documented as the smallest repository permission needed for selected-
repository setup/read visibility; its necessity, especially for
App-all, remains unproven. Never export or transfer a key, or send a
key, JWT, or token in chat, a repository file, or an issue comment.

### Remaining action owners

| Owner | Action | Expected result |
| --- | --- | --- |
| Ferdinand | Verify actual OS credential-store status using non-secret metadata or attestation, then link this sanitized result to #352 through the agreed workflow. Do not repeat the credential checks unless Hansen identifies a specific gap. | Hansen can review the two completed App-cohort results, and the credential-store criterion is resolved or explicitly recorded as a blocker. |
| Hansen | Independently review the evidence and this runbook after it is available. | Confirm which owner attestations and independently reproduced fields satisfy #407; make the final closure decision. #408 eligibility and live membership-removal validation remain separate. |

## App-cohort verification checklist

Run App-all, then App-selected, serially. The checks are reads plus one
POST per cohort to mint a short-lived installation access token; that
POST does not change sandbox resources, memberships, App permissions, or
repository access. It does create a temporary credential. Do not send a
secret as a command argument or print a JWT/token. Do not create an App,
private key, or PAT, downscope the installation token, or change any
permission. Send `X-GitHub-Api-Version: 2022-11-28` on every API request.

A prior maintainer report says the App token checks were completed. That
report is an owner attestation, not independently reviewable execution-
token evidence. Reuse a complete sanitized record when one exists; run
only the checks for fields it does not cover.

| Cohort | App ID | Installation ID | Team ID | Repository result |
| --- | --- | --- | --- | --- |
| App-all | `6061540` | `189197055` | `21011467` | Include `1483782143` and `1483782546`. |
| App-selected | `6061550` | `189197145` | `21011477` | Include `1483782143`. Exclude `1483782546`. |

1. Administrative baseline. Reuse the dated owner-side reads already
   linked from #352 when they cover these fields; do not repeat them.
   If a field is missing, Hansen can read it with his own owner login:
   read organization
   `364924275`, repositories `1483782143` and `1483782546`, and the two
   App team IDs in the table. Do not use the App key.
   Expect: the pinned IDs, private repositories, REST privacy `closed`,
   `parent: null`, user `156521721` as `member`, and user `92571864` as
   `maintainer`. `fixture-classic-pat` stays secret. The empty child
   list is the 2026-12-09 result, not this read.
   Record: date, operator, IDs, privacy, parent, and the two roles.
   Fail closed: stop on a mismatch. Do not repair it. This read is not
   execution-token evidence and it is not raw `inherited: false`.
2. App identity and installation inventory. This needs Ferdi's local
   credential client and the existing private key. Build an App JWT
   locally and use it as the Bearer credential; never print or persist
   it. Send the API version header on
   every request. Commands: `GET https://api.github.com/app` and
   paginated `GET https://api.github.com/app/installations?per_page=100`.
   Follow each `Link` `next` page until absent. These App endpoints
   require the App JWT; see [Get the authenticated app](https://docs.github.com/en/rest/apps/apps#get-the-authenticated-app)
   and [List installations for the authenticated app](https://docs.github.com/en/rest/apps/apps#list-installations-for-the-authenticated-app).
   Expect: `/app.id` matches the App ID in the row. The complete
   installation inventory contains exactly one installation, with the
   row's installation ID, `app_id`, `target_type: Organization`, and
   `account.id: 364924275`; it contains no other account or installation.
   Record: cohort, App ID, installation ID, target type, account ID, and
   the count of installation pages/rows. Do not record account logins
   beyond the sandbox organization.
   Fail closed: stop if any page is missing, the inventory has another
   row, or an ID/type differs. Do not mint a token after a mismatch.
3. Organization installation binding. This needs Ferdi's local
   credential client. Command:
   `GET https://api.github.com/orgs/octostate-integration-sandbox/installation`
   with the same App JWT as a Bearer credential. See [Get an organization installation](https://docs.github.com/en/rest/apps/apps#get-an-organization-installation-for-the-authenticated-app).
   Expect: `id` and `app_id` match the row, `account.id` is
   `364924275`, `account.type` is `Organization`, `suspended_at` is
   present and null (an active installation), and `repository_selection`
   is `all` for App-all or `selected` for App-selected. A non-null
   `suspended_at`, missing field, or any mismatch fails closed. The
   response has `suspended_at` and
   `suspended_by`; it has no boolean `suspended` field.
   Record: cohort, App ID, installation ID, account ID/type,
   `suspended_at`, and `repository_selection`.
4. Execution-token permissions and expiry. This needs Ferdi's local
   credential client. From that same JWT, send one bodyless
   `POST https://api.github.com/app/installations/{installation_id}/access_tokens`
   for the row's installation, authenticated with that App JWT. Keep the
   returned token only in memory. Do not send `permissions` or
   `repositories` in the request; this avoids narrowing the token and
   masking installation grants. See [Create an installation access token](https://docs.github.com/en/rest/apps/apps#create-an-installation-access-token-for-an-app).
   Inspect only the returned `permissions` names and `expires_at` in
   memory. Expect exactly `members: write` and `metadata: read`, no
   other permission, `expires_at` in the future, and enough remaining
   lifetime for the full read-only pass. Record only cohort, permission
   names, and `expires_at`; do not record token bytes or authorization
   headers.
   Fail closed on any missing/extra permission, missing expiry, or
   insufficient runway. Do not mint a replacement.
5. Repository scope. This needs Ferdi's local credential client. Use
   that same installation token as a Bearer credential with
   `GET https://api.github.com/installation/repositories?per_page=100`.
   Request up to 100 rows per page and follow every `Link` `next` page
   until absent. See [List repositories accessible to the installation](https://docs.github.com/en/rest/apps/installations#list-repositories-accessible-to-the-app-installation).
   Expect App-all to return exactly `1483782143` and `1483782546`;
   App-selected to return exactly `1483782143` and exclude
   `1483782546`. Check the complete numeric ID set, not only
   `total_count` or the first page.
   Record: cohort, page count, returned repository IDs, and total count.
   Fail closed if a page is missing, any ID is unexpected, or the set
   differs. Do not change repository access.
### #408-only fixture-readiness notes (partial; not a live preflight)

These notes cover fixture privacy, hierarchy, team-member listings, and
the private consent prerequisite. They are not a complete #408
eligibility checklist and do not establish live eligibility. The
historical #407 credential verification above cannot substitute for
verification of the actual #408 execution credential, its identity,
permissions, selection, and expiry. The full [#408 preflight contract](https://github.com/orang-gaboets/octostate/issues/408)
also requires fresh ordinary active organization membership and pinned
identity checks, external-management rejection, consistent state reads,
sufficient expiry runway, and separate maintainer authorization for the
live read-only preflight. Keep live eligibility and membership-removal
validation under #408 and #352; this section authorizes neither.

Resolve each login only in the private session, and do not record it.

1. Fresh membership and team eligibility. For each App team, use its
   pinned slug (`fixture-app-all` or `fixture-app-selected`) and run:
   `GET /orgs/octostate-integration-sandbox/teams/{team_slug}` for
   privacy and parent.
   `GET /orgs/octostate-integration-sandbox/teams/{team_slug}/teams?per_page=100`
   for children, following every `Link` `next` page.
   `GET /orgs/octostate-integration-sandbox/teams/{team_slug}/members?per_page=100`
   for the complete member list, following every page; this response
   includes member IDs, roles, and the `inherited` flag.
   `GET /orgs/octostate-integration-sandbox/teams/{team_slug}/memberships/{username}`
   for each of IDs `156521721` and `92571864`, resolving each login
   privately. The membership endpoint provides state and role; use the
   complete members list for directness. See [List team members](https://docs.github.com/en/rest/teams/members#list-team-members),
   [List child teams](https://docs.github.com/en/rest/teams/teams#list-child-teams),
   and [Get team membership for a user](https://docs.github.com/en/rest/teams/members#get-team-membership-for-a-user).
   Expect: privacy `closed`, `parent` null, and zero children after the
   last page. For `156521721`, state `active`, role `member`, and raw
   `inherited: false` or GraphQL `IMMEDIATE`. For `92571864`, state
   `active` and role `maintainer`.
   Record: cohort, team ID, privacy, parent, child count, page count,
   both user IDs, both states, both roles, and the target directness
   value.
   Fail closed: stop when any of those fields is missing or mismatched,
   when a page is missing, or when `next` remains unread. Do not reuse
   the 2026-12-09 child list. Do not infer directness from the
   membership-status endpoint's state or role alone.
2. Secret-team eligibility. Hansen can run the privacy read himself.
   The eligibility conclusion still needs the directness result from
   item 1 above.
   Command: read privacy for team `21011467` and team `21011477`.
   Expect: both are visible, with REST privacy `closed`. The
   secret-team configuration conflict is removed for these two teams.
   `fixture-classic-pat` stays secret and deferred.
   Record: both team IDs and both privacy values, plus the sentence
   that closed privacy does not establish live eligibility.
   Fail closed: stop if either App team is secret. Do not start a
   write.
3. Consent. This needs participant consent, confirmed in private by
   the provisioning maintainer.
   Command: none. Do not read or copy the consent record.
   Expect: the private prerequisite is already handled, and the record
   stays unpublished.
   Record: only that the confirmation was not copied.
   Fail closed: items 1 and 2 do not require consent. Any later
   write does. Stop a write when consent is withdrawn.

### Three blocker groups

#407 provisioning. Ferdinand-run sanitized results now record App
identity, one installation per cohort, organization binding and active
`suspended_at: null`, effective permissions and expiry, and the complete
paginated repository ID sets for both Apps. Hansen's independent review
is pending. Actual OS credential-store presence and location remain
unverified; the need for `metadata: read` on App-all remains unproven;
and the sanitized results still need a direct link from #352. Reuse the
recorded results and do not repeat credential checks unless Hansen
identifies a specific gap. Classic PAT and public-fixture validation are
explicitly deferred and do not block the agreed two-App scope.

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
| 2026-12-09 | Owner-side baseline | Administrative read only. Metadata read is an observed deviation; the #352 decision permits only Metadata: read when needed for repository selection. No permission expansion. `92571864` is the protected retained control for both App cohorts. Directness evidence remains a fresh #408 check. See the [owner-side baseline](https://github.com/orang-gaboets/octostate/issues/352#issuecomment-7554352001) and [approved #352 decisions](https://github.com/orang-gaboets/octostate/issues/352#issuecomment-7362493923). |
| 2026-12-09 | Classic PAT cohort | Deferred. Leave `fixture-classic-pat` unchanged. |
| 2026-12-09 | Public fixture | Deferred. Keep both repositories private. |
| 2026-12-08 | Partial readiness read | Repo IDs and repo access verified. See the [partial readiness comment](https://github.com/orang-gaboets/octostate/issues/352#issuecomment-7535964342). |
| 2026-12-05 | Classic PAT cohort | Deferred. Record the deferral on #352. |
| 2026-12-03 | Paid Enterprise, Enterprise Managed Users, and GitHub Enterprise Server | Deferred. |
| 2026-12-03 | Fine-grained personal access token | Unsupported. |
| 2026-12-03 | Membership removal under #407 | Not authorized. |
