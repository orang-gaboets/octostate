package apply

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	gh "github.com/google/go-github/v88/github"

	githubpkg "github.com/orang-gaboets/octostate/pkg/github"
	"github.com/orang-gaboets/octostate/pkg/gitops/config"
	gitopsplan "github.com/orang-gaboets/octostate/pkg/gitops/plan"
	"github.com/orang-gaboets/octostate/pkg/gitops/state"
)

// Omitted privacy (#409): the existing team keeps its live privacy while its
// unrelated update runs, and the new team is skipped instead of created.
func TestCheckAndExecuteHonorOmittedTeamPrivacy(t *testing.T) {
	desired := config.OrganizationConfig{
		Organization: "orang-gaboets",
		Teams: []config.TeamSpec{
			{Slug: "web", Name: "web", Description: "Web"},
			{Slug: "core", Name: "core"},
		},
	}
	actual := &state.OrganizationState{
		Organization: "orang-gaboets",
		Teams:        []state.Team{{Slug: "web", Name: "web", Privacy: "closed"}},
	}
	report, err := gitopsplan.Build(context.Background(), gitopsplan.Options{Desired: desired, Actual: actual})
	if err != nil {
		t.Fatalf("plan.Build returned error: %v", err)
	}

	var edits []gh.NewTeam
	teamSvc := &testTeamService{
		createTeamFunc: func(context.Context, string, gh.NewTeam) (*gh.Team, *gh.Response, error) {
			t.Fatal("a team without declared privacy must not be created")
			return nil, nil, nil
		},
		getTeamBySlugFunc: func(_ context.Context, _, slug string) (*gh.Team, *gh.Response, error) {
			if slug != "web" {
				t.Fatalf("unexpected team lookup %q", slug)
			}
			return &gh.Team{ID: gh.Ptr(int64(7)), Slug: gh.Ptr("web"), Name: gh.Ptr("web")}, nil, nil
		},
		editTeamBySlugFunc: func(_ context.Context, _, slug string, team gh.NewTeam, _ bool) (*gh.Team, *gh.Response, error) {
			edits = append(edits, team)
			return &gh.Team{ID: gh.Ptr(int64(7)), Slug: gh.Ptr(slug)}, nil, nil
		},
	}

	checked, err := Check(context.Background(), testApplyOptions(desired, actual, report, withTeamService(teamSvc)))
	if err != nil {
		t.Fatalf("Check returned error: %v", err)
	}
	if len(checked.CheckedActions) != 1 || checked.CheckedActions[0].ResourceID != "web" {
		t.Fatalf("checked actions = %#v, want only the web update", checked.CheckedActions)
	}
	if len(checked.SkippedActions) != 1 || checked.SkippedActions[0].ResourceID != "core" {
		t.Fatalf("skipped actions = %#v, want only the core create", checked.SkippedActions)
	}

	executed, err := Execute(context.Background(), testApplyOptions(desired, actual, report, withTeamService(teamSvc)))
	if err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}
	if len(executed.Executed) != 1 || len(executed.SkippedDrift) != 1 {
		t.Fatalf("executed = %#v, skipped = %#v", executed.Executed, executed.SkippedDrift)
	}
	if len(edits) != 1 || edits[0].Privacy != nil || edits[0].GetDescription() != "Web" {
		t.Fatalf("team edits = %#v, want one description-only edit", edits)
	}
	if got := UnfulfilledDesiredActions(report.Actions); len(got) != 1 || got[0].ResourceID != "core" {
		t.Fatalf("unfulfilled = %#v, want the blocked core create", got)
	}
}

// A caller-supplied plan that marks such a create executable is still rejected
// before any mutation.
func TestCheckAndExecuteRejectExecutableCreateWithoutPrivacy(t *testing.T) {
	desired := config.OrganizationConfig{Organization: "orang-gaboets", Teams: []config.TeamSpec{{Slug: "core", Name: "core"}}}
	actual := &state.OrganizationState{Organization: "orang-gaboets"}
	report := &gitopsplan.Report{Organization: "orang-gaboets", Actions: []gitopsplan.Action{{
		ResourceType: gitopsplan.ActionResourceTypeTeam, Operation: gitopsplan.ActionOperationCreate, ResourceID: teamResourceID("core"), Executable: true,
	}}}
	report.Normalize()
	teamSvc := &testTeamService{
		createTeamFunc: func(context.Context, string, gh.NewTeam) (*gh.Team, *gh.Response, error) {
			t.Fatal("team creation must not run")
			return nil, nil, nil
		},
		getTeamBySlugFunc: func(context.Context, string, string) (*gh.Team, *gh.Response, error) {
			return nil, nil, githubNotFoundError("team not found")
		},
	}

	for name, run := range map[string]func(context.Context, Options) error{
		"check":   func(ctx context.Context, opts Options) error { _, err := Check(ctx, opts); return err },
		"execute": func(ctx context.Context, opts Options) error { _, err := Execute(ctx, opts); return err },
	} {
		err := run(context.Background(), testApplyOptions(desired, actual, report, withTeamService(teamSvc)))
		// Execute redacts its message, so match the unwrapped cause.
		if !errors.Is(err, githubpkg.ErrInvalidFieldValue) || !strings.Contains(fmt.Sprint(err, errors.Unwrap(err)), "privacy") {
			t.Errorf("%s error = %v, want invalid privacy", name, err)
		}
	}
}
