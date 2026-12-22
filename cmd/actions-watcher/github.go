package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	gh "github.com/google/go-github/v88/github"
	watcher "github.com/orang-gaboets/octostate/internal/actionswatcher"
	githubclient "github.com/orang-gaboets/octostate/pkg/github/client"
)

const (
	apiPageSize      = 100
	expectedAppSlug  = "orang-gaboets-actions-watcher"
	expectedRepoName = "orang-gaboets/octostate"
)

type watcherClient struct {
	client   *gh.Client
	repo     watcher.RepositoryIdentity
	appLogin string
}

func newWatcherClient(ctx context.Context, token, apiURL, appSlug string, repo watcher.RepositoryIdentity) (*watcherClient, error) {
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("ACTIONS_WATCHER_TOKEN is required; no credential fallback is permitted")
	}
	if appSlug != expectedAppSlug {
		return nil, fmt.Errorf("ACTIONS_WATCHER_APP_SLUG must be %q", expectedAppSlug)
	}
	apiURL, err := normalizeAPIURL(apiURL)
	if err != nil {
		return nil, err
	}
	pat, err := githubclient.NewPAT(ctx, token)
	if err != nil {
		return nil, fmt.Errorf("construct authenticated GitHub client: %w", err)
	}
	httpClient := *pat.Client()
	client, err := gh.NewClient(gh.WithHTTPClient(&httpClient), gh.WithEnterpriseURLs(apiURL, apiURL))
	if err != nil {
		return nil, fmt.Errorf("configure GitHub API URL: %w", err)
	}
	return &watcherClient{client: client, repo: repo, appLogin: appSlug + "[bot]"}, nil
}

func normalizeAPIURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("GITHUB_API_URL is not a valid API origin")
	}
	if u.Scheme != "https" && (u.Scheme != "http" || !isLoopbackHost(u.Hostname())) {
		return "", errors.New("GITHUB_API_URL must use HTTPS (HTTP is allowed only for loopback tests)")
	}
	if strings.HasSuffix(u.Path, "/api/v3") {
		u.Path += "/"
	} else if !strings.HasSuffix(u.Path, "/") {
		u.Path += "/"
	}
	return u.String(), nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	parsed := net.ParseIP(host)
	return parsed != nil && parsed.IsLoopback()
}

func (c *watcherClient) verifyInstallationTokenRepositoryScope(ctx context.Context) error {
	page := 1
	var repositories []*gh.Repository
	for {
		listed, resp, err := c.client.Apps.ListRepos(ctx, &gh.ListOptions{PerPage: apiPageSize, Page: page})
		if err != nil {
			return fmt.Errorf("verify installation token repository scope: %w", err)
		}
		if listed == nil {
			return errors.New("installation token repository response is empty")
		}
		repositories = append(repositories, listed.Repositories...)
		next, done := nextPage(resp, len(listed.Repositories), page)
		if done {
			break
		}
		page = next
	}
	if len(repositories) != 1 || repositories[0] == nil || repositories[0].GetID() != c.repo.ID || !strings.EqualFold(repositories[0].GetFullName(), expectedRepoName) {
		return fmt.Errorf("installation token must be scoped only to %s with repository ID %d", expectedRepoName, c.repo.ID)
	}
	return nil
}

func (c *watcherClient) readAttempt(ctx context.Context, event triggerEvent) (watcher.RunAttempt, bool, error) {
	run, _, err := c.client.Actions.GetWorkflowRunAttempt(ctx, c.repo.Owner, c.repo.Name, event.RunID, event.Attempt, nil)
	if err != nil {
		return watcher.RunAttempt{}, false, fmt.Errorf("read workflow run %d attempt %d: %w", event.RunID, event.Attempt, err)
	}
	if run == nil {
		return watcher.RunAttempt{}, false, errors.New("workflow run attempt response is empty")
	}
	if run.GetID() != event.RunID || run.GetRunAttempt() != event.Attempt || run.GetWorkflowID() != event.WorkflowID || run.GetName() != event.WorkflowName || run.GetPath() != watcher.WorkflowPath(event.WorkflowName) {
		return watcher.RunAttempt{}, false, errors.New("workflow run event and API identity do not match")
	}
	if run.Repository == nil || run.Repository.GetID() != c.repo.ID || run.HeadRepository == nil || run.HeadRepository.GetID() != c.repo.ID {
		return watcher.RunAttempt{}, false, errors.New("workflow run source or destination repository does not match the trusted repository")
	}
	if run.GetStatus() != "completed" || run.GetHeadBranch() != "main" || !watcher.IsEligibleEvent(run.GetEvent()) {
		return watcher.RunAttempt{}, false, nil
	}
	conclusion := run.GetConclusion()
	if conclusion != "success" && !watcher.IsFailureConclusion(conclusion) {
		return watcher.RunAttempt{}, false, nil
	}
	started := run.RunStartedAt.GetTime()
	completed := run.UpdatedAt.GetTime()
	if started == nil || completed == nil || started.IsZero() || completed.Before(*started) || run.GetRunNumber() <= 0 || run.GetHeadSHA() == "" {
		return watcher.RunAttempt{}, false, errors.New("workflow run attempt is missing valid timestamps or commit identity")
	}
	jobs := []string(nil)
	jobsTruncated := false
	jobDataAvailable := true
	if watcher.IsFailureConclusion(conclusion) {
		jobs, jobDataAvailable, jobsTruncated, err = c.listFailedJobs(ctx, event.RunID, event.Attempt)
		if err != nil {
			return watcher.RunAttempt{}, false, fmt.Errorf("read failed jobs for run %d attempt %d: %w", event.RunID, event.Attempt, err)
		}
	}
	htmlURL := fmt.Sprintf("https://github.com/%s/actions/runs/%d", expectedRepoName, event.RunID)
	htmlURL += fmt.Sprintf("/attempts/%d", event.Attempt)
	return watcher.RunAttempt{
		WorkflowID: run.GetWorkflowID(), WorkflowName: run.GetName(), RunID: run.GetID(), RunNumber: run.GetRunNumber(), Attempt: run.GetRunAttempt(),
		Event: run.GetEvent(), HeadBranch: run.GetHeadBranch(), Conclusion: conclusion, HeadSHA: run.GetHeadSHA(), HTMLURL: htmlURL,
		StartedAt: *started, CompletedAt: *completed, FailedJobs: jobs, FailedJobsTruncated: jobsTruncated, JobDataAvailable: jobDataAvailable,
	}, true, nil
}

func (c *watcherClient) listFailedJobs(ctx context.Context, runID int64, attempt int) ([]string, bool, bool, error) {
	var names []string
	for page := 1; ; {
		jobs, resp, err := c.client.Actions.ListWorkflowJobsAttempt(ctx, c.repo.Owner, c.repo.Name, runID, int64(attempt), &gh.ListOptions{PerPage: apiPageSize, Page: page})
		if err != nil {
			if statusCode(err) == http.StatusNotFound || statusCode(err) == http.StatusGone {
				return nil, false, false, nil
			}
			return nil, false, false, err
		}
		if jobs == nil {
			return nil, false, false, errors.New("workflow jobs response is empty")
		}
		for _, job := range jobs.Jobs {
			if job == nil || !watcher.IsFailureConclusion(job.GetConclusion()) {
				continue
			}
			name := strings.TrimSpace(job.GetName())
			if name != "" {
				names = append(names, name)
			}
		}
		next, done := nextPage(resp, len(jobs.Jobs), page)
		if done {
			break
		}
		page = next
	}
	names, truncated := watcher.LimitFailedJobNames(names)
	return names, true, truncated, nil
}

func (c *watcherClient) listManagedIssues(ctx context.Context, workflowID int64, workflowName string) ([]watcher.IssueSnapshot, error) {
	page := 1
	var result []watcher.IssueSnapshot
	for {
		issues, resp, err := c.client.Issues.ListByRepo(ctx, c.repo.Owner, c.repo.Name, &gh.IssueListByRepoOptions{
			State: "all", Creator: c.appLogin, ListOptions: gh.ListOptions{PerPage: apiPageSize, Page: page},
		})
		if err != nil {
			return nil, err
		}
		for _, issue := range issues {
			if issue == nil || issue.IsPullRequest() || issue.User == nil || !strings.EqualFold(issue.User.GetLogin(), c.appLogin) {
				continue
			}
			managedLabel := false
			for _, label := range issue.Labels {
				if label != nil && label.GetName() == watcher.ManagedLabel {
					managedLabel = true
					break
				}
			}
			matches, err := c.issueMatchesWorkflow(ctx, issue, workflowID, workflowName, managedLabel)
			if err != nil {
				return nil, err
			}
			if !matches {
				continue
			}
			snapshot, err := c.issueSnapshot(ctx, issue, issue.GetState() == "open")
			if err != nil {
				return nil, fmt.Errorf("read watcher issue #%d: %w", issue.GetNumber(), err)
			}
			result = append(result, snapshot)
		}
		next, done := nextPage(resp, len(issues), page)
		if done {
			break
		}
		page = next
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Number < result[j].Number })
	return result, nil
}

func (c *watcherClient) issueMatchesWorkflow(ctx context.Context, issue *gh.Issue, workflowID int64, workflowName string, managedLabel bool) (bool, error) {
	state, stateErr := watcher.ParseStateMarker(c.repo, issue.GetBody())
	if !strings.Contains(issue.GetBody(), "<!-- actions-watcher:v1 ") {
		return c.checkDamagedWorkflowIdentity(ctx, issue, workflowID, workflowName, 0, "", errors.New("watcher identity marker is missing"), state, stateErr, managedLabel)
	}
	id, name, identityErr := watcher.ParseIdentity(c.repo, issue.GetBody())
	if identityErr != nil {
		idHint, _ := workflowIDHint(c.repo, issue.GetBody())
		return c.checkDamagedWorkflowIdentity(ctx, issue, workflowID, workflowName, idHint, "", identityErr, state, stateErr, managedLabel)
	}
	if stateErr != nil || state.WorkflowID != id || state.WorkflowName != name {
		return c.checkDamagedWorkflowIdentity(ctx, issue, workflowID, workflowName, id, name, nil, state, stateErr, managedLabel)
	}
	if id == workflowID && name == workflowName {
		return true, nil
	}
	if id == workflowID || name == workflowName {
		return false, fmt.Errorf("issue #%d has a mismatched watcher workflow identity", issue.GetNumber())
	}
	return false, nil
}

type issueWorkflowIdentity struct {
	id   int64
	name string
}

func hasConflictingWorkflowIdentities(identities []issueWorkflowIdentity) bool {
	for i := range identities {
		for j := i + 1; j < len(identities); j++ {
			left, right := identities[i], identities[j]
			if left.id != right.id || left.name != "" && right.name != "" && left.name != right.name {
				return true
			}
		}
	}
	return false
}

func (c *watcherClient) checkDamagedWorkflowIdentity(ctx context.Context, issue *gh.Issue, workflowID int64, workflowName string, bodyID int64, bodyName string, bodyErr error, state watcher.IncidentState, stateErr error, managedLabel bool) (bool, error) {
	identities := make([]issueWorkflowIdentity, 0, 3)
	if bodyID > 0 {
		identities = append(identities, issueWorkflowIdentity{id: bodyID, name: bodyName})
	}
	if stateErr == nil {
		identities = append(identities, issueWorkflowIdentity{id: state.WorkflowID, name: state.WorkflowName})
	}
	commentID, commentFound, commentsRead, commentErr := c.appCommentWorkflowID(ctx, issue)
	if commentFound {
		identities = append(identities, issueWorkflowIdentity{id: commentID})
	}
	if !commentsRead {
		return false, fmt.Errorf("recover workflow identity from comments for App-authored issue #%d: %w", issue.GetNumber(), commentErr)
	}

	matchesWorkflow := func(identity issueWorkflowIdentity) bool {
		return identity.id == workflowID || identity.name != "" && identity.name == workflowName
	}
	workflowAffected := false
	for _, identity := range identities {
		workflowAffected = workflowAffected || matchesWorkflow(identity)
	}
	if hasConflictingWorkflowIdentities(identities) {
		if workflowAffected {
			return false, fmt.Errorf("issue #%d has conflicting watcher workflow identities", issue.GetNumber())
		}
		return false, nil
	}
	if commentErr != nil {
		if workflowAffected || len(identities) == 0 {
			return false, fmt.Errorf("recover workflow identity from comments for App-authored issue #%d: %w", issue.GetNumber(), commentErr)
		}
		return false, nil
	}
	if bodyErr != nil && workflowAffected {
		return false, fmt.Errorf("issue #%d authored by the App has an invalid watcher identity: %w", issue.GetNumber(), bodyErr)
	}
	if stateErr != nil && workflowAffected {
		if bodyID > 0 && bodyErr == nil {
			if bodyID == workflowID && bodyName == workflowName {
				return true, nil
			}
			if bodyID == workflowID || bodyName == workflowName {
				return false, fmt.Errorf("issue #%d has a mismatched watcher workflow identity", issue.GetNumber())
			}
			return false, nil
		}
		return false, fmt.Errorf("issue #%d authored by the App has invalid managed state: %w", issue.GetNumber(), stateErr)
	}
	if len(identities) == 0 && managedLabel {
		return false, fmt.Errorf("issue #%d is labeled as a watcher incident but has no recoverable workflow identity", issue.GetNumber())
	}
	return false, nil
}

func (c *watcherClient) appCommentWorkflowID(ctx context.Context, issue *gh.Issue) (int64, bool, bool, error) {
	snapshot, err := c.issueSnapshot(ctx, issue, true)
	if err != nil {
		return 0, false, false, err
	}
	id, found, err := commentWorkflowID(snapshot.Comments, c.appLogin)
	if err != nil {
		if hint, ok := commentWorkflowIDHint(snapshot.Comments, c.appLogin); ok {
			return hint, true, true, err
		}
	}
	return id, found, true, err
}

// commentWorkflowIDHint recovers a unique workflow ID even when other marker fields are damaged.
func commentWorkflowIDHint(comments []watcher.CommentSnapshot, appLogin string) (int64, bool) {
	const (
		failurePrefix  = "<!-- actions-watcher:failure:v1 "
		recoveryPrefix = "<!-- actions-watcher:recovery:v1 "
	)
	prefixes := [...]string{failurePrefix, recoveryPrefix}
	var workflowID int64
	found := false
	for _, comment := range comments {
		if comment.AuthorLogin != appLogin {
			continue
		}
		for _, line := range strings.Split(comment.Body, "\n") {
			var prefix string
			for _, candidate := range prefixes {
				if !strings.Contains(line, candidate) {
					continue
				}
				if !strings.HasPrefix(line, candidate) || strings.Count(line, candidate) != 1 || prefix != "" {
					return 0, false
				}
				prefix = candidate
			}
			if prefix == "" {
				continue
			}
			marker := strings.TrimPrefix(line, prefix)
			if end := strings.Index(marker, " -->"); end >= 0 {
				marker = marker[:end]
			}
			var candidate int64
			candidateFound := false
			for _, field := range strings.Fields(marker) {
				key, raw, ok := strings.Cut(field, "=")
				if !ok || key != "workflow_id" {
					continue
				}
				value, err := strconv.ParseInt(raw, 10, 64)
				if err != nil || value <= 0 || (candidateFound && candidate != value) {
					return 0, false
				}
				candidate, candidateFound = value, true
			}
			if !candidateFound || (found && workflowID != candidate) {
				return 0, false
			}
			workflowID, found = candidate, true
		}
	}
	return workflowID, found
}

// commentWorkflowID recovers only the stable workflow ID from validated App-authored markers.
func commentWorkflowID(comments []watcher.CommentSnapshot, appLogin string) (int64, bool, error) {
	var workflowID int64
	found := false
	for _, comment := range comments {
		if comment.AuthorLogin != appLogin {
			continue
		}
		marker, hasMarker, err := watcher.ParseCommentMarker(comment.Body)
		if err != nil {
			return 0, false, err
		}
		if !hasMarker {
			continue
		}
		if found && workflowID != marker.WorkflowID {
			return 0, false, errors.New("app-authored comments identify multiple workflows")
		}
		workflowID, found = marker.WorkflowID, true
	}
	return workflowID, found, nil
}

// workflowIDHint attributes a damaged marker without treating it as valid.
func workflowIDHint(repo watcher.RepositoryIdentity, body string) (int64, bool) {
	var marker string
	for _, line := range strings.Split(body, "\n") {
		if !strings.HasPrefix(line, "<!-- actions-watcher:v1 ") {
			continue
		}
		if marker != "" {
			return 0, false
		}
		marker = line
	}
	if marker == "" {
		return 0, false
	}
	identity := strings.TrimSuffix(strings.TrimPrefix(marker, "<!-- actions-watcher:v1 "), " -->")
	if strings.Count(identity, "workflow_id=") != 1 {
		return 0, false
	}
	repoField, rest, ok := strings.Cut(identity, " ")
	if !ok || !strings.HasPrefix(repoField, "repo_id=") {
		return 0, false
	}
	repoID, err := strconv.ParseInt(strings.TrimPrefix(repoField, "repo_id="), 10, 64)
	if err != nil || repoID != repo.ID {
		return 0, false
	}
	workflowField, _, _ := strings.Cut(rest, " ")
	if strings.HasPrefix(workflowField, "workflow_id=") {
		workflowID, err := strconv.ParseInt(strings.TrimPrefix(workflowField, "workflow_id="), 10, 64)
		if err == nil && workflowID > 0 {
			return workflowID, true
		}
	}
	return 0, false
}

func (c *watcherClient) issueSnapshot(ctx context.Context, issue *gh.Issue, includeComments bool) (watcher.IssueSnapshot, error) {
	var comments []watcher.CommentSnapshot
	if includeComments {
		for page := 1; ; {
			listed, resp, err := c.client.Issues.ListComments(ctx, c.repo.Owner, c.repo.Name, issue.GetNumber(), &gh.IssueListCommentsOptions{ListOptions: gh.ListOptions{PerPage: apiPageSize, Page: page}})
			if err != nil {
				return watcher.IssueSnapshot{}, err
			}
			for _, comment := range listed {
				if comment == nil {
					continue
				}
				author := ""
				if comment.User != nil {
					author = comment.User.GetLogin()
				}
				comments = append(comments, watcher.CommentSnapshot{ID: comment.GetID(), AuthorLogin: author, Body: comment.GetBody()})
			}
			next, done := nextPage(resp, len(listed), page)
			if done {
				break
			}
			page = next
		}
	}
	labels := make([]string, 0, len(issue.Labels))
	for _, label := range issue.Labels {
		if label != nil {
			labels = append(labels, label.GetName())
		}
	}
	sort.Strings(labels)
	closedAt := issue.ClosedAt.GetTime()
	author := ""
	if issue.User != nil {
		author = issue.User.GetLogin()
	}
	return watcher.IssueSnapshot{
		Number: issue.GetNumber(), State: issue.GetState(), ClosedAt: closedAt, AuthorLogin: author,
		Title: issue.GetTitle(), Body: issue.GetBody(), Labels: labels, Comments: comments,
	}, nil
}

func (c *watcherClient) getIssueSnapshot(ctx context.Context, number int) (watcher.IssueSnapshot, error) {
	issue, _, err := c.client.Issues.Get(ctx, c.repo.Owner, c.repo.Name, number)
	if err != nil {
		return watcher.IssueSnapshot{}, err
	}
	if issue == nil || issue.IsPullRequest() {
		return watcher.IssueSnapshot{}, fmt.Errorf("issue #%d is missing or is a pull request", number)
	}
	if issue.GetNumber() != number {
		return watcher.IssueSnapshot{}, fmt.Errorf("issue #%d readback returned a different issue", number)
	}
	return c.issueSnapshot(ctx, issue, issue.GetState() == "open")
}

func (c *watcherClient) ensureLabels(ctx context.Context, change watcher.IssueChange) error {
	required := map[string]bool{watcher.ManagedLabel: true}
	if change.Status == watcher.StatusRecovered {
		required[watcher.RecoveredLabel] = true
	} else {
		required[watcher.FailingLabel] = true
	}
	labels := make(map[string]bool)
	for page := 1; ; {
		listed, resp, err := c.client.Issues.ListLabels(ctx, c.repo.Owner, c.repo.Name, &gh.ListOptions{PerPage: apiPageSize, Page: page})
		if err != nil {
			return fmt.Errorf("read issue label inventory: %w", err)
		}
		for _, label := range listed {
			if label != nil {
				labels[label.GetName()] = true
			}
		}
		next, done := nextPage(resp, len(listed), page)
		if done {
			break
		}
		page = next
	}
	for name := range required {
		if !labels[name] {
			return fmt.Errorf("required issue label %q is missing; maintainer provisioning is required", name)
		}
	}
	return nil
}

func (c *watcherClient) applyChange(ctx context.Context, change watcher.IssueChange, initial []watcher.IssueSnapshot) (int, error) {
	if change.Action == watcher.ActionNoop {
		return change.IssueNumber, nil
	}
	if change.Action == watcher.ActionCreate || len(change.AddLabels) > 0 {
		if err := c.ensureLabels(ctx, change); err != nil {
			return 0, err
		}
	}
	if change.Action == watcher.ActionCreate {
		created, err := c.createIssue(ctx, change, initial)
		if err != nil {
			return 0, err
		}
		if _, err := c.ensureComments(ctx, created, change.Comments); err != nil {
			return created.Number, err
		}
		return created.Number, nil
	}
	current, ok := findIssueSnapshot(initial, change.IssueNumber)
	if !ok {
		return 0, fmt.Errorf("planned issue #%d is missing from the initial snapshot", change.IssueNumber)
	}
	fresh, err := c.getIssueSnapshot(ctx, change.IssueNumber)
	if err != nil {
		return 0, fmt.Errorf("read issue #%d before update: %w", change.IssueNumber, err)
	}
	if !sameIssueSnapshot(current, fresh) || fresh.State != "open" {
		return 0, fmt.Errorf("issue #%d changed or closed during reconciliation; refusing to update it", change.IssueNumber)
	}
	fresh, err = c.ensureComments(ctx, fresh, change.Comments)
	if err != nil {
		return change.IssueNumber, err
	}
	labels := applyLabelDelta(fresh.Labels, change.AddLabels, change.RemoveLabels)
	if fresh.Title == change.Title && fresh.Body == change.Body && sameLabels(fresh.Labels, labels) {
		return change.IssueNumber, nil
	}
	if err := c.patchIssue(ctx, fresh, change.Title, change.Body, labels); err != nil {
		return change.IssueNumber, err
	}
	return change.IssueNumber, nil
}

func (c *watcherClient) createIssue(ctx context.Context, change watcher.IssueChange, initial []watcher.IssueSnapshot) (watcher.IssueSnapshot, error) {
	fresh, err := c.listManagedIssues(ctx, change.WorkflowID, change.WorkflowName)
	if err != nil {
		return watcher.IssueSnapshot{}, fmt.Errorf("recheck workflow incidents before create: %w", err)
	}
	if !sameIssueSets(initial, fresh) {
		return watcher.IssueSnapshot{}, errors.New("workflow incidents changed before create; refusing a possible duplicate")
	}
	labels := applyLabelDelta(nil, change.AddLabels, nil)
	createdIssue, _, writeErr := c.client.Issues.Create(ctx, c.repo.Owner, c.repo.Name, &gh.IssueRequest{
		Title: gh.Ptr(change.Title), Body: gh.Ptr(change.Body), Labels: &labels,
	})
	readback, readErr := c.listManagedIssues(ctx, change.WorkflowID, change.WorkflowName)
	if readErr != nil {
		if writeErr != nil {
			return watcher.IssueSnapshot{}, uncertainWriteError("issue create", writeErr, readErr)
		}
		return watcher.IssueSnapshot{}, fmt.Errorf("read back created issue: %w", readErr)
	}
	if len(readback) != len(initial)+1 {
		// The issue list can omit an issue that was just created. Re-read the
		// issue identified by the create response instead of creating another.
		if writeErr == nil && sameIssueSets(initial, readback) {
			snapshot, ok, err := c.confirmCreatedIssue(ctx, createdIssue, change, labels, initial)
			if err != nil {
				return watcher.IssueSnapshot{}, err
			}
			if ok {
				return snapshot, nil
			}
		}
		if writeErr != nil {
			return watcher.IssueSnapshot{}, fmt.Errorf("issue create outcome is uncertain (%w); readback found %d incidents", writeErr, len(readback))
		}
		return watcher.IssueSnapshot{}, fmt.Errorf("issue create readback found %d incidents; expected %d", len(readback), len(initial)+1)
	}
	var created *watcher.IssueSnapshot
	for i := range readback {
		if _, existed := findIssueSnapshot(initial, readback[i].Number); existed {
			continue
		}
		if created != nil {
			return watcher.IssueSnapshot{}, errors.New("multiple new incidents appeared during issue creation")
		}
		created = &readback[i]
	}
	if created == nil || !createdIssueMatches(*created, change, labels, c.appLogin) {
		if writeErr != nil {
			return watcher.IssueSnapshot{}, fmt.Errorf("issue create outcome is uncertain (%w); requested incident was not observed", writeErr)
		}
		return watcher.IssueSnapshot{}, errors.New("created issue does not match the requested incident")
	}
	if writeErr == nil && createdIssue != nil && createdIssue.GetNumber() > 0 && created.Number != createdIssue.GetNumber() {
		return watcher.IssueSnapshot{}, fmt.Errorf("created issue #%d does not match readback incident #%d", createdIssue.GetNumber(), created.Number)
	}
	return *created, nil
}

// confirmCreatedIssue re-reads the issue named by a successful create response.
// ok is false when that response does not identify a new issue.
func (c *watcherClient) confirmCreatedIssue(ctx context.Context, created *gh.Issue, change watcher.IssueChange, labels []string, initial []watcher.IssueSnapshot) (watcher.IssueSnapshot, bool, error) {
	if created == nil || created.GetNumber() <= 0 {
		return watcher.IssueSnapshot{}, false, nil
	}
	number := created.GetNumber()
	if _, existed := findIssueSnapshot(initial, number); existed {
		return watcher.IssueSnapshot{}, false, fmt.Errorf("issue create response identified existing incident #%d", number)
	}
	snapshot, err := c.getIssueSnapshot(ctx, number)
	if err != nil {
		return watcher.IssueSnapshot{}, false, fmt.Errorf("read back created issue #%d: %w", number, err)
	}
	if snapshot.Number != number {
		return watcher.IssueSnapshot{}, false, fmt.Errorf("created issue #%d readback returned a different issue", number)
	}
	if snapshot.State != "open" {
		return watcher.IssueSnapshot{}, false, fmt.Errorf("created issue #%d is not open; refusing to modify it", number)
	}
	if !createdIssueMatches(snapshot, change, labels, c.appLogin) {
		return watcher.IssueSnapshot{}, false, errors.New("created issue does not match the requested incident")
	}
	return snapshot, true, nil
}

func createdIssueMatches(issue watcher.IssueSnapshot, change watcher.IssueChange, labels []string, appLogin string) bool {
	return issue.AuthorLogin == appLogin && issue.State == "open" && issue.Title == change.Title && issue.Body == change.Body && sameLabels(issue.Labels, labels)
}

func (c *watcherClient) ensureComments(ctx context.Context, issue watcher.IssueSnapshot, comments []watcher.ManagedComment) (watcher.IssueSnapshot, error) {
	current := issue
	for _, comment := range comments {
		found := false
		for _, existing := range current.Comments {
			if existing.AuthorLogin == c.appLogin && strings.Contains(existing.Body, comment.Marker) {
				if existing.Body != comment.Body {
					return watcher.IssueSnapshot{}, fmt.Errorf("issue #%d has a conflicting watcher comment marker", current.Number)
				}
				found = true
			}
		}
		if found {
			continue
		}
		fresh, err := c.getIssueSnapshot(ctx, current.Number)
		if err != nil {
			return watcher.IssueSnapshot{}, fmt.Errorf("read issue #%d before comment: %w", current.Number, err)
		}
		if fresh.State != "open" || !sameIssueSnapshot(current, fresh) {
			return watcher.IssueSnapshot{}, fmt.Errorf("issue #%d changed before comment; refusing to mutate it", current.Number)
		}
		_, _, writeErr := c.client.Issues.CreateComment(ctx, c.repo.Owner, c.repo.Name, current.Number, &gh.IssueComment{Body: gh.Ptr(comment.Body)})
		readback, readErr := c.getIssueSnapshot(ctx, current.Number)
		if readErr != nil {
			if writeErr != nil {
				return watcher.IssueSnapshot{}, uncertainWriteError("comment", writeErr, readErr)
			}
			return watcher.IssueSnapshot{}, fmt.Errorf("read back comment: %w", readErr)
		}
		if readback.State != "open" || readback.Body != current.Body || readback.Title != current.Title || !sameLabels(readback.Labels, current.Labels) {
			return watcher.IssueSnapshot{}, fmt.Errorf("issue #%d changed during comment write", current.Number)
		}
		found = false
		for _, existing := range readback.Comments {
			if existing.AuthorLogin == c.appLogin && strings.Contains(existing.Body, comment.Marker) {
				if existing.Body != comment.Body {
					return watcher.IssueSnapshot{}, fmt.Errorf("issue #%d has a conflicting watcher comment after write", current.Number)
				}
				found = true
			}
		}
		if !found {
			if writeErr != nil {
				return watcher.IssueSnapshot{}, fmt.Errorf("comment outcome is uncertain (%w); marker was not observed", writeErr)
			}
			return watcher.IssueSnapshot{}, errors.New("created watcher comment did not appear in readback")
		}
		current = readback
	}
	return current, nil
}

func (c *watcherClient) patchIssue(ctx context.Context, current watcher.IssueSnapshot, title, body string, labels []string) error {
	if current.State != "open" {
		return fmt.Errorf("issue #%d is closed; refusing to update it", current.Number)
	}
	fresh, err := c.getIssueSnapshot(ctx, current.Number)
	if err != nil {
		return fmt.Errorf("preflight issue #%d update: %w", current.Number, err)
	}
	if !sameIssueSnapshot(current, fresh) {
		return fmt.Errorf("issue #%d changed before update; refusing to overwrite concurrent edits", current.Number)
	}
	_, _, writeErr := c.client.Issues.Edit(ctx, c.repo.Owner, c.repo.Name, current.Number, &gh.IssueRequest{
		Title: gh.Ptr(title), Body: gh.Ptr(body), Labels: &labels,
	})
	readback, readErr := c.getIssueSnapshot(ctx, current.Number)
	if readErr != nil {
		if writeErr != nil {
			return uncertainWriteError("issue update", writeErr, readErr)
		}
		return fmt.Errorf("read back issue update: %w", readErr)
	}
	if readback.State != "open" || readback.Title != title || readback.Body != body || !sameLabels(readback.Labels, labels) || !sameComments(readback.Comments, current.Comments) {
		if writeErr != nil {
			return fmt.Errorf("issue update outcome is uncertain (%w); requested state was not observed", writeErr)
		}
		return fmt.Errorf("issue #%d update readback did not match requested state", current.Number)
	}
	return nil
}

func nextPage(resp *gh.Response, count, current int) (int, bool) {
	if resp != nil && resp.NextPage > current {
		return resp.NextPage, false
	}
	if count >= apiPageSize {
		return current + 1, false
	}
	return 0, true
}

func statusCode(err error) int {
	var response *gh.ErrorResponse
	if errors.As(err, &response) && response.Response != nil {
		return response.Response.StatusCode
	}
	return 0
}

func safeDiagnosticError(err error) string {
	var response *gh.ErrorResponse
	if errors.As(err, &response) && response != nil {
		return safeErrorResponseDiagnostic(err, response)
	}
	var twoFactor *gh.TwoFactorAuthError
	if errors.As(err, &twoFactor) && twoFactor != nil {
		return safeErrorResponseDiagnostic(err, (*gh.ErrorResponse)(twoFactor))
	}
	var rateLimit *gh.RateLimitError
	if errors.As(err, &rateLimit) && rateLimit != nil {
		return redactDiagnosticMessage(err, rateLimit.Message)
	}
	var abuseLimit *gh.AbuseRateLimitError
	if errors.As(err, &abuseLimit) && abuseLimit != nil {
		return redactDiagnosticMessage(err, abuseLimit.Message)
	}
	return err.Error()
}

func safeErrorResponseDiagnostic(err error, response *gh.ErrorResponse) string {
	message := "GitHub API request failed"
	if response.Response != nil && response.Response.StatusCode > 0 {
		message = fmt.Sprintf("GitHub API request failed with HTTP status %d", response.Response.StatusCode)
	}
	responseText := response.Error()
	wrappedText := err.Error()
	if responseText == "" || !strings.Contains(wrappedText, responseText) {
		return message
	}
	return strings.Replace(wrappedText, responseText, message, 1)
}

func redactDiagnosticMessage(err error, apiMessage string) string {
	if apiMessage == "" {
		return err.Error()
	}
	return strings.ReplaceAll(err.Error(), apiMessage, "GitHub API error")
}

func uncertainWriteError(operation string, writeErr, readErr error) error {
	return fmt.Errorf("%s outcome is uncertain (%s); readback failed: %w", operation, safeDiagnosticError(writeErr), readErr)
}

func findIssueSnapshot(issues []watcher.IssueSnapshot, number int) (watcher.IssueSnapshot, bool) {
	for _, issue := range issues {
		if issue.Number == number {
			return issue, true
		}
	}
	return watcher.IssueSnapshot{}, false
}

func sameIssueSnapshot(left, right watcher.IssueSnapshot) bool {
	return left.Number == right.Number && left.State == right.State && sameOptionalTime(left.ClosedAt, right.ClosedAt) &&
		left.AuthorLogin == right.AuthorLogin && left.Title == right.Title && left.Body == right.Body &&
		sameLabels(left.Labels, right.Labels) && sameComments(left.Comments, right.Comments)
}

func sameIssueSets(left, right []watcher.IssueSnapshot) bool {
	if len(left) != len(right) {
		return false
	}
	a := append([]watcher.IssueSnapshot(nil), left...)
	b := append([]watcher.IssueSnapshot(nil), right...)
	sort.Slice(a, func(i, j int) bool { return a[i].Number < a[j].Number })
	sort.Slice(b, func(i, j int) bool { return b[i].Number < b[j].Number })
	for i := range a {
		if !sameIssueSnapshot(a[i], b[i]) {
			return false
		}
	}
	return true
}

func sameOptionalTime(left, right *time.Time) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return left.Equal(*right)
}

func sameLabels(left, right []string) bool {
	a, b := slices.Clone(left), slices.Clone(right)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

func sameComments(left, right []watcher.CommentSnapshot) bool {
	a, b := append([]watcher.CommentSnapshot(nil), left...), append([]watcher.CommentSnapshot(nil), right...)
	sort.Slice(a, func(i, j int) bool { return a[i].ID < a[j].ID })
	sort.Slice(b, func(i, j int) bool { return b[i].ID < b[j].ID })
	return reflect.DeepEqual(a, b)
}

func applyLabelDelta(current, add, remove []string) []string {
	labels := make(map[string]bool, len(current)+len(add))
	for _, value := range current {
		labels[value] = true
	}
	for _, value := range remove {
		delete(labels, value)
	}
	for _, value := range add {
		labels[value] = true
	}
	result := make([]string, 0, len(labels))
	for value := range labels {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}
