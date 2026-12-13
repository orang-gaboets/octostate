package apply

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	gh "github.com/google/go-github/v88/github"
	"github.com/orang-gaboets/octostate/pkg/gitops/config"
	gitopsplan "github.com/orang-gaboets/octostate/pkg/gitops/plan"
	"github.com/orang-gaboets/octostate/pkg/gitops/state"
)

// membershipResponses maps a username to the membership a fake write returns.
// A missing key returns a nil membership.
var membershipResponses = map[string]*gh.Membership{
	"active":  {State: gh.Ptr("active")},
	"pending": {State: gh.Ptr("pending")},
	"blank":   {},
	"unknown": {State: gh.Ptr("unknown")},
}

var membershipUsers = []string{"active", "pending", "blank", "unknown", "nil"}

func wantObservedMembershipStates(resourceType gitopsplan.ActionResourceType, id func(string) string, firstIndex int) []ExecutedMembershipState {
	return []ExecutedMembershipState{
		{PlanIndex: firstIndex, ResourceType: resourceType, ResourceID: id("active"), State: ObservedMembershipStateActive},
		{PlanIndex: firstIndex + 1, ResourceType: resourceType, ResourceID: id("pending"), State: ObservedMembershipStatePending},
	}
}

func TestExecuteReportsOrganizationMembershipStates(t *testing.T) {
	t.Parallel()

	desired := config.OrganizationConfig{Organization: "org-a"}
	plan := &gitopsplan.Report{Organization: "org-a"}
	// A skipped action first, so PlanIndex must keep original plan positions.
	plan.Actions = append(plan.Actions, gitopsplan.Action{
		ResourceType: gitopsplan.ActionResourceTypeOrganizationMember,
		Operation:    gitopsplan.ActionOperationRemove,
		ResourceID:   organizationMemberResourceID("extra"),
	})
	for _, user := range membershipUsers {
		desired.Members = append(desired.Members, config.OrganizationMemberSpec{Username: user, Role: "member"})
		plan.Actions = append(plan.Actions, gitopsplan.Action{
			ResourceType: gitopsplan.ActionResourceTypeOrganizationMember,
			Operation:    gitopsplan.ActionOperationCreate,
			ResourceID:   organizationMemberResourceID(user),
			Executable:   true,
		})
	}
	orgService := &testOrganizationService{
		editOrgMembershipFunc: func(_ context.Context, user, _ string, _ *gh.Membership) (*gh.Membership, *gh.Response, error) {
			return membershipResponses[user], nil, nil
		},
	}

	result, err := Execute(context.Background(), testApplyOptions(desired, &state.OrganizationState{Organization: "org-a"}, plan, withOrganizationService(orgService)))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(result.Executed) != len(membershipUsers) {
		t.Fatalf("executed %d actions, want %d: a missing or pending state must stay a successful write", len(result.Executed), len(membershipUsers))
	}
	want := wantObservedMembershipStates(gitopsplan.ActionResourceTypeOrganizationMember, organizationMemberResourceID, 1)
	if !reflect.DeepEqual(result.MembershipStates, want) {
		t.Fatalf("membership states = %#v, want %#v", result.MembershipStates, want)
	}
}

func TestExecuteReportsTeamMembershipStates(t *testing.T) {
	t.Parallel()

	team := config.TeamSpec{Slug: "platform", Name: "Platform", Privacy: "closed"}
	desired := config.OrganizationConfig{Organization: "org-a"}
	plan := &gitopsplan.Report{Organization: "org-a"}
	for _, user := range membershipUsers {
		desired.Members = append(desired.Members, config.OrganizationMemberSpec{Username: user, Role: "member"})
		team.Members = append(team.Members, config.TeamMemberSpec{Username: user, Role: "member"})
		plan.Actions = append(plan.Actions, gitopsplan.Action{
			ResourceType: gitopsplan.ActionResourceTypeTeamMember,
			Operation:    gitopsplan.ActionOperationCreate,
			ResourceID:   teamMemberResourceID("platform", user),
			Executable:   true,
		})
	}
	desired.Teams = []config.TeamSpec{team}
	teamService := &testTeamService{
		addTeamMembershipBySlugFunc: func(_ context.Context, _, _, user string, _ *gh.TeamAddTeamMembershipOptions) (*gh.Membership, *gh.Response, error) {
			return membershipResponses[user], nil, nil
		},
	}

	result, err := Execute(context.Background(), testApplyOptions(desired, &state.OrganizationState{Organization: "org-a"}, plan, withTeamService(teamService)))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(result.Executed) != len(membershipUsers) {
		t.Fatalf("executed %d actions, want %d", len(result.Executed), len(membershipUsers))
	}
	want := wantObservedMembershipStates(gitopsplan.ActionResourceTypeTeamMember, func(user string) string {
		return teamMemberResourceID("platform", user)
	}, 0)
	if !reflect.DeepEqual(result.MembershipStates, want) {
		t.Fatalf("membership states = %#v, want %#v", result.MembershipStates, want)
	}
}

func TestExecuteReportsMembershipStatesForUpdates(t *testing.T) {
	t.Parallel()

	team := config.TeamSpec{
		Slug:    "platform",
		Name:    "Platform",
		Privacy: "closed",
		Members: []config.TeamMemberSpec{{Username: "team-user", Role: "member"}},
	}
	desired := config.OrganizationConfig{
		Organization: "org-a",
		Members: []config.OrganizationMemberSpec{
			{Username: "org-user", Role: "member"},
			{Username: "team-user", Role: "member"},
		},
		Teams: []config.TeamSpec{team},
	}
	plan := &gitopsplan.Report{
		Organization: "org-a",
		Actions: []gitopsplan.Action{
			{
				ResourceType: gitopsplan.ActionResourceTypeOrganizationMember,
				Operation:    gitopsplan.ActionOperationUpdate,
				ResourceID:   organizationMemberResourceID("org-user"),
				Executable:   true,
			},
			{
				ResourceType: gitopsplan.ActionResourceTypeTeamMember,
				Operation:    gitopsplan.ActionOperationUpdate,
				ResourceID:   teamMemberResourceID("platform", "team-user"),
				Executable:   true,
			},
		},
	}
	orgService := &testOrganizationService{
		editOrgMembershipFunc: func(_ context.Context, _, _ string, _ *gh.Membership) (*gh.Membership, *gh.Response, error) {
			return membershipResponses["pending"], nil, nil
		},
	}
	teamService := &testTeamService{
		addTeamMembershipBySlugFunc: func(_ context.Context, _, _, _ string, _ *gh.TeamAddTeamMembershipOptions) (*gh.Membership, *gh.Response, error) {
			return membershipResponses["active"], nil, nil
		},
	}

	result, err := Execute(context.Background(), testApplyOptions(desired, &state.OrganizationState{Organization: "org-a"}, plan, withOrganizationService(orgService), withTeamService(teamService)))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(result.Executed) != 2 {
		t.Fatalf("executed %d actions, want 2", len(result.Executed))
	}
	for i, action := range result.Executed {
		if action.Operation != gitopsplan.ActionOperationUpdate {
			t.Fatalf("executed[%d].Operation = %q, want update", i, action.Operation)
		}
	}
	want := []ExecutedMembershipState{
		{PlanIndex: 0, ResourceType: gitopsplan.ActionResourceTypeOrganizationMember, ResourceID: organizationMemberResourceID("org-user"), State: ObservedMembershipStatePending},
		{PlanIndex: 1, ResourceType: gitopsplan.ActionResourceTypeTeamMember, ResourceID: teamMemberResourceID("platform", "team-user"), State: ObservedMembershipStateActive},
	}
	if !reflect.DeepEqual(result.MembershipStates, want) {
		t.Fatalf("membership states = %#v, want %#v", result.MembershipStates, want)
	}
}

func TestExecuteFailureKeepsObservedMembershipStatesAligned(t *testing.T) {
	t.Parallel()

	users := []string{"pending", "fails", "later"}
	desired := config.OrganizationConfig{Organization: "org-a"}
	plan := &gitopsplan.Report{Organization: "org-a"}
	for _, user := range users {
		desired.Members = append(desired.Members, config.OrganizationMemberSpec{Username: user, Role: "member"})
		plan.Actions = append(plan.Actions, gitopsplan.Action{
			ResourceType: gitopsplan.ActionResourceTypeOrganizationMember,
			Operation:    gitopsplan.ActionOperationCreate,
			ResourceID:   organizationMemberResourceID(user),
			Executable:   true,
		})
	}
	writeErr := errors.New("write failed")
	orgService := &testOrganizationService{
		editOrgMembershipFunc: func(_ context.Context, user, _ string, _ *gh.Membership) (*gh.Membership, *gh.Response, error) {
			if user == "fails" {
				return &gh.Membership{State: gh.Ptr("active")}, nil, writeErr
			}
			return membershipResponses[user], nil, nil
		},
	}

	_, err := Execute(context.Background(), testApplyOptions(desired, &state.OrganizationState{Organization: "org-a"}, plan, withOrganizationService(orgService)))
	report := executionReportFromError(t, err)
	got := make([]ObservedMembershipState, len(report.ActionOutcomes))
	for i, outcome := range report.ActionOutcomes {
		got[i] = outcome.ObservedState
	}
	want := []ObservedMembershipState{ObservedMembershipStatePending, "", ""}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("observed states = %q, want %q", got, want)
	}
	if report.ActionOutcomes[0].Status != ActionOutcomeStatusCompleted || report.ActionOutcomes[1].Status != ActionOutcomeStatusOutcomeUnknown {
		t.Fatalf("statuses = %q, %q; want completed, outcome_unknown", report.ActionOutcomes[0].Status, report.ActionOutcomes[1].Status)
	}
}

func TestMembershipStateFieldsAreOmittedWhenAbsent(t *testing.T) {
	t.Parallel()

	resultJSON, err := json.Marshal(Result{})
	if err != nil {
		t.Fatal(err)
	}
	outcomeJSON, err := json.Marshal(ActionOutcome{})
	if err != nil {
		t.Fatal(err)
	}
	for _, encoded := range []string{string(resultJSON), string(outcomeJSON)} {
		if strings.Contains(encoded, "membership_states") || strings.Contains(encoded, "observed_state") {
			t.Errorf("absent membership state is encoded: %s", encoded)
		}
	}
}
