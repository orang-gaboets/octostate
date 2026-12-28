package diff_test

import (
	"errors"
	"testing"
	"time"

	gitopsgithub "github.com/orang-gaboets/octostate/pkg/github"
	"github.com/orang-gaboets/octostate/pkg/gitops/config"
	gitopsdiff "github.com/orang-gaboets/octostate/pkg/gitops/diff"
	"github.com/orang-gaboets/octostate/pkg/gitops/plan"
	"github.com/orang-gaboets/octostate/pkg/gitops/snapshot"
	"github.com/orang-gaboets/octostate/pkg/gitops/state"
)

// Omitted privacy leaves an existing team's privacy unmanaged, and makes a new
// team (and everything that needs it) non-executable instead of picking a
// default (#409).
func TestPlanAndDiffParityForTeamPrivacy(t *testing.T) {
	alice := []config.OrganizationMemberSpec{{Username: "alice", Role: "member"}}
	liveCore := state.Team{Slug: "core", Name: "core", Privacy: "closed"}
	blocked := func(resourceType plan.ActionResourceType, operation plan.ActionOperation, id string) expectedAction {
		return expectedAction{resourceType: resourceType, operation: operation, resourceID: id}
	}

	tests := []struct {
		name    string
		desired config.OrganizationConfig
		actual  state.OrganizationState
		want    []expectedAction
	}{
		{
			name:    "existing team with omitted privacy has no action",
			desired: config.OrganizationConfig{Organization: "acme", Teams: []config.TeamSpec{{Slug: "core", Name: "core"}}},
			actual:  state.OrganizationState{Organization: "acme", Teams: []state.Team{liveCore}},
		},
		{
			name:    "existing team with omitted privacy keeps unrelated updates",
			desired: config.OrganizationConfig{Organization: "acme", Teams: []config.TeamSpec{{Slug: "core", Name: "core", Description: "Core"}}},
			actual:  state.OrganizationState{Organization: "acme", Teams: []state.Team{liveCore}},
			want: []expectedAction{{
				resourceType: plan.ActionResourceTypeTeam, operation: plan.ActionOperationUpdate, resourceID: "core", executable: true,
				changes: []plan.FieldChange{{Field: "description", From: "", To: "Core"}},
			}},
		},
		{
			name:    "existing team with explicit privacy is updated",
			desired: config.OrganizationConfig{Organization: "acme", Teams: []config.TeamSpec{{Slug: "core", Name: "core", Privacy: "secret"}}},
			actual:  state.OrganizationState{Organization: "acme", Teams: []state.Team{liveCore}},
			want: []expectedAction{{
				resourceType: plan.ActionResourceTypeTeam, operation: plan.ActionOperationUpdate, resourceID: "core", executable: true,
				changes: []plan.FieldChange{{Field: "privacy", From: "closed", To: "secret"}},
			}},
		},
		{
			name:    "existing team with matching explicit privacy has no action",
			desired: config.OrganizationConfig{Organization: "acme", Teams: []config.TeamSpec{{Slug: "core", Name: "core", Privacy: "closed"}}},
			actual:  state.OrganizationState{Organization: "acme", Teams: []state.Team{liveCore}},
		},
		{
			name:    "new closed team is creatable",
			desired: config.OrganizationConfig{Organization: "acme", Teams: []config.TeamSpec{{Slug: "core", Name: "core", Privacy: "closed"}}},
			actual:  state.OrganizationState{Organization: "acme"},
			want:    []expectedAction{{resourceType: plan.ActionResourceTypeTeam, operation: plan.ActionOperationCreate, resourceID: "core", executable: true}},
		},
		{
			name:    "new secret team is creatable",
			desired: config.OrganizationConfig{Organization: "acme", Teams: []config.TeamSpec{{Slug: "core", Name: "core", Privacy: "secret"}}},
			actual:  state.OrganizationState{Organization: "acme"},
			want:    []expectedAction{{resourceType: plan.ActionResourceTypeTeam, operation: plan.ActionOperationCreate, resourceID: "core", executable: true}},
		},
		{
			name: "new team with omitted privacy blocks itself and its dependents",
			desired: config.OrganizationConfig{
				Organization: "acme",
				Members:      alice,
				Teams: []config.TeamSpec{{
					Slug: "core", Name: "core",
					Members:      []config.TeamMemberSpec{{Username: "alice", Role: "member"}},
					Repositories: []config.TeamRepositorySpec{{Owner: "acme", Name: "app", Permission: "push"}},
				}},
			},
			actual: state.OrganizationState{
				Organization: "acme",
				Members:      []state.OrganizationMember{{Username: "alice", Role: "member"}},
				Repositories: []state.Repository{{Owner: "acme", Name: "app", Visibility: "private"}},
			},
			want: []expectedAction{
				blocked(plan.ActionResourceTypeTeam, plan.ActionOperationCreate, "core"),
				blocked(plan.ActionResourceTypeTeamMember, plan.ActionOperationCreate, "core/alice"),
				blocked(plan.ActionResourceTypeTeamRepositoryPermission, plan.ActionOperationCreate, "core/acme/app"),
				{resourceType: plan.ActionResourceTypeRepository, operation: plan.ActionOperationDelete, resourceID: "acme/app"},
			},
		},
		{
			name: "new child of a blocked new team is blocked",
			desired: config.OrganizationConfig{Organization: "acme", Teams: []config.TeamSpec{
				{Slug: "core", Name: "core"},
				{Slug: "child", Name: "child", Privacy: "closed", ParentSlug: "core"},
			}},
			actual: state.OrganizationState{Organization: "acme"},
			want: []expectedAction{
				blocked(plan.ActionResourceTypeTeam, plan.ActionOperationCreate, "core"),
				blocked(plan.ActionResourceTypeTeam, plan.ActionOperationCreate, "child"),
			},
		},
		{
			name: "existing team moving under a blocked new team is blocked",
			desired: config.OrganizationConfig{Organization: "acme", Teams: []config.TeamSpec{
				{Slug: "core", Name: "core"},
				{Slug: "web", Name: "web", Privacy: "closed", ParentSlug: "core"},
			}},
			actual: state.OrganizationState{Organization: "acme", Teams: []state.Team{{Slug: "web", Name: "web", Privacy: "closed"}}},
			want: []expectedAction{
				blocked(plan.ActionResourceTypeTeam, plan.ActionOperationCreate, "core"),
				{
					resourceType: plan.ActionResourceTypeTeam, operation: plan.ActionOperationUpdate, resourceID: "web",
					changes: []plan.FieldChange{{Field: "parent_slug", From: "", To: "core"}},
				},
			},
		},
		{
			name: "invite into a blocked new team is blocked",
			desired: config.OrganizationConfig{
				Organization: "acme",
				Teams:        []config.TeamSpec{{Slug: "core", Name: "core"}},
				Invites:      []config.InviteSpec{{Email: config.OptionalString{Present: true, Value: "bob@example.com"}, TeamSlugs: []string{"core"}}},
			},
			actual: state.OrganizationState{Organization: "acme"},
			want: []expectedAction{
				blocked(plan.ActionResourceTypeTeam, plan.ActionOperationCreate, "core"),
				blocked(plan.ActionResourceTypeInvite, plan.ActionOperationCreate, "email:bob@example.com"),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertPlanDiffParity(t, tt.desired, tt.actual, nil, nil, tt.want, nil)
		})
	}
}

func TestPlanAndDiffRejectUnsupportedTeamPrivacy(t *testing.T) {
	desired := config.OrganizationConfig{Organization: "acme", Teams: []config.TeamSpec{{Slug: "core", Name: "core", Privacy: "public"}}}
	actual := state.OrganizationState{Organization: "acme"}
	actualSnapshot := snapshot.NewActualSnapshot(time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC), &actual)

	_, planErr := plan.Build(t.Context(), plan.Options{Desired: desired, Actual: &actual})
	_, diffErr := gitopsdiff.Build(gitopsdiff.Options{Desired: desired, Snapshot: &actualSnapshot})
	for name, err := range map[string]error{"plan": planErr, "diff": diffErr} {
		var validationErr *config.ValidationError
		if err == nil || (!errors.As(err, &validationErr) && !errors.Is(err, gitopsgithub.ErrInvalidFieldValue)) {
			t.Errorf("%s error = %v, want a validation error", name, err)
		}
	}
}
