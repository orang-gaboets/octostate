package apply

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"

	gh "github.com/google/go-github/v88/github"
	githubpkg "github.com/orang-gaboets/octostate/pkg/github"
	"github.com/orang-gaboets/octostate/pkg/github/organizations"
	"github.com/orang-gaboets/octostate/pkg/github/repos"
	"github.com/orang-gaboets/octostate/pkg/github/teams"
	"github.com/orang-gaboets/octostate/pkg/gitops/config"
	gitopsplan "github.com/orang-gaboets/octostate/pkg/gitops/plan"
	"github.com/orang-gaboets/octostate/pkg/gitops/state"
)

func TestExecuteFailureReturnsPartialResultAndActionReport(t *testing.T) {
	secret := &applyTestAPIError{message: "request failed for hidden@example.com with token ghp_sensitive"}
	writeCount := 0
	orgService := &testOrganizationService{
		editOrgMembershipFunc: func(_ context.Context, username, _ string, _ *gh.Membership) (*gh.Membership, *gh.Response, error) {
			writeCount++
			if username == "b-fail" {
				return nil, nil, secret
			}
			return &gh.Membership{}, nil, nil
		},
	}
	plan := &gitopsplan.Report{Organization: "org-a", Actions: []gitopsplan.Action{
		{
			ResourceType: gitopsplan.ActionResourceTypeOrganizationMember,
			Operation:    gitopsplan.ActionOperationCreate,
			ResourceID:   organizationMemberResourceID("a-complete"),
			Executable:   true,
			Message:      "add a-complete",
		},
		{
			ResourceType: gitopsplan.ActionResourceTypeOrganizationMember,
			Operation:    gitopsplan.ActionOperationCreate,
			ResourceID:   organizationMemberResourceID("b-fail"),
			Executable:   true,
			Message:      "add b-fail",
		},
		{
			ResourceType: gitopsplan.ActionResourceTypeOrganizationMember,
			Operation:    gitopsplan.ActionOperationCreate,
			ResourceID:   organizationMemberResourceID("c-not-attempted"),
			Executable:   true,
			Message:      "add c-not-attempted",
		},
		{
			ResourceType: gitopsplan.ActionResourceTypeInvite,
			Operation:    gitopsplan.ActionOperationDelete,
			ResourceID:   "email:hidden@example.com",
			Executable:   false,
			Message:      "remove hidden@example.com",
		},
	}}
	desired := config.OrganizationConfig{
		Organization: "org-a",
		Members: []config.OrganizationMemberSpec{
			{Username: "a-complete", Role: "member"},
			{Username: "b-fail", Role: "member"},
			{Username: "c-not-attempted", Role: "member"},
		},
	}

	result, err := Execute(context.Background(), testApplyOptions(
		desired,
		&state.OrganizationState{Organization: "org-a", TeamMembers: []state.TeamMember{{TeamSlug: "private-team", Username: "private-member", Role: "member", Origin: githubpkg.TeamMembershipOriginUnknown}}},
		plan,
		withOrganizationService(orgService),
	))
	if err == nil {
		t.Fatal("Execute returned no error")
	}
	if result == nil {
		t.Fatal("Execute discarded the partial result")
	}
	if !errors.Is(err, secret) {
		t.Fatalf("execution error does not unwrap the mutation cause: %v", err)
	}
	var cause *applyTestAPIError
	if !errors.As(err, &cause) || cause != secret {
		t.Fatalf("execution error does not preserve the original cause for errors.As: %#v", cause)
	}

	var executionErr *ExecutionError
	if !errors.As(err, &executionErr) {
		t.Fatalf("error has type %T, want *ExecutionError", err)
	}
	if writeCount != 2 {
		t.Fatalf("mutation count = %d, want stop after second action", writeCount)
	}
	assertSafeText(t, executionErr.Error(), secret.Error(), "hidden@example.com", "ghp_sensitive")
	assertRedactedFailureResult(t, result)
	assertInitialFailureReport(t, executionErr.Report(), secret.Error())
}

func TestExecutionErrorReportReturnsDeepCopy(t *testing.T) {
	executionErr := &ExecutionError{report: ExecutionReport{
		FailedActionIndex: 0,
		ActionOutcomes: []ActionOutcome{{
			PlanIndex:      0,
			Status:         ActionOutcomeStatusCompleted,
			ConfirmedSteps: []string{"create_team"},
		}},
	}}

	first := executionErr.Report()
	first.ActionOutcomes[0].Status = ActionOutcomeStatusNotAttempted
	first.ActionOutcomes[0].ConfirmedSteps[0] = "modified"

	second := executionErr.Report()
	if got := second.ActionOutcomes[0].Status; got != ActionOutcomeStatusCompleted {
		t.Errorf("subsequent report status = %q, want completed", got)
	}
	if got := second.ActionOutcomes[0].ConfirmedSteps; !reflect.DeepEqual(got, []string{"create_team"}) {
		t.Errorf("subsequent report confirmed steps = %#v, want [create_team]", got)
	}
}

func TestSafeActionResourceIDRedactsSensitiveIDsAndEscapesControls(t *testing.T) {
	trustedIDs := trustedActionResourceIDs{
		gitopsplan.ActionResourceTypeRepository: {"org/repo": {}},
		gitopsplan.ActionResourceTypeTeam: {
			"platform":         {},
			"team\n\t\"\\\x01": {},
		},
		gitopsplan.ActionResourceTypeInvite: {
			"username:octocat": {},
			"user_id:42":       {},
		},
	}
	tests := []struct {
		name       string
		resource   gitopsplan.ActionResourceType
		operation  gitopsplan.ActionOperation
		resourceID string
		want       string
	}{
		{
			name:       "repository ID",
			resource:   gitopsplan.ActionResourceTypeRepository,
			operation:  gitopsplan.ActionOperationUpdate,
			resourceID: "org/repo",
			want:       "org/repo",
		},
		{
			name:       "team ID",
			resource:   gitopsplan.ActionResourceTypeTeam,
			operation:  gitopsplan.ActionOperationCreate,
			resourceID: "platform",
			want:       "platform",
		},
		{
			name:       "invite email",
			resource:   gitopsplan.ActionResourceTypeInvite,
			operation:  gitopsplan.ActionOperationCreate,
			resourceID: "email:private@example.com",
			want:       "email:<redacted>",
		},
		{
			name:       "invite username",
			resource:   gitopsplan.ActionResourceTypeInvite,
			operation:  gitopsplan.ActionOperationCreate,
			resourceID: "username:octocat",
			want:       "username:octocat",
		},
		{
			name:       "invite user ID",
			resource:   gitopsplan.ActionResourceTypeInvite,
			operation:  gitopsplan.ActionOperationCreate,
			resourceID: "user_id:42",
			want:       "user_id:42",
		},
		{
			name:       "email marker is always redacted",
			resource:   gitopsplan.ActionResourceType("unknown"),
			operation:  gitopsplan.ActionOperation("unknown"),
			resourceID: "email:repo@example.com",
			want:       "email:<redacted>",
		},
		{
			name:       "control characters and quotes",
			resource:   gitopsplan.ActionResourceTypeTeam,
			operation:  gitopsplan.ActionOperationCreate,
			resourceID: "team\n\t\"\\\x01",
			want:       "team\\n\\t\\\"\\\\\\x01",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := safeActionResourceID(test.resource, test.operation, test.resourceID, trustedIDs); got != test.want {
				t.Errorf("safeActionResourceID(%q) = %q, want %q", test.resourceID, got, test.want)
			}
		})
	}
}

func TestExecutionTrackerOmitsResourceIDsForUnknownActionCategories(t *testing.T) {
	trustedIDs := trustedActionResourceIDs{
		gitopsplan.ActionResourceTypeOrganizationMember:      {"ghp_sensitive": {}},
		gitopsplan.ActionResourceType("private@example.com"): {"private-member": {}},
	}
	tracker := newExecutionTracker([]gitopsplan.Action{
		{
			ResourceType: gitopsplan.ActionResourceTypeOrganizationMember,
			Operation:    gitopsplan.ActionOperation("ghp_sensitive"),
			ResourceID:   "ghp_sensitive",
		},
		{
			ResourceType: gitopsplan.ActionResourceType("private@example.com"),
			Operation:    gitopsplan.ActionOperationCreate,
			ResourceID:   "private-member",
		},
		{
			ResourceType: gitopsplan.ActionResourceType("private@example.com"),
			Operation:    gitopsplan.ActionOperationCreate,
			ResourceID:   "email:hidden@example.com",
		},
	}, trustedIDs)

	want := []string{"", "", "email:<redacted>"}
	for index, resourceID := range want {
		if got := tracker.outcomes[index].ResourceID; got != resourceID {
			t.Errorf("action %d resource ID = %q, want %q", index, got, resourceID)
		}
	}

	encoded, err := json.Marshal(tracker.report(-1))
	if err != nil {
		t.Fatalf("marshal execution report: %v", err)
	}
	assertSafeText(t, string(encoded), "ghp_sensitive", "private@example.com", "private-member")
}

func TestExecutionReportJSONContainsEscapedResourceIDs(t *testing.T) {
	tracker := newExecutionTracker([]gitopsplan.Action{{
		ResourceType: gitopsplan.ActionResourceTypeTeam,
		Operation:    gitopsplan.ActionOperationCreate,
		ResourceID:   "platform\nsecret\t",
		Executable:   true,
	}}, trustedActionResourceIDs{gitopsplan.ActionResourceTypeTeam: {"platform\nsecret\t": {}}})
	report := tracker.report(0)
	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("marshal execution report: %v", err)
	}
	if strings.Contains(string(encoded), "platform\nsecret") {
		t.Fatalf("serialized report contains a literal control character: %q", encoded)
	}
	var decoded ExecutionReport
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("unmarshal execution report: %v", err)
	}
	if got, want := decoded.ActionOutcomes[0].ResourceID, "platform\\nsecret\\t"; got != want {
		t.Errorf("decoded safe resource ID = %q, want %q", got, want)
	}
}

func TestKnownExecutionResourceIDsIncludeDesiredAndActualState(t *testing.T) {
	desired := config.OrganizationConfig{
		Repositories: []config.RepositorySpec{{Owner: "org-a", Name: "app"}},
		Members:      []config.OrganizationMemberSpec{{Username: "alice"}},
		Invites:      []config.InviteSpec{{UserID: config.OptionalInt64{Present: true, Value: 42}}},
		Teams: []config.TeamSpec{{
			Slug:         "platform",
			Members:      []config.TeamMemberSpec{{Username: "alice"}},
			Repositories: []config.TeamRepositorySpec{{Owner: "org-a", Name: "app"}},
		}},
	}
	actual := &state.OrganizationState{
		Repositories:       []state.Repository{{Owner: "org-a", Name: "legacy-repo"}},
		Members:            []state.OrganizationMember{{Username: "bob"}},
		PendingInvitations: []state.PendingInvitation{{ID: 84}},
		Teams:              []state.Team{{Slug: "legacy-team"}},
		TeamMembers:        []state.TeamMember{{TeamSlug: "legacy-team", Username: "bob"}},
		TeamRepositoryPermissions: []state.TeamRepositoryPermission{{
			TeamSlug: "legacy-team", Owner: "org-a", Name: "legacy-repo",
		}},
	}

	trustedIDs := knownExecutionResourceIDs(desired, actual)
	tests := []struct {
		resourceType gitopsplan.ActionResourceType
		resourceID   string
	}{
		{gitopsplan.ActionResourceTypeRepository, "org-a/app"},
		{gitopsplan.ActionResourceTypeRepository, "org-a/legacy-repo"},
		{gitopsplan.ActionResourceTypeOrganizationMember, "alice"},
		{gitopsplan.ActionResourceTypeOrganizationMember, "bob"},
		{gitopsplan.ActionResourceTypeInvite, "user_id:42"},
		{gitopsplan.ActionResourceTypeInvite, "invitation:84"},
		{gitopsplan.ActionResourceTypeTeam, "platform"},
		{gitopsplan.ActionResourceTypeTeam, "legacy-team"},
		{gitopsplan.ActionResourceTypeTeamMember, "platform/alice"},
		{gitopsplan.ActionResourceTypeTeamMember, "legacy-team/bob"},
		{gitopsplan.ActionResourceTypeTeamRepositoryPermission, "platform/org-a/app"},
		{gitopsplan.ActionResourceTypeTeamRepositoryPermission, "legacy-team/org-a/legacy-repo"},
	}
	for _, test := range tests {
		if got := safeActionResourceID(test.resourceType, gitopsplan.ActionOperationCreate, test.resourceID, trustedIDs); got != test.resourceID {
			t.Errorf("safeActionResourceID(%s, %q) = %q, want unchanged ID", test.resourceType, test.resourceID, got)
		}
	}
}

func TestClassifyExecutionFailureCause(t *testing.T) {
	rateLimitErr := &gh.RateLimitError{}
	abuseRateLimitErr := &gh.AbuseRateLimitError{}
	networkErr := &net.DNSError{Err: "lookup failed", Name: "private.example", IsTimeout: true}

	tests := []struct {
		name string
		err  error
		want ExecutionFailureCause
	}{
		{name: "canceled", err: context.Canceled, want: ExecutionFailureCauseCanceled},
		{name: "deadline exceeded", err: context.DeadlineExceeded, want: ExecutionFailureCauseDeadlineExceeded},
		{name: "primary rate limit", err: rateLimitErr, want: ExecutionFailureCauseRateLimited},
		{name: "secondary rate limit", err: abuseRateLimitErr, want: ExecutionFailureCauseRateLimited},
		{name: "wrapped primary rate limit", err: githubpkg.WrapError(rateLimitErr, "list teams"), want: ExecutionFailureCauseRateLimited},
		{name: "wrapped secondary rate limit", err: githubpkg.WrapError(abuseRateLimitErr, "list teams"), want: ExecutionFailureCauseRateLimited},
		{name: "wrapped network error", err: githubpkg.WrapError(networkErr, "list teams"), want: ExecutionFailureCauseNetwork},
		{name: "unauthorized", err: githubpkg.ErrUnauthorized, want: ExecutionFailureCauseUnauthorized},
		{name: "forbidden", err: githubpkg.ErrForbidden, want: ExecutionFailureCauseForbidden},
		{name: "not found", err: githubpkg.ErrNotFound, want: ExecutionFailureCauseNotFound},
		{name: "validation failed", err: githubpkg.ErrValidationFailed, want: ExecutionFailureCauseValidationFailed},
		{name: "invalid field value", err: githubpkg.ErrInvalidFieldValue, want: ExecutionFailureCauseValidationFailed},
		{name: "missing required field", err: githubpkg.ErrMissingRequiredField, want: ExecutionFailureCauseValidationFailed},
		{name: "network", err: networkErr, want: ExecutionFailureCauseNetwork},
		{name: "unknown error with hostile text", err: errors.New("private@example.com ghp_sensitive response body"), want: ExecutionFailureCauseOther},
		{name: "nil error", err: nil, want: ExecutionFailureCauseOther},
		{name: "canceled precedes deadline", err: errors.Join(context.DeadlineExceeded, context.Canceled), want: ExecutionFailureCauseCanceled},
		{name: "deadline precedes rate limit", err: errors.Join(rateLimitErr, context.DeadlineExceeded), want: ExecutionFailureCauseDeadlineExceeded},
		{name: "rate limit precedes forbidden", err: errors.Join(githubpkg.ErrForbidden, rateLimitErr), want: ExecutionFailureCauseRateLimited},
		{name: "unauthorized precedes forbidden", err: errors.Join(githubpkg.ErrForbidden, githubpkg.ErrUnauthorized), want: ExecutionFailureCauseUnauthorized},
		{name: "forbidden precedes not found", err: errors.Join(githubpkg.ErrNotFound, githubpkg.ErrForbidden), want: ExecutionFailureCauseForbidden},
		{name: "not found precedes validation", err: errors.Join(githubpkg.ErrValidationFailed, githubpkg.ErrNotFound), want: ExecutionFailureCauseNotFound},
		{name: "validation precedes network", err: errors.Join(networkErr, githubpkg.ErrValidationFailed), want: ExecutionFailureCauseValidationFailed},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := classifyExecutionFailureCause(test.err); got != test.want {
				t.Errorf("failure cause = %q, want %q", got, test.want)
			}
		})
	}
}

func TestExecutionErrorErrorFormatsSafeActionAndBatchContext(t *testing.T) {
	tests := []struct {
		name   string
		report ExecutionReport
		want   string
	}{{
		name: "failed action",
		report: ExecutionReport{
			FailedActionIndex: 3,
			FailureCause:      ExecutionFailureCauseForbidden,
			ActionOutcomes: []ActionOutcome{
				{},
				{},
				{},
				{
					PlanIndex:    3,
					ResourceID:   safeActionResourceID(gitopsplan.ActionResourceTypeTeam, gitopsplan.ActionOperationCreate, "team\nname", trustedActionResourceIDs{gitopsplan.ActionResourceTypeTeam: {"team\nname": {}}}),
					ResourceType: gitopsplan.ActionResourceTypeTeam,
					Operation:    gitopsplan.ActionOperationCreate,
				},
			},
		},
		want: `apply execution failed at plan index 3 (create team, resource_id="team\nname"): forbidden`,
	}, {
		name: "batch failure",
		report: ExecutionReport{
			FailedActionIndex: -1,
			FailurePhase:      ExecutionFailurePhaseInviteUsernameResolution,
			FailureCause:      ExecutionFailureCauseCanceled,
			ActionOutcomes:    []ActionOutcome{},
		},
		want: "apply execution failed during invite_username_resolution: canceled",
	}, {
		name: "unknown action and phase",
		report: ExecutionReport{
			FailedActionIndex: -1,
			FailureCause:      ExecutionFailureCauseRateLimited,
			ActionOutcomes:    []ActionOutcome{},
		},
		want: "apply execution failed: rate_limited",
	}}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			executionErr := &ExecutionError{
				cause:  errors.New("private@example.com ghp_secret https://api.github.test private response body"),
				report: test.report,
			}
			got := executionErr.Error()
			if got != test.want {
				t.Errorf("ExecutionError.Error() = %q, want %q", got, test.want)
			}
			assertSafeText(t, got, "private@example.com", "ghp_secret", "api.github.test", "private response body")
		})
	}
}

func TestExecuteRateLimitedMutationKeepsSafeStructuredReport(t *testing.T) {
	const marker = "SYNTHETIC_SENSITIVE_VALUE"
	writeErr := githubpkg.WrapError(&gh.RateLimitError{
		Response: &http.Response{
			StatusCode: http.StatusForbidden,
			Body:       io.NopCloser(strings.NewReader(`{"message":"` + marker + `"}`)),
			Request: &http.Request{
				Method: http.MethodPost,
				URL:    &url.URL{Scheme: "https", Host: "api.github.test", Path: "/orgs/org-a/memberships/member", RawQuery: "access_token=" + marker},
			},
		},
		Message: marker,
	}, "edit organization membership")
	orgService := &testOrganizationService{editOrgMembershipFunc: func(context.Context, string, string, *gh.Membership) (*gh.Membership, *gh.Response, error) {
		return nil, nil, writeErr
	}}
	plan := oneMembershipCreatePlan("org-a", "member")

	_, err := Execute(context.Background(), testApplyOptions(
		config.OrganizationConfig{Organization: "org-a", Members: []config.OrganizationMemberSpec{{Username: "member", Role: "member"}}},
		&state.OrganizationState{Organization: "org-a"},
		plan,
		withOrganizationService(orgService),
	))
	report := executionReportFromError(t, err)
	if report.FailureCause != ExecutionFailureCauseRateLimited {
		t.Errorf("failure cause = %q, want rate_limited", report.FailureCause)
	}
	if got := report.ActionOutcomes[0]; got.Status != ActionOutcomeStatusOutcomeUnknown || got.UncertainStep != "set_membership" {
		t.Errorf("rate-limited mutation outcome = %#v, want outcome_unknown with uncertain step", got)
	}
	wantDiagnostic := `apply execution failed at plan index 0 (create organization_member, resource_id="member"): rate_limited`
	if err.Error() != wantDiagnostic {
		t.Errorf("ExecutionError.Error() = %q, want %q", err, wantDiagnostic)
	}
	encoded, marshalErr := json.Marshal(report)
	if marshalErr != nil {
		t.Fatalf("marshal execution report: %v", marshalErr)
	}
	assertSafeText(t, err.Error(), marker, "api.github.test", "access_token")
	assertSafeText(t, string(encoded), marker, "api.github.test", "access_token", "primary rate limit exceeded")
	var rateLimitErr *gh.RateLimitError
	if !errors.As(err, &rateLimitErr) {
		t.Fatalf("apply error lost typed RateLimitError inspection")
	}
}

func TestExecuteForbiddenMutationRemainsOutcomeUnknown(t *testing.T) {
	calls := 0
	writeErr := githubpkg.WrapError(&gh.ErrorResponse{
		Response: &http.Response{
			StatusCode: http.StatusForbidden,
			Body:       io.NopCloser(strings.NewReader("private response body")),
		},
		Message: "forbidden for private@example.com with ghp_sensitive",
	}, "edit organization membership")
	orgService := &testOrganizationService{editOrgMembershipFunc: func(context.Context, string, string, *gh.Membership) (*gh.Membership, *gh.Response, error) {
		calls++
		return nil, nil, writeErr
	}}
	plan := oneMembershipCreatePlan("org-a", "member")

	_, err := Execute(context.Background(), testApplyOptions(
		config.OrganizationConfig{Organization: "org-a", Members: []config.OrganizationMemberSpec{{Username: "member", Role: "member"}}},
		&state.OrganizationState{Organization: "org-a"},
		plan,
		withOrganizationService(orgService),
	))
	if !errors.Is(err, githubpkg.ErrForbidden) || calls != 1 {
		t.Fatalf("Execute error = %v, mutation calls = %d; want forbidden after one entered mutation", err, calls)
	}
	report := executionReportFromError(t, err)
	if report.FailureCause != ExecutionFailureCauseForbidden {
		t.Errorf("failure cause = %q, want forbidden", report.FailureCause)
	}
	if got := report.ActionOutcomes[0]; got.Status != ActionOutcomeStatusOutcomeUnknown || got.UncertainStep != "set_membership" {
		t.Errorf("forbidden mutation outcome = %#v, want outcome_unknown with uncertain step", got)
	}
	wantDiagnostic := `apply execution failed at plan index 0 (create organization_member, resource_id="member"): forbidden`
	if err.Error() != wantDiagnostic {
		t.Errorf("ExecutionError.Error() = %q, want %q", err, wantDiagnostic)
	}
	assertSafeText(t, err.Error(), "private response body", "private@example.com", "ghp_sensitive")
}

func TestTrackedServicesRecordEveryCurrentMutationMethod(t *testing.T) {
	tracker := newExecutionTracker([]gitopsplan.Action{{Executable: true}}, nil)
	tracker.beginAction(0)
	ctx := context.Background()

	repositoryService := &trackedRepositoryService{Service: &testRepoService{}, tracker: tracker}
	if _, _, err := repositoryService.CreateFromTemplate(ctx, "template-owner", "template", &gh.TemplateRepoRequest{}); err != nil {
		t.Fatalf("CreateFromTemplate: %v", err)
	}
	if _, _, err := repositoryService.Create(ctx, "org-a", &gh.Repository{}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, _, err := repositoryService.Edit(ctx, "org-a", "repo", &gh.Repository{}); err != nil {
		t.Fatalf("Edit: %v", err)
	}
	if _, _, err := repositoryService.ReplaceAllTopics(ctx, "org-a", "repo", []string{"gitops"}); err != nil {
		t.Fatalf("ReplaceAllTopics: %v", err)
	}

	organizationService := &trackedOrganizationService{Service: &testOrganizationService{}, tracker: tracker}
	if _, _, err := organizationService.CreateOrgInvitation(ctx, "org-a", &gh.CreateOrgInvitationOptions{}); err != nil {
		t.Fatalf("CreateOrgInvitation: %v", err)
	}
	if _, _, err := organizationService.EditOrgMembership(ctx, "octocat", "org-a", &gh.Membership{}); err != nil {
		t.Fatalf("EditOrgMembership: %v", err)
	}

	teamService := &trackedTeamService{Service: &testTeamService{}, tracker: tracker}
	if _, _, err := teamService.CreateTeam(ctx, "org-a", gh.NewTeam{}); err != nil {
		t.Fatalf("CreateTeam: %v", err)
	}
	if _, _, err := teamService.EditTeamBySlug(ctx, "org-a", "platform", gh.NewTeam{}, false); err != nil {
		t.Fatalf("EditTeamBySlug: %v", err)
	}
	if _, _, err := teamService.AddTeamMembershipBySlug(ctx, "org-a", "platform", "octocat", &gh.TeamAddTeamMembershipOptions{}); err != nil {
		t.Fatalf("AddTeamMembershipBySlug: %v", err)
	}
	if _, err := teamService.AddTeamRepoBySlug(ctx, "org-a", "platform", "org-a", "repo", &gh.TeamAddTeamRepoOptions{}); err != nil {
		t.Fatalf("AddTeamRepoBySlug: %v", err)
	}

	want := []string{
		"create_repository",
		"create_repository",
		"apply_repository_settings",
		"replace_repository_topics",
		"create_invitation",
		"set_membership",
		"create_team",
		"update_team",
		"add_team_member",
		"grant_team_repository_permission",
	}
	if got := tracker.outcomes[0].ConfirmedSteps; !reflect.DeepEqual(got, want) {
		t.Fatalf("confirmed mutation steps = %#v, want %#v", got, want)
	}
}

func TestExecuteFailureOmitsCallerSuppliedResourceIDsOutsideValidatedInputs(t *testing.T) {
	desired := config.OrganizationConfig{Organization: "org-a"}
	actual := &state.OrganizationState{Organization: "org-a"}
	plan := &gitopsplan.Report{Organization: "org-a", Actions: []gitopsplan.Action{
		{ResourceType: gitopsplan.ActionResourceTypeOrganizationMember, Operation: gitopsplan.ActionOperationCreate, ResourceID: "ghp_sensitive", Executable: true},
		{ResourceType: gitopsplan.ActionResourceTypeTeam, Operation: gitopsplan.ActionOperationDelete, ResourceID: "private@example.com", Executable: false},
		{ResourceType: gitopsplan.ActionResourceTypeInvite, Operation: gitopsplan.ActionOperationCreate, ResourceID: "private@example.com", Executable: true},
	}}

	result, err := Execute(context.Background(), testApplyOptions(
		desired,
		actual,
		plan,
		withOrganizationService(&testOrganizationService{}),
		withRepoService(&testRepoService{}),
		withTeamService(&testTeamService{}),
		withUserService(&testUserService{}),
	))
	if !errors.Is(err, githubpkg.ErrNotFound) {
		t.Fatalf("Execute error = %v, want desired member not found", err)
	}
	if result == nil {
		t.Fatal("Execute returned no partial result")
	}

	report := executionReportFromError(t, err)
	for index, outcome := range report.ActionOutcomes {
		if outcome.ResourceID != "" {
			t.Errorf("action %d exposed untrusted resource ID %q", index, outcome.ResourceID)
		}
	}
	encoded, marshalErr := json.Marshal(report)
	if marshalErr != nil {
		t.Fatalf("marshal report: %v", marshalErr)
	}
	assertSafeText(t, err.Error(), "ghp_sensitive", "private@example.com")
	assertSafeText(t, string(encoded), "ghp_sensitive", "private@example.com")
}

func TestApplyServiceMutationMethodsAreExplicitlyClassified(t *testing.T) {
	tests := []struct {
		name        string
		serviceType reflect.Type
		tracked     []string
		unsupported []string
		readOnly    []string
	}{
		{
			name:        "repositories",
			serviceType: reflect.TypeOf((*repos.Service)(nil)).Elem(),
			tracked:     []string{"CreateFromTemplate", "Create", "Edit", "ReplaceAllTopics"},
			unsupported: []string{"Delete"},
			readOnly:    []string{"Get", "ListByOrg", "ListAllTopics"},
		},
		{
			name:        "organizations",
			serviceType: reflect.TypeOf((*organizations.Service)(nil)).Elem(),
			tracked:     []string{"CreateOrgInvitation", "EditOrgMembership"},
			readOnly:    []string{"Get", "ListMembers", "ListPendingOrgInvitations", "ListOrgInvitationTeams"},
		},
		{
			name:        "teams",
			serviceType: reflect.TypeOf((*teams.Service)(nil)).Elem(),
			tracked:     []string{"CreateTeam", "EditTeamBySlug", "AddTeamMembershipBySlug", "AddTeamRepoBySlug"},
			unsupported: []string{"DeleteTeamBySlug", "RemoveTeamMembershipBySlug", "RemoveTeamRepoBySlug"},
			readOnly:    []string{"GetTeamBySlug", "ListTeamReposBySlug", "ListTeamMembersBySlug", "ListTeams"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			classified := make(map[string]string, len(test.tracked)+len(test.unsupported)+len(test.readOnly))
			categories := []struct {
				name    string
				methods []string
			}{
				{name: "tracked", methods: test.tracked},
				{name: "intentionally unsupported", methods: test.unsupported},
				{name: "read-only", methods: test.readOnly},
			}
			for _, category := range categories {
				for _, method := range category.methods {
					if previous, exists := classified[method]; exists {
						t.Errorf("method %s is classified as both %s and %s", method, previous, category.name)
						continue
					}
					classified[method] = category.name
				}
			}

			for methodIndex := 0; methodIndex < test.serviceType.NumMethod(); methodIndex++ {
				methodName := test.serviceType.Method(methodIndex).Name
				if _, ok := classified[methodName]; !ok {
					t.Errorf("service method %s is unclassified; decide whether apply tracks, rejects, or only reads it", methodName)
				}
			}
			for methodName := range classified {
				if _, ok := test.serviceType.MethodByName(methodName); !ok {
					t.Errorf("classified method %s is not in the service interface", methodName)
				}
			}
		})
	}
}

func assertRedactedFailureResult(t *testing.T, result *Result) {
	t.Helper()
	if result == nil {
		t.Fatal("Execute discarded the partial result")
	}
	if len(result.Executed) != 1 || result.Executed[0].ResourceID != "" || result.Executed[0].Message != "" {
		t.Fatalf("partial result should retain one redacted completed action, got %#v", result.Executed)
	}
	if len(result.SkippedDrift) != 1 || result.SkippedDrift[0].ResourceID != "" {
		t.Fatalf("partial result should retain one redacted skipped action, got %#v", result.SkippedDrift)
	}
	if len(result.UnresolvedTeamMemberships) != 0 {
		t.Fatalf("failure result should omit unresolved member identities, got %#v", result.UnresolvedTeamMemberships)
	}
	encodedResult, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("marshal partial result: %v", err)
	}
	assertSafeText(t, string(encodedResult), "private-member", "b-fail", "hidden@example.com")
}

func assertInitialFailureReport(t *testing.T, report ExecutionReport, rawCause string) {
	t.Helper()
	if report.FailedActionIndex != 1 {
		t.Fatalf("failed action index = %d, want 1", report.FailedActionIndex)
	}
	if report.FailureCause != ExecutionFailureCauseOther {
		t.Errorf("failure cause = %q, want %q", report.FailureCause, ExecutionFailureCauseOther)
	}
	if len(report.ActionOutcomes) != 4 {
		t.Fatalf("action outcome count = %d, want 4", len(report.ActionOutcomes))
	}
	wantStatuses := []ActionOutcomeStatus{
		ActionOutcomeStatusCompleted,
		ActionOutcomeStatusOutcomeUnknown,
		ActionOutcomeStatusNotAttempted,
		ActionOutcomeStatusSkipped,
	}
	wantResourceIDs := []string{"a-complete", "b-fail", "c-not-attempted", "email:<redacted>"}
	for i, want := range wantStatuses {
		if got := report.ActionOutcomes[i].Status; got != want {
			t.Errorf("action %d status = %q, want %q", i, got, want)
		}
		if got := report.ActionOutcomes[i].ResourceID; got != wantResourceIDs[i] {
			t.Errorf("action %d resource ID = %q, want %q", i, got, wantResourceIDs[i])
		}
		if got := report.ActionOutcomes[i].PlanIndex; got != i {
			t.Errorf("action %d plan index = %d, want %d", i, got, i)
		}
	}
	if got := report.ActionOutcomes[0].ConfirmedSteps; len(got) != 1 || got[0] != "set_membership" {
		t.Errorf("completed action steps = %#v, want [set_membership]", got)
	}
	if got := report.ActionOutcomes[1].UncertainStep; got != "set_membership" {
		t.Errorf("uncertain step = %q, want set_membership", got)
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("marshal execution report: %v", err)
	}
	assertSafeText(t, string(encoded), "hidden@example.com", "ghp_sensitive", rawCause)
}

func assertSafeText(t *testing.T, text string, sensitiveValues ...string) {
	t.Helper()
	for _, sensitive := range sensitiveValues {
		if strings.Contains(text, sensitive) {
			t.Fatalf("text exposed sensitive value %q: %s", sensitive, text)
		}
	}
}

type applyTestAPIError struct{ message string }

func (e *applyTestAPIError) Error() string { return e.message }

func TestExecuteFailureBeforeWriteReportsSkippedAndNotAttempted(t *testing.T) {
	plan := &gitopsplan.Report{Organization: "org-a", Actions: []gitopsplan.Action{
		{ResourceType: gitopsplan.ActionResourceTypeOrganizationMember, Operation: gitopsplan.ActionOperationCreate, ResourceID: organizationMemberResourceID("missing"), Executable: true, Message: "add missing"},
		{ResourceType: gitopsplan.ActionResourceTypeOrganizationMember, Operation: gitopsplan.ActionOperationCreate, ResourceID: organizationMemberResourceID("later"), Executable: true},
		{ResourceType: gitopsplan.ActionResourceTypeInvite, Operation: gitopsplan.ActionOperationDelete, ResourceID: "email:person@example.com", Executable: false},
	}}
	writes := 0
	orgService := &testOrganizationService{editOrgMembershipFunc: func(context.Context, string, string, *gh.Membership) (*gh.Membership, *gh.Response, error) {
		writes++
		return &gh.Membership{}, nil, nil
	}}

	result, err := Execute(context.Background(), testApplyOptions(config.OrganizationConfig{Organization: "org-a"}, &state.OrganizationState{Organization: "org-a"}, plan, withOrganizationService(orgService)))
	if !errors.Is(err, githubpkg.ErrNotFound) {
		t.Fatalf("Execute error = %v, want ErrNotFound", err)
	}
	if result == nil || writes != 0 {
		t.Fatalf("partial result = %#v, writes = %d; want result and no writes", result, writes)
	}
	report := executionReportFromError(t, err)
	if report.FailedActionIndex != 0 {
		t.Fatalf("failed action index = %d, want 0", report.FailedActionIndex)
	}
	want := []ActionOutcomeStatus{ActionOutcomeStatusFailedBeforeWrite, ActionOutcomeStatusNotAttempted, ActionOutcomeStatusSkipped}
	for index, status := range want {
		if got := report.ActionOutcomes[index].Status; got != status {
			t.Errorf("action %d status = %q, want %q", index, got, status)
		}
	}
}

func TestExecuteFailureRedactsUnsupportedActionCategories(t *testing.T) {
	tests := []struct {
		name       string
		resourceID string
		resource   gitopsplan.ActionResourceType
		operation  gitopsplan.ActionOperation
		wantType   gitopsplan.ActionResourceType
		wantOp     gitopsplan.ActionOperation
	}{
		{
			name:       "resource type",
			resourceID: "email:private@example.com",
			resource:   gitopsplan.ActionResourceType("private@example.com"),
			operation:  gitopsplan.ActionOperationCreate,
			wantType:   "unknown",
			wantOp:     gitopsplan.ActionOperationCreate,
		},
		{
			name:       "operation",
			resourceID: "ghp_sensitive",
			resource:   gitopsplan.ActionResourceTypeOrganizationMember,
			operation:  gitopsplan.ActionOperation("ghp_sensitive"),
			wantType:   gitopsplan.ActionResourceTypeOrganizationMember,
			wantOp:     "unknown",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			plan := &gitopsplan.Report{Organization: "org-a", Actions: []gitopsplan.Action{
				{ResourceType: test.resource, Operation: test.operation, ResourceID: test.resourceID, Executable: false},
				{ResourceType: test.resource, Operation: test.operation, ResourceID: test.resourceID, Executable: true},
			}}
			result, err := Execute(context.Background(), testApplyOptions(
				config.OrganizationConfig{Organization: "org-a"},
				&state.OrganizationState{Organization: "org-a"},
				plan,
			))
			if !errors.Is(err, githubpkg.ErrInvalidFieldValue) {
				t.Fatalf("Execute error = %v, want ErrInvalidFieldValue", err)
			}
			if result == nil || len(result.SkippedDrift) != 1 {
				t.Fatalf("partial result = %#v, want one skipped action", result)
			}
			if got := result.SkippedDrift[0]; got.ResourceType != test.wantType || got.Operation != test.wantOp {
				t.Fatalf("redacted skipped action categories = %q/%q, want %q/%q", got.ResourceType, got.Operation, test.wantType, test.wantOp)
			}

			report := executionReportFromError(t, err)
			for index, outcome := range report.ActionOutcomes {
				if outcome.ResourceType != test.wantType || outcome.Operation != test.wantOp {
					t.Errorf("action %d categories = %q/%q, want %q/%q", index, outcome.ResourceType, outcome.Operation, test.wantType, test.wantOp)
				}
			}
			resultJSON, marshalErr := json.Marshal(result)
			if marshalErr != nil {
				t.Fatalf("marshal partial result: %v", marshalErr)
			}
			reportJSON, marshalErr := json.Marshal(report)
			if marshalErr != nil {
				t.Fatalf("marshal execution report: %v", marshalErr)
			}
			assertSafeText(t, string(resultJSON), "private@example.com", "ghp_sensitive")
			assertSafeText(t, string(reportJSON), "private@example.com", "ghp_sensitive")
		})
	}
}

func TestExecuteRepositoryUpdateReportsConfirmedAndUncertainSteps(t *testing.T) {
	writeErr := errors.New("topic update response included private payload")
	desiredRepo := config.RepositorySpec{Owner: "org-a", Name: "repo-a", Visibility: "private", Description: "new description", Topics: []string{"gitops"}}
	plan := &gitopsplan.Report{Organization: "org-a", Actions: []gitopsplan.Action{
		{ResourceType: gitopsplan.ActionResourceTypeRepository, Operation: gitopsplan.ActionOperationUpdate, ResourceID: repositoryResourceID("org-a", "repo-a"), Executable: true, Message: "update org-a/repo-a", Changes: []gitopsplan.FieldChange{{Field: "description", From: "old", To: "new description"}, {Field: "topics", From: []string{"old"}, To: []string{"gitops"}}}},
		{ResourceType: gitopsplan.ActionResourceTypeOrganizationMember, Operation: gitopsplan.ActionOperationCreate, ResourceID: organizationMemberResourceID("later"), Executable: true},
	}}
	editCalls := 0
	topicCalls := 0
	repoService := &testRepoService{
		editFunc: func(context.Context, string, string, *gh.Repository) (*gh.Repository, *gh.Response, error) {
			editCalls++
			return &gh.Repository{}, nil, nil
		},
		replaceAllTopicsFunc: func(context.Context, string, string, []string) ([]string, *gh.Response, error) {
			topicCalls++
			return nil, nil, writeErr
		},
	}

	result, err := Execute(context.Background(), testApplyOptions(config.OrganizationConfig{Organization: "org-a", Repositories: []config.RepositorySpec{desiredRepo}}, &state.OrganizationState{Organization: "org-a"}, plan, withRepoService(repoService)))
	if !errors.Is(err, writeErr) {
		t.Fatalf("Execute error = %v, want original topic error", err)
	}
	if result == nil || editCalls != 1 || topicCalls != 1 {
		t.Fatalf("partial result = %#v, edit calls = %d, topic calls = %d", result, editCalls, topicCalls)
	}
	report := executionReportFromError(t, err)
	outcome := report.ActionOutcomes[0]
	if outcome.Status != ActionOutcomeStatusPartiallyCompleted || outcome.UncertainStep != "replace_repository_topics" || !reflect.DeepEqual(outcome.ConfirmedSteps, []string{"apply_repository_settings"}) {
		t.Fatalf("repository outcome = %#v", outcome)
	}
	if report.FailedActionIndex != 0 || report.ActionOutcomes[1].Status != ActionOutcomeStatusNotAttempted {
		t.Fatalf("unexpected failure position or later action status: %#v", report)
	}
	if len(result.Executed) != 0 || len(result.SkippedDrift) != 0 {
		t.Fatalf("unexpected raw or uncompleted actions in partial result: %#v", result)
	}
}

func TestExecuteRepositoryCreateTracksAcknowledgedWritesBeforePostconditionFailure(t *testing.T) {
	desiredRepo := config.RepositorySpec{Owner: "org-a", Name: "repo-a", Visibility: "public", Topics: []string{"gitops"}}
	plan := &gitopsplan.Report{Organization: "org-a", Actions: []gitopsplan.Action{{
		ResourceType: gitopsplan.ActionResourceTypeRepository,
		Operation:    gitopsplan.ActionOperationCreate,
		ResourceID:   repositoryResourceID("org-a", "repo-a"),
		Executable:   true,
	}}}
	repoService := &testRepoService{
		createFunc: func(context.Context, string, *gh.Repository) (*gh.Repository, *gh.Response, error) {
			return &gh.Repository{}, nil, nil
		},
		editFunc: func(context.Context, string, string, *gh.Repository) (*gh.Repository, *gh.Response, error) {
			return nil, nil, nil
		},
		replaceAllTopicsFunc: func(context.Context, string, string, []string) ([]string, *gh.Response, error) {
			return nil, nil, errors.New("topics failed")
		},
	}

	_, err := Execute(context.Background(), testApplyOptions(config.OrganizationConfig{Organization: "org-a", Repositories: []config.RepositorySpec{desiredRepo}}, &state.OrganizationState{Organization: "org-a"}, plan, withRepoService(repoService)))
	if err == nil {
		t.Fatal("Execute returned no error")
	}
	outcome := executionReportFromError(t, err).ActionOutcomes[0]
	if outcome.Status != ActionOutcomeStatusPartiallyCompleted || outcome.UncertainStep != "replace_repository_topics" {
		t.Fatalf("repository outcome = %#v", outcome)
	}
	if !reflect.DeepEqual(outcome.ConfirmedSteps, []string{"create_repository", "apply_repository_settings"}) {
		t.Fatalf("confirmed repository steps = %#v", outcome.ConfirmedSteps)
	}
}

func TestExecuteGroupedTeamCreationPreservesPlanIndexesWhenReordered(t *testing.T) {
	createErr := errors.New("team write failed")
	var created []string
	teamService := &testTeamService{
		getTeamBySlugFunc: func(context.Context, string, string) (*gh.Team, *gh.Response, error) {
			return &gh.Team{ID: githubpkg.Ptr(int64(20)), Slug: githubpkg.Ptr("parent"), Name: githubpkg.Ptr("Parent")}, nil, nil
		},
		createTeamFunc: func(_ context.Context, _ string, team gh.NewTeam) (*gh.Team, *gh.Response, error) {
			created = append(created, team.Name)
			if team.Name == "Child" {
				return nil, nil, createErr
			}
			return &gh.Team{ID: githubpkg.Ptr(int64(20)), Slug: githubpkg.Ptr("parent"), Name: githubpkg.Ptr("Parent")}, nil, nil
		},
	}
	desired := config.OrganizationConfig{Organization: "org-a", Teams: []config.TeamSpec{
		{Slug: "child", Name: "Child", Privacy: "closed", ParentSlug: "parent"},
		{Slug: "parent", Name: "Parent", Privacy: "closed"},
	}}
	plan := &gitopsplan.Report{Organization: "org-a", Actions: []gitopsplan.Action{
		{ResourceType: gitopsplan.ActionResourceTypeTeam, Operation: gitopsplan.ActionOperationCreate, ResourceID: teamResourceID("child"), Executable: true},
		{ResourceType: gitopsplan.ActionResourceTypeTeam, Operation: gitopsplan.ActionOperationCreate, ResourceID: teamResourceID("parent"), Executable: true},
	}}

	result, err := Execute(context.Background(), testApplyOptions(desired, &state.OrganizationState{Organization: "org-a"}, plan, withTeamService(teamService)))
	if !errors.Is(err, createErr) {
		t.Fatalf("Execute error = %v, want child team error", err)
	}
	if result == nil || !reflect.DeepEqual(created, []string{"Parent", "Child"}) {
		t.Fatalf("partial result = %#v, create order = %#v", result, created)
	}
	report := executionReportFromError(t, err)
	if report.FailedActionIndex != 0 || report.ActionOutcomes[0].Status != ActionOutcomeStatusOutcomeUnknown || report.ActionOutcomes[1].Status != ActionOutcomeStatusCompleted {
		t.Fatalf("grouped team outcomes do not follow original indexes: %#v", report)
	}
}

func TestExecuteGroupedTeamDependencyFailureUsesBatchAttribution(t *testing.T) {
	var created []string
	teamService := &testTeamService{createTeamFunc: func(_ context.Context, _ string, team gh.NewTeam) (*gh.Team, *gh.Response, error) {
		created = append(created, team.Name)
		return &gh.Team{ID: githubpkg.Ptr(int64(42)), Slug: githubpkg.Ptr(strings.ToLower(team.Name)), Name: githubpkg.Ptr(team.Name)}, nil, nil
	}}
	desired := config.OrganizationConfig{Organization: "org-a", Teams: []config.TeamSpec{
		{Slug: "independent", Name: "Independent", Privacy: "closed"},
		{Slug: "missing-parent", Name: "Missing Parent", Privacy: "closed"},
		{Slug: "child-a", Name: "Child A", Privacy: "closed", ParentSlug: "missing-parent"},
		{Slug: "child-b", Name: "Child B", Privacy: "closed", ParentSlug: "missing-parent"},
	}}
	plan := &gitopsplan.Report{Organization: "org-a", Actions: []gitopsplan.Action{
		{ResourceType: gitopsplan.ActionResourceTypeTeam, Operation: gitopsplan.ActionOperationCreate, ResourceID: "independent", Executable: true},
		{ResourceType: gitopsplan.ActionResourceTypeTeam, Operation: gitopsplan.ActionOperationCreate, ResourceID: "child-a", Executable: true},
		{ResourceType: gitopsplan.ActionResourceTypeTeam, Operation: gitopsplan.ActionOperationCreate, ResourceID: "child-b", Executable: true},
	}}

	result, err := Execute(context.Background(), testApplyOptions(desired, &state.OrganizationState{Organization: "org-a"}, plan, withTeamService(teamService)))
	if !errors.Is(err, githubpkg.ErrInvalidFieldValue) {
		t.Fatalf("Execute error = %v, want unresolved team dependency error", err)
	}
	if result == nil || len(result.Executed) != 1 || !reflect.DeepEqual(created, []string{"Independent"}) {
		t.Fatalf("partial result = %#v, created teams = %#v; want only independent team created", result, created)
	}

	report := executionReportFromError(t, err)
	if report.FailedActionIndex != -1 {
		t.Errorf("failed action index = %d, want -1 for multiple blocked creates", report.FailedActionIndex)
	}
	if report.FailurePhase != ExecutionFailurePhaseTeamCreateDependencyResolution {
		t.Errorf("failure phase = %q, want %q", report.FailurePhase, ExecutionFailurePhaseTeamCreateDependencyResolution)
	}
	if report.FailureCause != ExecutionFailureCauseValidationFailed {
		t.Errorf("failure cause = %q, want validation_failed", report.FailureCause)
	}
	if got := err.Error(); got != "apply execution failed during team_create_dependency_resolution: validation_failed" {
		t.Errorf("ExecutionError.Error() = %q, want safe batch diagnostic", got)
	}
	wantStatuses := []ActionOutcomeStatus{ActionOutcomeStatusCompleted, ActionOutcomeStatusNotAttempted, ActionOutcomeStatusNotAttempted}
	for index, want := range wantStatuses {
		if got := report.ActionOutcomes[index].Status; got != want {
			t.Errorf("action %d status = %q, want %q", index, got, want)
		}
	}
}

func TestExecuteTeamCreationWithoutReturnedIDIsPartiallyCompleted(t *testing.T) {
	teamService := &testTeamService{createTeamFunc: func(context.Context, string, gh.NewTeam) (*gh.Team, *gh.Response, error) {
		return &gh.Team{}, nil, nil
	}}
	desired := config.OrganizationConfig{Organization: "org-a", Teams: []config.TeamSpec{{Slug: "platform", Name: "Platform", Privacy: "closed"}}}
	plan := &gitopsplan.Report{Organization: "org-a", Actions: []gitopsplan.Action{{
		ResourceType: gitopsplan.ActionResourceTypeTeam,
		Operation:    gitopsplan.ActionOperationCreate,
		ResourceID:   teamResourceID("platform"),
		Executable:   true,
	}}}

	_, err := Execute(context.Background(), testApplyOptions(desired, &state.OrganizationState{Organization: "org-a"}, plan, withTeamService(teamService)))
	if !errors.Is(err, githubpkg.ErrInvalidFieldValue) {
		t.Fatalf("Execute error = %v, want ErrInvalidFieldValue", err)
	}
	outcome := executionReportFromError(t, err).ActionOutcomes[0]
	if outcome.Status != ActionOutcomeStatusPartiallyCompleted || outcome.UncertainStep != "" || !reflect.DeepEqual(outcome.ConfirmedSteps, []string{"create_team"}) {
		t.Fatalf("team outcome = %#v", outcome)
	}
}

func TestExecuteInvitePreResolutionFailureIsIndexedAndBeforeWrite(t *testing.T) {
	lookupErr := errors.New("lookup failed for private@example.com with token ghp_sensitive")
	writes := 0
	orgService := &testOrganizationService{
		editOrgMembershipFunc: func(context.Context, string, string, *gh.Membership) (*gh.Membership, *gh.Response, error) {
			return &gh.Membership{}, nil, nil
		},
		createOrgInvitationFunc: func(context.Context, string, *gh.CreateOrgInvitationOptions) (*gh.Invitation, *gh.Response, error) {
			writes++
			return &gh.Invitation{}, nil, nil
		},
	}
	userService := &testUserService{getFunc: func(_ context.Context, username string) (*gh.User, *gh.Response, error) {
		if username == "second" {
			return nil, nil, lookupErr
		}
		return &gh.User{ID: githubpkg.Ptr(int64(42))}, nil, nil
	}}
	desired := config.OrganizationConfig{Organization: "org-a", Members: []config.OrganizationMemberSpec{{Username: "done", Role: "member"}}, Invites: []config.InviteSpec{inviteByUsername("first", "direct_member"), inviteByUsername("second", "direct_member")}}
	plan := &gitopsplan.Report{Organization: "org-a", Actions: []gitopsplan.Action{
		{ResourceType: gitopsplan.ActionResourceTypeOrganizationMember, Operation: gitopsplan.ActionOperationCreate, ResourceID: organizationMemberResourceID("done"), Executable: true},
		{ResourceType: gitopsplan.ActionResourceTypeInvite, Operation: gitopsplan.ActionOperationCreate, ResourceID: "username:first", Executable: true},
		{ResourceType: gitopsplan.ActionResourceTypeInvite, Operation: gitopsplan.ActionOperationCreate, ResourceID: "username:second", Executable: true},
	}}

	result, err := Execute(context.Background(), testApplyOptions(desired, &state.OrganizationState{Organization: "org-a"}, plan, withOrganizationService(orgService), withUserService(userService)))
	if !errors.Is(err, lookupErr) {
		t.Fatalf("Execute error = %v, want original lookup error", err)
	}
	if result == nil || len(result.Executed) != 1 || writes != 0 {
		t.Fatalf("partial result = %#v, invitation writes = %d", result, writes)
	}
	report := executionReportFromError(t, err)
	if report.FailedActionIndex != 2 || report.ActionOutcomes[0].Status != ActionOutcomeStatusCompleted || report.ActionOutcomes[1].Status != ActionOutcomeStatusNotAttempted || report.ActionOutcomes[2].Status != ActionOutcomeStatusFailedBeforeWrite {
		t.Fatalf("unexpected pre-resolution outcomes: %#v", report)
	}
	encoded, marshalErr := json.Marshal(report)
	if marshalErr != nil {
		t.Fatalf("marshal report: %v", marshalErr)
	}
	if strings.Contains(string(encoded), "private@example.com") || strings.Contains(string(encoded), "ghp_sensitive") {
		t.Fatalf("pre-resolution report exposed sensitive data: %s", encoded)
	}
}

func TestExecuteInvitePreResolutionParentCancellationHasNoActionIndex(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	lookupCalls := 0
	writes := 0
	userService := &testUserService{getFunc: func(context.Context, string) (*gh.User, *gh.Response, error) {
		lookupCalls++
		cancel()
		return nil, nil, context.Canceled
	}}
	orgService := &testOrganizationService{createOrgInvitationFunc: func(context.Context, string, *gh.CreateOrgInvitationOptions) (*gh.Invitation, *gh.Response, error) {
		writes++
		return &gh.Invitation{}, nil, nil
	}}
	desired := config.OrganizationConfig{
		Organization: "org-a",
		Invites: []config.InviteSpec{
			inviteByEmail("first@example.com", "direct_member"),
			inviteByUsername("second", "direct_member"),
		},
	}
	plan := &gitopsplan.Report{Organization: "org-a", Actions: []gitopsplan.Action{
		{ResourceType: gitopsplan.ActionResourceTypeInvite, Operation: gitopsplan.ActionOperationCreate, ResourceID: "email:first@example.com", Executable: true},
		{ResourceType: gitopsplan.ActionResourceTypeInvite, Operation: gitopsplan.ActionOperationCreate, ResourceID: "username:second", Executable: true},
	}}

	result, err := Execute(ctx, testApplyOptions(desired, &state.OrganizationState{Organization: "org-a"}, plan, withOrganizationService(orgService), withUserService(userService)))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Execute error = %v, want parent context cancellation", err)
	}
	if result == nil || len(result.Executed) != 0 || lookupCalls != 1 || writes != 0 {
		t.Fatalf("partial result = %#v, lookup calls = %d, invitation writes = %d; want no completed action or writes", result, lookupCalls, writes)
	}

	report := executionReportFromError(t, err)
	if report.FailedActionIndex != -1 {
		t.Errorf("failed action index = %d, want -1 for batch cancellation", report.FailedActionIndex)
	}
	if report.FailurePhase != ExecutionFailurePhaseInviteUsernameResolution {
		t.Errorf("failure phase = %q, want %q", report.FailurePhase, ExecutionFailurePhaseInviteUsernameResolution)
	}
	if report.FailureCause != ExecutionFailureCauseCanceled {
		t.Errorf("failure cause = %q, want canceled", report.FailureCause)
	}
	if got := err.Error(); got != "apply execution failed during invite_username_resolution: canceled" {
		t.Errorf("ExecutionError.Error() = %q, want safe batch diagnostic", got)
	}
	encoded, marshalErr := json.Marshal(report)
	if marshalErr != nil {
		t.Fatalf("marshal execution report: %v", marshalErr)
	}
	if !strings.Contains(string(encoded), `"failure_phase":"invite_username_resolution"`) {
		t.Errorf("serialized report missing failure phase: %s", encoded)
	}
	for index, outcome := range report.ActionOutcomes {
		if outcome.Status != ActionOutcomeStatusNotAttempted {
			t.Errorf("action %d status = %q, want not_attempted", index, outcome.Status)
		}
	}
}

func TestExecuteCancellationBeforeAndDuringMutationHaveDifferentStatuses(t *testing.T) {
	t.Run("before mutation call", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		calls := 0
		orgService := &testOrganizationService{editOrgMembershipFunc: func(context.Context, string, string, *gh.Membership) (*gh.Membership, *gh.Response, error) {
			calls++
			return &gh.Membership{}, nil, nil
		}}
		plan := oneMembershipCreatePlan("org-a", "member")
		_, err := Execute(ctx, testApplyOptions(config.OrganizationConfig{Organization: "org-a", Members: []config.OrganizationMemberSpec{{Username: "member", Role: "member"}}}, &state.OrganizationState{Organization: "org-a"}, plan, withOrganizationService(orgService)))
		if !errors.Is(err, context.Canceled) || calls != 0 {
			t.Fatalf("Execute error = %v, calls = %d; want cancellation before service call", err, calls)
		}
		outcome := executionReportFromError(t, err).ActionOutcomes[0]
		if outcome.Status != ActionOutcomeStatusFailedBeforeWrite || outcome.UncertainStep != "" {
			t.Fatalf("pre-call cancellation outcome = %#v", outcome)
		}
	})

	t.Run("during mutation call", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		calls := 0
		orgService := &testOrganizationService{editOrgMembershipFunc: func(context.Context, string, string, *gh.Membership) (*gh.Membership, *gh.Response, error) {
			calls++
			cancel()
			return nil, nil, context.Canceled
		}}
		plan := oneMembershipCreatePlan("org-a", "member")
		_, err := Execute(ctx, testApplyOptions(config.OrganizationConfig{Organization: "org-a", Members: []config.OrganizationMemberSpec{{Username: "member", Role: "member"}}}, &state.OrganizationState{Organization: "org-a"}, plan, withOrganizationService(orgService)))
		if !errors.Is(err, context.Canceled) || calls != 1 {
			t.Fatalf("Execute error = %v, calls = %d; want entered call to return cancellation", err, calls)
		}
		outcome := executionReportFromError(t, err).ActionOutcomes[0]
		if outcome.Status != ActionOutcomeStatusOutcomeUnknown || outcome.UncertainStep != "set_membership" {
			t.Fatalf("in-call cancellation outcome = %#v", outcome)
		}
	})
}

func executionReportFromError(t *testing.T, err error) ExecutionReport {
	t.Helper()
	var executionErr *ExecutionError
	if !errors.As(err, &executionErr) {
		t.Fatalf("error type = %T, want *ExecutionError", err)
	}
	return executionErr.Report()
}

func oneMembershipCreatePlan(org, username string) *gitopsplan.Report {
	return &gitopsplan.Report{Organization: org, Actions: []gitopsplan.Action{{
		ResourceType: gitopsplan.ActionResourceTypeOrganizationMember,
		Operation:    gitopsplan.ActionOperationCreate,
		ResourceID:   organizationMemberResourceID(username),
		Executable:   true,
	}}}
}
