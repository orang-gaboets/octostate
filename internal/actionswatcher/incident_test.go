package actionswatcher

import (
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestReconcileEventRecordsLateFailureWithoutRegressingStatus(t *testing.T) {
	repo := RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}
	first := testAttempt(1, "failure", "2026-11-28T10:00:00Z")
	latest := testAttempt(3, "success", "2026-11-28T12:00:00Z")
	state := IncidentState{WorkflowID: 7, WorkflowName: "CI", Status: StatusRecovered, FirstFailure: first, Latest: latest, LatestFailure: first}
	body, err := RenderBodyChecked(repo, state, "")
	if err != nil {
		t.Fatal(err)
	}
	issue := IssueSnapshot{Number: 12, State: "open", AuthorLogin: "watcher[bot]", Title: incidentTitle("CI"), Body: body, Labels: []string{ManagedLabel, RecoveredLabel}, Comments: []CommentSnapshot{{ID: 1, AuthorLogin: "watcher[bot]", Body: failureComment(first).Body}}}
	lateFailure := testAttempt(2, "failure", "2026-11-28T11:00:00Z")

	change, err := ReconcileEvent(repo, "watcher[bot]", lateFailure, []IssueSnapshot{issue})
	if err != nil {
		t.Fatal(err)
	}
	if change.Action != ActionUpdate || change.Status != StatusRecovered {
		t.Fatalf("got action %q and status %q, want update and recovered", change.Action, change.Status)
	}
	if change.Body != issue.Body || len(change.AddLabels) != 0 || len(change.RemoveLabels) != 0 {
		t.Fatalf("late failure changed status state: body changed=%t add=%v remove=%v", change.Body != issue.Body, change.AddLabels, change.RemoveLabels)
	}
	if len(change.Comments) != 1 || !strings.Contains(change.Comments[0].Body, "run_id=2") {
		t.Fatalf("late failure evidence comments = %#v, want one comment for run 2", change.Comments)
	}
}

func TestReconcileEventRetriesMissingFirstFailureEvidence(t *testing.T) {
	repo := RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}
	first := testAttempt(1, "failure", "2026-11-28T10:00:00Z")
	latest := testAttempt(2, "success", "2026-11-28T11:00:00Z")
	state := IncidentState{WorkflowID: 7, WorkflowName: "CI", Status: StatusRecovered, FirstFailure: first, Latest: latest, LatestFailure: first}
	body, err := RenderBodyChecked(repo, state, "")
	if err != nil {
		t.Fatal(err)
	}
	issue := IssueSnapshot{
		Number: 12, State: "open", AuthorLogin: "watcher[bot]", Title: incidentTitle("CI"), Body: body,
		Labels: []string{ManagedLabel, RecoveredLabel}, Comments: []CommentSnapshot{{ID: 1, AuthorLogin: "watcher[bot]", Body: recoveryComment(latest).Body}},
	}

	for _, tc := range []struct {
		name    string
		attempt RunAttempt
	}{
		{name: "new success", attempt: testAttempt(3, "success", "2026-11-28T12:00:00Z")},
		{name: "older failure", attempt: testAttempt(4, "failure", "2026-11-28T09:00:00Z")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			change, err := ReconcileEvent(repo, "watcher[bot]", tc.attempt, []IssueSnapshot{issue})
			if err != nil {
				t.Fatal(err)
			}
			if change.Action != ActionUpdate || len(change.Comments) != 1 || change.Comments[0].Marker != failureMarker(first) {
				t.Fatalf("missing first failure evidence was not retried: %#v", change)
			}
		})
	}
}

func TestReconcileEventFirstFailureIncludesEvidenceComment(t *testing.T) {
	repo := RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}
	failure := testAttempt(51, "failure", "2026-11-28T10:00:00Z")

	change, err := ReconcileEvent(repo, "watcher[bot]", failure, nil)
	if err != nil {
		t.Fatal(err)
	}
	if change.Action != ActionCreate || len(change.Comments) != 1 {
		t.Fatalf("first failure change = %#v", change)
	}
	assertFailureEvidence(t, change.Comments[0], failure, "`test`")

	unavailable := failure
	unavailable.RunID = 52
	unavailable.RunNumber = 52
	unavailable.HTMLURL = "https://github.com/orang-gaboets/octostate/actions/runs/52/attempts/1"
	unavailable.JobDataAvailable = false
	unavailable.FailedJobs = nil
	change, err = ReconcileEvent(repo, "watcher[bot]", unavailable, nil)
	if err != nil {
		t.Fatal(err)
	}
	if change.Action != ActionCreate || len(change.Comments) != 1 {
		t.Fatalf("unavailable-job change = %#v", change)
	}
	assertFailureEvidence(t, change.Comments[0], unavailable, "unavailable")
}

func TestReconcileEventRepairsMissingFirstFailureOnSameAttempt(t *testing.T) {
	repo := RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}
	first := testAttempt(51, "failure", "2026-11-28T10:00:00Z")
	state := IncidentState{WorkflowID: 7, WorkflowName: "CI", Status: StatusFailing, FirstFailure: first, Latest: first, LatestFailure: first}
	body, err := RenderBodyChecked(repo, state, "")
	if err != nil {
		t.Fatal(err)
	}
	issue := IssueSnapshot{
		Number: 12, State: "open", AuthorLogin: "watcher[bot]", Title: incidentTitle("CI"), Body: body,
		Labels: []string{ManagedLabel, FailingLabel},
	}
	replay := first
	replay.JobDataAvailable = false
	replay.FailedJobs = nil

	change, err := ReconcileEvent(repo, "watcher[bot]", replay, []IssueSnapshot{issue})
	if err != nil {
		t.Fatal(err)
	}
	if change.Action != ActionUpdate || len(change.Comments) != 1 || change.Body != issue.Body {
		t.Fatalf("same-attempt repair = %#v", change)
	}
	assertFailureEvidence(t, change.Comments[0], first, "`test`")
}

func TestReconcileEventRecoveryWithInitialFailureComment(t *testing.T) {
	repo := RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}
	first := testAttempt(51, "failure", "2026-11-28T10:00:00Z")
	state := IncidentState{WorkflowID: 7, WorkflowName: "CI", Status: StatusFailing, FirstFailure: first, Latest: first, LatestFailure: first}
	body, err := RenderBodyChecked(repo, state, "")
	if err != nil {
		t.Fatal(err)
	}
	recovery := testAttempt(52, "success", "2026-11-28T11:00:00Z")
	withComment := IssueSnapshot{
		Number: 12, State: "open", AuthorLogin: "watcher[bot]", Title: incidentTitle("CI"), Body: body,
		Labels:   []string{ManagedLabel, FailingLabel},
		Comments: []CommentSnapshot{{ID: 1, AuthorLogin: "watcher[bot]", Body: failureComment(first).Body}},
	}
	withoutComment := withComment
	withoutComment.Comments = nil

	present, err := ReconcileEvent(repo, "watcher[bot]", recovery, []IssueSnapshot{withComment})
	if err != nil {
		t.Fatal(err)
	}
	if present.Action != ActionUpdate || present.Status != StatusRecovered || len(present.Comments) != 1 || !strings.Contains(present.Comments[0].Marker, recoveryPrefix) {
		t.Fatalf("recovery with initial comment = %#v", present)
	}
	if strings.Contains(present.Comments[0].Marker, failurePrefix) {
		t.Fatalf("recovery duplicated the initial failure comment: %#v", present.Comments)
	}

	missing, err := ReconcileEvent(repo, "watcher[bot]", recovery, []IssueSnapshot{withoutComment})
	if err != nil {
		t.Fatal(err)
	}
	if missing.Action != ActionUpdate || missing.Status != StatusRecovered || len(missing.Comments) != 2 {
		t.Fatalf("recovery with missing initial comment = %#v", missing)
	}
	if missing.Comments[0].Marker != failureMarker(first) || !strings.Contains(missing.Comments[1].Marker, recoveryPrefix) {
		t.Fatalf("recovery comment order = %#v", missing.Comments)
	}
	assertFailureEvidence(t, missing.Comments[0], first, "`test`")
}

func TestReconcileEventDistinctAttemptAndRepeatDoNotDuplicateEvidence(t *testing.T) {
	repo := RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}
	first := testAttempt(51, "failure", "2026-11-28T10:00:00Z")
	state := IncidentState{WorkflowID: 7, WorkflowName: "CI", Status: StatusFailing, FirstFailure: first, Latest: first, LatestFailure: first}
	body, err := RenderBodyChecked(repo, state, "")
	if err != nil {
		t.Fatal(err)
	}
	issue := IssueSnapshot{
		Number: 12, State: "open", AuthorLogin: "watcher[bot]", Title: incidentTitle("CI"), Body: body,
		Labels: []string{ManagedLabel, FailingLabel},
	}
	second := testAttempt(52, "failure", "2026-11-28T11:00:00Z")

	change, err := ReconcileEvent(repo, "watcher[bot]", second, []IssueSnapshot{issue})
	if err != nil {
		t.Fatal(err)
	}
	if change.Action != ActionUpdate || len(change.Comments) != 2 {
		t.Fatalf("distinct failure with missing initial comment = %#v", change)
	}
	if change.Comments[0].Marker != failureMarker(first) || change.Comments[1].Marker != failureMarker(second) {
		t.Fatalf("distinct failure comments = %#v", change.Comments)
	}

	issue.Comments = []CommentSnapshot{
		{ID: 1, AuthorLogin: "watcher[bot]", Body: change.Comments[0].Body},
		{ID: 2, AuthorLogin: "watcher[bot]", Body: change.Comments[1].Body},
	}
	issue.Body = change.Body
	repeated, err := ReconcileEvent(repo, "watcher[bot]", second, []IssueSnapshot{issue})
	if err != nil {
		t.Fatal(err)
	}
	if repeated.Action != ActionNoop || len(repeated.Comments) != 0 {
		t.Fatalf("repeated distinct failure produced a change: %#v", repeated)
	}
}

func assertFailureEvidence(t *testing.T, comment ManagedComment, attempt RunAttempt, jobs string) {
	t.Helper()
	if comment.Marker != failureMarker(attempt) || comment.Body == "" || !strings.Contains(comment.Body, comment.Marker) {
		t.Fatalf("failure marker = %q body = %q", comment.Marker, comment.Body)
	}
	for _, want := range []string{renderRunLink(attempt), formatTime(attempt.StartedAt), "`" + attempt.HeadSHA + "`", jobs} {
		if !strings.Contains(comment.Body, want) {
			t.Errorf("failure comment missing %q\n%s", want, comment.Body)
		}
	}
}

func TestMonitoredWorkflowAllowlist(t *testing.T) {
	t.Parallel()

	want := map[string]string{
		"CI":                          ".github/workflows/ci.yml",
		"CodeQL Security":             ".github/workflows/codeql.yml",
		"Go vulnerability monitoring": ".github/workflows/govulncheck.yml",
		"Go toolchain remediation":    ".github/workflows/go-toolchain-remediation.yml",
		"Release Please":              ".github/workflows/release-please.yml",
		"Contributor showcase":        ".github/workflows/contributors.yml",
		"Trusted Live Integration":    ".github/workflows/live-integration.yml",
	}
	if len(monitoredWorkflowPaths) != len(want) {
		t.Fatalf("monitored workflow allowlist has %d entries, want exactly %d", len(monitoredWorkflowPaths), len(want))
	}
	for name, path := range want {
		if !IsMonitoredWorkflow(name) || WorkflowPath(name) != path {
			t.Errorf("workflow %q path=%q, want %q", name, WorkflowPath(name), path)
		}
	}
	for _, name := range []string{"Auto-merge Release Please PRs", "Octostate Config Review", "untrusted"} {
		if IsMonitoredWorkflow(name) {
			t.Errorf("unexpectedly monitored workflow %q", name)
		}
	}
}

func TestParseIdentitySupportsWorkflowNamesWithSpaces(t *testing.T) {
	repo := RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}
	for _, name := range []string{
		"CodeQL Security", "Go vulnerability monitoring", "Go toolchain remediation",
		"Release Please", "Contributor showcase", "Trusted Live Integration",
	} {
		t.Run(name, func(t *testing.T) {
			id, gotName, err := ParseIdentity(repo, identityMarker(repo, 7, name))
			if err != nil {
				t.Fatal(err)
			}
			if id != 7 || gotName != name {
				t.Fatalf("identity = (%d, %q), want (7, %q)", id, gotName, name)
			}
		})
	}
}

func TestEventAndConclusionEligibility(t *testing.T) {
	t.Parallel()

	for _, event := range []string{"push", "schedule", "workflow_dispatch"} {
		if !IsEligibleEvent(event) {
			t.Errorf("event %q should be eligible", event)
		}
	}
	for _, event := range []string{"pull_request", "workflow_run", "repository_dispatch"} {
		if IsEligibleEvent(event) {
			t.Errorf("event %q should be ineligible", event)
		}
	}
	for _, conclusion := range []string{"failure", "timed_out", "startup_failure"} {
		if !IsFailureConclusion(conclusion) {
			t.Errorf("conclusion %q should be a failure", conclusion)
		}
	}
	for _, conclusion := range []string{"success", "cancelled", "action_required", "neutral", "skipped"} {
		if IsFailureConclusion(conclusion) {
			t.Errorf("conclusion %q should not be a failure", conclusion)
		}
	}
}

func TestReconcileEventSkipsFailureOlderThanIncidentWindow(t *testing.T) {
	repo := RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}
	first := testAttempt(2, "failure", "2026-11-28T11:00:00Z")
	state := IncidentState{WorkflowID: 7, WorkflowName: "CI", Status: StatusFailing, FirstFailure: first, Latest: first, LatestFailure: first}
	body, err := RenderBodyChecked(repo, state, "")
	if err != nil {
		t.Fatal(err)
	}
	issue := IssueSnapshot{Number: 12, State: "open", AuthorLogin: "watcher[bot]", Title: incidentTitle("CI"), Body: body, Labels: []string{ManagedLabel, FailingLabel}, Comments: []CommentSnapshot{{ID: 1, AuthorLogin: "watcher[bot]", Body: failureComment(first).Body}}}
	olderFailure := testAttempt(1, "failure", "2026-11-28T10:00:00Z")

	change, err := ReconcileEvent(repo, "watcher[bot]", olderFailure, []IssueSnapshot{issue})
	if err != nil {
		t.Fatal(err)
	}
	if change.Action != ActionNoop || len(change.Comments) != 0 || len(change.AddLabels) != 0 || len(change.RemoveLabels) != 0 {
		t.Fatalf("older failure was not skipped: %#v", change)
	}
}

func TestReconcileEventCreatesNewIncidentOnlyAfterClosure(t *testing.T) {
	repo := RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}
	closedAt := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	latest := testAttempt(2, "success", "2026-11-28T11:00:00Z")
	state := IncidentState{WorkflowID: 7, WorkflowName: "CI", Status: StatusRecovered, FirstFailure: testAttempt(1, "failure", "2026-11-28T10:00:00Z"), Latest: latest, LatestFailure: testAttempt(1, "failure", "2026-11-28T10:00:00Z")}
	closedBody, err := RenderBodyChecked(repo, state, "")
	if err != nil {
		t.Fatal(err)
	}
	closed := IssueSnapshot{Number: 12, State: "closed", ClosedAt: &closedAt, AuthorLogin: "watcher[bot]", Title: incidentTitle("CI"), Body: closedBody}
	preClosureFailure := testAttempt(3, "failure", "2026-11-28T11:30:00Z")
	postClosureFailure := testAttempt(4, "failure", "2026-11-28T13:00:00Z")

	change, err := ReconcileEvent(repo, "watcher[bot]", preClosureFailure, []IssueSnapshot{closed})
	if err != nil {
		t.Fatal(err)
	}
	if change.Action != ActionNoop {
		t.Fatalf("pre-closure event action = %q, want no-op", change.Action)
	}

	change, err = ReconcileEvent(repo, "watcher[bot]", postClosureFailure, []IssueSnapshot{closed})
	if err != nil {
		t.Fatal(err)
	}
	if change.Action != ActionCreate || change.PreviousIssueNumber != closed.Number || change.Status != StatusFailing {
		t.Fatalf("post-closure event change = %#v, want linked failing incident", change)
	}
}

func TestReconcileEventDeduplicatesFailureByRunAndAttempt(t *testing.T) {
	repo := RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}
	failure := testAttempt(1, "failure", "2026-11-28T10:00:00Z")
	state := IncidentState{WorkflowID: 7, WorkflowName: "CI", Status: StatusFailing, FirstFailure: failure, Latest: failure, LatestFailure: failure}
	comment := failureComment(failure)
	body, err := RenderBodyChecked(repo, state, "")
	if err != nil {
		t.Fatal(err)
	}
	issue := IssueSnapshot{Number: 12, State: "open", AuthorLogin: "watcher[bot]", Title: incidentTitle("CI"), Body: body, Labels: []string{ManagedLabel, FailingLabel}, Comments: []CommentSnapshot{{ID: 1, AuthorLogin: "watcher[bot]", Body: comment.Body}}}

	change, err := ReconcileEvent(repo, "watcher[bot]", failure, []IssueSnapshot{issue})
	if err != nil {
		t.Fatal(err)
	}
	if change.Action != ActionNoop || len(change.Comments) != 0 {
		t.Fatalf("duplicate failure produced a change: %#v", change)
	}
}

func TestReconcileEventTreatsRerunAttemptAsDistinctFailure(t *testing.T) {
	repo := RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}
	first := testAttempt(5, "failure", "2026-11-28T10:00:00Z")
	state := IncidentState{WorkflowID: 7, WorkflowName: "CI", Status: StatusFailing, FirstFailure: first, Latest: first, LatestFailure: first}
	body, err := RenderBodyChecked(repo, state, "")
	if err != nil {
		t.Fatal(err)
	}
	issue := IssueSnapshot{Number: 12, State: "open", AuthorLogin: "watcher[bot]", Title: incidentTitle("CI"), Body: body, Labels: []string{ManagedLabel, FailingLabel}, Comments: []CommentSnapshot{{ID: 1, AuthorLogin: "watcher[bot]", Body: failureComment(first).Body}}}
	rerun := first
	rerun.Attempt = 2
	rerun.StartedAt = first.StartedAt.Add(time.Hour)
	rerun.CompletedAt = rerun.StartedAt.Add(time.Minute)
	rerun.HTMLURL = "https://github.com/orang-gaboets/octostate/actions/runs/5/attempts/2"

	change, err := ReconcileEvent(repo, "watcher[bot]", rerun, []IssueSnapshot{issue})
	if err != nil {
		t.Fatal(err)
	}
	if change.Action != ActionUpdate || len(change.Comments) != 1 || !strings.Contains(change.Comments[0].Body, "attempt=2") {
		t.Fatalf("rerun attempt was not recorded separately: %#v", change)
	}
}

func TestValidateAttemptRequiresAttemptSpecificURL(t *testing.T) {
	repo := RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}
	attempt := testAttempt(1, "failure", "2026-11-28T10:00:00Z")
	attempt.HTMLURL = "https://github.com/orang-gaboets/octostate/actions/runs/1"
	if err := validateAttempt(repo, attempt); err == nil {
		t.Fatal("run URL without an attempt number was accepted")
	}
}

func TestReconcileEventRejectsMismatchedWatcherIdentity(t *testing.T) {
	repo := RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}
	issue := IssueSnapshot{
		Number: 12, State: "open", AuthorLogin: "watcher[bot]",
		Body: "<!-- actions-watcher:v1 repo_id=42 workflow_id=8 workflow_name=\"CI\" -->",
	}
	if _, err := ReconcileEvent(repo, "watcher[bot]", testAttempt(1, "failure", "2026-11-28T10:00:00Z"), []IssueSnapshot{issue}); err == nil {
		t.Fatal("mismatched watcher identity was ignored, allowing a duplicate incident")
	}
}

func TestFailureMarkersRejectDuplicateIdentityFields(t *testing.T) {
	t.Parallel()

	comment := CommentSnapshot{
		AuthorLogin: "watcher[bot]",
		Body:        "A failure.\n\n<!-- actions-watcher:failure:v1 workflow_id=7 run_id=5 run_id=6 -->",
	}
	if _, _, err := commentEvidence([]CommentSnapshot{comment}, "watcher[bot]", 7); err == nil {
		t.Fatal("malformed duplicate run_id fields were accepted")
	}
}

func TestReconcileEventDeduplicatesNormalizedFailureMarkers(t *testing.T) {
	t.Parallel()

	failure := testAttempt(51, "failure", "2026-11-28T10:00:00Z")
	state := IncidentState{WorkflowID: 7, WorkflowName: "CI", Status: StatusFailing, FirstFailure: failure, Latest: failure, LatestFailure: failure}
	body, err := RenderBodyChecked(RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}, state, "")
	if err != nil {
		t.Fatal(err)
	}

	for _, marker := range []string{
		"<!-- actions-watcher:failure:v1 workflow_id=7 attempt=1 run_id=51 -->",
		"<!-- actions-watcher:failure:v1 workflow_id=007 run_id=051 attempt=01 -->",
	} {
		t.Run(marker, func(t *testing.T) {
			issue := IssueSnapshot{
				Number: 12, State: "open", AuthorLogin: "watcher[bot]", Body: body,
				Labels:   []string{ManagedLabel, FailingLabel},
				Comments: []CommentSnapshot{{ID: 1, AuthorLogin: "watcher[bot]", Body: "Failure evidence.\n\n" + marker}},
			}
			change, err := ReconcileEvent(RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}, "watcher[bot]", failure, []IssueSnapshot{issue})
			if err != nil {
				t.Fatal(err)
			}
			if change.Action != ActionNoop || len(change.Comments) != 0 {
				t.Fatalf("normalized duplicate failure produced a change: %#v", change)
			}
		})
	}
}

func TestReconcileEventDeduplicatesNormalizedRecoveryMarkers(t *testing.T) {
	t.Parallel()

	first := testAttempt(51, "failure", "2026-11-28T10:00:00Z")
	recovery := testAttempt(52, "success", "2026-11-28T11:00:00Z")
	state := IncidentState{WorkflowID: 7, WorkflowName: "CI", Status: StatusFailing, FirstFailure: first, Latest: first, LatestFailure: first}
	repo := RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}
	body, err := RenderBodyChecked(repo, state, "")
	if err != nil {
		t.Fatal(err)
	}
	marker := "<!-- actions-watcher:recovery:v1 attempt=01 workflow_id=007 run_id=052 -->"
	issue := IssueSnapshot{
		Number: 12, State: "open", AuthorLogin: "watcher[bot]", Body: body,
		Labels: []string{ManagedLabel, FailingLabel},
		Comments: []CommentSnapshot{
			{ID: 1, AuthorLogin: "watcher[bot]", Body: failureComment(first).Body},
			{ID: 2, AuthorLogin: "watcher[bot]", Body: "Observed a successful run.\n\n" + marker},
		},
	}
	change, err := ReconcileEvent(repo, "watcher[bot]", recovery, []IssueSnapshot{issue})
	if err != nil {
		t.Fatal(err)
	}
	if len(change.Comments) != 0 {
		t.Fatalf("normalized duplicate recovery produced a comment: %#v", change.Comments)
	}
}

func TestReconcileEventRejectsMalformedAppRecoveryMarkers(t *testing.T) {
	t.Parallel()

	first := testAttempt(51, "failure", "2026-11-28T10:00:00Z")
	recovery := testAttempt(52, "success", "2026-11-28T11:00:00Z")
	state := IncidentState{WorkflowID: 7, WorkflowName: "CI", Status: StatusFailing, FirstFailure: first, Latest: first, LatestFailure: first}
	repo := RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}
	body, err := RenderBodyChecked(repo, state, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name           string
		additionalBody string
	}{
		{
			name:           "marker embedded in unrelated text",
			additionalBody: "Copied marker: " + recoveryComment(recovery).Marker,
		},
		{
			name:           "recovery marker from another workflow",
			additionalBody: strings.Replace(recoveryComment(recovery).Marker, "workflow_id=7", "workflow_id=8", 1),
		},
		{
			name:           "multiple markers in one comment",
			additionalBody: failureComment(first).Marker + "\n" + recoveryComment(recovery).Marker,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			issue := IssueSnapshot{
				Number: 12, State: "open", AuthorLogin: "watcher[bot]", Body: body,
				Labels: []string{ManagedLabel, FailingLabel},
				Comments: []CommentSnapshot{
					{ID: 1, AuthorLogin: "watcher[bot]", Body: failureComment(first).Body},
					{ID: 2, AuthorLogin: "watcher[bot]", Body: "Evidence.\n\n" + tc.additionalBody},
				},
			}
			if _, err := ReconcileEvent(repo, "watcher[bot]", recovery, []IssueSnapshot{issue}); err == nil {
				t.Fatal("malformed App-authored recovery evidence was accepted")
			}
		})
	}
}

func TestHumanRecoveryMarkerCannotDeduplicateAppTransition(t *testing.T) {
	t.Parallel()

	first := testAttempt(51, "failure", "2026-11-28T10:00:00Z")
	recovery := testAttempt(52, "success", "2026-11-28T11:00:00Z")
	state := IncidentState{WorkflowID: 7, WorkflowName: "CI", Status: StatusFailing, FirstFailure: first, Latest: first, LatestFailure: first}
	repo := RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}
	body, err := RenderBodyChecked(repo, state, "")
	if err != nil {
		t.Fatal(err)
	}
	issue := IssueSnapshot{
		Number: 12, State: "open", AuthorLogin: "watcher[bot]", Body: body,
		Labels: []string{ManagedLabel, FailingLabel},
		Comments: []CommentSnapshot{
			{ID: 1, AuthorLogin: "watcher[bot]", Body: failureComment(first).Body},
			{ID: 2, AuthorLogin: "maintainer", Body: recoveryComment(recovery).Body},
		},
	}
	change, err := ReconcileEvent(repo, "watcher[bot]", recovery, []IssueSnapshot{issue})
	if err != nil {
		t.Fatal(err)
	}
	if len(change.Comments) != 1 || change.Comments[0].Marker != recoveryComment(recovery).Marker {
		t.Fatalf("human-authored marker suppressed the App recovery transition: %#v", change.Comments)
	}
}

func TestRenderJobsUsesMarkdownCodeSpansForSpecialNames(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		want string
	}{
		{name: "html and mention-like text", want: "`compile & <worker> @release-team`"},
		{name: "embedded backticks", want: "``run `unit` tests``"},
		{name: "leading backtick", want: "`` `starts with a tick ``"},
		{name: "line break", want: "`first line second line`"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			job := map[string]string{
				"html and mention-like text": "compile & <worker> @release-team",
				"embedded backticks":         "run `unit` tests",
				"leading backtick":           "`starts with a tick",
				"line break":                 "first line\nsecond line",
			}[tc.name]
			got := renderJobs(RunAttempt{JobDataAvailable: true, FailedJobs: []string{job}})
			if got != tc.want {
				t.Fatalf("renderJobs() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRenderedJobMarkerTextDoesNotCorruptWatcherMetadata(t *testing.T) {
	t.Parallel()

	repo := RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}
	failure := testAttempt(51, "failure", "2026-11-28T10:00:00Z")
	failure.FailedJobs = []string{
		"<!-- actions-watcher:failure:v1 workflow_id=7 run_id=51 attempt=1 -->",
		managedEnd,
	}
	evidence := failureComment(failure)
	if _, found, err := ParseCommentMarker(evidence.Body); err != nil || !found {
		t.Fatalf("generated failure evidence marker = (found=%t, err=%v), want a valid marker", found, err)
	}
	state := IncidentState{
		WorkflowID: 7, WorkflowName: "CI", Status: StatusFailing,
		FirstFailure: failure, LatestFailure: failure, Latest: failure,
	}
	body, err := RenderBodyChecked(repo, state, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(body, managedEnd); got != 1 {
		t.Fatalf("managed end marker count = %d, want exactly one", got)
	}
	if _, err := ParseBody(repo, body); err != nil {
		t.Fatalf("generated issue body did not parse: %v", err)
	}

	issue := IssueSnapshot{
		Number: 12, State: "open", AuthorLogin: "watcher[bot]", Title: incidentTitle("CI"), Body: body,
		Labels:   []string{ManagedLabel, FailingLabel},
		Comments: []CommentSnapshot{{ID: 1, AuthorLogin: "watcher[bot]", Body: evidence.Body}},
	}
	recovery := testAttempt(52, "success", "2026-11-28T11:00:00Z")
	change, err := ReconcileEvent(repo, "watcher[bot]", recovery, []IssueSnapshot{issue})
	if err != nil {
		t.Fatal(err)
	}
	if change.Action != ActionUpdate || change.Status != StatusRecovered || len(change.Comments) != 1 || change.Comments[0].Marker != recoveryComment(recovery).Marker {
		t.Fatalf("subsequent recovery was not reconciled: %#v", change)
	}
	if parsed, err := ParseBody(repo, change.Body); err != nil || parsed.Status != StatusRecovered {
		t.Fatalf("recovered issue body = (%#v, %v), want parseable recovered state", parsed, err)
	}
}

func TestRenderBodyBoundsFailedJobMetadata(t *testing.T) {
	t.Parallel()

	attempt := testAttempt(51, "failure", "2026-11-28T10:00:00Z")
	attempt.FailedJobs = make([]string, 80)
	for i := range attempt.FailedJobs {
		attempt.FailedJobs[i] = "matrix job " + strconv.Itoa(i) + " " + strings.Repeat("x", 500)
	}
	attempt.FailedJobs[0] = strings.Repeat("界", 250)
	state := IncidentState{
		WorkflowID: 7, WorkflowName: "CI", Status: StatusFailing,
		FirstFailure: attempt, LatestFailure: attempt, Latest: attempt,
	}
	repo := RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}
	body, err := RenderBodyChecked(repo, state, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(body) > 20_000 {
		t.Fatalf("managed body grew to %d bytes for 80 failed jobs", len(body))
	}
	if !strings.Contains(body, "additional failed-job details omitted") {
		t.Fatal("managed body did not indicate truncated job details")
	}
	parsed, err := ParseBody(repo, body)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.FirstFailure.FailedJobs) == 0 || len(parsed.Latest.FailedJobs) != 0 {
		t.Fatal("first-failure evidence was not retained or was duplicated into the latest-event cursor")
	}
	if !parsed.FirstFailure.FailedJobsTruncated || len(parsed.FirstFailure.FailedJobs) > 25 {
		t.Fatal("first-failure job metadata was not bounded for evidence retry")
	}
	if !parsed.LatestFailure.FailedJobsTruncated {
		t.Fatal("persisted state did not record that failed-job details were truncated")
	}
	if len(parsed.LatestFailure.FailedJobs) > 25 {
		t.Fatalf("persisted latest failure retained %d job names, want at most 25", len(parsed.LatestFailure.FailedJobs))
	}
	for _, job := range parsed.LatestFailure.FailedJobs {
		if len(job) > 128 {
			t.Fatalf("persisted job name has %d bytes, want at most 128", len(job))
		}
		if !utf8.ValidString(job) {
			t.Fatalf("persisted job name is not valid UTF-8: %q", job)
		}
	}
	comment := failureComment(attempt)
	if len(comment.Body) > 6_000 || !strings.Contains(comment.Body, "additional failed-job details omitted") {
		t.Fatalf("failure comment size or truncation notice is missing: size=%d", len(comment.Body))
	}
}

func TestHumanCommentCannotDeduplicateAppFailureEvidence(t *testing.T) {
	repo := RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}
	failure := testAttempt(1, "failure", "2026-11-28T10:00:00Z")
	state := IncidentState{WorkflowID: 7, WorkflowName: "CI", Status: StatusFailing, FirstFailure: failure, Latest: failure, LatestFailure: failure}
	body, err := RenderBodyChecked(repo, state, "")
	if err != nil {
		t.Fatal(err)
	}
	issue := IssueSnapshot{
		Number: 12, State: "open", AuthorLogin: "watcher[bot]", Title: incidentTitle("CI"), Body: body,
		Labels: []string{ManagedLabel, FailingLabel}, Comments: []CommentSnapshot{{ID: 1, AuthorLogin: "maintainer", Body: failureComment(failure).Body}},
	}

	change, err := ReconcileEvent(repo, "watcher[bot]", failure, []IssueSnapshot{issue})
	if err != nil {
		t.Fatal(err)
	}
	if change.Action != ActionUpdate || len(change.Comments) != 1 || change.Comments[0].Marker != failureMarker(failure) {
		t.Fatalf("human comment incorrectly deduplicated App evidence: %#v", change)
	}
}

func TestReconcileEventTransitionsRecoveryAndRegression(t *testing.T) {
	repo := RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}
	first := testAttempt(1, "failure", "2026-11-28T10:00:00Z")
	state := IncidentState{WorkflowID: 7, WorkflowName: "CI", Status: StatusFailing, FirstFailure: first, Latest: first, LatestFailure: first}
	body, err := RenderBodyChecked(repo, state, "")
	if err != nil {
		t.Fatal(err)
	}
	failure := failureComment(first)
	issue := IssueSnapshot{Number: 12, State: "open", AuthorLogin: "watcher[bot]", Title: incidentTitle("CI"), Body: body, Labels: []string{ManagedLabel, FailingLabel}, Comments: []CommentSnapshot{{ID: 1, AuthorLogin: "watcher[bot]", Body: failure.Body}}}

	recovery := testAttempt(2, "success", "2026-11-28T11:00:00Z")
	change, err := ReconcileEvent(repo, "watcher[bot]", recovery, []IssueSnapshot{issue})
	if err != nil {
		t.Fatal(err)
	}
	if change.Action != ActionUpdate || change.Status != StatusRecovered || !hasLabel(change.AddLabels, RecoveredLabel) || !hasLabel(change.RemoveLabels, FailingLabel) {
		t.Fatalf("recovery change = %#v", change)
	}
	if len(change.Comments) != 1 || !strings.Contains(change.Comments[0].Marker, recoveryPrefix) {
		t.Fatalf("recovery comments = %#v", change.Comments)
	}

	issue.Body = change.Body
	issue.Labels = []string{ManagedLabel, RecoveredLabel}
	issue.Comments = append(issue.Comments, CommentSnapshot{ID: 2, AuthorLogin: "watcher[bot]", Body: change.Comments[0].Body})
	regression := testAttempt(3, "failure", "2026-11-28T12:00:00Z")
	change, err = ReconcileEvent(repo, "watcher[bot]", regression, []IssueSnapshot{issue})
	if err != nil {
		t.Fatal(err)
	}
	if change.Action != ActionUpdate || change.Status != StatusFailing || !hasLabel(change.AddLabels, FailingLabel) || !hasLabel(change.RemoveLabels, RecoveredLabel) {
		t.Fatalf("regression change = %#v", change)
	}
	if len(change.Comments) != 1 || !strings.Contains(change.Comments[0].Body, "A workflow failure was observed.") {
		t.Fatalf("regression comments = %#v", change.Comments)
	}
}

func TestReconcileEventPreservesMaintainerBodyContent(t *testing.T) {
	repo := RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}
	first := testAttempt(1, "failure", "2026-11-28T10:00:00Z")
	state := IncidentState{WorkflowID: 7, WorkflowName: "CI", Status: StatusFailing, FirstFailure: first, Latest: first, LatestFailure: first}
	body, err := RenderBodyChecked(repo, state, "")
	if err != nil {
		t.Fatal(err)
	}
	body += "\n\n## Root cause\nHuman investigation notes stay here."
	issue := IssueSnapshot{Number: 12, State: "open", AuthorLogin: "watcher[bot]", Title: "Maintainer title", Body: body, Labels: []string{ManagedLabel, FailingLabel}, Comments: []CommentSnapshot{{ID: 1, AuthorLogin: "watcher[bot]", Body: failureComment(first).Body}}}

	next := testAttempt(2, "failure", "2026-11-28T11:00:00Z")
	change, err := ReconcileEvent(repo, "watcher[bot]", next, []IssueSnapshot{issue})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(change.Body, "## Root cause\nHuman investigation notes stay here.") {
		t.Fatalf("maintainer content was not preserved: %q", change.Body)
	}
	if change.Title != issue.Title {
		t.Fatalf("maintainer title = %q, got %q", issue.Title, change.Title)
	}
}

func TestReconcileEventSkipsMultipleOpenIncidents(t *testing.T) {
	repo := RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}
	failure := testAttempt(1, "failure", "2026-11-28T10:00:00Z")
	state := IncidentState{WorkflowID: 7, WorkflowName: "CI", Status: StatusFailing, FirstFailure: failure, Latest: failure, LatestFailure: failure}
	body, err := RenderBodyChecked(repo, state, "")
	if err != nil {
		t.Fatal(err)
	}
	first := IssueSnapshot{Number: 12, State: "open", AuthorLogin: "watcher[bot]", Title: incidentTitle("CI"), Body: body}
	second := first
	second.Number = 13

	change, err := ReconcileEvent(repo, "watcher[bot]", testAttempt(2, "failure", "2026-11-28T11:00:00Z"), []IssueSnapshot{first, second})
	if err != nil {
		t.Fatal(err)
	}
	if change.Action != ActionNoop || change.Diagnostic == "" {
		t.Fatalf("multiple open incidents were not skipped with a diagnostic: %#v", change)
	}
}

func testAttempt(runID int64, conclusion, startedAt string) RunAttempt {
	started, _ := time.Parse(time.RFC3339, startedAt)
	attempt := RunAttempt{
		WorkflowID: 7, WorkflowName: "CI", RunID: runID, RunNumber: int(runID), Attempt: 1,
		Event: "push", HeadBranch: "main", Conclusion: conclusion, HeadSHA: strings.Repeat("a", 40),
		HTMLURL:   "https://github.com/orang-gaboets/octostate/actions/runs/" + strconv.FormatInt(runID, 10) + "/attempts/1",
		StartedAt: started, CompletedAt: started.Add(time.Minute), JobDataAvailable: true,
	}
	if IsFailureConclusion(conclusion) {
		attempt.FailedJobs = []string{"test"}
	}
	return attempt
}
