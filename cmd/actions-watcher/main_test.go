package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	gh "github.com/google/go-github/v88/github"
	watcher "github.com/orang-gaboets/octostate/internal/actionswatcher"
)

func TestReadTriggerEventAcceptsOnlyCompletedMonitoredAttempts(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "event.json")
	payload := `{"action":"completed","workflow_run":{"id":51,"workflow_id":7,"run_attempt":2,"name":"CI"}}`
	if err := os.WriteFile(path, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := readTriggerEvent("workflow_run", path)
	if err != nil {
		t.Fatal(err)
	}
	if got.RunID != 51 || got.WorkflowID != 7 || got.WorkflowName != "CI" || got.Attempt != 2 {
		t.Fatalf("trigger = %#v", got)
	}

	for _, tc := range []struct {
		name    string
		payload string
	}{
		{name: "in-progress", payload: `{"action":"requested","workflow_run":{"id":51,"workflow_id":7,"run_attempt":1,"name":"CI"}}`},
		{name: "unmonitored", payload: `{"action":"completed","workflow_run":{"id":51,"workflow_id":7,"run_attempt":1,"name":"Untrusted"}}`},
		{name: "missing attempt", payload: `{"action":"completed","workflow_run":{"id":51,"workflow_id":7,"name":"CI"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(tc.payload), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := readTriggerEvent("workflow_run", path); err == nil {
				t.Fatal("expected event to be rejected")
			}
		})
	}
}

func TestReadConfigRequiresTrustedWorkflowContextAndExplicitToken(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "event.json")
	if err := os.WriteFile(path, []byte(`{"action":"completed","workflow_run":{"id":51,"workflow_id":7,"run_attempt":1,"name":"CI"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"GITHUB_REPOSITORY": "orang-gaboets/octostate", "GITHUB_REPOSITORY_ID": "42",
		"GITHUB_EVENT_NAME": "workflow_run", "GITHUB_REF": "refs/heads/main",
		"GITHUB_EVENT_PATH": path, "GITHUB_API_URL": "https://api.github.com",
		"ACTIONS_WATCHER_TOKEN": "installation-token", "ACTIONS_WATCHER_APP_SLUG": expectedAppSlug,
	}
	getenv := func(key string) string { return env[key] }
	if _, err := readConfig(getenv); err != nil {
		t.Fatalf("valid configuration rejected: %v", err)
	}

	for key, value := range map[string]string{
		"GITHUB_REPOSITORY":     "untrusted/octostate",
		"GITHUB_REF":            "refs/heads/feature",
		"GITHUB_EVENT_NAME":     "push",
		"ACTIONS_WATCHER_TOKEN": "",
	} {
		t.Run(key, func(t *testing.T) {
			changed := make(map[string]string, len(env))
			for name, oldValue := range env {
				changed[name] = oldValue
			}
			changed[key] = value
			if _, err := readConfig(func(name string) string { return changed[name] }); err == nil {
				t.Fatalf("configuration with %s=%q was accepted", key, value)
			}
		})
	}
}

func TestListManagedIssuesIgnoresUnrelatedAppAuthoredIssue(t *testing.T) {
	t.Parallel()

	requests := 0
	client := testGitHubClient(t, func(r *http.Request) *http.Response {
		requests++
		switch r.URL.Path {
		case "/repos/orang-gaboets/octostate/issues":
			return testResponse(r, http.StatusOK, `[{"number":9,"state":"open","title":"unrelated","body":"created by the App","user":{"login":"orang-gaboets-actions-watcher[bot]"}}]`)
		case "/repos/orang-gaboets/octostate/issues/9/comments":
			return testResponse(r, http.StatusOK, `[]`)
		default:
			return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
		}
	})
	api := &watcherClient{
		client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"},
		appLogin: expectedAppSlug + "[bot]",
	}

	issues, err := api.listManagedIssues(context.Background(), 7, "CI")
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 0 || requests != 2 {
		t.Fatalf("issues=%#v requests=%d, want no watcher issues after list and comment reads", issues, requests)
	}
}

func TestListManagedIssuesFiltersByAppCreator(t *testing.T) {
	t.Parallel()

	client := testGitHubClient(t, func(r *http.Request) *http.Response {
		if r.URL.Path != "/repos/orang-gaboets/octostate/issues" {
			return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
		}
		if creator := r.URL.Query().Get("creator"); creator != expectedAppSlug+"[bot]" {
			t.Errorf("issues creator filter = %q, want App login", creator)
		}
		return testResponse(r, http.StatusOK, `[]`)
	})
	api := &watcherClient{
		client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"},
		appLogin: expectedAppSlug + "[bot]",
	}
	if issues, err := api.listManagedIssues(context.Background(), 7, "CI"); err != nil || len(issues) != 0 {
		t.Fatalf("listManagedIssues returned %#v, %v; want no issues and no error", issues, err)
	}
}

func TestListManagedIssuesFindsIncidentOnSecondPage(t *testing.T) {
	t.Parallel()

	repo := watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}
	issuePageRequests := 0
	client := testGitHubClient(t, func(r *http.Request) *http.Response {
		switch r.URL.Path {
		case "/repos/orang-gaboets/octostate/issues":
			issuePageRequests++
			if r.URL.Query().Get("page") == "1" {
				return testResponseWithNextPage(r, http.StatusOK, `[]`)
			}
			body := "<!-- actions-watcher:v1 repo_id=42 workflow_id=7 workflow_name=\"CI\" -->"
			return testResponse(r, http.StatusOK, "["+testIssueJSON("Incident", body, "open", nil)+"]")
		case "/repos/orang-gaboets/octostate/issues/12/comments":
			return testResponse(r, http.StatusOK, `[]`)
		default:
			return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
		}
	})
	api := &watcherClient{client: client, repo: repo, appLogin: expectedAppSlug + "[bot]"}
	issues, err := api.listManagedIssues(context.Background(), 7, "CI")
	if err != nil {
		t.Fatal(err)
	}
	if issuePageRequests != 2 || len(issues) != 1 || issues[0].Number != 12 {
		t.Fatalf("issue page requests=%d issues=%#v, want page-two incident #12", issuePageRequests, issues)
	}
}

func TestListManagedIssuesUsesSecondPageCommentIdentity(t *testing.T) {
	t.Parallel()

	commentPages := 0
	client := testGitHubClient(t, func(r *http.Request) *http.Response {
		switch r.URL.Path {
		case "/repos/orang-gaboets/octostate/issues":
			return testResponse(r, http.StatusOK, `[ {"number":12,"state":"open","title":"incident","body":"identity marker was removed","labels":[{"name":"actions-watcher"}],"user":{"login":"`+expectedAppSlug+`[bot]"}} ]`)
		case "/repos/orang-gaboets/octostate/issues/12/comments":
			commentPages++
			if r.URL.Query().Get("page") == "1" {
				return testResponseWithNextPage(r, http.StatusOK, `[]`)
			}
			return testResponse(r, http.StatusOK, `[{"user":{"login":"`+expectedAppSlug+`[bot]"},"body":"failure evidence\n\n<!-- actions-watcher:failure:v1 workflow_id=7 run_id=51 attempt=1 -->"}]`)
		default:
			return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
		}
	})
	api := &watcherClient{
		client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"},
		appLogin: expectedAppSlug + "[bot]",
	}
	issues, err := api.listManagedIssues(context.Background(), 8, "CodeQL Security")
	if err != nil || len(issues) != 0 || commentPages != 2 {
		t.Fatalf("listManagedIssues = (%#v, %v), comment pages=%d; want no incident and two comment pages", issues, err, commentPages)
	}
}

func TestListManagedIssuesRejectsManagedIssueWithoutIdentity(t *testing.T) {
	t.Parallel()

	client := testGitHubClient(t, func(r *http.Request) *http.Response {
		if r.URL.Path == "/repos/orang-gaboets/octostate/issues/12/comments" {
			return testResponse(r, http.StatusOK, `[]`)
		}
		if r.URL.Path != "/repos/orang-gaboets/octostate/issues" || r.Method != http.MethodGet {
			return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
		}
		return testResponse(r, http.StatusOK, `[{"number":12,"state":"open","title":"incident","body":"identity marker was removed","labels":[{"name":"actions-watcher"}],"user":{"login":"`+expectedAppSlug+`[bot]"}}]`)
	})
	api := &watcherClient{
		client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"},
		appLogin: expectedAppSlug + "[bot]",
	}
	if _, err := api.listManagedIssues(context.Background(), 7, "CI"); err == nil {
		t.Fatal("App-authored managed issue without an identity marker was ignored")
	}
}

func TestListManagedIssuesRoutesIdentityFromAppAuthoredCommentMarkers(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name           string
		workflowID     int64
		workflowName   string
		comments       string
		wantIssueCount int
		wantErr        bool
	}{
		{
			name:           "unrelated workflow is not blocked",
			workflowID:     8,
			workflowName:   "CodeQL Security",
			comments:       `[{"user":{"login":"` + expectedAppSlug + `[bot]"},"body":"failure evidence\n\n<!-- actions-watcher:failure:v1 workflow_id=7 run_id=51 attempt=1 -->"}]`,
			wantIssueCount: 0,
		},
		{
			name:         "matching workflow fails closed for missing body identity",
			workflowID:   7,
			workflowName: "CI",
			comments:     `[{"user":{"login":"` + expectedAppSlug + `[bot]"},"body":"observed recovery\n\n<!-- actions-watcher:recovery:v1 workflow_id=7 run_id=51 attempt=2 -->"}]`,
			wantErr:      true,
		},
		{
			name:         "conflicting comment identities fail closed",
			workflowID:   8,
			workflowName: "CodeQL Security",
			comments:     `[{"user":{"login":"` + expectedAppSlug + `[bot]"},"body":"<!-- actions-watcher:failure:v1 workflow_id=7 run_id=51 attempt=1 -->"},{"user":{"login":"` + expectedAppSlug + `[bot]"},"body":"<!-- actions-watcher:failure:v1 workflow_id=8 run_id=52 attempt=1 -->"}]`,
			wantErr:      true,
		},
		{
			name:         "human-authored marker is not trusted",
			workflowID:   8,
			workflowName: "CodeQL Security",
			comments:     `[{"user":{"login":"maintainer"},"body":"<!-- actions-watcher:failure:v1 workflow_id=7 run_id=51 attempt=1 -->"}]`,
			wantErr:      true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testGitHubClient(t, func(r *http.Request) *http.Response {
				switch r.URL.Path {
				case "/repos/orang-gaboets/octostate/issues":
					return testResponse(r, http.StatusOK, `[{"number":12,"state":"open","title":"incident","body":"identity marker was removed","labels":[{"name":"actions-watcher"}],"user":{"login":"`+expectedAppSlug+`[bot]"}}]`)
				case "/repos/orang-gaboets/octostate/issues/12/comments":
					return testResponse(r, http.StatusOK, tc.comments)
				default:
					return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
				}
			})
			api := &watcherClient{
				client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"},
				appLogin: expectedAppSlug + "[bot]",
			}
			issues, err := api.listManagedIssues(context.Background(), tc.workflowID, tc.workflowName)
			if (err != nil) != tc.wantErr {
				t.Fatalf("listManagedIssues error = %v, want error=%t", err, tc.wantErr)
			}
			if err == nil && len(issues) != tc.wantIssueCount {
				t.Fatalf("listManagedIssues returned %d issues, want %d", len(issues), tc.wantIssueCount)
			}
		})
	}
}

func TestCommentWorkflowIDUsesNormalizedMarkers(t *testing.T) {
	t.Parallel()

	for _, body := range []string{
		"<!-- actions-watcher:failure:v1 workflow_id=7 attempt=1 run_id=51 -->",
		"<!-- actions-watcher:recovery:v1 attempt=01 workflow_id=007 run_id=051 -->",
	} {
		t.Run(body, func(t *testing.T) {
			id, found, err := commentWorkflowID([]watcher.CommentSnapshot{{AuthorLogin: expectedAppSlug + "[bot]", Body: body}}, expectedAppSlug+"[bot]")
			if err != nil || !found || id != 7 {
				t.Fatalf("comment workflow identity = (%d, %t, %v), want (7, true, nil)", id, found, err)
			}
		})
	}
}

func TestListManagedIssuesRoutesUnlabeledIssueFromAppAuthoredComments(t *testing.T) {
	t.Parallel()

	for _, body := range []string{
		"identity marker was removed",
		"<!-- actions-watcher:v1 repo_id=42 workflow_name=CI -->",
	} {
		t.Run(body, func(t *testing.T) {
			client := testGitHubClient(t, func(r *http.Request) *http.Response {
				switch r.URL.Path {
				case "/repos/orang-gaboets/octostate/issues":
					issue, err := json.Marshal(map[string]any{
						"number": 12, "state": "open", "title": "incident", "body": body,
						"user": map[string]string{"login": expectedAppSlug + "[bot]"},
					})
					if err != nil {
						t.Fatal(err)
					}
					return testResponse(r, http.StatusOK, "["+string(issue)+"]")
				case "/repos/orang-gaboets/octostate/issues/12/comments":
					return testResponse(r, http.StatusOK, `[{"user":{"login":"`+expectedAppSlug+`[bot]"},"body":"failure evidence\n\n<!-- actions-watcher:failure:v1 workflow_id=7 run_id=51 attempt=1 -->"}]`)
				default:
					return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
				}
			})
			api := &watcherClient{
				client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"},
				appLogin: expectedAppSlug + "[bot]",
			}
			if _, err := api.listManagedIssues(context.Background(), 7, "CI"); err == nil {
				t.Fatal("unlabeled watcher issue for the matching workflow was ignored")
			}
			if issues, err := api.listManagedIssues(context.Background(), 8, "CodeQL Security"); err != nil || len(issues) != 0 {
				t.Fatalf("unlabeled CI issue blocked another workflow: issues=%#v err=%v", issues, err)
			}
		})
	}
}

func TestListManagedIssuesRejectsManagedIssueWithMalformedIdentity(t *testing.T) {
	t.Parallel()

	client := testGitHubClient(t, func(r *http.Request) *http.Response {
		if r.URL.Path == "/repos/orang-gaboets/octostate/issues/12/comments" {
			return testResponse(r, http.StatusOK, `[]`)
		}
		if r.URL.Path != "/repos/orang-gaboets/octostate/issues" || r.Method != http.MethodGet {
			return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
		}
		return testResponse(r, http.StatusOK, `[{"number":12,"state":"open","title":"incident","body":"<!-- actions-watcher:v1 repo_id=42 workflow_name=\"CI\" -->","labels":[{"name":"actions-watcher"}],"user":{"login":"`+expectedAppSlug+`[bot]"}}]`)
	})
	api := &watcherClient{
		client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"},
		appLogin: expectedAppSlug + "[bot]",
	}
	if _, err := api.listManagedIssues(context.Background(), 7, "CI"); err == nil {
		t.Fatal("App-authored managed issue with a malformed identity marker was ignored")
	}
	if _, err := api.listManagedIssues(context.Background(), 8, "CodeQL Security"); err == nil {
		t.Fatal("managed issue without a workflow ID was not failed closed")
	}
}

func TestListManagedIssuesIgnoresMalformedIdentityForDifferentWorkflow(t *testing.T) {
	t.Parallel()

	client := testGitHubClient(t, func(r *http.Request) *http.Response {
		if r.URL.Path == "/repos/orang-gaboets/octostate/issues/12/comments" {
			return testResponse(r, http.StatusOK, `[]`)
		}
		if r.URL.Path != "/repos/orang-gaboets/octostate/issues" || r.Method != http.MethodGet {
			return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
		}
		return testResponse(r, http.StatusOK, `[{"number":12,"state":"open","title":"incident","body":"<!-- actions-watcher:v1 repo_id=42 workflow_id=7 workflow_name=CI -->","labels":[{"name":"actions-watcher"}],"user":{"login":"`+expectedAppSlug+`[bot]"}}]`)
	})
	api := &watcherClient{
		client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"},
		appLogin: expectedAppSlug + "[bot]",
	}
	if issues, err := api.listManagedIssues(context.Background(), 8, "CodeQL Security"); err != nil || len(issues) != 0 {
		t.Fatalf("malformed CI issue blocked another workflow: issues=%#v err=%v", issues, err)
	}
	if _, err := api.listManagedIssues(context.Background(), 7, "CI"); err == nil {
		t.Fatal("malformed CI issue was ignored by its workflow")
	}
}

func TestListManagedIssuesRoutesMalformedIdentityFromAppAuthoredComments(t *testing.T) {
	t.Parallel()

	client := testGitHubClient(t, func(r *http.Request) *http.Response {
		switch r.URL.Path {
		case "/repos/orang-gaboets/octostate/issues":
			return testResponse(r, http.StatusOK, `[{"number":12,"state":"open","title":"incident","body":"<!-- actions-watcher:v1 repo_id=42 workflow_name=CI -->","labels":[{"name":"actions-watcher"}],"user":{"login":"`+expectedAppSlug+`[bot]"}}]`)
		case "/repos/orang-gaboets/octostate/issues/12/comments":
			return testResponse(r, http.StatusOK, `[{"user":{"login":"`+expectedAppSlug+`[bot]"},"body":"failure evidence\n\n<!-- actions-watcher:failure:v1 workflow_id=7 run_id=51 attempt=1 -->"}]`)
		default:
			return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
		}
	})
	api := &watcherClient{
		client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"},
		appLogin: expectedAppSlug + "[bot]",
	}
	if _, err := api.listManagedIssues(context.Background(), 7, "CI"); err == nil {
		t.Fatal("malformed identity for the matching workflow was ignored")
	}
	if issues, err := api.listManagedIssues(context.Background(), 8, "CodeQL Security"); err != nil || len(issues) != 0 {
		t.Fatalf("malformed CI issue blocked another workflow: issues=%#v err=%v", issues, err)
	}
}

func TestListManagedIssuesIsolatesMalformedCommentByUniqueWorkflowID(t *testing.T) {
	t.Parallel()

	client := testGitHubClient(t, func(r *http.Request) *http.Response {
		switch r.URL.Path {
		case "/repos/orang-gaboets/octostate/issues":
			return testResponse(r, http.StatusOK, `[{"number":12,"state":"open","title":"incident","body":"","labels":[{"name":"actions-watcher"}],"user":{"login":"`+expectedAppSlug+`[bot]"}}]`)
		case "/repos/orang-gaboets/octostate/issues/12/comments":
			return testResponse(r, http.StatusOK, `[{"user":{"login":"`+expectedAppSlug+`[bot]"},"body":"failure evidence\n\n<!-- actions-watcher:failure:v1 workflow_id=7 run_id=51 run_id=52 -->"}]`)
		default:
			return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
		}
	})
	api := &watcherClient{
		client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"},
		appLogin: expectedAppSlug + "[bot]",
	}
	if issues, err := api.listManagedIssues(context.Background(), 8, "CodeQL Security"); err != nil || len(issues) != 0 {
		t.Fatalf("malformed CI comment blocked another workflow: issues=%#v err=%v", issues, err)
	}
	if _, err := api.listManagedIssues(context.Background(), 7, "CI"); err == nil {
		t.Fatal("malformed CI comment was not failed closed for its workflow")
	}
}

func TestListManagedIssuesIsolatesTruncatedCommentByUniqueWorkflowID(t *testing.T) {
	t.Parallel()

	client := testGitHubClient(t, func(r *http.Request) *http.Response {
		switch r.URL.Path {
		case "/repos/orang-gaboets/octostate/issues":
			return testResponse(r, http.StatusOK, `[{"number":12,"state":"open","title":"incident","body":"","labels":[{"name":"actions-watcher"}],"user":{"login":"`+expectedAppSlug+`[bot]"}}]`)
		case "/repos/orang-gaboets/octostate/issues/12/comments":
			return testResponse(r, http.StatusOK, `[{"user":{"login":"`+expectedAppSlug+`[bot]"},"body":"failure evidence\n\n<!-- actions-watcher:failure:v1 workflow_id=7 run_id=51 attempt=1"}]`)
		default:
			return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
		}
	})
	api := &watcherClient{
		client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"},
		appLogin: expectedAppSlug + "[bot]",
	}
	if issues, err := api.listManagedIssues(context.Background(), 8, "CodeQL Security"); err != nil || len(issues) != 0 {
		t.Fatalf("truncated CI comment blocked another workflow: issues=%#v err=%v", issues, err)
	}
	if _, err := api.listManagedIssues(context.Background(), 7, "CI"); err == nil {
		t.Fatal("truncated CI comment was not failed closed for its workflow")
	}
}

func TestListManagedIssuesDoesNotRouteInlineMarkerText(t *testing.T) {
	t.Parallel()

	client := testGitHubClient(t, func(r *http.Request) *http.Response {
		switch r.URL.Path {
		case "/repos/orang-gaboets/octostate/issues":
			return testResponse(r, http.StatusOK, `[{"number":12,"state":"open","title":"incident","body":"","labels":[{"name":"actions-watcher"}],"user":{"login":"`+expectedAppSlug+`[bot]"}}]`)
		case "/repos/orang-gaboets/octostate/issues/12/comments":
			return testResponse(r, http.StatusOK, `[{"user":{"login":"`+expectedAppSlug+`[bot]"},"body":"Copied marker: <!-- actions-watcher:failure:v1 workflow_id=7 run_id=51 attempt=1 -->"}]`)
		default:
			return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
		}
	})
	api := &watcherClient{
		client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"},
		appLogin: expectedAppSlug + "[bot]",
	}
	if _, err := api.listManagedIssues(context.Background(), 8, "CodeQL Security"); err == nil {
		t.Fatal("inline marker-shaped text was trusted to route the issue")
	}
}

func TestListManagedIssuesRejectsConflictingBodyAndCommentIdentity(t *testing.T) {
	t.Parallel()

	client := testGitHubClient(t, func(r *http.Request) *http.Response {
		switch r.URL.Path {
		case "/repos/orang-gaboets/octostate/issues":
			return testResponse(r, http.StatusOK, `[{"number":12,"state":"open","title":"incident","body":"<!-- actions-watcher:v1 repo_id=42 workflow_id=8 workflow_name=CI -->","labels":[{"name":"actions-watcher"}],"user":{"login":"`+expectedAppSlug+`[bot]"}}]`)
		case "/repos/orang-gaboets/octostate/issues/12/comments":
			return testResponse(r, http.StatusOK, `[{"user":{"login":"`+expectedAppSlug+`[bot]"},"body":"failure evidence\n\n<!-- actions-watcher:failure:v1 workflow_id=7 run_id=51 attempt=1 -->"}]`)
		default:
			return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
		}
	})
	api := &watcherClient{
		client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"},
		appLogin: expectedAppSlug + "[bot]",
	}
	if _, err := api.listManagedIssues(context.Background(), 7, "CI"); err == nil {
		t.Fatal("conflicting body and comment workflow identities were ignored")
	}
}

func TestListManagedIssuesRejectsConflictingValidBodyStateAndCommentIdentity(t *testing.T) {
	t.Parallel()

	repo := watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}
	attempt := watcher.RunAttempt{
		WorkflowID: 7, WorkflowName: "CI", RunID: 51, RunNumber: 51, Attempt: 1,
		Event: "push", HeadBranch: "main", Conclusion: "failure", HeadSHA: "0123456789abcdef",
		HTMLURL:     "https://github.com/orang-gaboets/octostate/actions/runs/51/attempts/1",
		StartedAt:   time.Date(2026, time.November, 28, 10, 0, 0, 0, time.UTC),
		CompletedAt: time.Date(2026, time.November, 28, 10, 1, 0, 0, time.UTC),
	}
	state := watcher.IncidentState{
		WorkflowID: 7, WorkflowName: "CI", Status: watcher.StatusFailing,
		FirstFailure: attempt, LatestFailure: attempt, Latest: attempt,
	}
	body, err := watcher.RenderBodyChecked(repo, state, "")
	if err != nil {
		t.Fatal(err)
	}
	body = strings.Replace(body,
		"<!-- actions-watcher:v1 repo_id=42 workflow_id=7 workflow_name=\"CI\" -->",
		"<!-- actions-watcher:v1 repo_id=42 workflow_id=8 workflow_name=\"CodeQL Security\" -->", 1)

	for _, tc := range []struct {
		name       string
		workflowID int64
		workflow   string
		wantError  bool
	}{
		{name: "state and comment workflow", workflowID: 7, workflow: "CI", wantError: true},
		{name: "body workflow", workflowID: 8, workflow: "CodeQL Security", wantError: true},
		{name: "unrelated workflow", workflowID: 9, workflow: "Go vulnerability monitoring"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			commentsRequested := false
			issue, err := json.Marshal(map[string]any{
				"number": 12, "state": "open", "title": "incident", "body": body,
				"labels": []map[string]string{{"name": watcher.ManagedLabel}},
				"user":   map[string]string{"login": expectedAppSlug + "[bot]"},
			})
			if err != nil {
				t.Fatal(err)
			}
			client := testGitHubClient(t, func(r *http.Request) *http.Response {
				switch r.URL.Path {
				case "/repos/orang-gaboets/octostate/issues":
					return testResponse(r, http.StatusOK, "["+string(issue)+"]")
				case "/repos/orang-gaboets/octostate/issues/12/comments":
					commentsRequested = true
					return testResponse(r, http.StatusOK, `[{"user":{"login":"`+expectedAppSlug+`[bot]"},"body":"failure evidence\n\n<!-- actions-watcher:failure:v1 workflow_id=7 run_id=51 attempt=1 -->"}]`)
				default:
					return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
				}
			})
			api := &watcherClient{client: client, repo: repo, appLogin: expectedAppSlug + "[bot]"}
			issues, err := api.listManagedIssues(context.Background(), tc.workflowID, tc.workflow)
			if (err != nil) != tc.wantError {
				t.Fatalf("listManagedIssues error = %v, wantError %t", err, tc.wantError)
			}
			if !commentsRequested {
				t.Fatal("conflicting valid body and state identities were not checked against App-authored comments")
			}
			if !tc.wantError && len(issues) != 0 {
				t.Fatalf("unrelated workflow received incident candidates: %#v", issues)
			}
		})
	}
}

func TestListManagedIssuesRejectsBodyAndCommentConflictWhenStateIsInvalid(t *testing.T) {
	t.Parallel()

	repo := watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}
	attempt := watcher.RunAttempt{
		WorkflowID: 7, WorkflowName: "CI", RunID: 51, RunNumber: 51, Attempt: 1,
		Event: "push", HeadBranch: "main", Conclusion: "failure", HeadSHA: "0123456789abcdef",
		HTMLURL:     "https://github.com/orang-gaboets/octostate/actions/runs/51/attempts/1",
		StartedAt:   time.Date(2026, time.December, 2, 10, 0, 0, 0, time.UTC),
		CompletedAt: time.Date(2026, time.December, 2, 10, 1, 0, 0, time.UTC),
	}
	state := watcher.IncidentState{
		WorkflowID: 7, WorkflowName: "CI", Status: watcher.StatusFailing,
		FirstFailure: attempt, LatestFailure: attempt, Latest: attempt,
	}
	body, err := watcher.RenderBodyChecked(repo, state, "")
	if err != nil {
		t.Fatal(err)
	}
	body = strings.Replace(body,
		"<!-- actions-watcher:v1 repo_id=42 workflow_id=7 workflow_name=\"CI\" -->",
		"<!-- actions-watcher:v1 repo_id=42 workflow_id=8 workflow_name=\"CodeQL Security\" -->", 1)
	lines := strings.Split(body, "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "<!-- actions-watcher:state:v1 ") {
			lines[i] = "<!-- actions-watcher:state:v1 not-base64 -->"
		}
	}
	body = strings.Join(lines, "\n")
	issue, err := json.Marshal(map[string]any{
		"number": 12, "state": "open", "title": "incident", "body": body,
		"labels": []map[string]string{{"name": watcher.ManagedLabel}},
		"user":   map[string]string{"login": expectedAppSlug + "[bot]"},
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		workflowID   int64
		workflowName string
		wantErr      bool
	}{
		{workflowID: 7, workflowName: "CI", wantErr: true},
		{workflowID: 8, workflowName: "CodeQL Security", wantErr: true},
		{workflowID: 9, workflowName: "Go vulnerability monitoring"},
	} {
		t.Run(tc.workflowName, func(t *testing.T) {
			client := testGitHubClient(t, func(r *http.Request) *http.Response {
				switch r.URL.Path {
				case "/repos/orang-gaboets/octostate/issues":
					return testResponse(r, http.StatusOK, "["+string(issue)+"]")
				case "/repos/orang-gaboets/octostate/issues/12/comments":
					return testResponse(r, http.StatusOK, `[{"user":{"login":"`+expectedAppSlug+`[bot]"},"body":"failure evidence\n\n<!-- actions-watcher:failure:v1 workflow_id=7 run_id=51 attempt=1 -->"}]`)
				default:
					return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
				}
			})
			api := &watcherClient{client: client, repo: repo, appLogin: expectedAppSlug + "[bot]"}
			issues, err := api.listManagedIssues(context.Background(), tc.workflowID, tc.workflowName)
			if (err != nil) != tc.wantErr {
				t.Fatalf("listManagedIssues error = %v, want error=%t", err, tc.wantErr)
			}
			if !tc.wantErr && len(issues) != 0 {
				t.Fatalf("unrelated workflow received incident candidates: %#v", issues)
			}
		})
	}
}

func TestListManagedIssuesUsesValidStateToIsolateMissingBodyIdentity(t *testing.T) {
	t.Parallel()

	repo := watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}
	attempt := watcher.RunAttempt{
		WorkflowID: 7, WorkflowName: "CI", RunID: 51, RunNumber: 51, Attempt: 1,
		Event: "push", HeadBranch: "main", Conclusion: "failure", HeadSHA: "0123456789abcdef",
		HTMLURL:     "https://github.com/orang-gaboets/octostate/actions/runs/51/attempts/1",
		StartedAt:   time.Date(2026, time.December, 2, 10, 0, 0, 0, time.UTC),
		CompletedAt: time.Date(2026, time.December, 2, 10, 1, 0, 0, time.UTC),
	}
	state := watcher.IncidentState{
		WorkflowID: 7, WorkflowName: "CI", Status: watcher.StatusFailing,
		FirstFailure: attempt, LatestFailure: attempt, Latest: attempt,
	}
	body, err := watcher.RenderBodyChecked(repo, state, "")
	if err != nil {
		t.Fatal(err)
	}
	body = strings.TrimPrefix(body, "<!-- actions-watcher:v1 repo_id=42 workflow_id=7 workflow_name=\"CI\" -->\n\n")
	if _, err := watcher.ParseStateMarker(repo, body); err != nil {
		t.Fatalf("test body does not contain valid managed state: %v", err)
	}
	issue, err := json.Marshal(map[string]any{
		"number": 12, "state": "open", "title": "incident", "body": body,
		"labels": []map[string]string{{"name": watcher.ManagedLabel}},
		"user":   map[string]string{"login": expectedAppSlug + "[bot]"},
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		workflowID   int64
		workflowName string
		wantErr      bool
	}{
		{workflowID: 7, workflowName: "CI", wantErr: true},
		{workflowID: 8, workflowName: "CodeQL Security"},
	} {
		t.Run(tc.workflowName, func(t *testing.T) {
			client := testGitHubClient(t, func(r *http.Request) *http.Response {
				switch r.URL.Path {
				case "/repos/orang-gaboets/octostate/issues":
					return testResponse(r, http.StatusOK, "["+string(issue)+"]")
				case "/repos/orang-gaboets/octostate/issues/12/comments":
					return testResponse(r, http.StatusOK, `[]`)
				default:
					return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
				}
			})
			api := &watcherClient{client: client, repo: repo, appLogin: expectedAppSlug + "[bot]"}
			issues, err := api.listManagedIssues(context.Background(), tc.workflowID, tc.workflowName)
			if (err != nil) != tc.wantErr {
				t.Fatalf("listManagedIssues error = %v, want error=%t", err, tc.wantErr)
			}
			if !tc.wantErr && len(issues) != 0 {
				t.Fatalf("unrelated workflow received incident candidates: %#v", issues)
			}
		})
	}
}

func TestListManagedIssuesDoesNotRouteByBodyTextOutsideMalformedIdentity(t *testing.T) {
	t.Parallel()

	client := testGitHubClient(t, func(r *http.Request) *http.Response {
		if r.URL.Path == "/repos/orang-gaboets/octostate/issues/12/comments" {
			return testResponse(r, http.StatusOK, `[]`)
		}
		if r.URL.Path != "/repos/orang-gaboets/octostate/issues" || r.Method != http.MethodGet {
			return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
		}
		body := `<!-- actions-watcher:v1 repo_id=42 workflow_id=8 workflow_name=CI -->` +
			"\n\nMaintainer note: workflow_id=7 was mentioned in an earlier discussion."
		issue, err := json.Marshal(map[string]any{
			"number": 12, "state": "open", "title": "incident", "body": body,
			"user": map[string]string{"login": expectedAppSlug + "[bot]"},
		})
		if err != nil {
			t.Fatal(err)
		}
		return testResponse(r, http.StatusOK, "["+string(issue)+"]")
	})
	api := &watcherClient{
		client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"},
		appLogin: expectedAppSlug + "[bot]",
	}
	if issues, err := api.listManagedIssues(context.Background(), 7, "CI"); err != nil || len(issues) != 0 {
		t.Fatalf("body text for workflow 7 blocked the event: issues=%#v err=%v", issues, err)
	}
	if _, err := api.listManagedIssues(context.Background(), 8, "CodeQL Security"); err == nil {
		t.Fatal("malformed workflow 8 identity was ignored for its workflow")
	}
}

func TestListManagedIssuesRejectsAmbiguousWorkflowIdentity(t *testing.T) {
	t.Parallel()

	client := testGitHubClient(t, func(r *http.Request) *http.Response {
		if r.URL.Path != "/repos/orang-gaboets/octostate/issues" || r.Method != http.MethodGet {
			return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
		}
		return testResponse(r, http.StatusOK, `[{"number":12,"state":"open","title":"incident","body":"<!-- actions-watcher:v1 repo_id=42 workflow_id=7 workflow_id=8 workflow_name=CI -->","labels":[{"name":"actions-watcher"}],"user":{"login":"`+expectedAppSlug+`[bot]"}}]`)
	})
	api := &watcherClient{
		client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"},
		appLogin: expectedAppSlug + "[bot]",
	}
	if _, err := api.listManagedIssues(context.Background(), 8, "CodeQL Security"); err == nil {
		t.Fatal("managed issue with conflicting workflow IDs was ignored")
	}
}

func TestListManagedIssuesRejectsPartiallyMatchingWatcherIdentity(t *testing.T) {
	t.Parallel()

	client := testGitHubClient(t, func(r *http.Request) *http.Response {
		if r.URL.Path != "/repos/orang-gaboets/octostate/issues" || r.Method != http.MethodGet {
			return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
		}
		return testResponse(r, http.StatusOK, `[{"number":12,"state":"open","title":"incident","body":"<!-- actions-watcher:v1 repo_id=42 workflow_id=8 workflow_name=\"CI\" -->","user":{"login":"`+expectedAppSlug+`[bot]"}}]`)
	})
	api := &watcherClient{
		client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"},
		appLogin: expectedAppSlug + "[bot]",
	}
	if _, err := api.listManagedIssues(context.Background(), 7, "CI"); err == nil {
		t.Fatal("partially matching watcher identity was ignored")
	}
}

func TestListManagedIssuesDoesNotFetchCommentsForClosedIncidents(t *testing.T) {
	t.Parallel()

	repo := watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}
	attempt := watcher.RunAttempt{
		WorkflowID: 7, WorkflowName: "CI", RunID: 51, RunNumber: 51, Attempt: 1,
		Event: "push", HeadBranch: "main", Conclusion: "failure", HeadSHA: strings.Repeat("a", 40),
		HTMLURL:     "https://github.com/orang-gaboets/octostate/actions/runs/51/attempts/1",
		StartedAt:   time.Date(2026, time.November, 28, 10, 0, 0, 0, time.UTC),
		CompletedAt: time.Date(2026, time.November, 28, 10, 1, 0, 0, time.UTC),
	}
	body, err := watcher.RenderBodyChecked(repo, watcher.IncidentState{
		WorkflowID: 7, WorkflowName: "CI", Status: watcher.StatusFailing,
		FirstFailure: attempt, LatestFailure: attempt, Latest: attempt,
	}, "")
	if err != nil {
		t.Fatal(err)
	}

	commentReads := 0
	client := testGitHubClient(t, func(r *http.Request) *http.Response {
		if strings.HasSuffix(r.URL.Path, "/issues/12/comments") {
			commentReads++
			return testResponse(r, http.StatusOK, `[]`)
		}
		if r.URL.Path == "/repos/orang-gaboets/octostate/issues" {
			issue, err := json.Marshal(map[string]any{
				"number": 12, "state": "closed", "closed_at": "2026-11-28T12:00:00Z",
				"title": "old incident", "body": body,
				"labels": []map[string]string{{"name": watcher.ManagedLabel}},
				"user":   map[string]string{"login": expectedAppSlug + "[bot]"},
			})
			if err != nil {
				t.Fatal(err)
			}
			return testResponse(r, http.StatusOK, "["+string(issue)+"]")
		}
		return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
	})
	api := &watcherClient{
		client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"},
		appLogin: expectedAppSlug + "[bot]",
	}
	issues, err := api.listManagedIssues(context.Background(), 7, "CI")
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 1 || issues[0].State != "closed" || commentReads != 0 {
		t.Fatalf("issues=%#v comment reads=%d, want one closed incident without reading comments", issues, commentReads)
	}
}

func TestListManagedIssuesRejectsConflictingIdentityOnDamagedClosedIncident(t *testing.T) {
	t.Parallel()

	repo := watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}
	body := "<!-- actions-watcher:v1 repo_id=42 workflow_id=8 workflow_name=\"CodeQL Security\" -->\n" +
		"<!-- actions-watcher:state:v1 not-base64 -->"
	issue, err := json.Marshal(map[string]any{
		"number": 12, "state": "closed", "closed_at": "2026-11-28T12:00:00Z",
		"title": "old CI incident", "body": body,
		"labels": []map[string]string{{"name": watcher.ManagedLabel}},
		"user":   map[string]string{"login": expectedAppSlug + "[bot]"},
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name         string
		workflowID   int64
		workflowName string
		wantErr      bool
	}{
		{name: "pre-closure CI replay", workflowID: 7, workflowName: "CI", wantErr: true},
		{name: "unrelated workflow", workflowID: 9, workflowName: "Go vulnerability monitoring"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			commentReads := 0
			client := testGitHubClient(t, func(r *http.Request) *http.Response {
				switch r.URL.Path {
				case "/repos/orang-gaboets/octostate/issues":
					return testResponse(r, http.StatusOK, "["+string(issue)+"]")
				case "/repos/orang-gaboets/octostate/issues/12/comments":
					commentReads++
					return testResponse(r, http.StatusOK, `[{"user":{"login":"`+expectedAppSlug+`[bot]"},"body":"failure evidence\n\n<!-- actions-watcher:failure:v1 workflow_id=7 run_id=51 attempt=1 -->"}]`)
				default:
					return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
				}
			})
			api := &watcherClient{client: client, repo: repo, appLogin: expectedAppSlug + "[bot]"}
			issues, err := api.listManagedIssues(context.Background(), tc.workflowID, tc.workflowName)
			if (err != nil) != tc.wantErr {
				t.Fatalf("listManagedIssues error = %v, want error=%t", err, tc.wantErr)
			}
			if commentReads != 1 {
				t.Fatalf("comment reads = %d, want 1 for damaged closed identity recovery", commentReads)
			}
			if !tc.wantErr && len(issues) != 0 {
				t.Fatalf("unrelated workflow received incident candidates: %#v", issues)
			}
		})
	}
}

func TestListManagedIssuesDistinguishesUnreadableAndMalformedRecoveryComments(t *testing.T) {
	t.Parallel()

	body := "<!-- actions-watcher:v1 repo_id=42 workflow_id=8 workflow_name=\"CodeQL Security\" -->\n" +
		"<!-- actions-watcher:state:v1 not-base64 -->"
	issue, err := json.Marshal(map[string]any{
		"number": 12, "state": "open", "title": "damaged CodeQL incident", "body": body,
		"labels": []map[string]string{{"name": watcher.ManagedLabel}},
		"user":   map[string]string{"login": expectedAppSlug + "[bot]"},
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name       string
		readFailed bool
		wantErr    bool
	}{
		{name: "comment read failed", readFailed: true, wantErr: true},
		{name: "retrieved malformed comment isolates another workflow"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			commentReads := 0
			client := testGitHubClient(t, func(r *http.Request) *http.Response {
				switch r.URL.Path {
				case "/repos/orang-gaboets/octostate/issues":
					return testResponse(r, http.StatusOK, "["+string(issue)+"]")
				case "/repos/orang-gaboets/octostate/issues/12/comments":
					commentReads++
					if tc.readFailed {
						return testResponse(r, http.StatusServiceUnavailable, `{"message":"comment history unavailable"}`)
					}
					return testResponse(r, http.StatusOK, `[{"user":{"login":"`+expectedAppSlug+`[bot]"},"body":"failure evidence\n\n<!-- actions-watcher:failure:v1 workflow_id=8 run_id=invalid attempt=1 -->"}]`)
				default:
					return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
				}
			})
			api := &watcherClient{
				client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"},
				appLogin: expectedAppSlug + "[bot]",
			}
			issues, err := api.listManagedIssues(context.Background(), 7, "CI")
			if (err != nil) != tc.wantErr {
				t.Fatalf("listManagedIssues error = %v, want error=%t", err, tc.wantErr)
			}
			if commentReads != 1 {
				t.Fatalf("comment reads = %d, want 1", commentReads)
			}
			if !tc.wantErr && len(issues) != 0 {
				t.Fatalf("unrelated workflow received incident candidates: %#v", issues)
			}
		})
	}
}

func TestVerifyInstallationTokenRepositoryScopeRejectsAdditionalRepositories(t *testing.T) {
	t.Parallel()

	client := testGitHubClient(t, func(r *http.Request) *http.Response {
		if r.URL.Path != "/installation/repositories" {
			return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
		}
		return testResponse(r, http.StatusOK, `{"total_count":2,"repositories":[{"id":42,"full_name":"orang-gaboets/octostate"},{"id":43,"full_name":"orang-gaboets/other"}]}`)
	})
	api := &watcherClient{
		client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"},
		appLogin: expectedAppSlug + "[bot]",
	}
	if err := api.verifyInstallationTokenRepositoryScope(context.Background()); err == nil {
		t.Fatal("token spanning multiple repositories was accepted")
	}
}

func TestVerifyInstallationTokenRepositoryScopeChecksSecondPage(t *testing.T) {
	t.Parallel()

	pages := 0
	client := testGitHubClient(t, func(r *http.Request) *http.Response {
		if r.URL.Path != "/installation/repositories" {
			return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
		}
		pages++
		if r.URL.Query().Get("page") == "1" {
			return testResponseWithNextPage(r, http.StatusOK, `{"total_count":2,"repositories":[{"id":42,"full_name":"orang-gaboets/octostate"}]}`)
		}
		return testResponse(r, http.StatusOK, `{"repositories":[{"id":43,"full_name":"orang-gaboets/other"}]}`)
	})
	api := &watcherClient{
		client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"},
		appLogin: expectedAppSlug + "[bot]",
	}
	if err := api.verifyInstallationTokenRepositoryScope(context.Background()); err == nil || pages != 2 {
		t.Fatalf("repository scope error = %v, pages=%d; want error after both pages", err, pages)
	}
}

func TestReadAttemptRequiresTrustedRunIdentityAndRepository(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name           string
		workflowID     int64
		workflowName   string
		workflowPath   string
		branch         string
		event          string
		status         string
		conclusion     string
		repositoryID   int64
		headRepository int64
		wantEligible   bool
		wantJobs       bool
		wantErr        bool
	}{
		{name: "trusted failure", workflowID: 7, branch: "main", headRepository: 42, wantEligible: true, wantJobs: true},
		{name: "workflow ID mismatch", workflowID: 8, branch: "main", headRepository: 42, wantErr: true},
		{name: "workflow name mismatch", workflowID: 7, workflowName: "Untrusted", branch: "main", headRepository: 42, wantErr: true},
		{name: "workflow path mismatch", workflowID: 7, workflowPath: ".github/workflows/codeql.yml", branch: "main", headRepository: 42, wantErr: true},
		{name: "ref-qualified workflow path", workflowID: 7, workflowPath: ".github/workflows/ci.yml@main", branch: "main", headRepository: 42, wantErr: true},
		{name: "workflow filename contains ref delimiter", workflowID: 7, workflowPath: ".github/workflows/ci.yml@rogue.yml@main", branch: "main", headRepository: 42, wantErr: true},
		{name: "repository mismatch", workflowID: 7, branch: "main", repositoryID: 43, headRepository: 42, wantErr: true},
		{name: "fork source", workflowID: 7, branch: "main", headRepository: 43, wantErr: true},
		{name: "untrusted branch", workflowID: 7, branch: "feature", headRepository: 42},
		{name: "pull request source event", workflowID: 7, branch: "main", event: "pull_request", headRepository: 42},
		{name: "incomplete run", workflowID: 7, branch: "main", status: "in_progress", headRepository: 42},
		{name: "successful recovery", workflowID: 7, branch: "main", conclusion: "success", headRepository: 42, wantEligible: true},
		{name: "skipped conclusion", workflowID: 7, branch: "main", conclusion: "skipped", headRepository: 42},
		{name: "neutral conclusion", workflowID: 7, branch: "main", conclusion: "neutral", headRepository: 42},
		{name: "cancelled conclusion", workflowID: 7, branch: "main", conclusion: "cancelled", headRepository: 42},
		{name: "unknown conclusion", workflowID: 7, branch: "main", conclusion: "unexpected", headRepository: 42},
	} {
		t.Run(tc.name, func(t *testing.T) {
			jobsRequested := false
			client := testGitHubClient(t, func(r *http.Request) *http.Response {
				switch r.URL.Path {
				case "/repos/orang-gaboets/octostate/actions/runs/51/attempts/2":
					payload := workflowRunPayload(tc.workflowID, tc.branch, tc.headRepository, 2)
					if tc.workflowName != "" {
						payload = strings.Replace(payload, `"name":"CI"`, fmt.Sprintf(`"name":%q`, tc.workflowName), 1)
					}
					if tc.workflowPath != "" {
						payload = strings.Replace(payload, `"path":".github/workflows/ci.yml"`, fmt.Sprintf(`"path":%q`, tc.workflowPath), 1)
					}
					if tc.event != "" {
						payload = strings.Replace(payload, `"event":"push"`, fmt.Sprintf(`"event":%q`, tc.event), 1)
					}
					if tc.status != "" {
						payload = strings.Replace(payload, `"status":"completed"`, fmt.Sprintf(`"status":%q`, tc.status), 1)
					}
					if tc.conclusion != "" {
						payload = strings.Replace(payload, `"conclusion":"failure"`, fmt.Sprintf(`"conclusion":%q`, tc.conclusion), 1)
					}
					if tc.repositoryID != 0 {
						payload = strings.Replace(payload, `"repository":{"id":42`, fmt.Sprintf(`"repository":{"id":%d`, tc.repositoryID), 1)
					}
					return testResponse(r, http.StatusOK, payload)
				case "/repos/orang-gaboets/octostate/actions/runs/51/attempts/2/jobs":
					jobsRequested = true
					return testResponse(r, http.StatusOK, `{"total_count":1,"jobs":[{"name":"test","conclusion":"failure"}]}`)
				default:
					return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
				}
			})
			api := &watcherClient{client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}}
			got, eligible, err := api.readAttempt(context.Background(), triggerEvent{RunID: 51, WorkflowID: 7, WorkflowName: "CI", Attempt: 2})
			if (err != nil) != tc.wantErr {
				t.Fatalf("readAttempt error = %v, want error=%t", err, tc.wantErr)
			}
			if err != nil {
				if jobsRequested {
					t.Fatal("jobs were requested for an untrusted workflow run")
				}
				return
			}
			if eligible != tc.wantEligible {
				t.Fatalf("eligible=%t, want %t", eligible, tc.wantEligible)
			}
			if jobsRequested != tc.wantJobs {
				t.Fatalf("jobs requested=%t, want %t", jobsRequested, tc.wantJobs)
			}
			if tc.wantJobs {
				if got.FailedJobs == nil || len(got.FailedJobs) != 1 || got.FailedJobs[0] != "test" {
					t.Fatalf("attempt job evidence = %#v", got.FailedJobs)
				}
				if got.HTMLURL != "https://github.com/orang-gaboets/octostate/actions/runs/51/attempts/2" {
					t.Fatalf("attempt URL = %q", got.HTMLURL)
				}
			}
		})
	}
}

func TestReadAttemptMarksExpiredJobEvidenceUnavailable(t *testing.T) {
	t.Parallel()

	client := testGitHubClient(t, func(r *http.Request) *http.Response {
		if strings.HasSuffix(r.URL.Path, "/jobs") {
			return testResponse(r, http.StatusNotFound, `{"message":"run jobs are no longer available"}`)
		}
		return testResponse(r, http.StatusOK, workflowRunPayload(7, "main", 42, 2))
	})
	api := &watcherClient{client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}}
	attempt, eligible, err := api.readAttempt(context.Background(), triggerEvent{RunID: 51, WorkflowID: 7, WorkflowName: "CI", Attempt: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !eligible || attempt.JobDataAvailable || len(attempt.FailedJobs) != 0 {
		t.Fatalf("attempt = %#v, eligible=%t", attempt, eligible)
	}
}

func TestReadAttemptBoundsFailedJobMetadata(t *testing.T) {
	t.Parallel()

	jobs := make([]map[string]string, 80)
	for i := range jobs {
		jobs[i] = map[string]string{"name": fmt.Sprintf("matrix job %03d %s", i, strings.Repeat("x", 500)), "conclusion": "failure"}
	}
	payload, err := json.Marshal(map[string]any{"total_count": len(jobs), "jobs": jobs})
	if err != nil {
		t.Fatal(err)
	}
	client := testGitHubClient(t, func(r *http.Request) *http.Response {
		if strings.HasSuffix(r.URL.Path, "/jobs") {
			return testResponse(r, http.StatusOK, string(payload))
		}
		return testResponse(r, http.StatusOK, workflowRunPayload(7, "main", 42, 2))
	})
	api := &watcherClient{client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}}
	attempt, eligible, err := api.readAttempt(context.Background(), triggerEvent{RunID: 51, WorkflowID: 7, WorkflowName: "CI", Attempt: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !eligible || !attempt.JobDataAvailable || !attempt.FailedJobsTruncated {
		t.Fatalf("attempt = %#v, eligible=%t, want available and truncated job evidence", attempt, eligible)
	}
	if len(attempt.FailedJobs) > 25 {
		t.Fatalf("attempt retained %d job names, want at most 25", len(attempt.FailedJobs))
	}
	for _, name := range attempt.FailedJobs {
		if len(name) > 128 {
			t.Fatalf("attempt retained a %d-byte job name, want at most 128", len(name))
		}
	}
}

func TestReadAttemptLinksToAttemptOne(t *testing.T) {
	t.Parallel()

	client := testGitHubClient(t, func(r *http.Request) *http.Response {
		if strings.HasSuffix(r.URL.Path, "/jobs") {
			return testResponse(r, http.StatusOK, `{"total_count":1,"jobs":[{"name":"test","conclusion":"failure"}]}`)
		}
		if r.URL.Path == "/repos/orang-gaboets/octostate/actions/runs/51/attempts/1" {
			return testResponse(r, http.StatusOK, workflowRunPayload(7, "main", 42, 1))
		}
		return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
	})
	api := &watcherClient{client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}}
	attempt, eligible, err := api.readAttempt(context.Background(), triggerEvent{RunID: 51, WorkflowID: 7, WorkflowName: "CI", Attempt: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !eligible || attempt.HTMLURL != "https://github.com/orang-gaboets/octostate/actions/runs/51/attempts/1" {
		t.Fatalf("attempt URL = %q, eligible=%t", attempt.HTMLURL, eligible)
	}
}

func TestSafeDiagnosticErrorRedactsGitHubResponseDetails(t *testing.T) {
	client := testGitHubClient(t, func(r *http.Request) *http.Response {
		if r.URL.Path != "/repos/orang-gaboets/octostate/actions/runs/51/attempts/1" {
			return testResponse(r, http.StatusNotFound, `{"message":"unexpected request"}`)
		}
		return testResponse(r, http.StatusUnprocessableEntity, `{"message":"SENTINEL_API_MESSAGE","errors":[{"resource":"workflow run","field":"run_id","code":"custom","message":"SENTINEL_VALIDATION_DETAIL"}]}`)
	})
	api := &watcherClient{client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}}
	_, _, err := api.readAttempt(context.Background(), triggerEvent{RunID: 51, WorkflowID: 7, WorkflowName: "CI", Attempt: 1})
	if err == nil || !strings.Contains(err.Error(), "SENTINEL_API_MESSAGE") {
		t.Fatalf("mock did not produce the expected GitHub API error: %v", err)
	}

	got := safeDiagnosticError(err)
	if strings.Contains(got, "SENTINEL") {
		t.Fatalf("safe diagnostic exposed API response details: %q", got)
	}
	for _, want := range []string{"read workflow run 51 attempt 1", "HTTP status 422"} {
		if !strings.Contains(got, want) {
			t.Errorf("safe diagnostic %q does not contain %q", got, want)
		}
	}
}

func TestSafeDiagnosticErrorRedactsSpecializedGitHubErrors(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		status     int
		body       string
		header     string
		headerVal  string
		sentinel   string
		wantStatus string
		wantDetail string
		wantError  func(error) bool
	}{
		{
			name: "primary rate limit", status: http.StatusForbidden,
			body: `{"message":"RATE_LIMIT_SENTINEL"}`, header: "X-RateLimit-Remaining", headerVal: "0",
			sentinel: "RATE_LIMIT_SENTINEL", wantStatus: "403", wantDetail: "rate limit was reset",
			wantError: func(err error) bool { var target *gh.RateLimitError; return errors.As(err, &target) },
		},
		{
			name: "secondary rate limit", status: http.StatusForbidden,
			body:   `{"message":"ABUSE_LIMIT_SENTINEL","documentation_url":"https://docs.github.com/rest/overview/rate-limits-for-the-rest-api#secondary-rate-limits"}`,
			header: "Retry-After", headerVal: "30", sentinel: "ABUSE_LIMIT_SENTINEL", wantStatus: "403", wantDetail: "retry after 30s",
			wantError: func(err error) bool { var target *gh.AbuseRateLimitError; return errors.As(err, &target) },
		},
		{
			name: "two factor authentication", status: http.StatusUnauthorized,
			body: `{"message":"TWO_FACTOR_SENTINEL"}`, header: "X-GitHub-OTP", headerVal: "required; app",
			sentinel: "TWO_FACTOR_SENTINEL", wantStatus: "401",
			wantError: func(err error) bool { var target *gh.TwoFactorAuthError; return errors.As(err, &target) },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testGitHubClient(t, func(r *http.Request) *http.Response {
				response := testResponse(r, tc.status, tc.body)
				response.Header.Set(tc.header, tc.headerVal)
				return response
			})
			api := &watcherClient{client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}}
			_, _, err := api.readAttempt(context.Background(), triggerEvent{RunID: 51, WorkflowID: 7, WorkflowName: "CI", Attempt: 1})
			if err == nil || !tc.wantError(err) {
				t.Fatalf("mock did not produce expected %s error: %v", tc.name, err)
			}

			got := safeDiagnosticError(err)
			if strings.Contains(got, tc.sentinel) {
				t.Fatalf("safe diagnostic exposed API response details: %q", got)
			}
			for _, want := range []string{"read workflow run 51 attempt 1", tc.wantStatus} {
				if !strings.Contains(got, want) {
					t.Errorf("safe diagnostic %q does not contain %q", got, want)
				}
			}
			if tc.wantDetail != "" && !strings.Contains(got, tc.wantDetail) {
				t.Errorf("safe diagnostic %q does not contain %q", got, tc.wantDetail)
			}
		})
	}
}

func TestCreateIssueRedactsBothErrorsForUncertainWrite(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		writeError error
		writeCode  int
		readError  error
		readCode   int
	}{
		{name: "API errors on write and readback", writeCode: http.StatusServiceUnavailable, readCode: http.StatusBadGateway},
		{name: "API write and network readback", writeCode: http.StatusServiceUnavailable, readError: errors.New("readback network unavailable")},
		{name: "network write and API readback", writeError: errors.New("write network unavailable"), readCode: http.StatusBadGateway},
	} {
		t.Run(tc.name, func(t *testing.T) {
			issueReads := 0
			transport := roundTripperWithErrorFunc(func(r *http.Request) (*http.Response, error) {
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/repos/orang-gaboets/octostate/issues":
					issueReads++
					if issueReads == 1 {
						return testResponse(r, http.StatusOK, `[]`), nil
					}
					if tc.readError != nil {
						return nil, tc.readError
					}
					return testResponse(r, tc.readCode, `{"message":"READ_SENTINEL"}`), nil
				case r.Method == http.MethodPost && r.URL.Path == "/repos/orang-gaboets/octostate/issues":
					if tc.writeError != nil {
						return nil, tc.writeError
					}
					return testResponse(r, tc.writeCode, `{"message":"WRITE_SENTINEL"}`), nil
				default:
					return testResponse(r, http.StatusNotFound, `{"message":"not found"}`), nil
				}
			})
			client, err := gh.NewClient(
				gh.WithHTTPClient(&http.Client{Transport: transport}),
				gh.WithURLs(gh.Ptr("https://github.test/"), nil),
			)
			if err != nil {
				t.Fatal(err)
			}
			api := &watcherClient{
				client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"},
				appLogin: expectedAppSlug + "[bot]",
			}
			change := watcher.IssueChange{
				WorkflowID: 7, WorkflowName: "CI", Title: "CI incident",
				Body:      `<!-- actions-watcher:v1 repo_id=42 workflow_id=7 workflow_name="CI" -->`,
				AddLabels: []string{watcher.ManagedLabel, watcher.FailingLabel},
			}
			_, err = api.createIssue(context.Background(), change, nil)
			if err == nil {
				t.Fatal("createIssue succeeded without a matching readback")
			}

			got := safeDiagnosticError(err)
			if !strings.Contains(got, "issue create outcome is uncertain") || !strings.Contains(got, "readback failed") {
				t.Fatalf("uncertain-write context missing from diagnostic: %q", got)
			}
			if strings.Contains(got, "SENTINEL") {
				t.Fatalf("diagnostic exposed GitHub API response details: %q", got)
			}
		})
	}
}

func TestCreateIssueAcceptsAmbiguousWriteWhenReadbackMatches(t *testing.T) {
	t.Parallel()

	change := watcher.IssueChange{
		WorkflowID: 7, WorkflowName: "CI", Title: "ci(actions): investigate CI workflow failures on main",
		Body:      `<!-- actions-watcher:v1 repo_id=42 workflow_id=7 workflow_name="CI" -->`,
		AddLabels: []string{watcher.ManagedLabel, watcher.FailingLabel},
	}
	labels := []string{watcher.ManagedLabel, watcher.FailingLabel}
	issueReads := 0
	client := testGitHubClient(t, func(r *http.Request) *http.Response {
		switch {
		case r.URL.Path == "/repos/orang-gaboets/octostate/issues" && r.Method == http.MethodGet:
			issueReads++
			if issueReads == 1 {
				return testResponse(r, http.StatusOK, `[]`)
			}
			return testResponse(r, http.StatusOK, `[`+testIssueJSON(change.Title, change.Body, "open", labels)+`]`)
		case r.URL.Path == "/repos/orang-gaboets/octostate/issues" && r.Method == http.MethodPost:
			return testResponse(r, http.StatusInternalServerError, `{"message":"response lost after the write"}`)
		case r.URL.Path == "/repos/orang-gaboets/octostate/issues/12/comments" && r.Method == http.MethodGet:
			return testResponse(r, http.StatusOK, `[]`)
		default:
			return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
		}
	})
	api := &watcherClient{
		client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"},
		appLogin: expectedAppSlug + "[bot]",
	}
	created, err := api.createIssue(context.Background(), change, nil)
	if err != nil {
		t.Fatal(err)
	}
	if created.Number != 12 || issueReads != 2 {
		t.Fatalf("created issue = %#v, issue-list reads=%d", created, issueReads)
	}
}

func TestCreateIssueRejectsUncertainOrMismatchedReadback(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		readback string
	}{
		{name: "readback fails", readback: "error"},
		{name: "issue does not match request", readback: "mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			change := watcher.IssueChange{
				WorkflowID: 7, WorkflowName: "CI", Title: "ci(actions): investigate CI workflow failures on main",
				Body:      `<!-- actions-watcher:v1 repo_id=42 workflow_id=7 workflow_name="CI" -->`,
				AddLabels: []string{watcher.ManagedLabel, watcher.FailingLabel},
			}
			issueReads := 0
			client := testGitHubClient(t, func(r *http.Request) *http.Response {
				switch {
				case r.URL.Path == "/repos/orang-gaboets/octostate/issues" && r.Method == http.MethodGet:
					issueReads++
					if issueReads == 1 {
						return testResponse(r, http.StatusOK, `[]`)
					}
					if tc.readback == "error" {
						return testResponse(r, http.StatusInternalServerError, `{"message":"readback unavailable"}`)
					}
					return testResponse(r, http.StatusOK, `[`+testIssueJSON("different title", change.Body, "open", []string{watcher.ManagedLabel, watcher.FailingLabel})+`]`)
				case r.URL.Path == "/repos/orang-gaboets/octostate/issues" && r.Method == http.MethodPost:
					return testResponse(r, http.StatusInternalServerError, `{"message":"write outcome is ambiguous"}`)
				case r.URL.Path == "/repos/orang-gaboets/octostate/issues/12/comments" && r.Method == http.MethodGet:
					return testResponse(r, http.StatusOK, `[]`)
				default:
					return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
				}
			})
			api := &watcherClient{
				client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"},
				appLogin: expectedAppSlug + "[bot]",
			}
			if _, err := api.createIssue(context.Background(), change, nil); err == nil {
				t.Fatal("ambiguous issue creation was accepted without matching readback")
			}
		})
	}
}

func TestPatchIssueAcceptsAmbiguousWriteWhenReadbackMatches(t *testing.T) {
	t.Parallel()

	const initialBody = "old managed issue body"
	var currentTitle, currentBody = "Incident", initialBody
	var currentLabels = []string{"actions-watcher", "workflow: failing", "triaged"}
	patches := 0
	client := testGitHubClient(t, func(r *http.Request) *http.Response {
		switch {
		case r.URL.Path == "/repos/orang-gaboets/octostate/issues/12" && r.Method == http.MethodGet:
			return testResponse(r, http.StatusOK, testIssueJSON(currentTitle, currentBody, "open", currentLabels))
		case r.URL.Path == "/repos/orang-gaboets/octostate/issues/12/comments" && r.Method == http.MethodGet:
			return testResponse(r, http.StatusOK, `[]`)
		case r.URL.Path == "/repos/orang-gaboets/octostate/issues/12" && r.Method == http.MethodPatch:
			patches++
			var request struct {
				Title  string   `json:"title"`
				Body   string   `json:"body"`
				Labels []string `json:"labels"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Fatalf("decode issue patch: %v", err)
			}
			currentTitle, currentBody, currentLabels = request.Title, request.Body, request.Labels
			return testResponse(r, http.StatusInternalServerError, `{"message":"response lost after the write"}`)
		default:
			return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
		}
	})
	api := &watcherClient{client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}}
	current := watcher.IssueSnapshot{
		Number: 12, State: "open", AuthorLogin: expectedAppSlug + "[bot]", Title: currentTitle,
		Body: initialBody, Labels: []string{"actions-watcher", "workflow: failing", "triaged"},
	}
	if err := api.patchIssue(context.Background(), current, "Incident", "new managed issue body", []string{"actions-watcher", "triaged", "workflow: recovered"}); err != nil {
		t.Fatal(err)
	}
	if patches != 1 || currentTitle != "Incident" || currentBody != "new managed issue body" || !sameLabels(currentLabels, []string{"actions-watcher", "triaged", "workflow: recovered"}) {
		t.Fatalf("write readback mismatch: patches=%d title=%q body=%q labels=%v", patches, currentTitle, currentBody, currentLabels)
	}
}

func TestApplyChangePostsFirstFailureCommentOnCreate(t *testing.T) {
	t.Parallel()

	for _, listLags := range []bool{false, true} {
		t.Run(fmt.Sprintf("list lag %t", listLags), func(t *testing.T) {
			t.Parallel()
			change := testCreateChange(t)
			labels := []string{watcher.ManagedLabel, watcher.FailingLabel}
			var comments []map[string]any
			creates, commentWrites, patches := 0, 0, 0
			client := testGitHubClient(t, func(r *http.Request) *http.Response {
				switch {
				case r.URL.Path == "/repos/orang-gaboets/octostate/labels" && r.Method == http.MethodGet:
					return testResponse(r, http.StatusOK, `[{"name":"actions-watcher"},{"name":"workflow: failing"},{"name":"workflow: recovered"}]`)
				case r.URL.Path == "/repos/orang-gaboets/octostate/issues" && r.Method == http.MethodGet:
					if creates == 0 || listLags {
						return testResponse(r, http.StatusOK, `[]`)
					}
					return testResponse(r, http.StatusOK, `[`+testIssueJSON(change.Title, change.Body, "open", labels)+`]`)
				case r.URL.Path == "/repos/orang-gaboets/octostate/issues" && r.Method == http.MethodPost:
					creates++
					return testResponse(r, http.StatusCreated, testIssueJSON(change.Title, change.Body, "open", labels))
				case r.URL.Path == "/repos/orang-gaboets/octostate/issues/12" && r.Method == http.MethodGet:
					return testResponse(r, http.StatusOK, testIssueJSON(change.Title, change.Body, "open", labels))
				case r.URL.Path == "/repos/orang-gaboets/octostate/issues/12/comments" && r.Method == http.MethodGet:
					encoded, _ := json.Marshal(comments)
					return testResponse(r, http.StatusOK, string(encoded))
				case r.URL.Path == "/repos/orang-gaboets/octostate/issues/12/comments" && r.Method == http.MethodPost:
					commentWrites++
					var request struct {
						Body string `json:"body"`
					}
					if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
						t.Fatalf("decode comment request: %v", err)
					}
					comments = append(comments, map[string]any{"id": len(comments) + 1, "body": request.Body, "user": map[string]string{"login": expectedAppSlug + "[bot]"}})
					return testResponse(r, http.StatusCreated, `{"id":1}`)
				case r.Method == http.MethodPatch:
					patches++
					return testResponse(r, http.StatusOK, `{}`)
				default:
					return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
				}
			})
			api := testWatcherClient(client)
			if _, err := api.applyChange(context.Background(), change, nil); err != nil {
				t.Fatal(err)
			}
			if creates != 1 || commentWrites != 1 || patches != 0 || len(comments) != 1 {
				t.Fatalf("creates=%d comments=%d patches=%d stored=%d", creates, commentWrites, patches, len(comments))
			}
			posted, _ := comments[0]["body"].(string)
			for _, want := range []string{
				change.Comments[0].Marker,
				"https://github.com/orang-gaboets/octostate/actions/runs/51/attempts/1",
				"2026-11-28T10:00:00Z",
				strings.Repeat("a", 40),
				"`test`",
			} {
				if !strings.Contains(posted, want) {
					t.Errorf("posted comment missing %q\n%s", want, posted)
				}
			}

			repeat := change
			repeat.Action = watcher.ActionUpdate
			repeat.IssueNumber = 12
			repeat.AddLabels = nil
			initial := []watcher.IssueSnapshot{{
				Number: 12, State: "open", AuthorLogin: expectedAppSlug + "[bot]", Title: change.Title, Body: change.Body, Labels: labels,
				Comments: []watcher.CommentSnapshot{{ID: 1, AuthorLogin: expectedAppSlug + "[bot]", Body: posted}},
			}}
			if _, err := api.applyChange(context.Background(), repeat, initial); err != nil {
				t.Fatal(err)
			}
			if creates != 1 || commentWrites != 1 {
				t.Fatalf("repeated delivery created=%d comments=%d", creates, commentWrites)
			}
		})
	}
}

func TestApplyChangeRepairsUnclearFailureCommentWithoutAnotherCreate(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		status int
		want   string
	}{
		{name: "comment write fails", status: http.StatusInternalServerError, want: "comment outcome is uncertain"},
		{name: "comment readback misses the write", status: http.StatusCreated, want: "created watcher comment did not appear in readback"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			change := testCreateChange(t)
			labels := []string{watcher.ManagedLabel, watcher.FailingLabel}
			var comments []map[string]any
			creates, commentWrites := 0, 0
			client := testGitHubClient(t, func(r *http.Request) *http.Response {
				switch {
				case r.URL.Path == "/repos/orang-gaboets/octostate/labels" && r.Method == http.MethodGet:
					return testResponse(r, http.StatusOK, `[{"name":"actions-watcher"},{"name":"workflow: failing"},{"name":"workflow: recovered"}]`)
				case r.URL.Path == "/repos/orang-gaboets/octostate/issues" && r.Method == http.MethodGet:
					if creates == 0 {
						return testResponse(r, http.StatusOK, `[]`)
					}
					return testResponse(r, http.StatusOK, `[`+testIssueJSON(change.Title, change.Body, "open", labels)+`]`)
				case r.URL.Path == "/repos/orang-gaboets/octostate/issues" && r.Method == http.MethodPost:
					creates++
					return testResponse(r, http.StatusCreated, testIssueJSON(change.Title, change.Body, "open", labels))
				case r.URL.Path == "/repos/orang-gaboets/octostate/issues/12" && r.Method == http.MethodGet:
					return testResponse(r, http.StatusOK, testIssueJSON(change.Title, change.Body, "open", labels))
				case r.URL.Path == "/repos/orang-gaboets/octostate/issues/12/comments" && r.Method == http.MethodGet:
					encoded, _ := json.Marshal(comments)
					return testResponse(r, http.StatusOK, string(encoded))
				case r.URL.Path == "/repos/orang-gaboets/octostate/issues/12/comments" && r.Method == http.MethodPost:
					commentWrites++
					if commentWrites == 1 {
						return testResponse(r, tc.status, `{"message":"COMMENT_SENTINEL"}`)
					}
					var request struct {
						Body string `json:"body"`
					}
					if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
						t.Fatalf("decode comment request: %v", err)
					}
					comments = append(comments, map[string]any{"id": 1, "body": request.Body, "user": map[string]string{"login": expectedAppSlug + "[bot]"}})
					return testResponse(r, http.StatusCreated, `{"id":1}`)
				default:
					return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
				}
			})
			api := testWatcherClient(client)
			err := error(nil)
			if _, err = api.applyChange(context.Background(), change, nil); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("applyChange error = %v, want %q", err, tc.want)
			}
			if creates != 1 || commentWrites != 1 || len(comments) != 0 {
				t.Fatalf("unclear write created=%d comments=%d stored=%d", creates, commentWrites, len(comments))
			}
			if strings.Contains(safeDiagnosticError(err), "COMMENT_SENTINEL") {
				t.Fatalf("diagnostic exposed comment API details: %q", safeDiagnosticError(err))
			}

			repair := change
			repair.Action = watcher.ActionUpdate
			repair.IssueNumber = 12
			repair.AddLabels = nil
			initial := []watcher.IssueSnapshot{{
				Number: 12, State: "open", AuthorLogin: expectedAppSlug + "[bot]", Title: change.Title, Body: change.Body, Labels: labels,
			}}
			if _, err := api.applyChange(context.Background(), repair, initial); err != nil {
				t.Fatal(err)
			}
			if creates != 1 || commentWrites != 2 || len(comments) != 1 {
				t.Fatalf("repair created=%d comments=%d stored=%d", creates, commentWrites, len(comments))
			}
			if _, err := api.applyChange(context.Background(), repair, []watcher.IssueSnapshot{{
				Number: 12, State: "open", AuthorLogin: expectedAppSlug + "[bot]", Title: change.Title, Body: change.Body, Labels: labels,
				Comments: []watcher.CommentSnapshot{{ID: 1, AuthorLogin: expectedAppSlug + "[bot]", Body: change.Comments[0].Body}},
			}}); err != nil {
				t.Fatal(err)
			}
			if creates != 1 || commentWrites != 2 {
				t.Fatalf("repeat after repair created=%d comments=%d", creates, commentWrites)
			}
		})
	}
}

func TestCreateIssueListLagDoesNotCreateTwice(t *testing.T) {
	t.Parallel()

	change := testCreateChange(t)
	labels := []string{watcher.ManagedLabel, watcher.FailingLabel}
	for _, tc := range []struct {
		name    string
		create  string
		read    string
		wantErr string
	}{
		{name: "direct read fails", create: testIssueJSON(change.Title, change.Body, "open", labels), read: "error", wantErr: "read back created issue #12"},
		{name: "created issue is closed", create: testIssueJSON(change.Title, change.Body, "open", labels), read: "closed", wantErr: "refusing to modify"},
		{name: "created issue has unexpected state", create: testIssueJSON(change.Title, change.Body, "open", labels), read: "unexpected", wantErr: "created issue #12 is not open"},
		{name: "created issue does not match", create: testIssueJSON(change.Title, change.Body, "open", labels), read: "mismatch", wantErr: "does not match"},
		{name: "create response has no issue number", create: `{}`, read: "unused", wantErr: "found 0 incidents; expected 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			creates := 0
			client := testGitHubClient(t, func(r *http.Request) *http.Response {
				switch {
				case r.URL.Path == "/repos/orang-gaboets/octostate/issues" && r.Method == http.MethodGet:
					return testResponse(r, http.StatusOK, `[]`)
				case r.URL.Path == "/repos/orang-gaboets/octostate/issues" && r.Method == http.MethodPost:
					creates++
					return testResponse(r, http.StatusCreated, tc.create)
				case r.URL.Path == "/repos/orang-gaboets/octostate/issues/12" && r.Method == http.MethodGet:
					switch tc.read {
					case "error":
						return testResponse(r, http.StatusBadGateway, `{"message":"READ_SENTINEL"}`)
					case "closed":
						return testResponse(r, http.StatusOK, testIssueJSON(change.Title, change.Body, "closed", labels))
					case "unexpected":
						return testResponse(r, http.StatusOK, testIssueJSON(change.Title, change.Body, "STATE_SENTINEL", labels))
					case "mismatch":
						return testResponse(r, http.StatusOK, testIssueJSON("different title", change.Body, "open", labels))
					default:
						return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
					}
				case strings.HasSuffix(r.URL.Path, "/comments") && r.Method == http.MethodGet:
					return testResponse(r, http.StatusOK, `[]`)
				case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/comments"):
					t.Errorf("comment posted after an unverified create: %s", r.URL.Path)
					return testResponse(r, http.StatusCreated, `{}`)
				default:
					return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
				}
			})
			api := testWatcherClient(client)
			_, err := api.createIssue(context.Background(), change, nil)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("createIssue error = %v, want %q", err, tc.wantErr)
			}
			if creates != 1 {
				t.Fatalf("issue creates = %d, want 1", creates)
			}
			if strings.Contains(safeDiagnosticError(err), "SENTINEL") {
				t.Fatalf("diagnostic exposed API response details: %q", safeDiagnosticError(err))
			}
		})
	}
}

func TestApplyChangeRejectsReadbackIncidentWithDifferentNumber(t *testing.T) {
	t.Parallel()

	change := testCreateChange(t)
	labels := []string{watcher.ManagedLabel, watcher.FailingLabel}
	creates, commentWrites, lists := 0, 0, 0
	client := testGitHubClient(t, func(r *http.Request) *http.Response {
		switch {
		case r.URL.Path == "/repos/orang-gaboets/octostate/labels" && r.Method == http.MethodGet:
			return testResponse(r, http.StatusOK, `[{"name":"actions-watcher"},{"name":"workflow: failing"},{"name":"workflow: recovered"}]`)
		case r.URL.Path == "/repos/orang-gaboets/octostate/issues" && r.Method == http.MethodGet:
			lists++
			if lists == 1 {
				return testResponse(r, http.StatusOK, `[]`)
			}
			return testResponse(r, http.StatusOK, `[`+testIssueJSONNumber(13, change.Title, change.Body, "open", labels)+`]`)
		case r.URL.Path == "/repos/orang-gaboets/octostate/issues" && r.Method == http.MethodPost:
			creates++
			return testResponse(r, http.StatusCreated, testIssueJSON(change.Title, change.Body, "open", labels))
		case strings.HasSuffix(r.URL.Path, "/comments") && r.Method == http.MethodGet:
			return testResponse(r, http.StatusOK, `[]`)
		case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/comments"):
			commentWrites++
			return testResponse(r, http.StatusCreated, `{"id":1}`)
		default:
			return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
		}
	})
	api := testWatcherClient(client)
	if _, err := api.applyChange(context.Background(), change, nil); err == nil || !strings.Contains(err.Error(), "created issue #12 does not match readback incident #13") {
		t.Fatalf("applyChange error = %v", err)
	}
	if creates != 1 || commentWrites != 0 {
		t.Fatalf("contradictory readback created=%d comments=%d", creates, commentWrites)
	}
}

func TestCreateIssueRejectsDirectReadbackWithDifferentNumber(t *testing.T) {
	t.Parallel()

	change := testCreateChange(t)
	labels := []string{watcher.ManagedLabel, watcher.FailingLabel}
	creates := 0
	client := testGitHubClient(t, func(r *http.Request) *http.Response {
		switch {
		case r.URL.Path == "/repos/orang-gaboets/octostate/issues" && r.Method == http.MethodGet:
			return testResponse(r, http.StatusOK, `[]`)
		case r.URL.Path == "/repos/orang-gaboets/octostate/issues" && r.Method == http.MethodPost:
			creates++
			return testResponse(r, http.StatusCreated, testIssueJSON(change.Title, change.Body, "open", labels))
		case r.URL.Path == "/repos/orang-gaboets/octostate/issues/12" && r.Method == http.MethodGet:
			return testResponse(r, http.StatusOK, testIssueJSONNumber(13, change.Title, change.Body, "open", labels))
		case strings.HasSuffix(r.URL.Path, "/comments") && r.Method == http.MethodGet:
			return testResponse(r, http.StatusOK, `[]`)
		default:
			return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
		}
	})
	api := testWatcherClient(client)
	if _, err := api.createIssue(context.Background(), change, nil); err == nil || !strings.Contains(err.Error(), "issue #12 readback returned a different issue") {
		t.Fatalf("createIssue error = %v", err)
	}
	if creates != 1 {
		t.Fatalf("issue creates = %d, want 1", creates)
	}
}

func TestApplyChangeDeduplicatesLaggingCommittedFailureComment(t *testing.T) {
	t.Parallel()

	change := testCreateChange(t)
	labels := []string{watcher.ManagedLabel, watcher.FailingLabel}
	var comments []map[string]any
	creates, commentWrites, lists := 0, 0, 0
	commentsVisible := false
	client := testGitHubClient(t, func(r *http.Request) *http.Response {
		switch {
		case r.URL.Path == "/repos/orang-gaboets/octostate/labels" && r.Method == http.MethodGet:
			return testResponse(r, http.StatusOK, `[{"name":"actions-watcher"},{"name":"workflow: failing"},{"name":"workflow: recovered"}]`)
		case r.URL.Path == "/repos/orang-gaboets/octostate/issues" && r.Method == http.MethodGet:
			lists++
			if lists == 1 {
				return testResponse(r, http.StatusOK, `[]`)
			}
			return testResponse(r, http.StatusOK, `[`+testIssueJSON(change.Title, change.Body, "open", labels)+`]`)
		case r.URL.Path == "/repos/orang-gaboets/octostate/issues" && r.Method == http.MethodPost:
			creates++
			return testResponse(r, http.StatusCreated, testIssueJSON(change.Title, change.Body, "open", labels))
		case r.URL.Path == "/repos/orang-gaboets/octostate/issues/12" && r.Method == http.MethodGet:
			return testResponse(r, http.StatusOK, testIssueJSON(change.Title, change.Body, "open", labels))
		case r.URL.Path == "/repos/orang-gaboets/octostate/issues/12/comments" && r.Method == http.MethodGet:
			if !commentsVisible {
				return testResponse(r, http.StatusOK, `[]`)
			}
			encoded, _ := json.Marshal(comments)
			return testResponse(r, http.StatusOK, string(encoded))
		case r.URL.Path == "/repos/orang-gaboets/octostate/issues/12/comments" && r.Method == http.MethodPost:
			commentWrites++
			var request struct {
				Body string `json:"body"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Fatalf("decode comment request: %v", err)
			}
			comments = append(comments, map[string]any{"id": 1, "body": request.Body, "user": map[string]string{"login": expectedAppSlug + "[bot]"}})
			return testResponse(r, http.StatusCreated, `{"id":1}`)
		default:
			return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
		}
	})
	api := testWatcherClient(client)
	if _, err := api.applyChange(context.Background(), change, nil); err == nil || !strings.Contains(err.Error(), "created watcher comment did not appear in readback") {
		t.Fatalf("applyChange error = %v", err)
	}
	if creates != 1 || commentWrites != 1 || len(comments) != 1 {
		t.Fatalf("lagging committed comment created=%d comments=%d stored=%d", creates, commentWrites, len(comments))
	}
	stored, _ := comments[0]["body"].(string)
	if stored != change.Comments[0].Body || !strings.Contains(stored, change.Comments[0].Marker) {
		t.Fatalf("stored comment = %q", stored)
	}

	commentsVisible = true
	repair := change
	repair.Action = watcher.ActionUpdate
	repair.IssueNumber = 12
	repair.AddLabels = nil
	initial := []watcher.IssueSnapshot{{
		Number: 12, State: "open", AuthorLogin: expectedAppSlug + "[bot]", Title: change.Title, Body: change.Body, Labels: labels,
		Comments: []watcher.CommentSnapshot{{ID: 1, AuthorLogin: expectedAppSlug + "[bot]", Body: stored}},
	}}
	if _, err := api.applyChange(context.Background(), repair, initial); err != nil {
		t.Fatal(err)
	}
	if creates != 1 || commentWrites != 1 || len(comments) != 1 {
		t.Fatalf("later reconciliation created=%d comments=%d stored=%d", creates, commentWrites, len(comments))
	}
}

func TestCreateIssueListLagRejectsUnexpectedExtraIncidents(t *testing.T) {
	t.Parallel()

	change := testCreateChange(t)
	labels := []string{watcher.ManagedLabel, watcher.FailingLabel}
	creates, lists := 0, 0
	client := testGitHubClient(t, func(r *http.Request) *http.Response {
		switch {
		case r.URL.Path == "/repos/orang-gaboets/octostate/issues" && r.Method == http.MethodGet:
			lists++
			if lists == 1 {
				return testResponse(r, http.StatusOK, `[]`)
			}
			return testResponse(r, http.StatusOK, `[`+testIssueJSON(change.Title, change.Body, "open", labels)+`,`+testIssueJSONNumber(13, change.Title, change.Body, "open", labels)+`]`)
		case r.URL.Path == "/repos/orang-gaboets/octostate/issues" && r.Method == http.MethodPost:
			creates++
			return testResponse(r, http.StatusCreated, testIssueJSON(change.Title, change.Body, "open", labels))
		case strings.HasSuffix(r.URL.Path, "/comments") && r.Method == http.MethodGet:
			return testResponse(r, http.StatusOK, `[]`)
		default:
			return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
		}
	})
	api := testWatcherClient(client)
	if _, err := api.createIssue(context.Background(), change, nil); err == nil || !strings.Contains(err.Error(), "found 2 incidents; expected 1") {
		t.Fatalf("createIssue error = %v", err)
	}
	if creates != 1 {
		t.Fatalf("issue creates = %d, want 1", creates)
	}
}

func testWatcherClient(client *gh.Client) *watcherClient {
	return &watcherClient{
		client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"},
		appLogin: expectedAppSlug + "[bot]",
	}
}

func testCreateChange(t *testing.T) watcher.IssueChange {
	t.Helper()
	started := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	attempt := watcher.RunAttempt{
		WorkflowID: 7, WorkflowName: "CI", RunID: 51, RunNumber: 10, Attempt: 1,
		Event: "push", HeadBranch: "main", Conclusion: "failure", HeadSHA: strings.Repeat("a", 40),
		HTMLURL:   "https://github.com/orang-gaboets/octostate/actions/runs/51/attempts/1",
		StartedAt: started, CompletedAt: started.Add(time.Minute), FailedJobs: []string{"test"}, JobDataAvailable: true,
	}
	change, err := watcher.ReconcileEvent(watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}, expectedAppSlug+"[bot]", attempt, nil)
	if err != nil {
		t.Fatal(err)
	}
	if change.Action != watcher.ActionCreate || len(change.Comments) != 1 {
		t.Fatalf("create plan = %#v", change)
	}
	return change
}

func testIssueJSONNumber(number int, title, body, state string, labels []string) string {
	encoded := testIssueJSON(title, body, state, labels)
	return strings.Replace(encoded, `"number":12`, fmt.Sprintf(`"number":%d`, number), 1)
}

func TestSameLabelsIgnoresOrderAndPreservesDuplicates(t *testing.T) {
	t.Parallel()

	if !sameLabels([]string{"triaged", "actions-watcher"}, []string{"actions-watcher", "triaged"}) {
		t.Fatal("label order should not affect equality")
	}
	if sameLabels([]string{"actions-watcher", "actions-watcher"}, []string{"actions-watcher"}) {
		t.Fatal("duplicate labels should still affect equality")
	}
	if !sameLabels(nil, []string{}) {
		t.Fatal("nil and empty label sets should remain equivalent")
	}
}

func TestPatchIssueRefusesIssueClosedDuringPreflight(t *testing.T) {
	t.Parallel()

	patches := 0
	client := testGitHubClient(t, func(r *http.Request) *http.Response {
		switch {
		case r.URL.Path == "/repos/orang-gaboets/octostate/issues/12" && r.Method == http.MethodGet:
			return testResponse(r, http.StatusOK, `{"number":12,"state":"closed","title":"Incident","body":"body","closed_at":"2026-11-28T12:00:00Z","labels":[{"name":"actions-watcher"},{"name":"workflow: failing"}],"user":{"login":"`+expectedAppSlug+`[bot]"}}`)
		case r.URL.Path == "/repos/orang-gaboets/octostate/issues/12/comments" && r.Method == http.MethodGet:
			return testResponse(r, http.StatusOK, `[]`)
		case r.URL.Path == "/repos/orang-gaboets/octostate/issues/12" && r.Method == http.MethodPatch:
			patches++
			return testResponse(r, http.StatusOK, `{}`)
		default:
			return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
		}
	})
	api := &watcherClient{client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}}
	current := watcher.IssueSnapshot{
		Number: 12, State: "open", AuthorLogin: expectedAppSlug + "[bot]", Title: "Incident",
		Body: "body", Labels: []string{"actions-watcher", "workflow: failing"},
	}
	if err := api.patchIssue(context.Background(), current, "Incident", "changed body", current.Labels); err == nil {
		t.Fatal("closed issue was accepted for update")
	}
	if patches != 0 {
		t.Fatalf("closed issue received %d PATCH requests", patches)
	}
}

func TestEnsureCommentsAcceptsAmbiguousWriteWhenMarkerIsReadBack(t *testing.T) {
	t.Parallel()

	const issueBody = "incident body"
	var comments []map[string]any
	commentWrites := 0
	client := testGitHubClient(t, func(r *http.Request) *http.Response {
		switch {
		case r.URL.Path == "/repos/orang-gaboets/octostate/issues/12" && r.Method == http.MethodGet:
			return testResponse(r, http.StatusOK, testIssueJSON("Incident", issueBody, "open", []string{"actions-watcher", "workflow: failing"}))
		case r.URL.Path == "/repos/orang-gaboets/octostate/issues/12/comments" && r.Method == http.MethodGet:
			encoded, _ := json.Marshal(comments)
			return testResponse(r, http.StatusOK, string(encoded))
		case r.URL.Path == "/repos/orang-gaboets/octostate/issues/12/comments" && r.Method == http.MethodPost:
			commentWrites++
			var request struct {
				Body string `json:"body"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Fatalf("decode comment request: %v", err)
			}
			comments = append(comments, map[string]any{
				"id": 99, "body": request.Body,
				"user": map[string]string{"login": expectedAppSlug + "[bot]"},
			})
			return testResponse(r, http.StatusInternalServerError, `{"message":"response lost after the write"}`)
		default:
			return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
		}
	})
	api := &watcherClient{client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}, appLogin: expectedAppSlug + "[bot]"}
	issue := watcher.IssueSnapshot{
		Number: 12, State: "open", AuthorLogin: expectedAppSlug + "[bot]", Title: "Incident",
		Body: issueBody, Labels: []string{"actions-watcher", "workflow: failing"},
	}
	comment := watcher.ManagedComment{Marker: "<!-- actions-watcher:failure:v1 workflow_id=7 run_id=51 attempt=1 -->", Body: "failure evidence\n\n<!-- actions-watcher:failure:v1 workflow_id=7 run_id=51 attempt=1 -->"}
	updated, err := api.ensureComments(context.Background(), issue, []watcher.ManagedComment{comment})
	if err != nil {
		t.Fatal(err)
	}
	if commentWrites != 1 || len(updated.Comments) != 1 || updated.Comments[0].Body != comment.Body {
		t.Fatalf("write readback mismatch: writes=%d comments=%#v", commentWrites, updated.Comments)
	}
}

func TestApplyChangeForLateFailureOnlyAddsComment(t *testing.T) {
	t.Parallel()

	const issueBody = "managed status body"
	labels := []string{"actions-watcher", "workflow: recovered", "triaged"}
	var comments []map[string]any
	labelReads, issuePatches, commentWrites := 0, 0, 0
	client := testGitHubClient(t, func(r *http.Request) *http.Response {
		switch {
		case r.URL.Path == "/repos/orang-gaboets/octostate/labels" && r.Method == http.MethodGet:
			labelReads++
			return testResponse(r, http.StatusNotFound, `{"message":"labels are not provisioned"}`)
		case r.URL.Path == "/repos/orang-gaboets/octostate/issues/12" && r.Method == http.MethodGet:
			return testResponse(r, http.StatusOK, testIssueJSON("Incident", issueBody, "open", labels))
		case r.URL.Path == "/repos/orang-gaboets/octostate/issues/12/comments" && r.Method == http.MethodGet:
			encoded, _ := json.Marshal(comments)
			return testResponse(r, http.StatusOK, string(encoded))
		case r.URL.Path == "/repos/orang-gaboets/octostate/issues/12/comments" && r.Method == http.MethodPost:
			commentWrites++
			var request struct {
				Body string `json:"body"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Fatalf("decode comment request: %v", err)
			}
			comments = append(comments, map[string]any{"id": 1, "body": request.Body, "user": map[string]string{"login": expectedAppSlug + "[bot]"}})
			return testResponse(r, http.StatusCreated, `{"id":1}`)
		case r.URL.Path == "/repos/orang-gaboets/octostate/issues/12" && r.Method == http.MethodPatch:
			issuePatches++
			return testResponse(r, http.StatusOK, `{}`)
		default:
			return testResponse(r, http.StatusNotFound, `{"message":"not found"}`)
		}
	})
	api := &watcherClient{client: client, repo: watcher.RepositoryIdentity{ID: 42, Owner: "orang-gaboets", Name: "octostate"}, appLogin: expectedAppSlug + "[bot]"}
	initial := []watcher.IssueSnapshot{{
		Number: 12, State: "open", AuthorLogin: expectedAppSlug + "[bot]", Title: "Incident",
		Body: issueBody, Labels: labels,
	}}
	change := watcher.IssueChange{
		Action: watcher.ActionUpdate, IssueNumber: 12, Title: "Incident", Body: issueBody,
		Status:   watcher.StatusRecovered,
		Comments: []watcher.ManagedComment{{Marker: "<!-- failure-marker -->", Body: "late failure evidence\n\n<!-- failure-marker -->"}},
	}
	if _, err := api.applyChange(context.Background(), change, initial); err != nil {
		t.Fatal(err)
	}
	if labelReads != 0 || issuePatches != 0 || commentWrites != 1 {
		t.Fatalf("late failure effects: label reads=%d issue patches=%d comments=%d", labelReads, issuePatches, commentWrites)
	}
}

type roundTripperFunc func(*http.Request) *http.Response

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r), nil }

type roundTripperWithErrorFunc func(*http.Request) (*http.Response, error)

func (f roundTripperWithErrorFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func testGitHubClient(t *testing.T, respond func(*http.Request) *http.Response) *gh.Client {
	t.Helper()
	httpClient := &http.Client{Transport: roundTripperFunc(respond)}
	client, err := gh.NewClient(gh.WithHTTPClient(httpClient), gh.WithURLs(gh.Ptr("https://github.test/"), nil))
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func testResponse(request *http.Request, status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}},
		Body: io.NopCloser(strings.NewReader(body)), Request: request,
	}
}

func testResponseWithNextPage(request *http.Request, status int, body string) *http.Response {
	response := testResponse(request, status, body)
	nextURL := *request.URL
	query := nextURL.Query()
	query.Set("page", "2")
	nextURL.RawQuery = query.Encode()
	response.Header.Set("Link", fmt.Sprintf("<%s>; rel=\"next\"", nextURL.String()))
	return response
}

func testIssueJSON(title, body, state string, labels []string) string {
	labelObjects := make([]map[string]string, 0, len(labels))
	for _, name := range labels {
		labelObjects = append(labelObjects, map[string]string{"name": name})
	}
	issue := map[string]any{
		"number": 12, "state": state, "title": title, "body": body,
		"labels": labelObjects, "user": map[string]string{"login": expectedAppSlug + "[bot]"},
	}
	encoded, _ := json.Marshal(issue)
	return string(encoded)
}

func workflowRunPayload(workflowID int64, branch string, headRepositoryID int64, attempt int) string {
	return fmt.Sprintf(`{"id":51,"name":"CI","workflow_id":%d,"path":".github/workflows/ci.yml","run_number":10,"run_attempt":%d,"event":"push","status":"completed","conclusion":"failure","head_branch":%q,"head_sha":"%s","run_started_at":"2026-11-28T10:00:00Z","updated_at":"2026-11-28T10:01:00Z","repository":{"id":42,"full_name":"orang-gaboets/octostate"},"head_repository":{"id":%d,"full_name":"orang-gaboets/octostate"}}`, workflowID, attempt, branch, strings.Repeat("a", 40), headRepositoryID)
}

func TestNormalizeAPIURLAllowsOnlyHTTPSOrLoopbackHTTP(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		value string
		want  bool
	}{
		{value: "https://api.github.com", want: true},
		{value: "http://127.0.0.1:8080/api/v3", want: true},
		{value: "http://example.com/api/v3", want: false},
		{value: "https://user@example.com", want: false},
		{value: "https://example.com?token=secret", want: false},
	} {
		t.Run(tc.value, func(t *testing.T) {
			_, err := normalizeAPIURL(tc.value)
			if (err == nil) != tc.want {
				t.Fatalf("normalizeAPIURL(%q) error=%v, want success=%t", tc.value, err, tc.want)
			}
		})
	}
}

func TestWriteResultEmitsJSONOnly(t *testing.T) {
	t.Parallel()

	var output strings.Builder
	if err := writeResult(&output, commandResult{Action: watcher.ActionNoop, Repository: expectedRepoName}); err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(output.String()), &decoded); err != nil {
		t.Fatalf("result is not JSON: %q: %v", output.String(), err)
	}
	if decoded["action"] != string(watcher.ActionNoop) {
		t.Fatalf("result = %#v", decoded)
	}
}

func TestGitHubAPIBasePathNormalization(t *testing.T) {
	t.Parallel()

	got, err := normalizeAPIURL("https://github.example/api/v3")
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(got)
	if err != nil {
		t.Fatal(err)
	}
	if u.Path != "/api/v3/" {
		t.Fatalf("normalized path = %q", u.Path)
	}
}
