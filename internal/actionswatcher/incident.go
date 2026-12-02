// Package actionswatcher plans event-scoped workflow incident changes.
package actionswatcher

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// ManagedLabel identifies issues owned by Actions Watcher.
	ManagedLabel = "actions-watcher"
	// FailingLabel marks an incident whose latest observed attempt failed.
	FailingLabel = "workflow: failing"
	// RecoveredLabel marks an incident with a later successful attempt.
	RecoveredLabel = "workflow: recovered"
	managedStart   = "<!-- actions-watcher:managed:start -->"
	managedEnd     = "<!-- actions-watcher:managed:end -->"
	identityPrefix = "<!-- actions-watcher:v1 "
	statePrefix    = "<!-- actions-watcher:state:v1 "
	failurePrefix  = "<!-- actions-watcher:failure:v1 "
	recoveryPrefix = "<!-- actions-watcher:recovery:v1 "
)

var monitoredWorkflowPaths = map[string]string{
	"CI":                          ".github/workflows/ci.yml",
	"CodeQL Security":             ".github/workflows/codeql.yml",
	"Go vulnerability monitoring": ".github/workflows/govulncheck.yml",
	"Go toolchain remediation":    ".github/workflows/go-toolchain-remediation.yml",
	"Release Please":              ".github/workflows/release-please.yml",
	"Contributor showcase":        ".github/workflows/contributors.yml",
	"Trusted Live Integration":    ".github/workflows/live-integration.yml",
}

// RepositoryIdentity contains the stable ID and name used to scope watcher issues.
type RepositoryIdentity struct {
	ID    int64
	Owner string
	Name  string
}

// RunAttempt is the trusted workflow run attempt used for ordering and evidence.
type RunAttempt struct {
	WorkflowID       int64     `json:"workflow_id"`
	WorkflowName     string    `json:"workflow_name"`
	RunID            int64     `json:"run_id"`
	RunNumber        int       `json:"run_number"`
	Attempt          int       `json:"attempt"`
	Event            string    `json:"event"`
	HeadBranch       string    `json:"head_branch"`
	Conclusion       string    `json:"conclusion"`
	HeadSHA          string    `json:"head_sha"`
	HTMLURL          string    `json:"html_url"`
	StartedAt        time.Time `json:"started_at"`
	CompletedAt      time.Time `json:"completed_at"`
	FailedJobs       []string  `json:"failed_jobs,omitempty"`
	JobDataAvailable bool      `json:"job_data_available"`
}

// CommentSnapshot contains the author and body needed to deduplicate App comments.
type CommentSnapshot struct {
	ID          int64
	AuthorLogin string
	Body        string
}

// IssueSnapshot contains the incident state needed to plan a safe update.
type IssueSnapshot struct {
	Number      int
	State       string
	ClosedAt    *time.Time
	AuthorLogin string
	Title       string
	Body        string
	Labels      []string
	Comments    []CommentSnapshot
}

// IncidentStatus is the latest incident state inferred from completed attempts.
type IncidentStatus string

const (
	// StatusFailing means the latest observed attempt failed.
	StatusFailing IncidentStatus = "failing"
	// StatusRecovered means a successful attempt followed the latest failure.
	StatusRecovered IncidentStatus = "recovered"
)

// IssueAction identifies the issue operation planned for an event.
type IssueAction string

const (
	// ActionNoop means no issue mutation is required.
	ActionNoop IssueAction = "noop"
	// ActionCreate means a new incident issue should be created.
	ActionCreate IssueAction = "create"
	// ActionUpdate means an existing open incident should be updated.
	ActionUpdate IssueAction = "update"
)

// IncidentState stores the attempt cursors for one workflow incident.
type IncidentState struct {
	WorkflowID          int64          `json:"workflow_id"`
	WorkflowName        string         `json:"workflow_name"`
	Status              IncidentStatus `json:"status"`
	FirstFailure        RunAttempt     `json:"first_failure"`
	LatestFailure       RunAttempt     `json:"latest_failure"`
	Latest              RunAttempt     `json:"latest"`
	PreviousIssueNumber int            `json:"previous_issue_number,omitempty"`
}

// ManagedComment is an App-authored evidence comment with a deduplication marker.
type ManagedComment struct {
	Marker string
	Body   string
}

// IssueChange describes the single incident mutation planned for an event.
type IssueChange struct {
	Action              IssueAction
	WorkflowID          int64
	WorkflowName        string
	IssueNumber         int
	PreviousIssueNumber int
	Title               string
	Body                string
	Status              IncidentStatus
	AddLabels           []string
	RemoveLabels        []string
	Comments            []ManagedComment
	Diagnostic          string
}

// IsMonitoredWorkflow reports whether a workflow belongs to the fixed allowlist.
func IsMonitoredWorkflow(name string) bool {
	_, ok := monitoredWorkflowPaths[name]
	return ok
}

// IsEligibleEvent reports whether the source event is tracked by Actions Watcher.
func IsEligibleEvent(event string) bool {
	return event == "push" || event == "schedule" || event == "workflow_dispatch"
}

// IsFailureConclusion reports whether an attempt conclusion represents failure.
func IsFailureConclusion(conclusion string) bool {
	return conclusion == "failure" || conclusion == "timed_out" || conclusion == "startup_failure"
}

// WorkflowPath returns the trusted repository path for an allowlisted workflow.
func WorkflowPath(name string) string {
	return monitoredWorkflowPaths[name]
}

// ReconcileEvent plans changes for one trusted, completed workflow attempt.
func ReconcileEvent(repo RepositoryIdentity, appLogin string, attempt RunAttempt, issues []IssueSnapshot) (IssueChange, error) {
	if err := validateAttempt(repo, attempt); err != nil {
		return IssueChange{}, err
	}
	if !strings.HasSuffix(appLogin, "[bot]") || strings.TrimSpace(appLogin) != appLogin {
		return IssueChange{}, errors.New("expected GitHub App bot login is invalid")
	}
	open, closed, err := managedIssuesForWorkflow(repo, appLogin, attempt, issues)
	if err != nil {
		return IssueChange{}, err
	}
	if len(open) > 1 {
		return IssueChange{Action: ActionNoop, WorkflowName: attempt.WorkflowName, Diagnostic: "multiple open watcher incidents; skipped workflow"}, nil
	}
	if len(open) == 1 {
		return updateOpenIssue(repo, appLogin, attempt, open[0], issues)
	}
	if !IsFailureConclusion(attempt.Conclusion) {
		return IssueChange{Action: ActionNoop, WorkflowName: attempt.WorkflowName}, nil
	}
	if len(closed) > 0 {
		previous := closed[len(closed)-1]
		state, err := ParseBody(repo, previous.Body)
		if err != nil {
			return IssueChange{}, fmt.Errorf("read previous incident #%d: %w", previous.Number, err)
		}
		if previous.ClosedAt == nil {
			return IssueChange{}, fmt.Errorf("closed incident #%d has no closure timestamp", previous.Number)
		}
		if !attempt.StartedAt.After(*previous.ClosedAt) || !attemptLess(state.Latest, attempt) {
			return IssueChange{Action: ActionNoop, WorkflowName: attempt.WorkflowName, Diagnostic: "failure is not newer than the last closed incident; skipped workflow"}, nil
		}
		return createIssue(repo, attempt, previous.Number)
	}
	return createIssue(repo, attempt, 0)
}

func updateOpenIssue(repo RepositoryIdentity, appLogin string, attempt RunAttempt, issue IssueSnapshot, issues []IssueSnapshot) (IssueChange, error) {
	state, err := ParseBody(repo, issue.Body)
	if err != nil {
		return IssueChange{}, fmt.Errorf("read incident #%d: %w", issue.Number, err)
	}
	if state.WorkflowID != attempt.WorkflowID || state.WorkflowName != attempt.WorkflowName {
		return IssueChange{}, fmt.Errorf("incident #%d identifies a different workflow", issue.Number)
	}
	change := IssueChange{
		Action: ActionNoop, WorkflowID: attempt.WorkflowID, WorkflowName: attempt.WorkflowName,
		IssueNumber: issue.Number, Title: issue.Title, Body: issue.Body, Status: state.Status,
	}
	if diagnostic, err := previousClosureDiagnostic(repo, appLogin, attempt, state, issues); err != nil {
		return IssueChange{}, err
	} else if diagnostic != "" {
		change.Diagnostic = diagnostic
		return change, nil
	}
	if issue.State != "open" || issue.AuthorLogin != appLogin {
		return IssueChange{}, fmt.Errorf("incident #%d is not an open App-owned issue", issue.Number)
	}
	knownFailures, err := failureMarkers(issue.Comments, appLogin, attempt.WorkflowID)
	if err != nil {
		return IssueChange{}, fmt.Errorf("read failure comments on issue #%d: %w", issue.Number, err)
	}
	if attemptKey(state.FirstFailure) != attemptKey(attempt) && !knownFailures[failureMarker(state.FirstFailure)] {
		change.Comments = append(change.Comments, failureComment(state.FirstFailure))
		knownFailures[failureMarker(state.FirstFailure)] = true
	}
	if skip, diagnostic := appendFailureEvidence(&change, attempt, state, knownFailures); skip {
		change.Diagnostic = diagnostic
		if len(change.Comments) > 0 {
			change.Action = ActionUpdate
		}
		return change, nil
	}

	if !attemptLess(state.Latest, attempt) {
		if len(change.Comments) > 0 {
			change.Action = ActionUpdate
		}
		return change, nil
	}

	state, transitions := advanceIncidentState(state, attempt, issue.Comments, appLogin)
	change.Comments = append(change.Comments, transitions...)
	change.Status = state.Status
	change.Body, err = RenderBodyChecked(repo, state, issue.Body)
	if err != nil {
		return IssueChange{}, err
	}
	change.AddLabels, change.RemoveLabels = desiredLabelDelta(issue.Labels, state.Status)
	if change.Body != issue.Body || len(change.AddLabels) > 0 || len(change.RemoveLabels) > 0 || len(change.Comments) > 0 {
		change.Action = ActionUpdate
	}
	return change, nil
}

func previousClosureDiagnostic(repo RepositoryIdentity, appLogin string, attempt RunAttempt, state IncidentState, issues []IssueSnapshot) (string, error) {
	if state.PreviousIssueNumber == 0 {
		return "", nil
	}
	previous, ok := findIssue(issues, state.PreviousIssueNumber)
	if !ok || previous.State != "closed" || previous.ClosedAt == nil || previous.AuthorLogin != appLogin {
		return "", errors.New("open incident references a missing or non-closed previous issue")
	}
	previousState, err := ParseBody(repo, previous.Body)
	if err != nil || previousState.WorkflowID != state.WorkflowID || previousState.WorkflowName != state.WorkflowName {
		return "", errors.New("open incident previous issue does not match its workflow identity")
	}
	if !attempt.StartedAt.After(*previous.ClosedAt) {
		return "event predates the previous incident closure; skipped workflow", nil
	}
	return "", nil
}

func appendFailureEvidence(change *IssueChange, attempt RunAttempt, state IncidentState, knownFailures map[string]bool) (bool, string) {
	if !IsFailureConclusion(attempt.Conclusion) || knownFailures[failureMarker(attempt)] {
		return false, ""
	}
	if attemptKey(state.FirstFailure) != attemptKey(attempt) && !attemptLess(state.FirstFailure, attempt) {
		return true, "failure predates this incident; skipped evidence"
	}
	change.Comments = append(change.Comments, failureComment(attempt))
	return false, ""
}

func advanceIncidentState(state IncidentState, attempt RunAttempt, comments []CommentSnapshot, appLogin string) (IncidentState, []ManagedComment) {
	state.Latest = attempt
	if IsFailureConclusion(attempt.Conclusion) {
		state.Status = StatusFailing
		if attemptLess(state.LatestFailure, attempt) {
			state.LatestFailure = attempt
		}
		return state, nil
	}
	if state.Status != StatusFailing {
		return state, nil
	}
	state.Status = StatusRecovered
	transition := recoveryComment(attempt)
	if hasCommentMarker(comments, transition.Marker, appLogin) {
		return state, nil
	}
	return state, []ManagedComment{transition}
}

func createIssue(repo RepositoryIdentity, attempt RunAttempt, previousIssue int) (IssueChange, error) {
	state := IncidentState{
		WorkflowID: attempt.WorkflowID, WorkflowName: attempt.WorkflowName, Status: StatusFailing,
		FirstFailure: attempt, LatestFailure: attempt, Latest: attempt, PreviousIssueNumber: previousIssue,
	}
	body, err := RenderBodyChecked(repo, state, "")
	if err != nil {
		return IssueChange{}, err
	}
	return IssueChange{
		Action: ActionCreate, WorkflowID: attempt.WorkflowID, WorkflowName: attempt.WorkflowName,
		PreviousIssueNumber: previousIssue, Title: incidentTitle(attempt.WorkflowName), Body: body,
		Status:    StatusFailing,
		AddLabels: []string{ManagedLabel, FailingLabel}, Comments: []ManagedComment{failureComment(attempt)},
	}, nil
}

func managedIssuesForWorkflow(repo RepositoryIdentity, appLogin string, attempt RunAttempt, issues []IssueSnapshot) ([]IssueSnapshot, []IssueSnapshot, error) {
	var open, closed []IssueSnapshot
	for _, issue := range issues {
		if !strings.Contains(issue.Body, identityPrefix) {
			continue
		}
		id, name, err := ParseIdentity(repo, issue.Body)
		if err != nil {
			if strings.Contains(issue.Body, fmt.Sprintf("workflow_id=%d ", attempt.WorkflowID)) {
				return nil, nil, fmt.Errorf("issue #%d has an invalid watcher identity: %w", issue.Number, err)
			}
			continue
		}
		if id != attempt.WorkflowID || name != attempt.WorkflowName {
			if issue.AuthorLogin == appLogin && (id == attempt.WorkflowID || name == attempt.WorkflowName) {
				return nil, nil, fmt.Errorf("issue #%d has a mismatched watcher workflow identity", issue.Number)
			}
			continue
		}
		if issue.AuthorLogin != appLogin {
			return nil, nil, fmt.Errorf("issue #%d has watcher identity but is not authored by %q", issue.Number, appLogin)
		}
		if issue.Number <= 0 || (issue.State != "open" && issue.State != "closed") {
			return nil, nil, fmt.Errorf("issue #%d has an invalid number or state", issue.Number)
		}
		if _, err := ParseBody(repo, issue.Body); err != nil {
			return nil, nil, fmt.Errorf("issue #%d has invalid managed state: %w", issue.Number, err)
		}
		if issue.State == "closed" {
			if issue.ClosedAt == nil {
				return nil, nil, fmt.Errorf("closed incident #%d has no closure timestamp", issue.Number)
			}
			closed = append(closed, issue)
		} else {
			open = append(open, issue)
		}
	}
	sort.Slice(closed, func(i, j int) bool {
		if closed[i].ClosedAt.Equal(*closed[j].ClosedAt) {
			return closed[i].Number < closed[j].Number
		}
		return closed[i].ClosedAt.Before(*closed[j].ClosedAt)
	})
	return open, closed, nil
}

// RenderBodyChecked renders the managed region while preserving surrounding issue text.
func RenderBodyChecked(repo RepositoryIdentity, state IncidentState, existing string) (string, error) {
	encoded, err := json.Marshal(state)
	if err != nil {
		return "", fmt.Errorf("encode incident state: %w", err)
	}
	stateMarker := statePrefix + base64.RawURLEncoding.EncodeToString(encoded) + " -->"
	managed := renderManaged(state, stateMarker)
	if existing == "" {
		identity := identityMarker(repo, state.WorkflowID, state.WorkflowName)
		return identity + "\n\n" + managedStart + "\n" + managed + "\n" + managedEnd + "\n\n## Maintainer investigation\n\n_Add investigation notes here._", nil
	}
	if strings.Count(existing, identityPrefix) != 1 || strings.Count(existing, managedStart) != 1 || strings.Count(existing, managedEnd) != 1 {
		return "", errors.New("managed issue must contain one identity marker and one managed region")
	}
	identity, name, err := ParseIdentity(repo, existing)
	if err != nil || identity != state.WorkflowID || name != state.WorkflowName {
		return "", errors.New("managed issue identity does not match the target workflow")
	}
	start := strings.Index(existing, managedStart)
	contentStart := start + len(managedStart)
	endRel := strings.Index(existing[contentStart:], managedEnd)
	if start < 0 || endRel < 0 {
		return "", errors.New("managed issue markers are missing or out of order")
	}
	end := contentStart + endRel
	return existing[:contentStart] + "\n" + managed + "\n" + existing[end:], nil
}

// ParseBody validates and returns the persisted state from a watcher issue.
func ParseBody(repo RepositoryIdentity, body string) (IncidentState, error) {
	workflowID, workflowName, err := ParseIdentity(repo, body)
	if err != nil {
		return IncidentState{}, err
	}
	state, err := ParseStateMarker(repo, body)
	if err != nil {
		return IncidentState{}, err
	}
	if state.WorkflowID != workflowID || state.WorkflowName != workflowName {
		return IncidentState{}, errors.New("managed issue state does not match its identity")
	}
	return state, nil
}

// ParseStateMarker validates and returns the persisted state independently of the body identity.
func ParseStateMarker(repo RepositoryIdentity, body string) (IncidentState, error) {
	state, err := parseManagedState(body)
	if err != nil {
		return IncidentState{}, err
	}
	if err := validateIncidentState(repo, state.WorkflowID, state.WorkflowName, state); err != nil {
		return IncidentState{}, err
	}
	return state, nil
}

func parseManagedState(body string) (IncidentState, error) {
	if strings.Count(body, managedStart) != 1 || strings.Count(body, managedEnd) != 1 {
		return IncidentState{}, errors.New("managed issue body markers are missing or duplicated")
	}
	start := strings.Index(body, managedStart) + len(managedStart)
	end := strings.Index(body, managedEnd)
	if end < start {
		return IncidentState{}, errors.New("managed issue body markers are out of order")
	}
	var marker string
	for _, line := range strings.Split(body[start:end], "\n") {
		if strings.HasPrefix(line, statePrefix) {
			if marker != "" || !strings.HasSuffix(line, " -->") {
				return IncidentState{}, errors.New("managed issue state marker is malformed or duplicated")
			}
			marker = strings.TrimSuffix(strings.TrimPrefix(line, statePrefix), " -->")
		}
	}
	if marker == "" {
		return IncidentState{}, errors.New("managed issue state marker is missing")
	}
	decoded, err := base64.RawURLEncoding.DecodeString(marker)
	if err != nil {
		return IncidentState{}, errors.New("managed issue state marker is invalid")
	}
	var state IncidentState
	if err := json.Unmarshal(decoded, &state); err != nil {
		return IncidentState{}, errors.New("managed issue state marker is invalid JSON")
	}
	return state, nil
}

func validateIncidentState(repo RepositoryIdentity, workflowID int64, workflowName string, state IncidentState) error {
	if state.WorkflowID != workflowID || state.WorkflowName != workflowName || state.Status != StatusFailing && state.Status != StatusRecovered {
		return errors.New("managed issue state does not match its identity")
	}
	if !validPersistedAttempt(repo, state.FirstFailure) || !IsFailureConclusion(state.FirstFailure.Conclusion) ||
		!validPersistedAttempt(repo, state.LatestFailure) || !IsFailureConclusion(state.LatestFailure.Conclusion) ||
		!validPersistedAttempt(repo, state.Latest) ||
		state.FirstFailure.WorkflowID != workflowID || state.LatestFailure.WorkflowID != workflowID || state.Latest.WorkflowID != workflowID ||
		state.FirstFailure.WorkflowName != workflowName || state.LatestFailure.WorkflowName != workflowName || state.Latest.WorkflowName != workflowName {
		return errors.New("managed issue contains an invalid attempt cursor")
	}
	if !state.FirstFailure.JobDataAvailable && len(state.FirstFailure.FailedJobs) > 0 ||
		!state.LatestFailure.JobDataAvailable && len(state.LatestFailure.FailedJobs) > 0 {
		return errors.New("managed issue contains failed-job names marked unavailable")
	}
	if attemptLess(state.LatestFailure, state.FirstFailure) || attemptLess(state.Latest, state.LatestFailure) ||
		(state.Status == StatusFailing && !IsFailureConclusion(state.Latest.Conclusion)) ||
		(state.Status == StatusRecovered && (state.Latest.Conclusion != "success" || !attemptLess(state.LatestFailure, state.Latest))) {
		return errors.New("managed issue status does not match its attempt cursors")
	}
	if state.PreviousIssueNumber < 0 {
		return errors.New("managed issue has an invalid previous-incident number")
	}
	return nil
}

// ParseIdentity returns the repository-scoped workflow identity from an issue body.
func ParseIdentity(repo RepositoryIdentity, body string) (int64, string, error) {
	var marker string
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, identityPrefix) {
			if marker != "" {
				return 0, "", errors.New("managed issue has duplicate identity markers")
			}
			marker = line
		}
	}
	if marker == "" || !strings.HasSuffix(marker, " -->") {
		return 0, "", errors.New("managed issue identity marker is missing or malformed")
	}
	identity := strings.TrimSuffix(strings.TrimPrefix(marker, identityPrefix), " -->")
	repoField, rest, ok := strings.Cut(identity, " ")
	workflowField, nameField, hasName := strings.Cut(rest, " ")
	if !ok || !hasName || !strings.HasPrefix(repoField, "repo_id=") || !strings.HasPrefix(workflowField, "workflow_id=") || !strings.HasPrefix(nameField, "workflow_name=") {
		return 0, "", errors.New("managed issue identity fields are malformed")
	}
	repoID, err := strconv.ParseInt(strings.TrimPrefix(repoField, "repo_id="), 10, 64)
	if err != nil || repoID != repo.ID {
		return 0, "", errors.New("managed issue repository identity does not match")
	}
	workflowID, err := strconv.ParseInt(strings.TrimPrefix(workflowField, "workflow_id="), 10, 64)
	if err != nil || workflowID <= 0 {
		return 0, "", errors.New("managed issue workflow ID is invalid")
	}
	workflowName, err := strconv.Unquote(strings.TrimPrefix(nameField, "workflow_name="))
	if err != nil || !IsMonitoredWorkflow(workflowName) {
		return 0, "", errors.New("managed issue workflow name is invalid")
	}
	return workflowID, workflowName, nil
}

func validateAttempt(repo RepositoryIdentity, attempt RunAttempt) error {
	if repo.ID <= 0 || repo.Owner == "" || repo.Name == "" || attempt.WorkflowID <= 0 || attempt.RunID <= 0 || attempt.RunNumber <= 0 || attempt.Attempt <= 0 {
		return errors.New("repository or workflow run identity is incomplete")
	}
	if !IsMonitoredWorkflow(attempt.WorkflowName) || attempt.HeadBranch != "main" || !IsEligibleEvent(attempt.Event) {
		return errors.New("workflow run is not eligible for incident tracking")
	}
	if !IsFailureConclusion(attempt.Conclusion) && attempt.Conclusion != "success" {
		return errors.New("workflow conclusion is not eligible for incident tracking")
	}
	if attempt.StartedAt.IsZero() || attempt.CompletedAt.IsZero() || attempt.CompletedAt.Before(attempt.StartedAt) || attempt.HeadSHA == "" || !validRunURL(repo, attempt) {
		return errors.New("workflow run attempt has invalid metadata")
	}
	return nil
}

func validPersistedAttempt(repo RepositoryIdentity, attempt RunAttempt) bool {
	return attempt.WorkflowID > 0 && attempt.RunID > 0 && attempt.RunNumber > 0 && attempt.Attempt > 0 &&
		IsEligibleEvent(attempt.Event) &&
		attempt.HeadBranch == "main" && !attempt.StartedAt.IsZero() && !attempt.CompletedAt.IsZero() &&
		!attempt.CompletedAt.Before(attempt.StartedAt) && attempt.HeadSHA != "" && validRunURL(repo, attempt)
}

func validRunURL(repo RepositoryIdentity, attempt RunAttempt) bool {
	u, err := url.Parse(attempt.HTMLURL)
	if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, "github.com") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	base := fmt.Sprintf("/%s/%s/actions/runs/%d", repo.Owner, repo.Name, attempt.RunID)
	return strings.EqualFold(u.Path, fmt.Sprintf("%s/attempts/%d", base, attempt.Attempt))
}

func renderManaged(state IncidentState, marker string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## Current status\n\n- Workflow: **%s**\n- Branch: `main`\n- Latest observed status: **%s**\n", escapeInline(state.WorkflowName), strings.ToUpper(string(state.Status)))
	fmt.Fprintf(&b, "- First failure: %s\n- Latest failure: %s\n", formatTime(state.FirstFailure.StartedAt), formatTime(state.LatestFailure.StartedAt))
	fmt.Fprintf(&b, "- Latest failed run: %s\n- Commit: `%s`\n- Failed jobs: %s\n", renderRunLink(state.LatestFailure), escapeInline(state.LatestFailure.HeadSHA), renderJobs(state.LatestFailure))
	if state.Status == StatusRecovered {
		fmt.Fprintf(&b, "- Latest observed recovery: %s at %s\n", renderRunLink(state.Latest), formatTime(state.Latest.StartedAt))
	} else {
		b.WriteString("- Latest observed recovery: none\n")
	}
	if state.PreviousIssueNumber > 0 {
		fmt.Fprintf(&b, "- Previous closed incident: #%d\n", state.PreviousIssueNumber)
	}
	b.WriteString("- A successful run is observed recovery, not proof that the root cause is fixed.\n")
	b.WriteString(marker)
	return b.String()
}

func failureMarkers(comments []CommentSnapshot, appLogin string, workflowID int64) (map[string]bool, error) {
	markers := make(map[string]bool)
	for _, comment := range comments {
		if comment.AuthorLogin != appLogin || !strings.Contains(comment.Body, failurePrefix) {
			continue
		}
		marker, err := commentMarker(comment.Body, failurePrefix)
		if err != nil {
			return nil, err
		}
		fields := strings.Fields(strings.TrimSuffix(strings.TrimPrefix(marker, failurePrefix), " -->"))
		if len(fields) != 3 || fields[0] != fmt.Sprintf("workflow_id=%d", workflowID) {
			return nil, errors.New("failure comment marker belongs to another workflow or is malformed")
		}
		seen := make(map[string]bool, 2)
		for _, field := range fields[1:] {
			key, raw, ok := strings.Cut(field, "=")
			value, parseErr := strconv.ParseInt(raw, 10, 64)
			if !ok || (key != "run_id" && key != "attempt") || seen[key] || parseErr != nil || value <= 0 {
				return nil, errors.New("failure comment marker has an invalid run identity")
			}
			seen[key] = true
		}
		if !seen["run_id"] || !seen["attempt"] {
			return nil, errors.New("failure comment marker is missing run identity fields")
		}
		markers[marker] = true
	}
	return markers, nil
}

func failureMarker(attempt RunAttempt) string {
	return fmt.Sprintf("%sworkflow_id=%d run_id=%d attempt=%d -->", failurePrefix, attempt.WorkflowID, attempt.RunID, attempt.Attempt)
}

func failureComment(attempt RunAttempt) ManagedComment {
	marker := failureMarker(attempt)
	var b strings.Builder
	b.WriteString("A workflow failure was observed.\n\n")
	fmt.Fprintf(&b, "- Run: %s\n- Started (UTC): %s\n- Commit: `%s`\n- Failed jobs: %s\n\n", renderRunLink(attempt), formatTime(attempt.StartedAt), escapeInline(attempt.HeadSHA), renderJobs(attempt))
	b.WriteString(marker)
	return ManagedComment{Marker: marker, Body: b.String()}
}

func recoveryComment(attempt RunAttempt) ManagedComment {
	marker := fmt.Sprintf("%sworkflow_id=%d run_id=%d attempt=%d -->", recoveryPrefix, attempt.WorkflowID, attempt.RunID, attempt.Attempt)
	body := fmt.Sprintf("Observed a successful run after the latest failure: %s. This records an observed recovery and does not prove the root cause is fixed.\n\n%s", renderRunLink(attempt), marker)
	return ManagedComment{Marker: marker, Body: body}
}

func commentMarker(body, prefix string) (string, error) {
	var found string
	for _, line := range strings.Split(body, "\n") {
		if !strings.Contains(line, prefix) {
			continue
		}
		if found != "" || !strings.HasPrefix(line, prefix) || !strings.HasSuffix(line, " -->") {
			return "", errors.New("watcher comment marker is malformed or duplicated")
		}
		found = line
	}
	if found == "" {
		return "", errors.New("watcher comment marker is missing")
	}
	return found, nil
}

func hasCommentMarker(comments []CommentSnapshot, marker, appLogin string) bool {
	for _, comment := range comments {
		if comment.AuthorLogin == appLogin && strings.Contains(comment.Body, marker) {
			return true
		}
	}
	return false
}

func desiredLabelDelta(labels []string, status IncidentStatus) (add, remove []string) {
	want, other := FailingLabel, RecoveredLabel
	if status == StatusRecovered {
		want, other = RecoveredLabel, FailingLabel
	}
	if !hasLabel(labels, ManagedLabel) {
		add = append(add, ManagedLabel)
	}
	if !hasLabel(labels, want) {
		add = append(add, want)
	}
	if hasLabel(labels, other) {
		remove = append(remove, other)
	}
	sort.Strings(add)
	sort.Strings(remove)
	return add, remove
}

func attemptLess(left, right RunAttempt) bool {
	if !left.StartedAt.Equal(right.StartedAt) {
		return left.StartedAt.Before(right.StartedAt)
	}
	if left.RunNumber != right.RunNumber {
		return left.RunNumber < right.RunNumber
	}
	if left.Attempt != right.Attempt {
		return left.Attempt < right.Attempt
	}
	return left.RunID < right.RunID
}

func incidentTitle(workflow string) string {
	return "ci(actions): investigate " + workflow + " workflow failures on main"
}

func identityMarker(repo RepositoryIdentity, workflowID int64, workflowName string) string {
	return fmt.Sprintf("%srepo_id=%d workflow_id=%d workflow_name=%q -->", identityPrefix, repo.ID, workflowID, workflowName)
}

func renderRunLink(attempt RunAttempt) string {
	return fmt.Sprintf("[run %d, attempt %d](%s)", attempt.RunID, attempt.Attempt, attempt.HTMLURL)
}

func renderJobs(attempt RunAttempt) string {
	if !attempt.JobDataAvailable {
		return "unavailable"
	}
	if len(attempt.FailedJobs) == 0 {
		return "none reported"
	}
	jobs := append([]string(nil), attempt.FailedJobs...)
	sort.Strings(jobs)
	values := make([]string, 0, len(jobs))
	for _, job := range jobs {
		values = append(values, "`"+escapeInline(job)+"`")
	}
	return strings.Join(values, ", ")
}

func formatTime(value time.Time) string {
	return value.UTC().Format(time.RFC3339)
}

func escapeInline(value string) string {
	value = strings.ReplaceAll(value, "\n", " ")
	value = strings.ReplaceAll(value, "\r", " ")
	value = strings.ReplaceAll(value, "`", "\\`")
	value = html.EscapeString(value)
	return strings.ReplaceAll(value, "@", "&#64;")
}

func attemptKey(attempt RunAttempt) string {
	return fmt.Sprintf("%d/%d/%d", attempt.WorkflowID, attempt.RunID, attempt.Attempt)
}

func findIssue(issues []IssueSnapshot, number int) (IssueSnapshot, bool) {
	for _, issue := range issues {
		if issue.Number == number {
			return issue, true
		}
	}
	return IssueSnapshot{}, false
}

func hasLabel(labels []string, want string) bool {
	for _, label := range labels {
		if label == want {
			return true
		}
	}
	return false
}
