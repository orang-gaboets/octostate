// Package main runs the event-scoped Actions Watcher command.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	watcher "github.com/orang-gaboets/octostate/internal/actionswatcher"
)

type triggerEvent struct {
	RunID        int64
	WorkflowID   int64
	WorkflowName string
	Attempt      int
}

type commandConfig struct {
	Repository watcher.RepositoryIdentity
	APIURL     string
	Token      string
	AppSlug    string
	EventPath  string
	EventName  string
	Ref        string
	Trigger    triggerEvent
}

type commandResult struct {
	Repository string                 `json:"repository"`
	Workflow   string                 `json:"workflow"`
	RunID      int64                  `json:"run_id"`
	Attempt    int                    `json:"attempt"`
	Action     watcher.IssueAction    `json:"action"`
	Issue      int                    `json:"issue,omitempty"`
	Previous   int                    `json:"previous_issue,omitempty"`
	Status     watcher.IncidentStatus `json:"status,omitempty"`
	Diagnostic string                 `json:"diagnostic,omitempty"`
}

func main() {
	if err := run(context.Background(), os.Getenv, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "actions-watcher: %s\n", safeDiagnosticError(err))
		os.Exit(1)
	}
}

func run(ctx context.Context, getenv func(string) string, stdout, stderr io.Writer) error {
	cfg, err := readConfig(getenv)
	if err != nil {
		return err
	}
	client, err := newWatcherClient(ctx, cfg.Token, cfg.APIURL, cfg.AppSlug, cfg.Repository)
	if err != nil {
		return err
	}
	if err := client.verifyInstallationTokenRepositoryScope(ctx); err != nil {
		return err
	}
	attempt, eligible, err := client.readAttempt(ctx, cfg.Trigger)
	if err != nil {
		return err
	}
	result := commandResult{
		Repository: expectedRepoName, Workflow: cfg.Trigger.WorkflowName,
		RunID: cfg.Trigger.RunID, Attempt: cfg.Trigger.Attempt, Action: watcher.ActionNoop,
	}
	if !eligible {
		return writeResult(stdout, result)
	}
	issues, err := client.listManagedIssues(ctx, attempt.WorkflowID, attempt.WorkflowName)
	if err != nil {
		return fmt.Errorf("read workflow incidents: %w", err)
	}
	change, err := watcher.ReconcileEvent(cfg.Repository, client.appLogin, attempt, issues)
	if err != nil {
		return fmt.Errorf("plan workflow incident: %w", err)
	}
	if change.Diagnostic != "" {
		if _, err := fmt.Fprintf(stderr, "actions-watcher: workflow %q: %s\n", attempt.WorkflowName, change.Diagnostic); err != nil {
			return fmt.Errorf("write workflow diagnostic: %w", err)
		}
	}
	result.Action = change.Action
	result.Issue = change.IssueNumber
	result.Previous = change.PreviousIssueNumber
	result.Status = change.Status
	result.Diagnostic = change.Diagnostic
	if change.Action != watcher.ActionNoop {
		issueNumber, err := client.applyChange(ctx, change, issues)
		if err != nil {
			return fmt.Errorf("apply workflow incident change: %w", err)
		}
		result.Issue = issueNumber
	}
	return writeResult(stdout, result)
}

func readConfig(getenv func(string) string) (commandConfig, error) {
	var cfg commandConfig
	repository := strings.TrimSpace(getenv("GITHUB_REPOSITORY"))
	if !strings.EqualFold(repository, expectedRepoName) {
		return cfg, fmt.Errorf("GITHUB_REPOSITORY must be %q", expectedRepoName)
	}
	repoID, err := strconv.ParseInt(strings.TrimSpace(getenv("GITHUB_REPOSITORY_ID")), 10, 64)
	if err != nil || repoID <= 0 {
		return cfg, errors.New("GITHUB_REPOSITORY_ID must be a positive integer")
	}
	cfg.Repository = watcher.RepositoryIdentity{ID: repoID, Owner: "orang-gaboets", Name: "octostate"}
	cfg.EventName = strings.TrimSpace(getenv("GITHUB_EVENT_NAME"))
	if cfg.EventName != "workflow_run" {
		return cfg, errors.New("ACTIONS_WATCHER accepts workflow_run events only")
	}
	cfg.Ref = strings.TrimSpace(getenv("GITHUB_REF"))
	if cfg.Ref != "refs/heads/main" {
		return cfg, errors.New("actions watcher must run from refs/heads/main")
	}
	cfg.EventPath = strings.TrimSpace(getenv("GITHUB_EVENT_PATH"))
	if cfg.EventPath == "" {
		return cfg, errors.New("GITHUB_EVENT_PATH is required")
	}
	cfg.Trigger, err = readTriggerEvent(cfg.EventName, cfg.EventPath)
	if err != nil {
		return cfg, err
	}
	cfg.APIURL = strings.TrimSpace(getenv("GITHUB_API_URL"))
	if cfg.APIURL == "" {
		return cfg, errors.New("GITHUB_API_URL is required")
	}
	cfg.Token = strings.TrimSpace(getenv("ACTIONS_WATCHER_TOKEN"))
	if cfg.Token == "" {
		return cfg, errors.New("ACTIONS_WATCHER_TOKEN is required; no credential fallback is permitted")
	}
	cfg.AppSlug = strings.TrimSpace(getenv("ACTIONS_WATCHER_APP_SLUG"))
	if cfg.AppSlug != expectedAppSlug {
		return cfg, fmt.Errorf("ACTIONS_WATCHER_APP_SLUG must be %q", expectedAppSlug)
	}
	return cfg, nil
}

func readTriggerEvent(eventName, path string) (triggerEvent, error) {
	var event triggerEvent
	if eventName != "workflow_run" {
		return event, errors.New("only workflow_run events are accepted")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return event, fmt.Errorf("read GitHub event payload: %w", err)
	}
	if len(data) > 1<<20 {
		return event, errors.New("GitHub event payload exceeds 1 MiB")
	}
	var payload struct {
		Action      string `json:"action"`
		WorkflowRun struct {
			ID         int64  `json:"id"`
			WorkflowID int64  `json:"workflow_id"`
			RunAttempt int    `json:"run_attempt"`
			Name       string `json:"name"`
		} `json:"workflow_run"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return event, fmt.Errorf("decode GitHub event payload: %w", err)
	}
	if payload.Action != "completed" {
		return event, fmt.Errorf("workflow_run action must be completed, got %q", payload.Action)
	}
	if payload.WorkflowRun.ID <= 0 || payload.WorkflowRun.WorkflowID <= 0 || payload.WorkflowRun.RunAttempt <= 0 || !watcher.IsMonitoredWorkflow(payload.WorkflowRun.Name) {
		return event, errors.New("workflow_run payload has an incomplete or unmonitored identity")
	}
	return triggerEvent{
		RunID: payload.WorkflowRun.ID, WorkflowID: payload.WorkflowRun.WorkflowID,
		WorkflowName: payload.WorkflowRun.Name, Attempt: payload.WorkflowRun.RunAttempt,
	}, nil
}

func writeResult(stdout io.Writer, result commandResult) error {
	if err := json.NewEncoder(stdout).Encode(result); err != nil {
		return fmt.Errorf("write reconciliation result: %w", err)
	}
	return nil
}
