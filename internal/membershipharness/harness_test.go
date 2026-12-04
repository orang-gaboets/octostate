package membershipharness

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

func testTime() time.Time {
	return time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
}

func validManifest() Manifest {
	now := testTime()
	return Manifest{
		SchemaVersion:          1,
		APIHost:                "https://api.github.com",
		AllowedOrganizationIDs: []int64{408000001},
		EvaluationTime:         now,
		Cases:                  []Scenario{validScenario(now, CohortAppAll), validScenario(now, CohortAppSelected), validScenario(now, CohortClassicPAT)},
	}
}

func validScenario(now time.Time, cohort CredentialCohort) Scenario {
	org := OrganizationEvidence{ID: 408000001, Login: "octostate-408-offline-fixture"}
	team := TeamEvidence{
		ID:                 408000101,
		OrganizationID:     org.ID,
		Slug:               "offline-fixture",
		CanonicalSlug:      "offline-fixture",
		ParentFieldPresent: true,
		Children:           []int64{},
		ChildrenComplete:   true,
		Privacy:            "closed",
		ExternalManagement: "manual",
	}
	target := TargetIdentity{ID: 408000201, Login: "offline-member"}
	member := MembershipEvidence{
		UserID:            target.ID,
		Login:             target.Login,
		OrganizationState: "active",
		OrganizationRole:  "member",
		TeamState:         "active",
		TeamRole:          "member",
		Inherited:         boolPointer(false),
	}
	control := MembershipEvidence{
		UserID:            408000202,
		Login:             "offline-control",
		OrganizationState: "active",
		OrganizationRole:  "member",
		TeamState:         "active",
		TeamRole:          "maintainer",
		Inherited:         boolPointer(false),
	}
	revalidation := &RevalidationEvidence{
		OrganizationID:   org.ID,
		TeamID:           team.ID,
		ParentID:         team.ParentID,
		Children:         append([]int64(nil), team.Children...),
		ChildrenComplete: team.ChildrenComplete,
		Membership:       member,
	}
	caseID := string(cohort)
	auth := Authorization{
		ID:             "offline-approval-remove-" + caseID,
		APIHost:        "https://api.github.com",
		Cohort:         cohort,
		OrganizationID: org.ID,
		TeamID:         team.ID,
		UserID:         target.ID,
		Operation:      "remove",
		Effect:         "remove only the pinned direct membership",
		WindowStart:    now.Add(-time.Minute),
		WindowEnd:      now.Add(time.Hour),
		ResetPlan:      "verify target and retained control, then restore the pinned target",
	}
	reset := auth
	reset.ID = "offline-approval-restore-" + caseID
	reset.Operation = "restore"
	reset.Effect = "restore only the pinned direct membership"
	credential := CredentialEvidence{Kind: CredentialKindApp}
	switch cohort {
	case CohortAppAll:
		credential.App = &AppCredentialEvidence{
			AppID: 408000301, PinnedAppID: 408000301,
			InstallationID: 408000311, PinnedInstallationID: 408000311,
			AccountID: org.ID, AccountType: "Organization",
			RepositorySelection: "all", Permissions: map[string]string{"members": "write"},
			ExpiresAt: now.Add(2 * time.Hour), TokenRef: "synthetic-app-all-reference", ExecutionTokenRef: "synthetic-app-all-reference",
		}
	case CohortAppSelected:
		credential.App = &AppCredentialEvidence{
			AppID: 408000302, PinnedAppID: 408000302,
			InstallationID: 408000312, PinnedInstallationID: 408000312,
			AccountID: org.ID, AccountType: "Organization",
			RepositorySelection: "selected", RepositoryIDs: []int64{408000401},
			PinnedRepositoryIDs:   []int64{408000401},
			ExcludedRepositoryIDs: []int64{408000402},
			Permissions:           map[string]string{"members": "write", "metadata": "read"},
			ExpiresAt:             now.Add(2 * time.Hour), TokenRef: "synthetic-app-selected-reference", ExecutionTokenRef: "synthetic-app-selected-reference",
		}
	case CohortClassicPAT:
		credential.Kind = CredentialKindPAT
		credential.PAT = &PATCredentialEvidence{
			ActorID: 408000321, PinnedActorID: 408000321,
			OrganizationID: org.ID,
			ScopesHeader:   "write:org", ActorRole: "maintainer", ActorRoleVerified: true,
			SSORequired: false, SSOAuthorized: true,
			ExpiresAt: now.Add(2 * time.Hour),
		}
	}
	return Scenario{
		ID:              caseID,
		Cohort:          cohort,
		Credential:      credential,
		Organization:    org,
		Team:            team,
		Members:         []MembershipEvidence{member, control},
		MembersComplete: true,
		Targets: []TargetCase{{
			Identity:           target,
			TargetedStatus:     http.StatusOK,
			TargetedMembership: &member,
			Revalidation:       revalidation,
			Authorization:      auth,
			ResetAuthorization: reset,
		}},
	}
}

func boolPointer(v bool) *bool { return &v }

func TestRunOfflineCompletesEachCredentialCohortAndRedactsSyntheticCredentials(t *testing.T) {
	report, err := RunOffline(context.Background(), validManifest())
	if err != nil {
		t.Fatalf("RunOffline returned error: %v", err)
	}
	if len(report.Cases) != 3 {
		t.Fatalf("case count = %d, want 3", len(report.Cases))
	}
	for _, got := range report.Cases {
		if got.Status != StatusSimulatedPass {
			t.Errorf("case %s status = %q, want %q", got.ID, got.Status, StatusSimulatedPass)
		}
		if !got.TargetRemoved || !got.ControlsUnchanged || !got.RepeatNoop || !got.Restored {
			t.Errorf("case %s outcome = %#v, want target removed, controls unchanged, repeat no-op, and authorized reset", got.ID, got)
		}
		if got.DeleteRequests != 1 || got.RestoreRequests != 1 {
			t.Errorf("case %s mutations = delete:%d restore:%d, want one each", got.ID, got.DeleteRequests, got.RestoreRequests)
		}
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("marshal report: %v", err)
	}
	for _, forbidden := range []string{"synthetic-app-all-reference", "synthetic-app-selected-reference", "write:org", "Bearer ", "private_key"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Errorf("report contains sensitive or credential evidence %q: %s", forbidden, encoded)
		}
	}
}

func TestRunOfflineRejectsInvalidManifestBeforeRunningCases(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*Manifest)
	}{
		{name: "unsupported schema", mutate: func(m *Manifest) { m.SchemaVersion = 2 }},
		{name: "non GitHub API host", mutate: func(m *Manifest) { m.APIHost = "https://example.invalid" }},
		{name: "empty allowlist", mutate: func(m *Manifest) { m.AllowedOrganizationIDs = nil }},
		{name: "duplicate case IDs", mutate: func(m *Manifest) { m.Cases[1].ID = m.Cases[0].ID }},
		{name: "replayed authorization ID", mutate: func(m *Manifest) { m.Cases[1].Targets[0].Authorization.ID = m.Cases[0].Targets[0].Authorization.ID }},
		{name: "credential reference is not synthetic", mutate: func(m *Manifest) { m.Cases[0].Credential.App.TokenRef = "synthetic-bearer value" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := validManifest()
			tc.mutate(&m)
			if _, err := RunOffline(context.Background(), m); err == nil {
				t.Fatal("RunOffline returned nil error, want manifest validation error")
			}
		})
	}
}

func TestOfflineEligibilityRejectsCredentialEvidenceOutsideApprovedCeilings(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cohort CredentialCohort
		mutate func(*Scenario)
	}{
		{name: "wrong App ID", cohort: CohortAppAll, mutate: func(s *Scenario) { s.Credential.App.AppID++ }},
		{name: "wrong installation ID", cohort: CohortAppAll, mutate: func(s *Scenario) { s.Credential.App.InstallationID++ }},
		{name: "wrong installation organization", cohort: CohortAppAll, mutate: func(s *Scenario) { s.Credential.App.AccountID++ }},
		{name: "suspended installation", cohort: CohortAppAll, mutate: func(s *Scenario) { s.Credential.App.Suspended = true }},
		{name: "missing Members write", cohort: CohortAppAll, mutate: func(s *Scenario) { s.Credential.App.Permissions["members"] = "read" }},
		{name: "excess App permission", cohort: CohortAppAll, mutate: func(s *Scenario) { s.Credential.App.Permissions["contents"] = "write" }},
		{name: "wrong selected installation", cohort: CohortAppSelected, mutate: func(s *Scenario) { s.Credential.App.RepositoryIDs = []int64{408000402} }},
		{name: "selected installation includes excluded repo", cohort: CohortAppSelected, mutate: func(s *Scenario) { s.Credential.App.RepositoryIDs = []int64{408000401, 408000402} }},
		{name: "expired IAT", cohort: CohortAppAll, mutate: func(s *Scenario) { s.Credential.App.ExpiresAt = testTime().Add(-time.Second) }},
		{name: "IAT does not cover authorization window", cohort: CohortAppAll, mutate: func(s *Scenario) { s.Credential.App.ExpiresAt = testTime().Add(30 * time.Minute) }},
		{name: "IAT lacks safety runway", cohort: CohortAppAll, mutate: func(s *Scenario) {
			s.Credential.App.ExpiresAt = s.Targets[0].Authorization.WindowEnd.Add(30 * time.Second)
		}},
		{name: "IAT expires before reset window", cohort: CohortAppAll, mutate: func(s *Scenario) {
			s.Targets[0].ResetAuthorization.WindowEnd = s.Targets[0].Authorization.WindowEnd.Add(30 * time.Second)
			s.Credential.App.ExpiresAt = s.Targets[0].Authorization.WindowEnd.Add(time.Minute)
		}},
		{name: "IAT reference changed before execution", cohort: CohortAppAll, mutate: func(s *Scenario) { s.Credential.App.ExecutionTokenRef = "synthetic-replacement-token" }},
		{name: "PAT actor mismatch", cohort: CohortClassicPAT, mutate: func(s *Scenario) { s.Credential.PAT.ActorID++ }},
		{name: "PAT lacks safety runway", cohort: CohortClassicPAT, mutate: func(s *Scenario) {
			s.Credential.PAT.ExpiresAt = s.Targets[0].Authorization.WindowEnd.Add(30 * time.Second)
		}},
		{name: "PAT expires before reset window", cohort: CohortClassicPAT, mutate: func(s *Scenario) {
			s.Targets[0].ResetAuthorization.WindowEnd = s.Targets[0].Authorization.WindowEnd.Add(30 * time.Second)
			s.Credential.PAT.ExpiresAt = s.Targets[0].Authorization.WindowEnd.Add(time.Minute)
		}},
		{name: "PAT scope missing", cohort: CohortClassicPAT, mutate: func(s *Scenario) { s.Credential.PAT.ScopesHeader = "read:org" }},
		{name: "PAT extra scope", cohort: CohortClassicPAT, mutate: func(s *Scenario) { s.Credential.PAT.ScopesHeader = "write:org, repo" }},
		{name: "PAT malformed scope list", cohort: CohortClassicPAT, mutate: func(s *Scenario) { s.Credential.PAT.ScopesHeader = "write:org," }},
		{name: "PAT actor role unverified", cohort: CohortClassicPAT, mutate: func(s *Scenario) { s.Credential.PAT.ActorRoleVerified = false }},
		{name: "PAT SSO required but unauthorized", cohort: CohortClassicPAT, mutate: func(s *Scenario) { s.Credential.PAT.SSORequired, s.Credential.PAT.SSOAuthorized = true, false }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := validManifest()
			s := scenarioByCohort(t, &m, tc.cohort)
			tc.mutate(s)
			got, err := RunOffline(context.Background(), m)
			if err != nil {
				t.Fatalf("RunOffline returned error: %v", err)
			}
			result := caseResult(t, got, string(tc.cohort))
			if result.Status != StatusIneligible || result.DeleteRequests != 0 {
				t.Fatalf("result = %#v, want ineligible with zero DELETEs", result)
			}
		})
	}
}

func TestOfflineEligibilityRequiresCompleteDirectOrdinaryMembershipAndStandaloneTeam(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*Scenario)
	}{
		{name: "unknown origin", mutate: func(s *Scenario) { targetMembership(s).Inherited = nil }},
		{name: "inherited origin", mutate: func(s *Scenario) { targetMembership(s).Inherited = boolPointer(true) }},
		{name: "maintainer target", mutate: func(s *Scenario) {
			targetMembership(s).TeamRole = "maintainer"
			s.Targets[0].TargetedMembership.TeamRole = "maintainer"
		}},
		{name: "owner target", mutate: func(s *Scenario) {
			targetMembership(s).OrganizationRole = "owner"
			s.Targets[0].TargetedMembership.OrganizationRole = "owner"
		}},
		{name: "pending target", mutate: func(s *Scenario) {
			targetMembership(s).TeamState = "pending"
			s.Targets[0].TargetedMembership.TeamState = "pending"
		}},
		{name: "secret team", mutate: func(s *Scenario) { s.Team.Privacy = "secret" }},
		{name: "parent team", mutate: func(s *Scenario) { s.Team.ParentID = int64Pointer(408000099) }},
		{name: "missing parent metadata", mutate: func(s *Scenario) { s.Team.ParentFieldPresent = false }},
		{name: "hidden children", mutate: func(s *Scenario) { s.Team.ChildrenComplete = false }},
		{name: "non-canonical slug", mutate: func(s *Scenario) { s.Team.CanonicalSlug = "different-slug" }},
		{name: "non-empty children", mutate: func(s *Scenario) { s.Team.Children = []int64{408000102} }},
		{name: "incomplete membership pages", mutate: func(s *Scenario) { s.MembersComplete = false }},
		{name: "restricted caller visibility", mutate: func(s *Scenario) { s.RestrictedVisibility = true }},
		{name: "team belongs to another org", mutate: func(s *Scenario) { s.Team.OrganizationID++ }},
		{name: "conflicting targeted read", mutate: func(s *Scenario) { s.Targets[0].TargetedMembership.Login = "different-login" }},
		{name: "known external management", mutate: func(s *Scenario) { s.Team.ExternalManagement = "managed" }},
		{name: "unknown external management", mutate: func(s *Scenario) { s.Team.ExternalManagement = "unknown" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := validManifest()
			tc.mutate(&m.Cases[0])
			got, err := RunOffline(context.Background(), m)
			if err != nil {
				t.Fatalf("RunOffline returned error: %v", err)
			}
			result := caseResult(t, got, string(CohortAppAll))
			if (result.Status != StatusIneligible && result.Status != StatusUnresolved) || result.DeleteRequests != 0 {
				t.Fatalf("result = %#v, want ineligible or unresolved with zero DELETEs", result)
			}
		})
	}
}

func TestVerifiedAbsenceRequiresCompleteConsistentReads(t *testing.T) {
	m := validManifest()
	s := &m.Cases[0]
	s.Members = s.Members[1:]
	s.Targets[0].TargetedStatus = http.StatusNotFound
	s.Targets[0].TargetedMembership = nil
	got, err := RunOffline(context.Background(), m)
	if err != nil {
		t.Fatalf("RunOffline returned error: %v", err)
	}
	result := caseResult(t, got, string(CohortAppAll))
	if result.Status != StatusSatisfiedAbsent || result.DeleteRequests != 0 {
		t.Fatalf("complete absent result = %#v, want satisfied absence and no DELETE", result)
	}

	s.MembersComplete = false
	got, err = RunOffline(context.Background(), m)
	if err != nil {
		t.Fatalf("RunOffline returned error: %v", err)
	}
	result = caseResult(t, got, string(CohortAppAll))
	if result.Status != StatusUnresolved || result.DeleteRequests != 0 {
		t.Fatalf("incomplete absent result = %#v, want unresolved and no DELETE", result)
	}

	empty := validManifest()
	empty.Cases[0].Members = nil
	empty.Cases[0].Targets[0].TargetedStatus = http.StatusNotFound
	empty.Cases[0].Targets[0].TargetedMembership = nil
	got, err = RunOffline(context.Background(), empty)
	if err != nil {
		t.Fatalf("RunOffline returned error for complete empty listing: %v", err)
	}
	result = caseResult(t, got, string(CohortAppAll))
	if result.Status != StatusSatisfiedAbsent || result.DeleteRequests != 0 {
		t.Fatalf("empty complete absence result = %#v, want satisfied absence and no DELETE", result)
	}
}

func TestControlMembershipIsRequiredForMutationAndVerifiedAfterward(t *testing.T) {
	t.Run("missing control", func(t *testing.T) {
		manifest := validManifest()
		manifest.Cases[0].Members = manifest.Cases[0].Members[:1]
		report, err := RunOffline(context.Background(), manifest)
		if err != nil {
			t.Fatalf("RunOffline returned error: %v", err)
		}
		result := caseResult(t, report, string(CohortAppAll))
		if result.Status != StatusUnresolved || result.Reason != "control_membership_missing" || result.DeleteRequests != 0 {
			t.Fatalf("result = %#v, want missing control and no DELETE", result)
		}
	})

	t.Run("control changes during removal", func(t *testing.T) {
		manifest := validManifest()
		manifest.Cases[0].fault = faultControlChanged
		report, err := RunOffline(context.Background(), manifest)
		if err != nil {
			t.Fatalf("RunOffline returned error: %v", err)
		}
		result := caseResult(t, report, string(CohortAppAll))
		if result.Status != StatusUncertain || result.Reason != "control_state_changed" || result.DeleteRequests != 1 || result.RestoreRequests != 0 || result.ControlsUnchanged {
			t.Fatalf("result = %#v, want uncertain control change, one DELETE, and no reset", result)
		}
	})
}

func TestResetFailuresAreReportedWithoutRetry(t *testing.T) {
	for _, tc := range []struct {
		name       string
		fault      fault
		wantStatus CaseStatus
		wantReason string
	}{
		{name: "403", fault: faultRestoreHTTP403, wantStatus: StatusFailed, wantReason: "restore_offline_http_403"},
		{name: "timeout before commit", fault: faultRestoreTimeoutBefore, wantStatus: StatusUncertain, wantReason: "restore_outcome_uncertain"},
		{name: "timeout after commit", fault: faultRestoreTimeoutAfter, wantStatus: StatusUncertain, wantReason: "restore_outcome_uncertain"},
		{name: "control changes during reset", fault: faultControlChangedOnReset, wantStatus: StatusUncertain, wantReason: "control_state_changed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := validManifest()
			manifest.Cases[0].fault = tc.fault
			report, err := RunOffline(context.Background(), manifest)
			if err != nil {
				t.Fatalf("RunOffline returned error: %v", err)
			}
			result := caseResult(t, report, string(CohortAppAll))
			if result.Status != tc.wantStatus || result.Reason != tc.wantReason || result.DeleteRequests != 1 || result.RestoreRequests != 1 {
				t.Fatalf("result = %#v, want reset status %q reason %q and exactly one reset request", result, tc.wantStatus, tc.wantReason)
			}
		})
	}
}

func TestMissingAndNullMembershipOriginAreUnresolved(t *testing.T) {
	for _, omitted := range []bool{true, false} {
		name := "null"
		if omitted {
			name = "missing"
		}
		t.Run(name, func(t *testing.T) {
			data, err := json.Marshal(validManifest())
			if err != nil {
				t.Fatalf("marshal fixture: %v", err)
			}
			var document map[string]any
			if err := json.Unmarshal(data, &document); err != nil {
				t.Fatalf("decode fixture map: %v", err)
			}
			first := document["cases"].([]any)[0].(map[string]any)
			members := first["members"].([]any)
			targeted := first["targets"].([]any)[0].(map[string]any)["targeted_membership"].(map[string]any)
			delete(members[0].(map[string]any), "inherited")
			delete(targeted, "inherited")
			if !omitted {
				members[0].(map[string]any)["inherited"] = nil
				targeted["inherited"] = nil
			}
			data, err = json.Marshal(document)
			if err != nil {
				t.Fatalf("marshal modified fixture: %v", err)
			}
			manifest, err := DecodeManifest(strings.NewReader(string(data)))
			if err != nil {
				t.Fatalf("DecodeManifest returned error: %v", err)
			}
			report, err := RunOffline(context.Background(), manifest)
			if err != nil {
				t.Fatalf("RunOffline returned error: %v", err)
			}
			result := caseResult(t, report, string(CohortAppAll))
			if result.Status != StatusUnresolved || result.Reason != "membership_origin_unknown" || result.DeleteRequests != 0 {
				t.Fatalf("result = %#v, want unknown origin and no DELETE", result)
			}
		})
	}
}

func TestMissingImmediateRevalidationStopsBeforeMutation(t *testing.T) {
	manifest := validManifest()
	manifest.Cases[0].Targets[0].Revalidation = nil
	report, err := RunOffline(context.Background(), manifest)
	if err != nil {
		t.Fatalf("RunOffline returned error: %v", err)
	}
	result := caseResult(t, report, string(CohortAppAll))
	if result.Status != StatusUnresolved || result.Reason != "revalidation_evidence_missing" || result.DeleteRequests != 0 {
		t.Fatalf("result = %#v, want missing revalidation and no DELETE", result)
	}
}

func TestMutationFailuresStopWithoutRetryFallbackOrAutomaticRestore(t *testing.T) {
	for _, tc := range []struct {
		name       string
		fault      fault
		wantStatus CaseStatus
	}{
		{name: "403", fault: faultHTTP403, wantStatus: StatusFailed},
		{name: "generic 404", fault: faultHTTP404, wantStatus: StatusUncertain},
		{name: "redirect", fault: faultRedirect, wantStatus: StatusFailed},
		{name: "422", fault: faultHTTP422, wantStatus: StatusFailed},
		{name: "429", fault: faultHTTP429, wantStatus: StatusFailed},
		{name: "SSO", fault: faultSSO, wantStatus: StatusFailed},
		{name: "malformed response", fault: faultMalformedResponse, wantStatus: StatusUncertain},
		{name: "timeout before commit", fault: faultTimeoutBeforeCommit, wantStatus: StatusUncertain},
		{name: "timeout after commit", fault: faultTimeoutAfterCommit, wantStatus: StatusUncertain},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := validManifest()
			m.Cases[0].fault = tc.fault
			got, err := RunOffline(context.Background(), m)
			if err != nil {
				t.Fatalf("RunOffline returned error: %v", err)
			}
			result := caseResult(t, got, string(CohortAppAll))
			if result.Status != tc.wantStatus || result.DeleteRequests != 1 || result.RestoreRequests != 0 {
				t.Fatalf("result = %#v, want status %q, one DELETE, and no automatic restore", result, tc.wantStatus)
			}
			if tc.fault == faultHTTP403 && result.Reason != "offline_http_403" {
				t.Fatalf("403 reason = %q, want offline-scoped reason", result.Reason)
			}
		})
	}
}

func TestPreflightValidatesWholeBatchBeforeFirstMutationAndStopsAtFirstUncertainWrite(t *testing.T) {
	m := validManifest()
	s := &m.Cases[0]
	second := s.Targets[0]
	second.Identity = TargetIdentity{ID: 408000203, Login: "offline-member-two"}
	second.Authorization = rebindAuthorization(second.Authorization, second.Identity, "remove", "offline-approval-remove-two")
	second.ResetAuthorization = rebindAuthorization(second.ResetAuthorization, second.Identity, "restore", "offline-approval-restore-two")
	second.TargetedMembership = &MembershipEvidence{
		UserID: second.Identity.ID, Login: second.Identity.Login,
		OrganizationState: "active", OrganizationRole: "member", TeamState: "active", TeamRole: "member", Inherited: boolPointer(false),
	}
	second.Revalidation = &RevalidationEvidence{
		OrganizationID: s.Organization.ID, TeamID: s.Team.ID,
		ParentID: s.Team.ParentID, Children: append([]int64(nil), s.Team.Children...),
		ChildrenComplete: s.Team.ChildrenComplete, Membership: *second.TargetedMembership,
	}
	s.Targets = append(s.Targets, second)
	s.Members = append(s.Members, *second.TargetedMembership)
	third := second
	third.Identity = TargetIdentity{ID: 408000204, Login: "offline-member-three"}
	third.Authorization = rebindAuthorization(third.Authorization, third.Identity, "remove", "offline-approval-remove-three")
	third.ResetAuthorization = rebindAuthorization(third.ResetAuthorization, third.Identity, "restore", "offline-approval-restore-three")
	third.TargetedMembership = &MembershipEvidence{
		UserID: third.Identity.ID, Login: third.Identity.Login,
		OrganizationState: "active", OrganizationRole: "member", TeamState: "active", TeamRole: "member", Inherited: boolPointer(false),
	}
	third.Revalidation = &RevalidationEvidence{
		OrganizationID: s.Organization.ID, TeamID: s.Team.ID,
		ParentID: s.Team.ParentID, Children: append([]int64(nil), s.Team.Children...),
		ChildrenComplete: s.Team.ChildrenComplete, Membership: *third.TargetedMembership,
	}
	s.Targets = append(s.Targets, third)
	s.Members = append(s.Members, *third.TargetedMembership)

	s.Targets[1].TargetedMembership.TeamRole = "maintainer"
	got, err := RunOffline(context.Background(), m)
	if err != nil {
		t.Fatalf("RunOffline returned error: %v", err)
	}
	result := caseResult(t, got, string(CohortAppAll))
	if result.DeleteRequests != 0 {
		t.Fatalf("DELETE count = %d, want 0 until every action passes preflight", result.DeleteRequests)
	}

	s.Targets[1].TargetedMembership.TeamRole = "member"
	s.fault = faultHTTP403OnSecondTarget
	got, err = RunOffline(context.Background(), m)
	if err != nil {
		t.Fatalf("RunOffline returned error: %v", err)
	}
	result = caseResult(t, got, string(CohortAppAll))
	if result.Status != StatusFailed || result.DeleteRequests != 2 || result.RestoreRequests != 0 || len(result.Targets) != 3 {
		t.Fatalf("partial batch result = %#v, want first completed, second failed, third unattempted, no restore", result)
	}
	if result.Targets[0].Status != TargetCompleted || result.Targets[1].Status != TargetFailed || result.Targets[2].Status != TargetUnattempted {
		t.Fatalf("target outcomes = %#v, want completed, failed, then unattempted", result.Targets)
	}
}

func TestApprovalBindingRejectsStaleMismatchAndReplay(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*Scenario)
	}{
		{name: "wrong API host", mutate: func(s *Scenario) { s.Targets[0].Authorization.APIHost = "https://example.invalid" }},
		{name: "wrong cohort", mutate: func(s *Scenario) { s.Targets[0].Authorization.Cohort = CohortAppSelected }},
		{name: "wrong target ID", mutate: func(s *Scenario) { s.Targets[0].Authorization.UserID++ }},
		{name: "wrong operation", mutate: func(s *Scenario) { s.Targets[0].Authorization.Operation = "restore" }},
		{name: "stale window", mutate: func(s *Scenario) { s.Targets[0].Authorization.WindowEnd = testTime().Add(-time.Second) }},
		{name: "missing reset authorization", mutate: func(s *Scenario) { s.Targets[0].ResetAuthorization.ID = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := validManifest()
			tc.mutate(&m.Cases[0])
			got, err := RunOffline(context.Background(), m)
			if err != nil {
				t.Fatalf("RunOffline returned error: %v", err)
			}
			result := caseResult(t, got, string(CohortAppAll))
			if result.Status != StatusIneligible || result.DeleteRequests != 0 {
				t.Fatalf("result = %#v, want rejected authorization with zero DELETEs", result)
			}
		})
	}
}

func TestImmediateRevalidationRejectsChangedIdentityHierarchyRoleOrOrigin(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*RevalidationEvidence)
	}{
		{name: "organization identity", mutate: func(r *RevalidationEvidence) { r.OrganizationID++ }},
		{name: "team identity", mutate: func(r *RevalidationEvidence) { r.TeamID++ }},
		{name: "new child team", mutate: func(r *RevalidationEvidence) { r.Children = []int64{408000102} }},
		{name: "parent changed", mutate: func(r *RevalidationEvidence) { r.ParentID = int64Pointer(408000099) }},
		{name: "target login changed", mutate: func(r *RevalidationEvidence) { r.Membership.Login = "renamed-user" }},
		{name: "target user ID changed", mutate: func(r *RevalidationEvidence) { r.Membership.UserID++ }},
		{name: "role changed", mutate: func(r *RevalidationEvidence) { r.Membership.TeamRole = "maintainer" }},
		{name: "origin changed", mutate: func(r *RevalidationEvidence) { r.Membership.Inherited = boolPointer(true) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := validManifest()
			s := &m.Cases[0]
			member := *s.Targets[0].TargetedMembership
			s.Targets[0].Revalidation = &RevalidationEvidence{
				OrganizationID:   s.Organization.ID,
				TeamID:           s.Team.ID,
				ParentID:         s.Team.ParentID,
				Children:         append([]int64(nil), s.Team.Children...),
				ChildrenComplete: s.Team.ChildrenComplete,
				Membership:       member,
			}
			tc.mutate(s.Targets[0].Revalidation)
			got, err := RunOffline(context.Background(), m)
			if err != nil {
				t.Fatalf("RunOffline returned error: %v", err)
			}
			result := caseResult(t, got, string(CohortAppAll))
			if result.Status != StatusUnresolved || result.DeleteRequests != 0 {
				t.Fatalf("result = %#v, want unresolved with zero DELETEs", result)
			}
		})
	}
}

func TestOfflineDeleteRequestUsesPinnedNumericRouteAndRejectsRedirect(t *testing.T) {
	request, err := newDeleteRequest(408000001, 408000101, "offline-member")
	if err != nil {
		t.Fatalf("newDeleteRequest returned error: %v", err)
	}
	if request.Method != http.MethodDelete || request.URL.Path != "/organizations/408000001/team/408000101/memberships/offline-member" {
		t.Fatalf("request = %s %s, want numeric-ID DELETE route", request.Method, request.URL.Path)
	}
	if got := request.Header.Get("X-GitHub-Api-Version"); got != "2022-11-28" {
		t.Fatalf("API version = %q, want 2022-11-28", got)
	}
	if _, err := newDeleteRequest(408000001, 408000101, "../../other"); err == nil {
		t.Fatal("newDeleteRequest accepted a path-injection login")
	}

	transport := &testRoundTripper{response: &http.Response{
		StatusCode: http.StatusFound,
		Header:     http.Header{"Location": []string{"https://elsewhere.invalid/delete"}},
		Body:       http.NoBody,
	}}
	client, err := newOfflineHTTPClient(transport)
	if err != nil {
		t.Fatalf("newOfflineHTTPClient returned error: %v", err)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("client.Do returned error: %v", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusFound || transport.calls != 1 {
		t.Fatalf("redirect response/calls = %d/%d, want 302/1", response.StatusCode, transport.calls)
	}
}

func TestOfflineHTTPClientRequiresScriptedTransportAndNeverDials(t *testing.T) {
	if _, err := newOfflineHTTPClient(nil); err == nil {
		t.Fatal("newOfflineHTTPClient accepted nil transport")
	}
	transport := newOfflineTransport(validScenario(testTime(), CohortAppAll))
	request, err := http.NewRequest(http.MethodDelete, "https://elsewhere.invalid/", nil)
	if err != nil {
		t.Fatalf("NewRequest returned error: %v", err)
	}
	if _, err := transport.RoundTrip(request); err == nil || !strings.Contains(err.Error(), errUnexpectedOfflineHost.Error()) {
		t.Fatalf("RoundTrip error = %v, want offline host rejection", err)
	}
}

func TestOfflineReportsAreStableAndOrdered(t *testing.T) {
	m := validManifest()
	m.Cases[0], m.Cases[2] = m.Cases[2], m.Cases[0]
	first, err := RunOffline(context.Background(), m)
	if err != nil {
		t.Fatalf("RunOffline returned error: %v", err)
	}
	second, err := RunOffline(context.Background(), m)
	if err != nil {
		t.Fatalf("second RunOffline returned error: %v", err)
	}
	a, _ := json.Marshal(first)
	b, _ := json.Marshal(second)
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("reports differ across identical runs:\n%s\n%s", a, b)
	}
	if first.Cases[0].ID > first.Cases[1].ID || first.Cases[1].ID > first.Cases[2].ID {
		t.Fatalf("case results are not sorted: %#v", first.Cases)
	}
}

func TestMalformedManifestJSONIsRejected(t *testing.T) {
	if _, err := DecodeManifest(strings.NewReader(`{"schema_version":1,"token":"not-accepted"}`)); err == nil {
		t.Fatal("DecodeManifest accepted unknown credential field")
	}
	if _, err := DecodeManifest(strings.NewReader(`{"schema_version":1} {}`)); err == nil {
		t.Fatal("DecodeManifest accepted trailing JSON")
	}
}

type testRoundTripper struct {
	response *http.Response
	calls    int
}

func (rt *testRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	rt.calls++
	if request.URL.Host != "api.github.com" {
		return nil, &url.Error{Op: "roundtrip", URL: request.URL.String(), Err: errUnexpectedOfflineHost}
	}
	return rt.response, nil
}

func scenarioByCohort(t *testing.T, m *Manifest, cohort CredentialCohort) *Scenario {
	t.Helper()
	for i := range m.Cases {
		if m.Cases[i].Cohort == cohort {
			return &m.Cases[i]
		}
	}
	t.Fatalf("fixture missing cohort %q", cohort)
	return nil
}

func caseResult(t *testing.T, report Report, id string) CaseResult {
	t.Helper()
	for _, result := range report.Cases {
		if result.ID == id {
			return result
		}
	}
	t.Fatalf("report missing case %q: %#v", id, report.Cases)
	return CaseResult{}
}

func targetMembership(s *Scenario) *MembershipEvidence {
	for i := range s.Members {
		if s.Members[i].UserID == s.Targets[0].Identity.ID {
			return &s.Members[i]
		}
	}
	panic("target membership missing from fixture")
}

func int64Pointer(v int64) *int64 { return &v }

func rebindAuthorization(a Authorization, target TargetIdentity, operation, id string) Authorization {
	a.ID = id
	a.UserID = target.ID
	a.Operation = operation
	if operation == "restore" {
		a.Effect = "restore only the pinned direct membership"
	} else {
		a.Effect = "remove only the pinned direct membership"
	}
	return a
}
