# Actions Watcher

Actions Watcher tracks completed runs of a fixed set of trusted workflows and
maintains one open incident issue per workflow when event writes do not race.
It listens only to
`workflow_run.completed` events for the allowlisted workflows on `main`. The
source run must itself have been triggered by `push`, `schedule`, or
`workflow_dispatch`, and the watcher re-reads the run and attempt from GitHub
before acting.

The watcher has no scheduled sweep, historical reconciliation, checkpoint, or
archive process. A missed or expired GitHub event can therefore leave the
incident state stale. The watcher does not read or copy workflow logs. Failure
comments contain the run link, attempt, commit SHA, and failed job names; job
details are reported as unavailable if GitHub has already removed them. To
bound issue and comment size, the watcher includes at most 25 failed job names
and limits each name to 128 UTF-8 bytes. It marks omitted or shortened job
details explicitly. The issue body keeps this bounded metadata for the first
and latest failure cursors so a missing first-failure comment can be retried;
the latest-event cursor does not duplicate the job names.

## Monitored workflows and exclusions

The explicit workflow allowlist contains:

| Workflow | Workflow file |
| --- | --- |
| CI | `.github/workflows/ci.yml` |
| CodeQL Security | `.github/workflows/codeql.yml` |
| Go vulnerability monitoring | `.github/workflows/govulncheck.yml` |
| Go toolchain remediation | `.github/workflows/go-toolchain-remediation.yml` |
| Release Please | `.github/workflows/release-please.yml` |
| Contributor showcase | `.github/workflows/contributors.yml` |
| Trusted Live Integration | `.github/workflows/live-integration.yml` |

The watcher ignores the watcher workflow itself and any workflow outside this
list. It also ignores pull request runs (including runs for pull requests
targeting `main`), runs on branches other than `main`, source events other than
`push`, `schedule`, or `workflow_dispatch`, and conclusions other than
`success`, `failure`, `timed_out`, or `startup_failure`. In particular,
`skipped`, `neutral`, and `cancelled` runs are not treated as recovery.

## Incident behavior

- The first eligible failure creates an issue authored by the watcher App.
- Each distinct failed run attempt is recorded in an App-authored issue comment.
  The marker uses the workflow ID, run ID, and attempt number, so a rerun is a
  distinct attempt and a redelivered event does not intentionally add the same
  evidence twice.
- The issue body contains the current status and ordering cursors in a managed
  region. Text outside that region, a maintainer-edited title, and unrelated
  labels are preserved. The watcher manages only `actions-watcher`,
  `workflow: failing`, and `workflow: recovered` labels.
- A newer success marks an open incident recovered; a later failure marks it
  failing again. A successful run is only observed recovery, not proof that a
  root cause is fixed.
- The watcher does not intentionally reopen or edit a closed incident. A
  failure can start a new incident only if it started after the latest closed
  incident and is newer than that incident's latest recorded attempt. The new
  issue links to the closed one.
- A late failure older than the latest observed attempt cannot change status,
  the managed status text, or labels. It is recorded as a comment only when it
  is not older than the incident's first failure; older failures are skipped.
- If multiple open incidents exist for one workflow, the watcher logs a
  diagnostic and skips that workflow. Each event handles one workflow, so a
  workflow-specific issue/state error does not prevent separate event runs for
  other workflows. A repository-wide API or token outage, or a managed incident
  with no recoverable workflow ID, can affect all runs.

## Required GitHub configuration

Before enabling the workflow, maintainers must provision and verify:

- A GitHub App installed only on `orang-gaboets/octostate`, with `Actions:
  read`, `Issues: write`, and `Metadata: read` repository permissions.
- The `actions-watcher` environment, restricted to the `main` branch, with the
  `ACTIONS_WATCHER_APP_CLIENT_ID` variable and `ACTIONS_WATCHER_PRIVATE_KEY`
  secret.
- These repository labels: `actions-watcher`, `workflow: failing`, and
  `workflow: recovered`.

The workflow mints an installation token scoped to this repository and the
permissions above. Its built-in `GITHUB_TOKEN` is read-only. The program checks
that the installation token can see exactly this repository and that the App
slug matches `orang-gaboets-actions-watcher`. Missing labels, credentials,
permissions, or an unconfigured environment stop the run; the workflow does
not create or broaden them automatically.

The repository code does not attest that these organization settings, App
installation, secrets, environment protection rules, or label inventory are
currently configured. Hosted validation and enabling the watcher require
separate maintainer authorization.

## Limits and recovery

GitHub issue reads and writes are separate API operations. The watcher checks
the issue before mutation and reads it back after a write, but GitHub provides
no transaction spanning incident discovery, comments, labels, and body edits.
Concurrent event handlers can still race, including creating duplicate issues
or allowing an older status update to land last. The implementation does not
claim exactly-once processing. If an API write has an ambiguous result, the
watcher reads back the issue and stops if it cannot verify the result. A later
event can retry a missing first-failure comment because that attempt is stored
in the incident body; evidence for another attempt can remain missing unless
that attempt's event is replayed.

The first incidents for #431 and #432 hit that gap on creation. Watcher runs
[48862334517](https://github.com/orang-gaboets/octostate/actions/runs/48862334517)
and
[48879209918](https://github.com/orang-gaboets/octostate/actions/runs/48879209918)
created the issues, then failed with `issue create readback found 0 incidents;
expected 1` because the following issue list did not include the new issue.
That error was returned before the failure comment was posted, so the comment
was written only when a later recovery updated the open incident. A successful
create response now identifies the issue. The watcher reads that issue directly
and posts the failure comment in the same cycle when the direct read matches
the requested open incident. It does not issue a second create to compensate
for list lag. If that read or the comment write is missing or unclear, the run
fails visibly and does not retry the write. A later eligible event re-reads
the open incident and adds the first-failure comment when that App-authored
run/attempt marker is absent, including when the later event is the same
failure. Closed incidents are not modified.

The watcher does not monitor or notify on its own failed runs. Maintainers need
to monitor the Actions Watcher run history because a failed handler is not
automatically retried. If the watcher detects a maintainer edit to an incident's
title, body, labels, or comments between its initial snapshot and pre-write
re-read, it aborts that event rather than overwrite the edit. The event's status
or evidence may remain incomplete until a later eligible event or maintainer
follow-up. An edit after the pre-write re-read can still race with the mutation
because the read and write are not atomic.

When no incident is open, successful events do not persist a workflow cursor.
A delayed failure newer than the last closed incident's latest attempt can
therefore create an incident even if a newer success has already completed.
Without a history lookup or checkpoint, the watcher cannot detect that stale
ordering; the incident may remain marked failing until another eligible success
is delivered.

A manual closure can also race with the final API write: the watcher rechecks
that the issue is open first, but GitHub does not offer a conditional comment
or issue edit tied to that state. A write already in flight may land after a
maintainer closes the issue. Readback detects a closed issue, but cannot undo a
comment or body edit that has already landed.

The managed body is the persisted ordering state and is expected to remain
App-authored. If its identity or state markers are edited into an invalid form,
the watcher fails closed for the identifiable workflow until a maintainer
repairs the incident. When the body identity is missing, a unique workflow ID
in an App-authored failure or recovery marker at the start of a comment line
lets the watcher isolate the affected workflow; events for other workflows can
continue. Marker-shaped text elsewhere in a comment is not trusted as identity.
If comments contain malformed workflow markers, reconciliation fails closed
for the workflow ID that can still be uniquely recovered; conflicting or
unrecoverable IDs can affect all runs. An App-authored issue with no recoverable
identity and no `actions-watcher` label is ignored as unrelated; removing all
watcher identity evidence from an incident can therefore allow a later failure
to create a duplicate. A remaining watcher label without recoverable identity
fails closed because the issue cannot be safely assigned to one workflow. There
is no external checkpoint or signed state store.

When investigating a skipped or failed reconciliation, inspect the Actions
Watcher run, the specific source workflow run and attempt, and the matching
incident issue. Do not add a manual failure comment with an App marker; markers
are used to deduplicate App-authored evidence.
