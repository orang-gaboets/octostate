package membershipharness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"sort"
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
	cohortIndex := int64(0)
	switch cohort {
	case CohortAppSelected:
		cohortIndex = 1
	case CohortClassicPAT:
		cohortIndex = 2
	}
	cohortLabel := string(cohort)
	team := TeamEvidence{
		ID:                 408000101 + cohortIndex,
		OrganizationID:     org.ID,
		Slug:               "offline-fixture-" + cohortLabel,
		CanonicalSlug:      "offline-fixture-" + cohortLabel,
		ParentFieldPresent: true,
		parentIDPresent:    true,
		Children:           []int64{},
		ChildrenComplete:   true,
		Privacy:            "closed",
		ExternalManagement: "manual",
	}
	target := TargetIdentity{ID: 408000201 + cohortIndex, Login: "offline-member-" + cohortLabel}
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
		UserID:            408000211 + cohortIndex,
		Login:             "offline-control-" + cohortLabel,
		OrganizationState: "active",
		OrganizationRole:  "member",
		TeamState:         "active",
		TeamRole:          "maintainer",
		Inherited:         boolPointer(false),
	}
	members := []MembershipEvidence{member, control}
	revalidation := &RevalidationEvidence{
		OrganizationID:   org.ID,
		TeamID:           team.ID,
		ParentID:         observedParentID{id: team.ParentID, present: true},
		Children:         append([]int64{}, team.Children...),
		ChildrenComplete: team.ChildrenComplete,
		Membership:       member,
	}
	caseID := string(cohort)
	credential := CredentialEvidence{Kind: CredentialKindApp}
	var tokenRef string
	var appID, installationID, patActorID int64
	switch cohort {
	case CohortAppAll:
		appID, installationID = 408000301, 408000311
		tokenRef = "synthetic-app-all-reference"
		credential.App = &AppCredentialEvidence{
			AppID: appID, PinnedAppID: appID,
			InstallationID: installationID, PinnedInstallationID: installationID,
			AccountID: org.ID, AccountType: "Organization", Suspended: boolPointer(false),
			RepositorySelection: "all", Permissions: map[string]string{"members": "write"},
			ExpiresAt: now.Add(55 * time.Minute), TokenRef: tokenRef, ExecutionTokenRef: tokenRef,
		}
	case CohortAppSelected:
		appID, installationID = 408000302, 408000312
		tokenRef = "synthetic-app-selected-reference"
		credential.App = &AppCredentialEvidence{
			AppID: appID, PinnedAppID: appID,
			InstallationID: installationID, PinnedInstallationID: installationID,
			AccountID: org.ID, AccountType: "Organization", Suspended: boolPointer(false),
			RepositorySelection: "selected", RepositoryIDs: []int64{408000401},
			PinnedRepositoryIDs:   []int64{408000401},
			ExcludedRepositoryIDs: []int64{408000402},
			Permissions:           map[string]string{"members": "write", "metadata": "read"},
			ExpiresAt:             now.Add(55 * time.Minute), TokenRef: tokenRef, ExecutionTokenRef: tokenRef,
		}
	case CohortClassicPAT:
		credential.Kind = CredentialKindPAT
		patActorID = 408000321
		members = append(members, MembershipEvidence{
			UserID: patActorID, Login: "offline-pat-maintainer-classic-pat",
			OrganizationState: "active", OrganizationRole: "member",
			TeamState: "active", TeamRole: "maintainer", Inherited: boolPointer(false),
		})
		tokenRef = "synthetic-classic-pat-reference"
		credential.PAT = &PATCredentialEvidence{
			ActorID: patActorID, PinnedActorID: patActorID,
			OrganizationID: org.ID, ScopesHeader: "write:org",
			OrganizationRole: "member", OrganizationRoleVerified: true,
			TeamID: team.ID, TeamRole: "maintainer", TeamRoleVerified: true,
			TokenRef: tokenRef, ExecutionTokenRef: tokenRef,
			SSORequired: boolPointer(false), SSOAuthorized: boolPointer(true),
			ExpiresAt: now.Add(2 * time.Hour),
		}
	}
	auth := Authorization{
		ID:             "offline-approval-remove-" + caseID,
		APIHost:        "https://api.github.com",
		Cohort:         cohort,
		CredentialKind: credential.Kind,
		CredentialRef:  tokenRef,
		AppID:          appID,
		InstallationID: installationID,
		PATActorID:     patActorID,
		OrganizationID: org.ID,
		TeamID:         team.ID,
		UserID:         target.ID,
		Operation:      "remove",
		Effect:         "remove only the pinned direct membership",
		WindowStart:    now.Add(-time.Minute),
		WindowEnd:      now.Add(20 * time.Minute),
		ResetPlan:      "verify target and retained control, then restore the pinned target",
	}
	reset := auth
	reset.ID = "offline-approval-restore-" + caseID
	reset.Operation = "restore"
	reset.Effect = "restore only the pinned direct membership"
	return Scenario{
		ID:                   caseID,
		Cohort:               cohort,
		Credential:           credential,
		Organization:         org,
		Team:                 team,
		Members:              members,
		MembersComplete:      true,
		RestrictedVisibility: boolPointer(false),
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
	if report.EvidenceMode != evidenceModePredecoded {
		t.Fatalf("evidence mode = %q, want %q", report.EvidenceMode, evidenceModePredecoded)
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
		if len(got.Targets) != 1 || got.Targets[0].ResetStatus != TargetCompleted {
			t.Errorf("case %s reset target outcomes = %#v, want a completed reset", got.ID, got.Targets)
		}
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("marshal report: %v", err)
	}
	for _, forbidden := range []string{"synthetic-app-all-reference", "synthetic-app-selected-reference", "synthetic-classic-pat-reference", "write:org", "Bearer ", "private_key"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Errorf("report contains sensitive or credential evidence %q: %s", forbidden, encoded)
		}
	}
}

func TestRepeatNoopRequiresFullBatchAbsenceAndAddsNoDelete(t *testing.T) {
	manifest := validManifest()
	scenario := scenarioByCohort(t, &manifest, CohortAppAll)
	addTwoExtraTargets(t, scenario)
	targets := append([]TargetCase(nil), scenario.Targets...)
	sort.Slice(targets, func(i, j int) bool { return targets[i].Identity.ID < targets[j].Identity.ID })
	transport := newOfflineTransport(*scenario)
	for _, target := range targets {
		transport.targetPresent[target.Identity.ID] = false
	}
	result := CaseResult{Targets: make([]TargetResult, len(targets))}

	if !verifyRepeatNoop(manifest, *scenario, targets, transport, &result) {
		t.Fatalf("verifyRepeatNoop failed for a fully absent batch: %#v", result)
	}
	if !result.RepeatNoop || transport.deleteRequestCount() != 0 {
		t.Fatalf("repeat result = %#v, DELETE requests = %d, want verified no-op and no writes", result, transport.deleteRequestCount())
	}

	result.RepeatNoop = true
	transport.targetPresent[targets[0].Identity.ID] = true
	if verifyRepeatNoop(manifest, *scenario, targets, transport, &result) {
		t.Fatal("verifyRepeatNoop accepted a batch with a present target")
	}
	if result.RepeatNoop || result.Status != StatusUncertain || result.Reason != "repeat_preflight_not_satisfied_absent" || transport.deleteRequestCount() != 0 {
		t.Fatalf("rejected repeat result = %#v, DELETE requests = %d, want uncertain without a DELETE", result, transport.deleteRequestCount())
	}
}

func TestRunOfflineCancellationKeepsCompletedAndUnattemptedCases(t *testing.T) {
	manifest := validManifest()
	cases := append([]Scenario(nil), manifest.Cases...)
	sort.Slice(cases, func(i, j int) bool { return cases[i].ID < cases[j].ID })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	report := Report{SchemaVersion: ManifestSchemaVersion, EvidenceMode: evidenceModePredecoded}
	runCalls := 0

	got, err := runOfflineCases(ctx, manifest, report, cases, func(_ context.Context, _ Manifest, scenario Scenario) CaseResult {
		runCalls++
		cancel()
		return CaseResult{ID: scenario.ID, Cohort: scenario.Cohort, Status: StatusSimulatedPass}
	})
	if err == nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("runOfflineCases error = %v, want context cancellation", err)
	}
	if runCalls != 1 || len(got.Cases) != len(cases) {
		t.Fatalf("runner calls = %d, reported cases = %d, want one call and %d reported cases", runCalls, len(got.Cases), len(cases))
	}
	if got.Cases[0].Status != StatusSimulatedPass {
		t.Fatalf("first case = %#v, want completed case retained", got.Cases[0])
	}
	for i, result := range got.Cases[1:] {
		if result.Status != StatusUnattempted || result.Reason != "offline_run_canceled" {
			t.Errorf("case %d = %#v, want unattempted cancellation result", i+1, result)
		}
		for _, target := range result.Targets {
			if target.Status != TargetUnattempted || target.ResetStatus != TargetUnattempted {
				t.Errorf("unattempted target = %#v, want no removal or reset attempt", target)
			}
		}
	}
}

func TestDecodeManifestRejectsTokenLikeCaseIDWithoutDisclosure(t *testing.T) {
	const tokenLikeID = "ghp_123456789012345678901234567890123456"
	for _, tc := range []struct {
		name   string
		cohort CredentialCohort
	}{
		{name: "valid cohort mismatch", cohort: CohortAppAll},
		{name: "unsupported cohort", cohort: CredentialCohort("unsupported")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := validManifest()
			manifest.Cases[0].ID = tokenLikeID
			manifest.Cases[0].Cohort = tc.cohort
			data, err := json.Marshal(manifest)
			if err != nil {
				t.Fatalf("marshal fixture: %v", err)
			}
			if _, err := DecodeManifest(strings.NewReader(string(data))); err == nil {
				t.Fatal("DecodeManifest accepted token-like case ID")
			} else if strings.Contains(err.Error(), tokenLikeID) {
				t.Errorf("DecodeManifest error disclosed case ID %q: %v", tokenLikeID, err)
			}
		})
	}
}

func TestDecodeManifestRejectsTokenLikeCredentialReferencesWithoutDisclosure(t *testing.T) {
	const tokenLikeRef = "ghp_123456789012345678901234567890123456"
	for _, tc := range []struct {
		name   string
		mutate func(*Manifest)
	}{
		{name: "App token_ref", mutate: func(m *Manifest) { m.Cases[0].Credential.App.TokenRef = tokenLikeRef }},
		{name: "App execution_token_ref", mutate: func(m *Manifest) { m.Cases[0].Credential.App.ExecutionTokenRef = tokenLikeRef }},
		{name: "PAT token_ref", mutate: func(m *Manifest) { m.Cases[2].Credential.PAT.TokenRef = tokenLikeRef }},
		{name: "PAT execution_token_ref", mutate: func(m *Manifest) { m.Cases[2].Credential.PAT.ExecutionTokenRef = tokenLikeRef }},
		{name: "removal credential_ref", mutate: func(m *Manifest) { m.Cases[0].Targets[0].Authorization.CredentialRef = tokenLikeRef }},
		{name: "reset credential_ref", mutate: func(m *Manifest) { m.Cases[0].Targets[0].ResetAuthorization.CredentialRef = tokenLikeRef }},
		{name: "reset credential_ref without authorization ID", mutate: func(m *Manifest) {
			m.Cases[0].Targets[0].ResetAuthorization.ID = ""
			m.Cases[0].Targets[0].ResetAuthorization.CredentialRef = tokenLikeRef
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := validManifest()
			tc.mutate(&manifest)
			data, err := json.Marshal(manifest)
			if err != nil {
				t.Fatalf("marshal fixture: %v", err)
			}
			if _, err := DecodeManifest(strings.NewReader(string(data))); err == nil {
				t.Fatal("DecodeManifest accepted a token-like credential reference")
			} else if strings.Contains(err.Error(), tokenLikeRef) {
				t.Error("DecodeManifest error disclosed the credential reference")
			}
		})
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
		{name: "unapproved organization ID", mutate: func(m *Manifest) {
			const unapprovedID = int64(987654321)
			m.AllowedOrganizationIDs = []int64{unapprovedID}
			for i := range m.Cases {
				scenario := &m.Cases[i]
				scenario.Organization.ID = unapprovedID
				scenario.Team.OrganizationID = unapprovedID
				if scenario.Credential.App != nil {
					scenario.Credential.App.AccountID = unapprovedID
				}
				if scenario.Credential.PAT != nil {
					scenario.Credential.PAT.OrganizationID = unapprovedID
				}
				for j := range scenario.Targets {
					target := &scenario.Targets[j]
					target.Authorization.OrganizationID = unapprovedID
					target.ResetAuthorization.OrganizationID = unapprovedID
					if target.Revalidation != nil {
						target.Revalidation.OrganizationID = unapprovedID
					}
				}
			}
		}},
		{name: "duplicate case IDs", mutate: func(m *Manifest) { m.Cases[1].ID = m.Cases[0].ID }},
		{name: "duplicate cohort team ID", mutate: func(m *Manifest) { m.Cases[1].Team.ID = m.Cases[0].Team.ID }},
		{name: "duplicate cohort target ID", mutate: func(m *Manifest) { m.Cases[1].Targets[0].Identity.ID = m.Cases[0].Targets[0].Identity.ID }},
		{name: "duplicate cohort control ID", mutate: func(m *Manifest) { m.Cases[1].Members[1].UserID = m.Cases[0].Members[1].UserID }},
		{name: "replayed authorization ID", mutate: func(m *Manifest) { m.Cases[1].Targets[0].Authorization.ID = m.Cases[0].Targets[0].Authorization.ID }},
		{name: "shared App principal", mutate: func(m *Manifest) { m.Cases[1].Credential.App.AppID = m.Cases[0].Credential.App.AppID }},
		{name: "shared installation principal", mutate: func(m *Manifest) { m.Cases[1].Credential.App.InstallationID = m.Cases[0].Credential.App.InstallationID }},
		{name: "shared cohort credential reference", mutate: func(m *Manifest) { m.Cases[1].Credential.App.TokenRef = m.Cases[0].Credential.App.TokenRef }},
		{name: "PAT actor overlaps fixture identity", mutate: func(m *Manifest) { m.Cases[2].Credential.PAT.ActorID = m.Cases[0].Targets[0].Identity.ID }},
		{name: "PAT actor is target", mutate: func(m *Manifest) { m.Cases[2].Credential.PAT.ActorID = m.Cases[2].Targets[0].Identity.ID }},
		{name: "credential reference is not synthetic", mutate: func(m *Manifest) { m.Cases[0].Credential.App.TokenRef = "synthetic-bearer value" }},
		{name: "credential evidence lacks its kind", mutate: func(m *Manifest) { m.Cases[2].Credential.Kind = "" }},
		{name: "credential has wrong kind and missing evidence", mutate: func(m *Manifest) {
			m.Cases[2].Credential = CredentialEvidence{Kind: CredentialKindApp}
		}},
		{name: "credential has evidence from another cohort", mutate: func(m *Manifest) {
			m.Cases[2].Credential.PAT = nil
			m.Cases[2].Credential.App = m.Cases[0].Credential.App
		}},
		{name: "authorization reference invalid with missing evidence", mutate: func(m *Manifest) {
			m.Cases[2].Credential.PAT = nil
			m.Cases[2].Targets[0].Authorization.CredentialRef = "synthetic-bearer value"
		}},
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

func TestMissingOrganizationLoginIsUnresolvedPerCohort(t *testing.T) {
	m := validManifest()
	scenarioByCohort(t, &m, CohortAppAll).Organization.Login = ""

	report, err := RunOffline(context.Background(), m)
	if err != nil {
		t.Fatalf("RunOffline returned error: %v", err)
	}
	affected := caseResult(t, report, string(CohortAppAll))
	if affected.Status != StatusUnresolved || affected.Reason != "organization_identity_unverified" || affected.DeleteRequests != 0 || affected.RestoreRequests != 0 {
		t.Errorf("missing organization login result = %#v, want unresolved with zero writes", affected)
	}
	for _, cohort := range []CredentialCohort{CohortAppSelected, CohortClassicPAT} {
		independent := caseResult(t, report, string(cohort))
		if independent.Status != StatusSimulatedPass || independent.DeleteRequests != 1 || independent.RestoreRequests != 1 {
			t.Errorf("independent %s result = %#v, want simulated pass", cohort, independent)
		}
	}
}

func TestManifestRejectsConflictingOrganizationIdentityAcrossCohorts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*Manifest)
	}{
		{
			name: "same ID with different login",
			mutate: func(m *Manifest) {
				scenarioByCohort(t, m, CohortAppSelected).Organization.Login = "different-offline-org"
			},
		},
		{
			name: "same login with different ID",
			mutate: func(m *Manifest) {
				scenarioByCohort(t, m, CohortAppSelected).Organization.ID++
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := validManifest()
			tc.mutate(&m)
			if err := m.Validate(); err == nil {
				t.Fatal("Validate accepted conflicting organization identities")
			} else if strings.Contains(err.Error(), "different-offline-org") {
				t.Errorf("Validate disclosed a login: %v", err)
			}
		})
	}
}

func TestPATMaintainerMayBeDistinctNonTargetMemberInItsCohort(t *testing.T) {
	m := validManifest()
	pat := m.Cases[2].Credential.PAT
	if pat.ActorID == m.Cases[2].Targets[0].Identity.ID {
		t.Fatal("fixture PAT actor overlaps target")
	}
	member, found := memberByID(m.Cases[2].Members, pat.ActorID)
	if !found || member.TeamState != "active" || member.TeamRole != "maintainer" {
		t.Fatalf("PAT actor membership = %#v, found %v; want active maintainer", member, found)
	}
	if _, err := RunOffline(context.Background(), m); err != nil {
		t.Fatalf("RunOffline rejected same-cohort PAT maintainer evidence: %v", err)
	}
}

func TestOfflineEligibilityRejectsCredentialEvidenceOutsideApprovedCeilings(t *testing.T) {
	for _, tc := range []struct {
		name       string
		cohort     CredentialCohort
		mutate     func(*Scenario)
		wantReason string
	}{
		{name: "wrong App ID", cohort: CohortAppAll, mutate: func(s *Scenario) { s.Credential.App.AppID += 10 }},
		{name: "wrong installation ID", cohort: CohortAppAll, mutate: func(s *Scenario) { s.Credential.App.InstallationID += 10 }},
		{name: "wrong installation organization", cohort: CohortAppAll, mutate: func(s *Scenario) { s.Credential.App.AccountID++ }},
		{name: "suspended installation", cohort: CohortAppAll, mutate: func(s *Scenario) { s.Credential.App.Suspended = boolPointer(true) }},
		{name: "missing Members write", cohort: CohortAppAll, mutate: func(s *Scenario) { s.Credential.App.Permissions["members"] = "read" }},
		{name: "excess App permission", cohort: CohortAppAll, mutate: func(s *Scenario) { s.Credential.App.Permissions["contents"] = "write" }},
		{name: "wrong selected installation", cohort: CohortAppSelected, mutate: func(s *Scenario) { s.Credential.App.RepositoryIDs = []int64{408000402} }},
		{name: "selected installation has no excluded repo", cohort: CohortAppSelected, mutate: func(s *Scenario) { s.Credential.App.ExcludedRepositoryIDs = nil }},
		{name: "selected installation includes excluded repo", cohort: CohortAppSelected, mutate: func(s *Scenario) { s.Credential.App.ExcludedRepositoryIDs = []int64{408000401} }},
		{name: "expired IAT", cohort: CohortAppAll, mutate: func(s *Scenario) { s.Credential.App.ExpiresAt = testTime().Add(-time.Second) }},
		{name: "IAT does not cover authorization window", cohort: CohortAppAll, mutate: func(s *Scenario) { s.Credential.App.ExpiresAt = testTime().Add(20 * time.Minute) }},
		{name: "IAT expiry exceeds maximum lifetime", cohort: CohortAppAll, mutate: func(s *Scenario) { s.Credential.App.ExpiresAt = testTime().Add(time.Hour + time.Nanosecond) }},
		{name: "IAT lacks safety runway", cohort: CohortAppAll, mutate: func(s *Scenario) {
			s.Credential.App.ExpiresAt = s.Targets[0].Authorization.WindowEnd.Add(30 * time.Second)
		}},
		{name: "IAT expires before reset window", cohort: CohortAppAll, mutate: func(s *Scenario) {
			s.Targets[0].ResetAuthorization.WindowEnd = s.Targets[0].Authorization.WindowEnd.Add(30 * time.Second)
			s.Credential.App.ExpiresAt = s.Targets[0].Authorization.WindowEnd.Add(time.Minute)
		}},
		{name: "IAT reference changed before execution", cohort: CohortAppAll, mutate: func(s *Scenario) { s.Credential.App.ExecutionTokenRef = "synthetic-replacement-token" }},
		{name: "PAT actor mismatch", cohort: CohortClassicPAT, mutate: func(s *Scenario) {
			s.Credential.PAT.ActorID++
			for i := range s.Members {
				if s.Members[i].UserID == s.Credential.PAT.ActorID-1 {
					s.Members[i].UserID = s.Credential.PAT.ActorID
				}
			}
		}},
		{name: "PAT lacks safety runway", cohort: CohortClassicPAT, mutate: func(s *Scenario) {
			s.Credential.PAT.ExpiresAt = s.Targets[0].Authorization.WindowEnd.Add(30 * time.Second)
		}},
		{name: "PAT expiry missing", cohort: CohortClassicPAT, mutate: func(s *Scenario) { s.Credential.PAT.ExpiresAt = time.Time{} }, wantReason: "pat_expiry_missing"},
		{name: "PAT expires before reset window", cohort: CohortClassicPAT, mutate: func(s *Scenario) {
			s.Targets[0].ResetAuthorization.WindowEnd = s.Targets[0].Authorization.WindowEnd.Add(30 * time.Second)
			s.Credential.PAT.ExpiresAt = s.Targets[0].Authorization.WindowEnd.Add(time.Minute)
		}},
		{name: "PAT scope missing", cohort: CohortClassicPAT, mutate: func(s *Scenario) { s.Credential.PAT.ScopesHeader = "read:org" }},
		{name: "PAT extra scope", cohort: CohortClassicPAT, mutate: func(s *Scenario) { s.Credential.PAT.ScopesHeader = "write:org, repo" }},
		{name: "PAT malformed scope list", cohort: CohortClassicPAT, mutate: func(s *Scenario) { s.Credential.PAT.ScopesHeader = "write:org," }},
		{name: "PAT team member lacks removal authority", cohort: CohortClassicPAT, mutate: func(s *Scenario) { s.Credential.PAT.TeamRole = "member" }},
		{name: "PAT team role for wrong team", cohort: CohortClassicPAT, mutate: func(s *Scenario) { s.Credential.PAT.TeamID++ }},
		{name: "PAT team role unverified", cohort: CohortClassicPAT, mutate: func(s *Scenario) { s.Credential.PAT.TeamRoleVerified = false }},
		{name: "PAT organization role unverified", cohort: CohortClassicPAT, mutate: func(s *Scenario) { s.Credential.PAT.OrganizationRoleVerified = false }},
		{name: "PAT token reference changed before execution", cohort: CohortClassicPAT, mutate: func(s *Scenario) { s.Credential.PAT.ExecutionTokenRef = "synthetic-replacement-token" }},
		{name: "PAT SSO required but unauthorized", cohort: CohortClassicPAT, mutate: func(s *Scenario) {
			s.Credential.PAT.SSORequired, s.Credential.PAT.SSOAuthorized = boolPointer(true), boolPointer(false)
		}},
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
			if result.Status != StatusIneligible || result.DeleteRequests != 0 || (tc.wantReason != "" && result.Reason != tc.wantReason) {
				t.Fatalf("result = %#v, want ineligible with zero DELETEs and reason %q", result, tc.wantReason)
			}
		})
	}
}

func TestAppTokenExpiryAtMaximumLifetimeIsAccepted(t *testing.T) {
	m := validManifest()
	s := scenarioByCohort(t, &m, CohortAppAll)
	s.Credential.App.ExpiresAt = m.EvaluationTime.Add(time.Hour)
	got, err := RunOffline(context.Background(), m)
	if err != nil {
		t.Fatalf("RunOffline returned error: %v", err)
	}
	result := caseResult(t, got, string(CohortAppAll))
	if result.Status != StatusSimulatedPass {
		t.Fatalf("result = %#v, want simulated pass at the one-hour expiry boundary", result)
	}
}

func TestOfflineEligibilityRejectsInvalidSelectedRepositoryIDs(t *testing.T) {
	for _, tc := range []struct {
		name     string
		selected []int64
		excluded []int64
	}{
		{name: "zero selected and pinned ID", selected: []int64{0}, excluded: []int64{408000402}},
		{name: "negative selected and pinned ID", selected: []int64{-1}, excluded: []int64{408000402}},
		{name: "duplicate selected and pinned ID", selected: []int64{408000401, 408000403, 408000401}, excluded: []int64{408000402}},
		{name: "zero excluded ID", selected: []int64{408000401}, excluded: []int64{0}},
		{name: "negative excluded ID", selected: []int64{408000401}, excluded: []int64{-1}},
		{name: "duplicate excluded ID", selected: []int64{408000401}, excluded: []int64{408000402, 408000403, 408000402}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := validManifest()
			app := scenarioByCohort(t, &manifest, CohortAppSelected).Credential.App
			app.RepositoryIDs = tc.selected
			app.PinnedRepositoryIDs = tc.selected
			app.ExcludedRepositoryIDs = tc.excluded

			report, err := RunOffline(context.Background(), manifest)
			if err != nil {
				t.Fatalf("RunOffline returned error: %v", err)
			}
			result := caseResult(t, report, string(CohortAppSelected))
			if result.Status != StatusIneligible || result.DeleteRequests != 0 || result.RestoreRequests != 0 {
				t.Fatalf("result = %#v, want ineligible with zero simulated mutations", result)
			}
		})
	}
}

func TestVerifiedOrganizationOwnerIsAnEligiblePATActor(t *testing.T) {
	for _, tc := range []struct {
		name       string
		mutate     func(*Scenario)
		wantStatus CaseStatus
	}{
		{name: "verified team role", wantStatus: StatusSimulatedPass},
		{name: "unknown verified team role", mutate: func(s *Scenario) {
			s.Credential.PAT.TeamRole = "unknown"
			s.Members[2].TeamRole = "unknown"
		}, wantStatus: StatusUnresolved},
		{name: "no team role or listed actor", mutate: func(s *Scenario) {
			s.Credential.PAT.TeamRoleVerified = false
			s.Credential.PAT.TeamID = 0
			s.Credential.PAT.TeamRole = ""
			s.Members = s.Members[:2]
		}, wantStatus: StatusSimulatedPass},
		{name: "verified team role for a different team", mutate: func(s *Scenario) {
			s.Credential.PAT.TeamID++
		}, wantStatus: StatusIneligible},
		{name: "suspended organization membership", mutate: func(s *Scenario) {
			s.Members[2].OrganizationState = "suspended"
		}, wantStatus: StatusIneligible},
		{name: "pending organization membership", mutate: func(s *Scenario) {
			s.Members[2].OrganizationState = "pending"
		}, wantStatus: StatusIneligible},
		{name: "unknown organization membership state", mutate: func(s *Scenario) {
			s.Members[2].OrganizationState = "unknown"
		}, wantStatus: StatusUnresolved},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := validManifest()
			scenario := scenarioByCohort(t, &manifest, CohortClassicPAT)
			pat := scenario.Credential.PAT
			pat.OrganizationRole = "owner"
			pat.TeamRole = "member"
			scenario.Members[2].OrganizationRole = "owner"
			scenario.Members[2].TeamRole = "member"
			if tc.mutate != nil {
				tc.mutate(scenario)
			}
			report, err := RunOffline(context.Background(), manifest)
			if err != nil {
				t.Fatalf("RunOffline returned error: %v", err)
			}
			result := caseResult(t, report, string(CohortClassicPAT))
			if result.Status != tc.wantStatus {
				t.Fatalf("verified owner PAT result = %#v, want %q", result, tc.wantStatus)
			}
			if tc.wantStatus == StatusSimulatedPass {
				if !result.Restored {
					t.Fatalf("verified owner PAT result = %#v, want restored target", result)
				}
			} else if result.DeleteRequests != 0 || result.RestoreRequests != 0 {
				t.Fatalf("verified owner PAT result = %#v, want zero simulated mutations", result)
			}
		})
	}
}

func TestPATMaintainerMembershipConflictsPreserveAppCohortResults(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*Scenario)
	}{
		{name: "missing from complete member list", mutate: func(s *Scenario) { s.Members = s.Members[:2] }},
		{name: "listed with wrong role", mutate: func(s *Scenario) { s.Members[2].TeamRole = "member" }},
		{name: "listed with inactive team membership", mutate: func(s *Scenario) { s.Members[2].TeamState = "pending" }},
		{name: "unknown verified team role", mutate: func(s *Scenario) {
			s.Credential.PAT.TeamRole = "unknown"
			s.Members[2].TeamRole = "unknown"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := validManifest()
			tc.mutate(scenarioByCohort(t, &manifest, CohortClassicPAT))
			data, err := json.Marshal(manifest)
			if err != nil {
				t.Fatal(err)
			}
			manifest, err = DecodeManifest(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("DecodeManifest returned error: %v", err)
			}
			report, err := RunOffline(context.Background(), manifest)
			if err != nil {
				t.Fatalf("RunOffline returned error: %v", err)
			}
			result := caseResult(t, report, string(CohortClassicPAT))
			if result.Status != StatusUnresolved || result.DeleteRequests != 0 || result.RestoreRequests != 0 {
				t.Fatalf("PAT maintainer result = %#v, want unresolved with zero simulated mutations", result)
			}
			for _, cohort := range []CredentialCohort{CohortAppAll, CohortAppSelected} {
				if app := caseResult(t, report, string(cohort)); app.Status != StatusSimulatedPass {
					t.Errorf("App result = %#v, want independent simulated pass", app)
				}
			}
		})
	}
}

func TestVerifiedPATActorRoleConflictsAreUnresolvedBeforeMutations(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*Scenario)
	}{
		{name: "organization role", mutate: func(s *Scenario) {
			s.Credential.PAT.OrganizationRole = "owner"
		}},
		{name: "verified team role", mutate: func(s *Scenario) {
			s.Credential.PAT.OrganizationRole = "owner"
			s.Credential.PAT.TeamRole = "member"
			s.Credential.PAT.TeamRoleVerified = true
			for i := range s.Members {
				if s.Members[i].UserID == s.Credential.PAT.ActorID {
					s.Members[i].OrganizationRole = "owner"
				}
			}
		}},
		{name: "verified team role without listed actor", mutate: func(s *Scenario) {
			s.Credential.PAT.OrganizationRole = "owner"
			s.Credential.PAT.TeamRole = "member"
			s.Credential.PAT.TeamRoleVerified = true
			for i := range s.Members {
				if s.Members[i].UserID == s.Credential.PAT.ActorID {
					s.Members = append(s.Members[:i], s.Members[i+1:]...)
					break
				}
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := validManifest()
			scenario := scenarioByCohort(t, &manifest, CohortClassicPAT)
			tc.mutate(scenario)
			report, err := RunOffline(context.Background(), manifest)
			if err != nil {
				t.Fatalf("RunOffline returned error: %v", err)
			}
			result := caseResult(t, report, string(CohortClassicPAT))
			if result.Status != StatusUnresolved || result.DeleteRequests != 0 || result.RestoreRequests != 0 {
				t.Fatalf("result = %#v, want unresolved with zero simulated DELETE/restore requests", result)
			}
		})
	}
}

func TestVerifiedOrganizationOwnerPATActorCannotBeTarget(t *testing.T) {
	manifest := validManifest()
	scenario := scenarioByCohort(t, &manifest, CohortClassicPAT)
	pat := scenario.Credential.PAT
	pat.OrganizationRole = "owner"
	pat.TeamRole = "member"
	pat.ActorID = scenario.Targets[0].Identity.ID
	pat.PinnedActorID = pat.ActorID
	scenario.Targets[0].Authorization.PATActorID = pat.ActorID
	scenario.Targets[0].ResetAuthorization.PATActorID = pat.ActorID

	if _, err := RunOffline(context.Background(), manifest); err == nil {
		t.Fatal("RunOffline returned nil error, want owner PAT target-overlap validation error")
	}
}

func TestOfflineEligibilityRequiresCompleteDirectOrdinaryMembershipAndStandaloneTeam(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*Scenario)
	}{
		{name: "unknown origin", mutate: func(s *Scenario) { targetMembership(s).Inherited = nil }},
		{name: "inherited origin", mutate: func(s *Scenario) {
			targetMembership(s).Inherited = boolPointer(true)
			s.Targets[0].TargetedMembership.Inherited = boolPointer(true)
			s.Targets[0].Revalidation.Membership.Inherited = boolPointer(true)
		}},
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
		{name: "restricted caller visibility", mutate: func(s *Scenario) { s.RestrictedVisibility = boolPointer(true) }},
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

func TestTeamPrivacyEligibilityFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		privacy    string
		wantStatus CaseStatus
		wantReason string
	}{
		{privacy: "closed", wantStatus: StatusSimulatedPass},
		{privacy: "secret", wantStatus: StatusIneligible, wantReason: "secret_team"},
		{privacy: "open", wantStatus: StatusUnresolved, wantReason: "team_privacy_unknown"},
		{privacy: "mystery", wantStatus: StatusUnresolved, wantReason: "team_privacy_unknown"},
	} {
		t.Run(tc.privacy, func(t *testing.T) {
			manifest := validManifest()
			manifest.Cases[0].Team.Privacy = tc.privacy
			report, err := RunOffline(context.Background(), manifest)
			if err != nil {
				t.Fatalf("RunOffline returned error: %v", err)
			}
			result := caseResult(t, report, string(CohortAppAll))
			if result.Status != tc.wantStatus || result.Reason != tc.wantReason {
				t.Fatalf("result = %#v, want status %q and reason %q", result, tc.wantStatus, tc.wantReason)
			}
			if tc.privacy != "closed" && (result.DeleteRequests != 0 || result.RestoreRequests != 0 || result.Status == StatusSimulatedPass) {
				t.Fatalf("unsupported/ineligible privacy produced simulated pass or mutation: %#v", result)
			}
		})
	}
}

func TestUnknownMembershipStateAndOrganizationRoleAreUnresolved(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*MembershipEvidence)
	}{
		{"missing organization state", func(m *MembershipEvidence) { m.OrganizationState = "" }},
		{"unknown organization state", func(m *MembershipEvidence) { m.OrganizationState = "mystery" }},
		{"missing team state", func(m *MembershipEvidence) { m.TeamState = "" }},
		{"unknown team state", func(m *MembershipEvidence) { m.TeamState = "mystery" }},
		{"missing organization role", func(m *MembershipEvidence) { m.OrganizationRole = "" }},
		{"unknown organization role", func(m *MembershipEvidence) { m.OrganizationRole = "maintainer" }},
		{"missing team role", func(m *MembershipEvidence) { m.TeamRole = "" }},
		{"unknown team role", func(m *MembershipEvidence) { m.TeamRole = "admin" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := validManifest()
			s := &manifest.Cases[0]
			tc.mutate(&s.Members[0])
			s.Targets[0].TargetedMembership = &s.Members[0]
			s.Targets[0].Revalidation.Membership = s.Members[0]
			got, err := RunOffline(context.Background(), manifest)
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

func TestKnownDisqualifyingMembershipEvidenceRemainsIneligible(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*MembershipEvidence)
	}{
		{"suspended organization member", func(m *MembershipEvidence) { m.OrganizationState = "suspended" }},
		{"pending team member", func(m *MembershipEvidence) { m.TeamState = "pending" }},
		{"organization owner", func(m *MembershipEvidence) { m.OrganizationRole = "owner" }},
		{"team maintainer", func(m *MembershipEvidence) { m.TeamRole = "maintainer" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := validManifest()
			s := &manifest.Cases[0]
			tc.mutate(&s.Members[0])
			s.Targets[0].TargetedMembership = &s.Members[0]
			s.Targets[0].Revalidation.Membership = s.Members[0]
			got, err := RunOffline(context.Background(), manifest)
			if err != nil {
				t.Fatalf("RunOffline returned error: %v", err)
			}
			result := caseResult(t, got, string(CohortAppAll))
			if result.Status != StatusIneligible || result.Reason != "target_not_active_ordinary_member" || result.DeleteRequests != 0 {
				t.Fatalf("result = %#v, want ineligible target_not_active_ordinary_member with zero DELETEs", result)
			}
		})
	}
}

func TestInheritedMembershipIsConsistentAndIneligible(t *testing.T) {
	manifest := validManifest()
	s := &manifest.Cases[0]
	s.Members[0].Inherited = boolPointer(true)
	s.Targets[0].TargetedMembership.Inherited = boolPointer(true)
	s.Targets[0].Revalidation.Membership.Inherited = boolPointer(true)
	got, err := RunOffline(context.Background(), manifest)
	if err != nil {
		t.Fatalf("RunOffline returned error: %v", err)
	}
	result := caseResult(t, got, string(CohortAppAll))
	if result.Status != StatusIneligible || result.Reason != "membership_is_inherited" || result.DeleteRequests != 0 {
		t.Fatalf("result = %#v, want ineligible membership_is_inherited with zero DELETEs", result)
	}
}

func TestVerifiedAbsenceRequiresCompleteConsistentReads(t *testing.T) {
	m := validManifest()
	s := &m.Cases[0]
	s.Members = s.Members[1:]
	s.Targets[0].TargetedStatus = http.StatusNotFound
	s.Targets[0].TargetedMembership = nil
	stale, err := RunOffline(context.Background(), m)
	if err != nil {
		t.Fatalf("RunOffline returned error: %v", err)
	}
	if result := caseResult(t, stale, string(CohortAppAll)); result.Status != StatusUnresolved || result.DeleteRequests != 0 || result.RestoreRequests != 0 {
		t.Errorf("contradicted absence result = %#v, want unresolved and no writes", result)
	}

	s.Targets[0].Revalidation = nil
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
	empty.Cases[0].Members = []MembershipEvidence{}
	empty.Cases[0].Targets[0].TargetedStatus = http.StatusNotFound
	empty.Cases[0].Targets[0].TargetedMembership = nil
	empty.Cases[0].Targets[0].Revalidation = nil
	got, err = RunOffline(context.Background(), empty)
	if err != nil {
		t.Fatalf("RunOffline returned error for complete empty listing: %v", err)
	}
	result = caseResult(t, got, string(CohortAppAll))
	if result.Status != StatusSatisfiedAbsent || result.DeleteRequests != 0 {
		t.Fatalf("empty complete absence result = %#v, want satisfied absence and no DELETE", result)
	}
}

func TestVerifiedAbsenceRejectsDuplicateTargetLogins(t *testing.T) {
	manifest := validManifest()
	scenario := &manifest.Cases[0]
	scenario.Members = []MembershipEvidence{}
	first := &scenario.Targets[0]
	first.TargetedStatus = http.StatusNotFound
	first.TargetedMembership = nil
	first.Revalidation = nil
	second := *first
	second.Identity = TargetIdentity{ID: 408000251, Login: strings.ToUpper(first.Identity.Login)}
	second.Authorization = rebindAuthorization(second.Authorization, second.Identity, "remove", "offline-approval-remove-two")
	second.ResetAuthorization = rebindAuthorization(second.ResetAuthorization, second.Identity, "restore", "offline-approval-restore-two")
	scenario.Targets = append(scenario.Targets, second)

	if _, err := RunOffline(context.Background(), manifest); err == nil || !strings.Contains(err.Error(), "repeats target login") {
		t.Fatalf("RunOffline error = %v, want duplicate target login", err)
	}
}

func TestTargetedMembershipReadErrorsDoNotEstablishEligibilityOrAbsence(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		nil    bool
	}{
		{name: "forbidden", status: http.StatusForbidden},
		{name: "generic not found conflicts with complete list", status: http.StatusNotFound},
		{name: "redirect", status: http.StatusFound},
		{name: "unprocessable", status: http.StatusUnprocessableEntity},
		{name: "rate limited", status: http.StatusTooManyRequests},
		{name: "malformed successful response", status: http.StatusOK, nil: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := validManifest()
			target := &manifest.Cases[0].Targets[0]
			target.TargetedStatus = tc.status
			if tc.nil {
				target.TargetedMembership = nil
			}
			report, err := RunOffline(context.Background(), manifest)
			if err != nil {
				t.Fatalf("RunOffline returned error: %v", err)
			}
			result := caseResult(t, report, string(CohortAppAll))
			if result.Status != StatusUnresolved || result.DeleteRequests != 0 {
				t.Fatalf("result = %#v, want unresolved with zero DELETEs", result)
			}
		})
	}
}

func TestPreflightRejectsAdditionalIncompleteControl(t *testing.T) {
	manifest := validManifest()
	scenario := &manifest.Cases[0]
	scenario.Members = append(scenario.Members, MembershipEvidence{
		UserID: 408000250,
		Login:  "offline-incomplete-control",
	})
	report, err := RunOffline(context.Background(), manifest)
	if err != nil {
		t.Fatal(err)
	}
	result := caseResult(t, report, string(CohortAppAll))
	if result.Status != StatusUnresolved || result.ControlsUnchanged || result.DeleteRequests != 0 || result.RestoreRequests != 0 {
		t.Fatalf("result = %#v, want unresolved control and zero writes", result)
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

	for _, tc := range []struct {
		name   string
		mutate func(*MembershipEvidence)
	}{
		{name: "identity-only control", mutate: func(control *MembershipEvidence) {
			*control = MembershipEvidence{UserID: control.UserID, Login: control.Login}
		}},
		{name: "inactive control organization membership", mutate: func(control *MembershipEvidence) { control.OrganizationState = "suspended" }},
		{name: "inactive control team membership", mutate: func(control *MembershipEvidence) { control.TeamState = "pending" }},
		{name: "unknown control organization role", mutate: func(control *MembershipEvidence) { control.OrganizationRole = "unknown" }},
		{name: "unknown control team role", mutate: func(control *MembershipEvidence) { control.TeamRole = "unknown" }},
		{name: "unknown control membership origin", mutate: func(control *MembershipEvidence) { control.Inherited = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := validManifest()
			tc.mutate(&manifest.Cases[0].Members[1])
			report, err := RunOffline(context.Background(), manifest)
			if err != nil {
				t.Fatal(err)
			}
			result := caseResult(t, report, string(CohortAppAll))
			if result.Status != StatusUnresolved || result.ControlsUnchanged || result.DeleteRequests != 0 || result.RestoreRequests != 0 {
				t.Fatalf("result = %#v, want unresolved control and zero writes", result)
			}
		})
	}

	t.Run("member control changes during removal", func(t *testing.T) {
		manifest := validManifest()
		manifest.Cases[0].Members[1].TeamRole = "member"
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

	t.Run("control change stops later removals", func(t *testing.T) {
		manifest := validManifest()
		scenario := &manifest.Cases[0]
		addTwoExtraTargets(t, scenario)
		scenario.fault = faultControlChanged

		report, err := RunOffline(context.Background(), manifest)
		if err != nil {
			t.Fatalf("RunOffline returned error: %v", err)
		}
		result := caseResult(t, report, string(CohortAppAll))
		if result.Status != StatusUncertain || result.Reason != "control_state_changed" || result.DeleteRequests != 1 || result.RestoreRequests != 0 || result.ControlsUnchanged {
			t.Fatalf("result = %#v, want control change after exactly one DELETE", result)
		}
		if result.Targets[0].Status != TargetUncertain || result.Targets[1].Status != TargetUnattempted || result.Targets[2].Status != TargetUnattempted {
			t.Fatalf("target outcomes = %#v, want first uncertain and later targets unattempted", result.Targets)
		}
	})
}

func TestDeleteCompletionRequiresVerifiedPostconditions(t *testing.T) {
	for _, tc := range []struct {
		name        string
		fault       fault
		wantReason  string
		wantStatus  []TargetStatus
		wantDeletes int
	}{
		{name: "control changed after delete", fault: faultControlChanged, wantReason: "control_state_changed", wantStatus: []TargetStatus{TargetUncertain}, wantDeletes: 1},
		{name: "success without removal", fault: faultDeleteSuccessNoCommit, wantReason: "post_removal_state_unverified", wantStatus: []TargetStatus{TargetUncertain}, wantDeletes: 1},
		{name: "later mutation invalidates earlier outcome", fault: faultControlSecondDelete, wantReason: "control_state_changed", wantStatus: []TargetStatus{TargetUncertain, TargetUncertain, TargetUnattempted}, wantDeletes: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := validManifest()
			scenario := scenarioByCohort(t, &manifest, CohortAppAll)
			if len(tc.wantStatus) > 1 {
				addTwoExtraTargets(t, scenario)
			}
			scenario.fault = tc.fault

			report, err := RunOffline(context.Background(), manifest)
			if err != nil {
				t.Fatalf("RunOffline returned error: %v", err)
			}
			result := caseResult(t, report, string(CohortAppAll))
			if result.Status != StatusUncertain || result.Reason != tc.wantReason || result.DeleteRequests != tc.wantDeletes || result.RestoreRequests != 0 || result.TargetRemoved {
				t.Fatalf("result = %#v, want uncertain %q after %d DELETE(s), with no reset", result, tc.wantReason, tc.wantDeletes)
			}
			for i, want := range tc.wantStatus {
				if got := result.Targets[i].Status; got != want {
					t.Errorf("target %d removal status = %q, want %q", i, got, want)
				}
			}
		})
	}
}

func TestResetFailuresAreReportedWithoutRetry(t *testing.T) {
	for _, tc := range []struct {
		name       string
		fault      fault
		wantStatus CaseStatus
		wantReason string
		wantReset  TargetStatus
	}{
		{name: "403", fault: faultRestoreHTTP403, wantStatus: StatusFailed, wantReason: "restore_offline_http_403", wantReset: TargetFailed},
		{name: "timeout before commit", fault: faultRestoreTimeoutBefore, wantStatus: StatusUncertain, wantReason: "restore_outcome_uncertain", wantReset: TargetUncertain},
		{name: "timeout after commit", fault: faultRestoreTimeoutAfter, wantStatus: StatusUncertain, wantReason: "restore_outcome_uncertain", wantReset: TargetUncertain},
		{name: "member control changes during reset", fault: faultControlChangedOnReset, wantStatus: StatusUncertain, wantReason: "control_state_changed", wantReset: TargetCompleted},
		{name: "success response without restored state", fault: faultRestoreSuccessNoCommit, wantStatus: StatusUncertain, wantReason: "restore_state_unverified", wantReset: TargetUncertain},
		{name: "login reassigned before reset", fault: faultLoginReassigned, wantStatus: StatusUncertain, wantReason: "restore_identity_unverified", wantReset: TargetUncertain},
		{name: "identity returns wrong numeric ID", fault: faultIdentityWrongID, wantStatus: StatusUncertain, wantReason: "restore_identity_unverified", wantReset: TargetUncertain},
		{name: "successful response has wrong membership state", fault: faultRestoreWrongMembership, wantStatus: StatusUncertain, wantReason: "restore_state_unverified", wantReset: TargetUncertain},
		{name: "control changes and target stays absent", fault: faultControlChangedNoCommit, wantStatus: StatusUncertain, wantReason: "control_state_changed", wantReset: TargetUncertain},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := validManifest()
			manifest.Cases[0].fault = tc.fault
			if tc.fault == faultControlChangedOnReset {
				manifest.Cases[0].Members[1].TeamRole = "member"
			}
			report, err := RunOffline(context.Background(), manifest)
			if err != nil {
				t.Fatalf("RunOffline returned error: %v", err)
			}
			result := caseResult(t, report, string(CohortAppAll))
			wantRestoreRequests := 1
			if tc.fault == faultLoginReassigned || tc.fault == faultIdentityWrongID {
				wantRestoreRequests = 0
			}
			if result.Status != tc.wantStatus || result.Reason != tc.wantReason || result.DeleteRequests != 1 || result.RestoreRequests != wantRestoreRequests {
				t.Fatalf("result = %#v, want reset status %q reason %q and exactly one reset request", result, tc.wantStatus, tc.wantReason)
			}
			if result.Targets[0].ResetStatus != tc.wantReset {
				t.Fatalf("reset target status = %q, want %q", result.Targets[0].ResetStatus, tc.wantReset)
			}
		})
	}
}

func TestPartialResetReportsCompletedFailedAndUnattemptedTargets(t *testing.T) {
	for _, tc := range []struct {
		name      string
		fault     fault
		wantReset []TargetStatus
	}{
		{name: "first restore completed", fault: faultRestore403Second, wantReset: []TargetStatus{TargetCompleted, TargetFailed, TargetUnattempted}},
		{name: "earlier restored membership changed before later failure", fault: faultRestorePriorChanged, wantReset: []TargetStatus{TargetUncertain, TargetFailed, TargetUnattempted}},
		{name: "first success did not restore state", fault: faultRestoreNoCommitThen403, wantReset: []TargetStatus{TargetUncertain, TargetUnattempted, TargetUnattempted}},
		{name: "first success restored wrong membership state", fault: faultRestoreWrongMembership, wantReset: []TargetStatus{TargetUncertain, TargetUnattempted, TargetUnattempted}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := validManifest()
			scenario := &manifest.Cases[0]
			addTwoExtraTargets(t, scenario)
			scenario.fault = tc.fault

			report, err := RunOffline(context.Background(), manifest)
			if err != nil {
				t.Fatalf("RunOffline returned error: %v", err)
			}
			result := caseResult(t, report, string(CohortAppAll))
			wantRestoreRequests := 2
			wantStatus := StatusFailed
			if tc.fault == faultRestoreNoCommitThen403 || tc.fault == faultRestoreWrongMembership {
				wantRestoreRequests = 1
				wantStatus = StatusUncertain
			}
			if result.Status != wantStatus || result.DeleteRequests != 3 || result.RestoreRequests != wantRestoreRequests || result.Restored {
				t.Fatalf("partial reset result = %#v, want stop after %d reset request(s)", result, wantRestoreRequests)
			}
			for i, status := range tc.wantReset {
				if result.Targets[i].ResetStatus != status {
					t.Errorf("target %d reset status = %q, want %q", i, result.Targets[i].ResetStatus, status)
				}
			}
		})
	}
}

func TestRestoreStopsOnMalformedJSON(t *testing.T) {
	for _, tc := range []struct {
		name        string
		method      string
		firstField  string
		suffix      string
		wantReason  string
		wantMethods []string
	}{
		{"identity with garbage", http.MethodGet, "", " malformed", "restore_identity_unverified", []string{http.MethodGet}},
		{"identity with another value", http.MethodGet, "", " {}", "restore_identity_unverified", []string{http.MethodGet}},
		{"identity with repeated ID", http.MethodGet, `"id":0,`, "", "restore_identity_unverified", []string{http.MethodGet}},
		{"identity with repeated login", http.MethodGet, `"Login":"offline-unexpected",`, "", "restore_identity_unverified", []string{http.MethodGet}},
		{"restore with garbage", http.MethodPut, "", " malformed", "restore_state_unverified", []string{http.MethodGet, http.MethodPut}},
		{"restore with another value", http.MethodPut, "", " {}", "restore_state_unverified", []string{http.MethodGet, http.MethodPut}},
		{"restore with repeated state", http.MethodPut, `"state":"pending",`, "", "restore_state_unverified", []string{http.MethodGet, http.MethodPut}},
		{"restore with repeated role", http.MethodPut, `"Role":"maintainer",`, "", "restore_state_unverified", []string{http.MethodGet, http.MethodPut}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scenario := validManifest().Cases[0]
			addTwoExtraTargets(t, &scenario)
			transport := newOfflineTransport(scenario)
			for _, target := range scenario.Targets {
				transport.targetPresent[target.Identity.ID] = false
			}
			client, err := newOfflineHTTPClient(roundTripperFunc(func(req *http.Request) (*http.Response, error) {
				response, err := transport.RoundTrip(req)
				if err == nil && req.Method == tc.method {
					data, readErr := io.ReadAll(response.Body)
					_ = response.Body.Close()
					if readErr != nil {
						return nil, readErr
					}
					body := strings.Replace(string(data), "{", "{"+tc.firstField, 1)
					response.Body = io.NopCloser(strings.NewReader(body + tc.suffix))
				}
				return response, err
			}))
			if err != nil {
				t.Fatal(err)
			}
			result := CaseResult{Targets: make([]TargetResult, len(scenario.Targets))}
			ok := executeRestores(context.Background(), client, scenario, scenario.Targets, []int{0, 1, 2}, transport, &result)
			if ok || result.Status != StatusUncertain || result.Reason != tc.wantReason || result.Restored {
				t.Errorf("restore result = %#v, want uncertain with reason %q", result, tc.wantReason)
			}
			var methods []string
			for _, request := range transport.requests {
				methods = append(methods, request.Method)
			}
			if !slices.Equal(methods, tc.wantMethods) || result.RestoreRequests != len(tc.wantMethods)-1 {
				t.Errorf("request methods = %v, reported PUTs = %d, want %v", methods, result.RestoreRequests, tc.wantMethods)
			}
			for i, want := range []TargetStatus{TargetUncertain, TargetUnattempted, TargetUnattempted} {
				if got := result.Targets[i].ResetStatus; got != want {
					t.Errorf("target %d reset status = %q, want %q", i, got, want)
				}
			}
		})
	}
}

func TestEachRestoreHasFreshIdentityReadImmediatelyBeforePut(t *testing.T) {
	scenario := validManifest().Cases[0]
	addTwoExtraTargets(t, &scenario)
	transport := newOfflineTransport(scenario)
	targets := append([]TargetCase(nil), scenario.Targets...)
	sort.Slice(targets, func(i, j int) bool { return targets[i].Identity.ID < targets[j].Identity.ID })
	for _, target := range targets {
		transport.targetPresent[target.Identity.ID] = false
	}
	client, err := newOfflineHTTPClient(transport)
	if err != nil {
		t.Fatal(err)
	}
	result := CaseResult{Targets: make([]TargetResult, len(targets))}
	removed := []int{0, 1, 2}
	if !executeRestores(context.Background(), client, scenario, targets, removed, transport, &result) {
		t.Fatalf("executeRestores failed: %#v", result)
	}
	if len(transport.requests) != 6 {
		t.Fatalf("request sequence = %#v, want three GET/PUT pairs", transport.requests)
	}
	for i := 0; i < len(transport.requests); i += 2 {
		identity, restore := transport.requests[i], transport.requests[i+1]
		if identity.Method != http.MethodGet || !strings.HasPrefix(identity.Path, "/users/") || restore.Method != http.MethodPut {
			t.Fatalf("request pair %d = %#v, %#v; want identity GET immediately before restore PUT", i/2, identity, restore)
		}
		wantLogin := targets[i/2].Identity.Login
		if identity.Path != "/users/"+wantLogin || restore.Path != membershipPath(scenario.Organization.ID, scenario.Team.ID, wantLogin) {
			t.Fatalf("request paths = %q then %q, want fresh identity check and restore for %q", identity.Path, restore.Path, wantLogin)
		}
	}
}

func addTwoExtraTargets(t *testing.T, scenario *Scenario) {
	t.Helper()
	second := scenario.Targets[0]
	second.Identity = TargetIdentity{ID: 408000251, Login: "offline-member-two"}
	second.Authorization = rebindAuthorization(second.Authorization, second.Identity, "remove", "offline-approval-remove-two")
	second.ResetAuthorization = rebindAuthorization(second.ResetAuthorization, second.Identity, "restore", "offline-approval-restore-two")
	second.TargetedMembership = &MembershipEvidence{
		UserID: second.Identity.ID, Login: second.Identity.Login,
		OrganizationState: "active", OrganizationRole: "member", TeamState: "active", TeamRole: "member", Inherited: boolPointer(false),
	}
	second.Revalidation = &RevalidationEvidence{
		OrganizationID: scenario.Organization.ID, TeamID: scenario.Team.ID,
		ParentID: observedParentID{id: scenario.Team.ParentID, present: true}, Children: append([]int64{}, scenario.Team.Children...),
		ChildrenComplete: scenario.Team.ChildrenComplete, Membership: *second.TargetedMembership,
	}
	scenario.Targets = append(scenario.Targets, second)
	scenario.Members = append(scenario.Members, *second.TargetedMembership)
	third := second
	third.Identity = TargetIdentity{ID: 408000252, Login: "offline-member-three"}
	third.Authorization = rebindAuthorization(third.Authorization, third.Identity, "remove", "offline-approval-remove-three")
	third.ResetAuthorization = rebindAuthorization(third.ResetAuthorization, third.Identity, "restore", "offline-approval-restore-three")
	third.TargetedMembership = &MembershipEvidence{
		UserID: third.Identity.ID, Login: third.Identity.Login,
		OrganizationState: "active", OrganizationRole: "member", TeamState: "active", TeamRole: "member", Inherited: boolPointer(false),
	}
	third.Revalidation = &RevalidationEvidence{
		OrganizationID: scenario.Organization.ID, TeamID: scenario.Team.ID,
		ParentID: observedParentID{id: scenario.Team.ParentID, present: true}, Children: append([]int64{}, scenario.Team.Children...),
		ChildrenComplete: scenario.Team.ChildrenComplete, Membership: *third.TargetedMembership,
	}
	scenario.Targets = append(scenario.Targets, third)
	scenario.Members = append(scenario.Members, *third.TargetedMembership)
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
	var timeoutReport *Report
	for _, tc := range []struct {
		name              string
		fault             fault
		wantStatus        CaseStatus
		wantTargetRemoved bool
	}{
		{name: "403", fault: faultHTTP403, wantStatus: StatusFailed},
		{name: "generic 404", fault: faultHTTP404, wantStatus: StatusUncertain},
		{name: "redirect", fault: faultRedirect, wantStatus: StatusFailed},
		{name: "422", fault: faultHTTP422, wantStatus: StatusFailed},
		{name: "429", fault: faultHTTP429, wantStatus: StatusFailed},
		{name: "SSO", fault: faultSSO, wantStatus: StatusFailed},
		{name: "unexpected success status", fault: faultUnexpectedDeleteStatus, wantStatus: StatusUncertain},
		{name: "timeout before commit", fault: faultTimeoutBeforeCommit, wantStatus: StatusUncertain, wantTargetRemoved: false},
		{name: "timeout after commit", fault: faultTimeoutAfterCommit, wantStatus: StatusUncertain, wantTargetRemoved: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := validManifest()
			m.Cases[0].fault = tc.fault
			got, err := RunOffline(context.Background(), m)
			if err != nil {
				t.Fatalf("RunOffline returned error: %v", err)
			}
			result := caseResult(t, got, string(CohortAppAll))
			if result.Status != tc.wantStatus || result.DeleteRequests != 1 || result.RestoreRequests != 0 || result.TargetRemoved != tc.wantTargetRemoved {
				t.Fatalf("result = %#v, want status %q, one DELETE, and no automatic restore", result, tc.wantStatus)
			}
			if tc.fault == faultTimeoutBeforeCommit || tc.fault == faultTimeoutAfterCommit {
				if timeoutReport == nil {
					reportCopy := got
					timeoutReport = &reportCopy
				} else if !reflect.DeepEqual(*timeoutReport, got) {
					t.Fatalf("timeout reports differ: first=%#v current=%#v", *timeoutReport, got)
				}
			}
			if tc.fault == faultHTTP403 && result.Reason != "offline_http_403" {
				t.Fatalf("403 reason = %q, want offline-scoped reason", result.Reason)
			}
		})
	}
	if timeoutReport == nil {
		t.Fatal("timeout fault cases did not run")
	}
}

func TestDeleteRevalidatesIdentityAndLaterTargetsBeforeMutation(t *testing.T) {
	for _, tc := range []struct {
		name  string
		fault fault
	}{
		{name: "login reassigned before DELETE", fault: faultDeleteLoginReassigned},
		{name: "login resolves to a different numeric user", fault: faultDeleteIdentityWrongID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := validManifest()
			manifest.Cases[0].fault = tc.fault
			report, err := RunOffline(context.Background(), manifest)
			if err != nil {
				t.Fatalf("RunOffline returned error: %v", err)
			}
			result := caseResult(t, report, string(CohortAppAll))
			if result.Status != StatusUnresolved || result.Reason != "delete_identity_unverified" || result.DeleteRequests != 0 || result.RestoreRequests != 0 {
				t.Fatalf("result = %#v, want identity failure before any mutation", result)
			}
			if result.Targets[0].Status != TargetUnattempted || result.Targets[0].ResetStatus != TargetUnattempted {
				t.Fatalf("target outcome = %#v, want removal and reset unattempted", result.Targets[0])
			}
		})
	}

	t.Run("each DELETE follows an identity read", func(t *testing.T) {
		manifest := validManifest()
		scenario := scenarioByCohort(t, &manifest, CohortAppAll)
		addTwoExtraTargets(t, scenario)
		transport := newOfflineTransport(*scenario)
		client, err := newOfflineHTTPClient(transport)
		if err != nil {
			t.Fatal(err)
		}
		targets := append([]TargetCase(nil), scenario.Targets...)
		sort.Slice(targets, func(i, j int) bool { return targets[i].Identity.ID < targets[j].Identity.ID })
		result := CaseResult{Targets: make([]TargetResult, len(targets))}
		decisions := []CaseStatus{statusEligible, statusEligible, statusEligible}
		if _, ok := executeDeletes(context.Background(), client, manifest, *scenario, targets, decisions, transport, &result); !ok {
			t.Fatalf("executeDeletes failed: %#v", result)
		}
		if len(transport.requests) != 6 {
			t.Fatalf("request sequence = %#v, want three GET/DELETE pairs", transport.requests)
		}
		for i, target := range targets {
			identity, deletion := transport.requests[2*i], transport.requests[2*i+1]
			if identity.Method != http.MethodGet || identity.Path != "/users/"+target.Identity.Login ||
				deletion.Method != http.MethodDelete || deletion.Path != membershipPath(scenario.Organization.ID, scenario.Team.ID, target.Identity.Login) {
				t.Errorf("target %d requests = %#v, %#v; want immediate identity GET before pinned DELETE", i, identity, deletion)
			}
		}
	})

	t.Run("later target changes after first DELETE", func(t *testing.T) {
		manifest := validManifest()
		scenario := scenarioByCohort(t, &manifest, CohortAppAll)
		addTwoExtraTargets(t, scenario)
		scenario.fault = faultSecondTargetChanged
		report, err := RunOffline(context.Background(), manifest)
		if err != nil {
			t.Fatalf("RunOffline returned error: %v", err)
		}
		result := caseResult(t, report, string(CohortAppAll))
		if result.Status != StatusUnresolved || result.Reason != "revalidation_membership_changed" || result.DeleteRequests != 1 || result.RestoreRequests != 0 {
			t.Fatalf("result = %#v, want second-target change after one DELETE and no reset", result)
		}
		for i, want := range []TargetStatus{TargetCompleted, TargetUnattempted, TargetUnattempted} {
			if result.Targets[i].Status != want || result.Targets[i].ResetStatus != TargetUnattempted {
				t.Errorf("target %d = %#v, want removal %q and unattempted reset", i, result.Targets[i], want)
			}
		}
	})
}

func TestPreflightValidatesWholeBatchBeforeFirstMutationAndStopsAtFirstUncertainWrite(t *testing.T) {
	m := validManifest()
	s := &m.Cases[0]
	addTwoExtraTargets(t, s)

	s.Targets[1].TargetedMembership.TeamRole = "maintainer"
	got, err := RunOffline(context.Background(), m)
	if err != nil {
		t.Fatalf("RunOffline returned error: %v", err)
	}
	result := caseResult(t, got, string(CohortAppAll))
	if result.Status != StatusUnresolved || result.DeleteRequests != 0 || result.RestoreRequests != 0 || len(result.Targets) != 3 {
		t.Fatalf("preflight result = %#v, want unresolved with three targets and no writes", result)
	}
	for i, target := range result.Targets {
		if target.UserID != s.Targets[i].Identity.ID || target.Status != TargetUnattempted || target.ResetStatus != TargetUnattempted {
			t.Errorf("target %d = %#v, want user %d with unattempted removal and reset", i, target, s.Targets[i].Identity.ID)
		}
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

func TestContradictedAbsencePreventsAllBatchWrites(t *testing.T) {
	manifest := validManifest()
	scenario := scenarioByCohort(t, &manifest, CohortAppAll)
	addTwoExtraTargets(t, scenario)
	last := &scenario.Targets[2]
	last.TargetedStatus = http.StatusNotFound
	last.TargetedMembership = nil
	scenario.Members = slices.DeleteFunc(scenario.Members, func(member MembershipEvidence) bool { return member.UserID == last.Identity.ID })

	report, err := RunOffline(context.Background(), manifest)
	if err != nil {
		t.Fatal(err)
	}
	result := caseResult(t, report, string(CohortAppAll))
	if result.Status != StatusUnresolved || result.DeleteRequests != 0 || result.RestoreRequests != 0 {
		t.Fatalf("result = %#v, want unresolved and zero batch writes", result)
	}
	for _, target := range result.Targets {
		if target.Status != TargetUnattempted || target.ResetStatus != TargetUnattempted {
			t.Errorf("target = %#v, want unattempted removal and restore", target)
		}
	}
	for _, cohort := range []CredentialCohort{CohortAppSelected, CohortClassicPAT} {
		if other := caseResult(t, report, string(cohort)); other.Status != StatusSimulatedPass {
			t.Errorf("other cohort = %#v, want independent simulated pass", other)
		}
	}
}

func TestDeleteFailurePreservesLaterVerifiedAbsence(t *testing.T) {
	for _, tc := range []struct {
		fault       fault
		status      CaseStatus
		firstTarget TargetStatus
	}{
		{faultHTTP403, StatusFailed, TargetFailed},
		{faultTimeoutBeforeCommit, StatusUncertain, TargetUncertain},
	} {
		t.Run(string(tc.fault), func(t *testing.T) {
			m := validManifest()
			s := &m.Cases[0]
			addTwoExtraTargets(t, s)
			last := &s.Targets[2]
			last.TargetedStatus = http.StatusNotFound
			last.TargetedMembership = nil
			last.Revalidation = nil
			s.Members = slices.DeleteFunc(s.Members, func(member MembershipEvidence) bool { return member.UserID == last.Identity.ID })
			s.fault = tc.fault
			report, err := RunOffline(context.Background(), m)
			if err != nil {
				t.Fatal(err)
			}
			result := caseResult(t, report, string(CohortAppAll))
			if result.Status != tc.status || result.DeleteRequests != 1 || result.RestoreRequests != 0 {
				t.Fatalf("case status %s, DELETEs %d, restores %d", result.Status, result.DeleteRequests, result.RestoreRequests)
			}
			for i, want := range []TargetStatus{tc.firstTarget, TargetUnattempted, TargetSatisfiedAbsent} {
				if result.Targets[i].Status != want || result.Targets[i].ResetStatus != TargetUnattempted {
					t.Errorf("target %d = %#v, want %s and unattempted reset", i, result.Targets[i], want)
				}
			}
		})
	}
}

func TestApprovalBindingRejectsStaleMismatchAndReplay(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*Scenario)
		status CaseStatus
		reason string
	}{
		{name: "wrong API host", mutate: func(s *Scenario) { s.Targets[0].Authorization.APIHost = "https://example.invalid" }},
		{name: "wrong cohort", mutate: func(s *Scenario) { s.Targets[0].Authorization.Cohort = CohortAppSelected }},
		{name: "wrong target ID", mutate: func(s *Scenario) { s.Targets[0].Authorization.UserID++ }},
		{name: "wrong operation", mutate: func(s *Scenario) { s.Targets[0].Authorization.Operation = "restore" }},
		{name: "stale window", mutate: func(s *Scenario) { s.Targets[0].Authorization.WindowEnd = testTime().Add(-time.Second) }},
		{name: "missing reset authorization", mutate: func(s *Scenario) { s.Targets[0].ResetAuthorization.ID = "" }, status: StatusUnresolved, reason: "reset_authorization_evidence_missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := validManifest()
			tc.mutate(&m.Cases[0])
			got, err := RunOffline(context.Background(), m)
			if err != nil {
				t.Fatalf("RunOffline returned error: %v", err)
			}
			result := caseResult(t, got, string(CohortAppAll))
			wantStatus := tc.status
			if wantStatus == "" {
				wantStatus = StatusIneligible
			}
			if result.Status != wantStatus || (tc.reason != "" && result.Reason != tc.reason) || result.DeleteRequests != 0 {
				t.Fatalf("result = %#v, want %s authorization outcome with zero DELETEs", result, wantStatus)
			}
		})
	}
}

func TestAuthorizationBindsExactCredentialPrincipalAndReference(t *testing.T) {
	for _, tc := range []struct {
		name       string
		cohort     CredentialCohort
		mutate     func(*Scenario)
		wantReason string
	}{
		{name: "App ID in receipt", cohort: CohortAppAll, mutate: func(s *Scenario) { s.Targets[0].Authorization.AppID++ }, wantReason: "authorization_credential_mismatch"},
		{name: "installation ID in receipt", cohort: CohortAppAll, mutate: func(s *Scenario) { s.Targets[0].Authorization.InstallationID++ }, wantReason: "authorization_credential_mismatch"},
		{name: "App token ref in receipt", cohort: CohortAppAll, mutate: func(s *Scenario) { s.Targets[0].Authorization.CredentialRef = "synthetic-other-app-token" }, wantReason: "authorization_credential_mismatch"},
		{name: "valid replacement App principal", cohort: CohortAppAll, mutate: func(s *Scenario) {
			s.Credential.App.AppID += 10
			s.Credential.App.PinnedAppID += 10
			s.Credential.App.InstallationID += 10
			s.Credential.App.PinnedInstallationID += 10
		}, wantReason: "authorization_credential_mismatch"},
		{name: "PAT actor ID in receipt", cohort: CohortClassicPAT, mutate: func(s *Scenario) { s.Targets[0].Authorization.PATActorID++ }, wantReason: "authorization_credential_mismatch"},
		{name: "PAT token ref in receipt", cohort: CohortClassicPAT, mutate: func(s *Scenario) { s.Targets[0].Authorization.CredentialRef = "synthetic-other-pat-token" }, wantReason: "authorization_credential_mismatch"},
		{name: "App reset principal in receipt", cohort: CohortAppAll, mutate: func(s *Scenario) { s.Targets[0].ResetAuthorization.InstallationID++ }},
		{name: "PAT reset principal in receipt", cohort: CohortClassicPAT, mutate: func(s *Scenario) { s.Targets[0].ResetAuthorization.PATActorID++ }},
		{name: "valid replacement PAT principal", cohort: CohortClassicPAT, mutate: func(s *Scenario) {
			s.Credential.PAT.ActorID++
			s.Credential.PAT.PinnedActorID++
			for i := range s.Members {
				if s.Members[i].UserID == s.Credential.PAT.ActorID-1 {
					s.Members[i].UserID = s.Credential.PAT.ActorID
				}
			}
		}, wantReason: "authorization_credential_mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := validManifest()
			scenario := scenarioByCohort(t, &manifest, tc.cohort)
			tc.mutate(scenario)
			report, err := RunOffline(context.Background(), manifest)
			if err != nil {
				t.Fatalf("RunOffline returned error: %v", err)
			}
			result := caseResult(t, report, string(tc.cohort))
			if tc.wantReason == "" {
				tc.wantReason = "reset_authorization_credential_mismatch"
			}
			if result.Status != StatusIneligible || result.Reason != tc.wantReason || result.DeleteRequests != 0 {
				t.Fatalf("result = %#v, want exact-principal rejection before mutation", result)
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
		{name: "parent changed", mutate: func(r *RevalidationEvidence) { r.ParentID.id = int64Pointer(408000099) }},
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
				ParentID:         observedParentID{id: s.Team.ParentID, present: true},
				Children:         append([]int64{}, s.Team.Children...),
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
	if _, err := DecodeManifest(strings.NewReader("{")); err == nil {
		t.Fatal("DecodeManifest accepted malformed JSON")
	}
	if _, err := DecodeManifest(strings.NewReader(`{"schema_version":1,"token":"not-accepted"}`)); err == nil {
		t.Fatal("DecodeManifest accepted unknown credential field")
	}
	if _, err := DecodeManifest(strings.NewReader(`{"schema_version":1} {}`)); err == nil {
		t.Fatal("DecodeManifest accepted trailing JSON")
	}
}

func TestDecodeManifestRejectsUnknownFieldsInCustomEvidence(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(map[string]any)
	}{
		{"team", func(c map[string]any) {
			c["team"].(map[string]any)["unexpected"] = true
		}},
		{"revalidation", func(c map[string]any) {
			target := c["targets"].([]any)[0].(map[string]any)
			target["revalidation"].(map[string]any)["unexpected"] = true
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := json.Marshal(validManifest())
			if err != nil {
				t.Fatal(err)
			}
			var document map[string]any
			if err := json.Unmarshal(data, &document); err != nil {
				t.Fatal(err)
			}
			caseDoc := document["cases"].([]any)[0].(map[string]any)
			tc.mutate(caseDoc)
			data, err = json.Marshal(document)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := DecodeManifest(bytes.NewReader(data)); err == nil {
				t.Fatal("DecodeManifest accepted unknown field in custom evidence")
			}
		})
	}
}

func TestDecoderToRunnerRequiresExplicitVisibilityHierarchyAndMemberLists(t *testing.T) {
	for _, tc := range []struct {
		name              string
		mutate            func(map[string]any)
		keepTargetPresent bool
	}{
		{name: "restricted visibility omitted", mutate: func(c map[string]any) { delete(c, "restricted_visibility") }},
		{name: "restricted visibility null", mutate: func(c map[string]any) { c["restricted_visibility"] = nil }},
		{name: "team parent omitted", mutate: func(c map[string]any) { delete(c["team"].(map[string]any), "parent_id") }},
		{name: "team children omitted", mutate: func(c map[string]any) { delete(c["team"].(map[string]any), "children") }},
		{name: "team children null", mutate: func(c map[string]any) { c["team"].(map[string]any)["children"] = nil }},
		{name: "revalidation children omitted", keepTargetPresent: true, mutate: func(c map[string]any) {
			delete(c["targets"].([]any)[0].(map[string]any)["revalidation"].(map[string]any), "children")
		}},
		{name: "revalidation children null", keepTargetPresent: true, mutate: func(c map[string]any) {
			c["targets"].([]any)[0].(map[string]any)["revalidation"].(map[string]any)["children"] = nil
		}},
		{name: "members omitted", mutate: func(c map[string]any) { delete(c, "members") }},
		{name: "members null", mutate: func(c map[string]any) { c["members"] = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := json.Marshal(validManifest())
			if err != nil {
				t.Fatal(err)
			}
			var document map[string]any
			if err := json.Unmarshal(data, &document); err != nil {
				t.Fatal(err)
			}
			caseDoc := document["cases"].([]any)[0].(map[string]any)
			tc.mutate(caseDoc)
			if !tc.keepTargetPresent {
				// Missing evidence must also prevent an absence decision.
				target := caseDoc["targets"].([]any)[0].(map[string]any)
				target["targeted_status"] = float64(http.StatusNotFound)
				delete(target, "targeted_membership")
				delete(target, "revalidation")
				if members, ok := caseDoc["members"].([]any); ok {
					caseDoc["members"] = members[1:]
				}
			}
			data, err = json.Marshal(document)
			if err != nil {
				t.Fatal(err)
			}
			manifest, err := DecodeManifest(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			report, err := RunOffline(context.Background(), manifest)
			if err != nil {
				t.Fatal(err)
			}
			result := caseResult(t, report, string(CohortAppAll))
			if result.Status != StatusUnresolved || result.DeleteRequests != 0 || result.RestoreRequests != 0 {
				t.Fatalf("result = %#v, want unresolved with no simulated writes", result)
			}
		})
	}

	// Explicit empty arrays and an explicit false visibility value remain usable.
	empty := validManifest()
	empty.Cases[0].Members = []MembershipEvidence{}
	empty.Cases[0].Targets[0].TargetedStatus = http.StatusNotFound
	empty.Cases[0].Targets[0].TargetedMembership = nil
	empty.Cases[0].Targets[0].Revalidation = nil
	data, err := json.Marshal(empty)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := DecodeManifest(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	report, err := RunOffline(context.Background(), manifest)
	if err != nil {
		t.Fatal(err)
	}
	if result := caseResult(t, report, string(CohortAppAll)); result.Status != StatusSatisfiedAbsent || result.DeleteRequests != 0 {
		t.Fatalf("explicit empty lists result = %#v, want satisfied absence", result)
	}
}

type testRoundTripper struct {
	response *http.Response
	calls    int
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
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

func TestIncompleteSafetyEvidencePreventsCohortWrites(t *testing.T) {
	for _, tc := range []struct {
		name    string
		cohort  CredentialCohort
		section string
		fields  []string
		status  CaseStatus
	}{
		{"App suspension", CohortAppAll, "app", []string{"suspended"}, StatusIneligible},
		{"PAT SSO required", CohortClassicPAT, "pat", []string{"sso_required"}, StatusIneligible},
		{"PAT SSO authorized", CohortClassicPAT, "pat", []string{"sso_authorized"}, StatusIneligible},
		{"both PAT SSO facts", CohortClassicPAT, "pat", []string{"sso_required", "sso_authorized"}, StatusIneligible},
		{"revalidation parent", CohortAppAll, "revalidation", []string{"parent_id"}, StatusUnresolved},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := json.Marshal(validManifest())
			if err != nil {
				t.Fatal(err)
			}
			var document map[string]any
			if err := json.Unmarshal(data, &document); err != nil {
				t.Fatal(err)
			}
			for _, entry := range document["cases"].([]any) {
				scenario := entry.(map[string]any)
				if scenario["cohort"] != string(tc.cohort) {
					continue
				}
				container := scenario["credential"].(map[string]any)
				if tc.section == "revalidation" {
					container = scenario["targets"].([]any)[0].(map[string]any)
				}
				object := container[tc.section].(map[string]any)
				for _, key := range tc.fields {
					delete(object, key)
				}
			}
			data, err = json.Marshal(document)
			if err != nil {
				t.Fatal(err)
			}
			m, err := DecodeManifest(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			report, err := RunOffline(context.Background(), m)
			if err != nil {
				t.Fatal(err)
			}
			result := caseResult(t, report, string(tc.cohort))
			if result.Status != tc.status || result.DeleteRequests != 0 || result.RestoreRequests != 0 {
				t.Errorf("status %s, DELETEs %d, restores %d", result.Status, result.DeleteRequests, result.RestoreRequests)
			}
		})
	}
}

type failedManifestReader struct {
	err error
}

func (r failedManifestReader) Read([]byte) (int, error) {
	return 0, r.err
}

func TestDecodeManifestDoesNotDiscloseReadErrors(t *testing.T) {
	const sentinel = "ghp_synthetic_read_error_non_disclosing_test"
	_, err := DecodeManifest(failedManifestReader{err: errors.New(sentinel)})
	if err == nil || strings.Contains(err.Error(), sentinel) {
		t.Fatalf("DecodeManifest error = %v, want a sanitized read failure", err)
	}
}
