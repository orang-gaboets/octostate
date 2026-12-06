package membershipharness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"time"
)

const (
	statusEligible CaseStatus = "eligible"
)

// RunOffline validates and simulates every fixture using an in-memory
// RoundTripper. It has no constructor or fallback that can reach GitHub.
func RunOffline(ctx context.Context, manifest Manifest) (Report, error) {
	if err := manifest.Validate(); err != nil {
		return Report{}, err
	}
	if ctx == nil {
		return Report{}, errors.New("offline run context is nil")
	}
	report := Report{SchemaVersion: ManifestSchemaVersion, EvidenceMode: evidenceModePredecoded}
	cases := append([]Scenario(nil), manifest.Cases...)
	sort.Slice(cases, func(i, j int) bool { return cases[i].ID < cases[j].ID })
	return runOfflineCases(ctx, manifest, report, cases, runScenario)
}

func runOfflineCases(ctx context.Context, manifest Manifest, report Report, cases []Scenario, runCase func(context.Context, Manifest, Scenario) CaseResult) (Report, error) {
	for i, scenario := range cases {
		if err := ctx.Err(); err != nil {
			for _, pending := range cases[i:] {
				report.Cases = append(report.Cases, unattemptedCaseResult(pending))
			}
			return report, fmt.Errorf("offline run canceled: %w", err)
		}
		report.Cases = append(report.Cases, runCase(ctx, manifest, scenario))
		if err := ctx.Err(); err != nil {
			for _, pending := range cases[i+1:] {
				report.Cases = append(report.Cases, unattemptedCaseResult(pending))
			}
			return report, fmt.Errorf("offline run canceled: %w", err)
		}
	}
	return report, nil
}

func unattemptedCaseResult(scenario Scenario) CaseResult {
	targets := append([]TargetCase(nil), scenario.Targets...)
	sort.Slice(targets, func(i, j int) bool { return targets[i].Identity.ID < targets[j].Identity.ID })
	result := CaseResult{
		ID: scenario.ID, Cohort: scenario.Cohort,
		Status: StatusUnattempted, Reason: "offline_run_canceled",
		Targets: make([]TargetResult, len(targets)),
	}
	for i, target := range targets {
		result.Targets[i] = TargetResult{
			UserID: target.Identity.ID, Status: TargetUnattempted, ResetStatus: TargetUnattempted,
		}
	}
	return result
}

func runScenario(ctx context.Context, manifest Manifest, scenario Scenario) CaseResult {
	result, targets, decisions, allAbsent, ready := preflightScenario(manifest, scenario)
	if !ready || allAbsent {
		return result
	}
	if status, reason := validateBatch(manifest, scenario, targets, decisions); reason != "" {
		result.Status = status
		result.Reason = reason
		return result
	}
	transport := newOfflineTransport(scenario)
	client, err := newOfflineHTTPClient(transport)
	if err != nil {
		result.Status = StatusUnresolved
		result.Reason = "offline_transport_unavailable"
		return result
	}
	removed, ok := executeDeletes(ctx, client, manifest, scenario, targets, decisions, transport, &result)
	if !ok {
		return result
	}
	if !verifyRepeatNoop(manifest, scenario, targets, transport, &result) {
		return result
	}
	if !executeRestores(ctx, client, scenario, targets, removed, transport, &result) {
		return result
	}
	result.Status = StatusSimulatedPass
	return result
}

func preflightScenario(manifest Manifest, scenario Scenario) (CaseResult, []TargetCase, []CaseStatus, bool, bool) {
	result := CaseResult{ID: scenario.ID, Cohort: scenario.Cohort, Status: StatusUnresolved, ControlsUnchanged: hasVerifiedControlMemberships(scenario)}
	targets := append([]TargetCase(nil), scenario.Targets...)
	sort.Slice(targets, func(i, j int) bool { return targets[i].Identity.ID < targets[j].Identity.ID })
	result.Targets = make([]TargetResult, len(targets))
	for i, target := range targets {
		result.Targets[i] = TargetResult{
			UserID: target.Identity.ID,
			Status: TargetUnattempted, ResetStatus: TargetUnattempted,
		}
	}
	decisions := make([]CaseStatus, len(targets))
	allAbsent := true
	for i, target := range targets {
		status, reason := preflightTarget(manifest, scenario, target)
		decisions[i] = status
		if status == StatusIneligible || status == StatusUnresolved {
			result.Status = status
			result.Reason = reason
			return result, targets, decisions, false, false
		}
		if status == StatusSatisfiedAbsent {
			result.Targets[i].Status = TargetSatisfiedAbsent
		} else {
			allAbsent = false
		}
	}
	if allAbsent {
		result.Status = StatusSatisfiedAbsent
		result.RepeatNoop = true
	} else if !result.ControlsUnchanged {
		result.Reason = "control_membership_missing"
		return result, targets, decisions, false, false
	}
	return result, targets, decisions, allAbsent, true
}

func validateBatch(manifest Manifest, scenario Scenario, targets []TargetCase, decisions []CaseStatus) (CaseStatus, string) {
	for i, target := range targets {
		if decisions[i] == StatusSatisfiedAbsent {
			continue
		}
		if reason := validateAuthorization(manifest, scenario, target, target.Authorization, "remove"); reason != "" {
			return authorizationFailureStatus(reason), reason
		}
		if reason := validateAuthorization(manifest, scenario, target, target.ResetAuthorization, "restore"); reason != "" {
			return authorizationFailureStatus(reason), "reset_" + reason
		}
		if reason := validateRevalidation(scenario, target); reason != "" {
			return StatusUnresolved, reason
		}
	}
	return statusEligible, ""
}

func executeDeletes(ctx context.Context, client *http.Client, manifest Manifest, scenario Scenario, targets []TargetCase, decisions []CaseStatus, transport *offlineTransport, result *CaseResult) ([]int, bool) {
	removed := make([]int, 0, len(targets))
	for i, target := range targets {
		if decisions[i] == StatusSatisfiedAbsent {
			continue
		}
		// Batch preflight can go stale while earlier targets are being removed.
		if reason := validateRevalidation(transport.scenario, target); reason != "" {
			result.DeleteRequests = transport.deleteRequestCount()
			result.Status = StatusUnresolved
			result.Reason = reason
			result.TargetRemoved = len(removed) > 0
			result.ControlsUnchanged = transport.controlsUnchanged()
			return removed, false
		}
		if !verifyTargetIdentity(ctx, client, target) {
			result.DeleteRequests = transport.deleteRequestCount()
			result.Status = StatusUnresolved
			result.Reason = "delete_identity_unverified"
			result.TargetRemoved = len(removed) > 0
			result.ControlsUnchanged = transport.controlsUnchanged()
			return removed, false
		}
		request, err := newDeleteRequest(scenario.Organization.ID, scenario.Team.ID, target.Identity.Login)
		if err != nil {
			result.Status = StatusIneligible
			result.Reason = "invalid_pinned_route"
			return removed, false
		}
		response, err := client.Do(request.WithContext(ctx))
		if err != nil {
			result.DeleteRequests = transport.deleteRequestCount()
			result.Status = StatusUncertain
			result.Reason = "mutation_outcome_uncertain"
			result.Targets[i].Status = TargetUncertain
			result.TargetRemoved = len(removed) > 0 || !transport.targetPresent[target.Identity.ID]
			result.ControlsUnchanged = transport.controlsUnchanged()
			return removed, false
		}
		_ = response.Body.Close()
		if response.StatusCode != http.StatusNoContent {
			result.DeleteRequests = transport.deleteRequestCount()
			result.Reason = mutationErrorCode(response)
			result.Status = statusForMutationResponse(response)
			result.Targets[i].Status = targetStatusFor(result.Status)
			result.TargetRemoved = len(removed) > 0
			result.ControlsUnchanged = transport.controlsUnchanged()
			return removed, false
		}
		removed = append(removed, i)
		if !verifyRemoval(manifest, scenario, targets, removed, transport, result) {
			return removed, false
		}
	}
	return removed, true
}

func targetStatusFor(status CaseStatus) TargetStatus {
	if status == StatusFailed {
		return TargetFailed
	}
	return TargetUncertain
}

func verifyTargetIdentity(ctx context.Context, client *http.Client, target TargetCase) bool {
	request, err := newIdentityRequest(target.Identity.Login)
	if err != nil {
		return false
	}
	response, err := client.Do(request.WithContext(ctx))
	if err != nil {
		return false
	}
	defer func() { _ = response.Body.Close() }()
	var identity struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
	}
	return response.StatusCode == http.StatusOK && decodeSingleJSON(response.Body, &identity) &&
		identity.ID == target.Identity.ID && strings.EqualFold(identity.Login, target.Identity.Login)
}

func verifyRemoval(manifest Manifest, scenario Scenario, targets []TargetCase, removed []int, transport *offlineTransport, result *CaseResult) bool {
	result.DeleteRequests = transport.deleteRequestCount()
	result.TargetRemoved = false
	for _, i := range removed {
		result.Targets[i].Status = TargetUncertain
	}
	result.ControlsUnchanged = transport.controlsUnchanged()
	if !result.ControlsUnchanged {
		result.Status = StatusUncertain
		result.Reason = "control_state_changed"
		return false
	}
	postRemoval := scenarioAfterRemoval(scenario, targets, transport.targetPresent)
	for _, i := range removed {
		postTarget, ok := targetByID(postRemoval.Targets, targets[i].Identity.ID)
		if !ok {
			result.Status = StatusUncertain
			result.Reason = "post_removal_identity_unverified"
			return false
		}
		status, _ := preflightTarget(manifest, postRemoval, postTarget)
		if status != StatusSatisfiedAbsent {
			result.Status = StatusUncertain
			result.Reason = "post_removal_state_unverified"
			return false
		}
		result.Targets[i].Status = TargetCompleted
		result.TargetRemoved = true
	}
	return true
}

func verifyRepeatNoop(manifest Manifest, scenario Scenario, targets []TargetCase, transport *offlineTransport, result *CaseResult) bool {
	result.RepeatNoop = false
	deleteRequests := transport.deleteRequestCount()
	postRemoval := scenarioAfterRemoval(scenario, targets, transport.targetPresent)
	for i, target := range targets {
		postTarget, ok := targetByID(postRemoval.Targets, target.Identity.ID)
		if !ok {
			result.Status = StatusUncertain
			result.Reason = "repeat_preflight_not_satisfied_absent"
			result.DeleteRequests = transport.deleteRequestCount()
			result.Targets[i].Status = TargetUncertain
			result.TargetRemoved = false
			return false
		}
		status, _ := preflightTarget(manifest, postRemoval, postTarget)
		if status != StatusSatisfiedAbsent {
			result.Status = StatusUncertain
			result.Reason = "repeat_preflight_not_satisfied_absent"
			result.DeleteRequests = transport.deleteRequestCount()
			result.Targets[i].Status = TargetUncertain
			result.TargetRemoved = false
			return false
		}
	}
	result.DeleteRequests = transport.deleteRequestCount()
	if result.DeleteRequests != deleteRequests {
		result.Status = StatusUncertain
		result.Reason = "repeat_noop_mutation_detected"
		return false
	}
	if !transport.controlsUnchanged() {
		result.Status = StatusUncertain
		result.Reason = "control_state_changed"
		result.ControlsUnchanged = false
		result.TargetRemoved = false
		for i := range targets {
			result.Targets[i].Status = TargetUncertain
		}
		return false
	}
	result.RepeatNoop = true
	return true
}

func executeRestores(ctx context.Context, client *http.Client, scenario Scenario, targets []TargetCase, removed []int, transport *offlineTransport, result *CaseResult) bool {
	for position, i := range removed {
		target := targets[i]
		if !verifyTargetIdentity(ctx, client, target) {
			return failReset(result, targets, removed, position, i, transport, "restore_identity_unverified", TargetUncertain)
		}
		request, err := newRestoreRequest(scenario.Organization.ID, scenario.Team.ID, target.Identity.Login)
		if err != nil {
			return failReset(result, targets, removed, position, i, transport, "restore_request_invalid", TargetUncertain)
		}
		response, err := client.Do(request.WithContext(ctx))
		if err != nil {
			return failReset(result, targets, removed, position, i, transport, "restore_outcome_uncertain", TargetUncertain)
		}
		if response.StatusCode != http.StatusOK {
			_ = response.Body.Close()
			status := statusForMutationResponse(response)
			result.Status = status
			return failResetWithStatus(result, targets, removed, position, i, transport, "restore_"+mutationErrorCode(response), targetStatusFor(status), status)
		}
		var restored restoredMembershipState
		restoreDecoded := decodeSingleJSON(response.Body, &restored)
		_ = response.Body.Close()
		modeled, exists := transport.restoredMembership[target.Identity.ID]
		restoredVerified := restoreDecoded && exists && restored == modeled && restoredMembershipMatches(target, transport)
		if !transport.controlsUnchanged() {
			targetStatus := TargetUncertain
			if restoredVerified {
				targetStatus = TargetCompleted
			}
			return failReset(result, targets, removed, position, i, transport, "control_state_changed", targetStatus)
		}
		if !restoredVerified {
			return failReset(result, targets, removed, position, i, transport, "restore_state_unverified", TargetUncertain)
		}
		result.Targets[i].ResetStatus = TargetCompleted
	}
	result.RestoreRequests = transport.restoreRequestCount()
	result.ControlsUnchanged = true
	result.Restored = true
	return true
}

func decodeSingleJSON(body io.Reader, value any) bool {
	decoder := json.NewDecoder(body)
	var data json.RawMessage
	if err := decoder.Decode(&data); err != nil {
		return false
	}
	if _, err := decoder.Token(); err != io.EOF {
		return false
	}
	keys := json.NewDecoder(bytes.NewReader(data))
	keys.UseNumber()
	return checkUniqueFields(keys) == nil && json.Unmarshal(data, value) == nil
}

func failReset(result *CaseResult, targets []TargetCase, removed []int, position, current int, transport *offlineTransport, reason string, status TargetStatus) bool {
	return failResetWithStatus(result, targets, removed, position, current, transport, reason, status, StatusUncertain)
}

func failResetWithStatus(result *CaseResult, targets []TargetCase, removed []int, position, current int, transport *offlineTransport, reason string, targetStatus TargetStatus, caseStatus CaseStatus) bool {
	result.RestoreRequests = transport.restoreRequestCount()
	result.Status = caseStatus
	result.Reason = reason
	result.Targets[current].ResetStatus = targetStatus
	reconcileResetPostconditions(targets, removed[:position], transport, result)
	markResetUnattempted(result.Targets, removed[position+1:])
	result.ControlsUnchanged = transport.controlsUnchanged()
	return false
}

func reconcileResetPostconditions(targets []TargetCase, indexes []int, transport *offlineTransport, result *CaseResult) {
	for _, index := range indexes {
		if restoredMembershipMatches(targets[index], transport) {
			result.Targets[index].ResetStatus = TargetCompleted
		} else {
			result.Targets[index].ResetStatus = TargetUncertain
		}
	}
}

func restoredMembershipMatches(target TargetCase, transport *offlineTransport) bool {
	if target.TargetedMembership == nil || target.TargetedMembership.Inherited == nil || *target.TargetedMembership.Inherited {
		return false
	}
	if !transport.targetPresent[target.Identity.ID] {
		return false
	}
	restored, exists := transport.restoredMembership[target.Identity.ID]
	if !exists {
		return false
	}
	expected := restoredMembershipState{
		State: target.TargetedMembership.TeamState,
		Role:  target.TargetedMembership.TeamRole,
	}
	return restored == expected
}

func markResetUnattempted(targets []TargetResult, indexes []int) {
	for _, index := range indexes {
		targets[index].ResetStatus = TargetUnattempted
	}
}

func preflightTarget(manifest Manifest, scenario Scenario, target TargetCase) (CaseStatus, string) {
	if status, reason := validateOrganizationAndTeam(manifest, scenario); reason != "" {
		return status, reason
	}
	if authorizationEvidenceMissing(target.Authorization) {
		return StatusUnresolved, "authorization_evidence_missing"
	}
	if status, reason := validateCredential(scenario, target, manifest.EvaluationTime); reason != "" {
		return status, reason
	}
	if status, reason := validatePATActorMembership(scenario); reason != "" {
		return status, reason
	}
	if reason := validateAuthorization(manifest, scenario, target, target.Authorization, "remove"); reason != "" {
		return authorizationFailureStatus(reason), reason
	}
	listed, matches := listedMembership(scenario, target.Identity)
	if matches == 0 {
		if target.TargetedStatus == http.StatusNotFound && target.TargetedMembership == nil && target.Revalidation == nil {
			return StatusSatisfiedAbsent, ""
		}
		return StatusUnresolved, "membership_absence_unverified"
	}
	if matches != 1 || target.TargetedStatus != http.StatusOK || target.TargetedMembership == nil {
		return StatusUnresolved, "membership_reads_inconsistent"
	}
	if !reflect.DeepEqual(*listed, *target.TargetedMembership) || listed.UserID != target.Identity.ID || !strings.EqualFold(listed.Login, target.Identity.Login) {
		return StatusUnresolved, "membership_reads_conflict"
	}
	return validateDirectMembership(*listed)
}

func validatePATActorMembership(scenario Scenario) (CaseStatus, string) {
	pat := scenario.Credential.PAT
	if scenario.Cohort != CohortClassicPAT || pat == nil {
		return statusEligible, ""
	}
	if pat.TeamRoleVerified && !knownTeamRole(pat.TeamRole) {
		return StatusUnresolved, "pat_actor_team_role_unknown"
	}
	teamMaintainer := pat.TeamRoleVerified && pat.TeamRole == "maintainer"
	if !pat.OrganizationRoleVerified || !knownOrganizationRole(pat.OrganizationRole) || (pat.OrganizationRole != "owner" && !teamMaintainer) {
		return StatusIneligible, "pat_actor_role_unverified"
	}
	actor, found := memberByID(scenario.Members, pat.ActorID)
	if !found {
		if pat.TeamRoleVerified {
			return StatusUnresolved, "pat_actor_membership_unverified"
		}
		return statusEligible, ""
	}
	if (pat.OrganizationRoleVerified && pat.OrganizationRole != actor.OrganizationRole) ||
		(pat.TeamRoleVerified && pat.TeamRole != actor.TeamRole) {
		return StatusUnresolved, "pat_actor_role_conflict"
	}
	switch actor.OrganizationState {
	case "active":
	case "pending", "suspended":
		return StatusIneligible, "pat_actor_organization_membership_inactive"
	default:
		return StatusUnresolved, "pat_actor_organization_membership_state_unknown"
	}
	if teamMaintainer && actor.TeamState != "active" {
		return StatusUnresolved, "pat_actor_membership_unverified"
	}
	return statusEligible, ""
}

func validateOrganizationAndTeam(manifest Manifest, scenario Scenario) (CaseStatus, string) {
	allowed := false
	for _, id := range manifest.AllowedOrganizationIDs {
		if id == scenario.Organization.ID {
			allowed = true
			break
		}
	}
	if !allowed || scenario.Organization.ID == known247OrgID || strings.EqualFold(scenario.Organization.Login, "orang-gaboets") || strings.EqualFold(scenario.Organization.Login, "octostate-test") {
		return StatusIneligible, "organization_not_allowlisted"
	}
	if !validLogin(scenario.Organization.Login) {
		return StatusUnresolved, "organization_identity_unverified"
	}
	if scenario.Team.OrganizationID != scenario.Organization.ID || scenario.Team.ID <= 0 || scenario.Team.CanonicalSlug != scenario.Team.Slug {
		return StatusIneligible, "team_identity_mismatch"
	}
	if !scenario.Team.ParentFieldPresent || !scenario.Team.parentIDPresent || scenario.Team.Children == nil || !scenario.Team.ChildrenComplete || !scenario.MembersComplete || scenario.RestrictedVisibility == nil {
		return StatusUnresolved, "team_or_membership_visibility_incomplete"
	}
	if *scenario.RestrictedVisibility {
		return StatusUnresolved, "team_or_membership_visibility_incomplete"
	}
	if scenario.Members == nil {
		return StatusUnresolved, "team_or_membership_visibility_incomplete"
	}
	if scenario.Team.ParentID != nil || len(scenario.Team.Children) != 0 {
		return StatusIneligible, "team_not_standalone"
	}
	if scenario.Team.Privacy == "secret" {
		return StatusIneligible, "secret_team"
	}
	if scenario.Team.Privacy != "closed" {
		return StatusUnresolved, "team_privacy_unknown"
	}
	switch scenario.Team.ExternalManagement {
	case "manual":
	case "managed":
		return StatusIneligible, "known_external_management"
	case "unknown":
		return StatusUnresolved, "external_management_unverified"
	default:
		return StatusUnresolved, "external_management_unverified"
	}
	return "", ""
}

func hasVerifiedControlMemberships(scenario Scenario) bool {
	hasActiveControl := false
	for _, member := range scenario.Members {
		if isTarget(scenario, member.UserID) {
			continue
		}
		if !knownMembershipState(member.OrganizationState, "pending", "suspended") ||
			!knownMembershipState(member.TeamState, "pending", "suspended") ||
			!knownOrganizationRole(member.OrganizationRole) || !knownTeamRole(member.TeamRole) || member.Inherited == nil {
			return false
		}
		if member.OrganizationState == "active" && member.TeamState == "active" {
			hasActiveControl = true
		}
	}
	return hasActiveControl
}

func memberByID(members []MembershipEvidence, id int64) (MembershipEvidence, bool) {
	for _, member := range members {
		if member.UserID == id {
			return member, true
		}
	}
	return MembershipEvidence{}, false
}

func listedMembership(scenario Scenario, identity TargetIdentity) (*MembershipEvidence, int) {
	var listed *MembershipEvidence
	listMatches := 0
	for i := range scenario.Members {
		member := &scenario.Members[i]
		if member.UserID == identity.ID || strings.EqualFold(member.Login, identity.Login) {
			listMatches++
			listed = member
		}
	}
	return listed, listMatches
}

func validateDirectMembership(listed MembershipEvidence) (CaseStatus, string) {
	if !knownMembershipState(listed.OrganizationState, "pending", "suspended") || !knownMembershipState(listed.TeamState, "pending", "suspended") {
		return StatusUnresolved, "membership_state_unknown"
	}
	if !knownOrganizationRole(listed.OrganizationRole) {
		return StatusUnresolved, "organization_role_unknown"
	}
	if !knownTeamRole(listed.TeamRole) {
		return StatusUnresolved, "team_role_unknown"
	}
	if listed.OrganizationState != "active" || listed.OrganizationRole != "member" || listed.TeamState != "active" || listed.TeamRole != "member" {
		return StatusIneligible, "target_not_active_ordinary_member"
	}
	if listed.Inherited == nil {
		return StatusUnresolved, "membership_origin_unknown"
	}
	if *listed.Inherited {
		return StatusIneligible, "membership_is_inherited"
	}
	return statusEligible, ""
}

func knownMembershipState(state string, disqualifying ...string) bool {
	if state == "active" {
		return true
	}
	for _, known := range disqualifying {
		if state == known {
			return true
		}
	}
	return false
}

func knownOrganizationRole(role string) bool {
	return role == "member" || role == "owner"
}

func knownTeamRole(role string) bool {
	return role == "member" || role == "maintainer"
}

func validateCredential(scenario Scenario, target TargetCase, now time.Time) (CaseStatus, string) {
	deadline := target.Authorization.WindowEnd
	if target.ResetAuthorization.WindowEnd.After(deadline) {
		deadline = target.ResetAuthorization.WindowEnd
	}
	var reason string
	switch scenario.Cohort {
	case CohortAppAll, CohortAppSelected:
		app := scenario.Credential.App
		if app == nil {
			return StatusUnresolved, "app_credential_evidence_missing"
		}
		if app.AppID == 0 || app.InstallationID == 0 {
			return StatusUnresolved, "app_installation_identity_invalid"
		}
		if app.TokenRef == "" || app.ExecutionTokenRef == "" {
			return StatusUnresolved, "app_credential_reference_missing"
		}
		reason = validateAppCredential(scenario, deadline, now)
	case CohortClassicPAT:
		if scenario.Credential.PAT == nil {
			return StatusUnresolved, "pat_credential_evidence_missing"
		}
		if scenario.Credential.PAT.TokenRef == "" || scenario.Credential.PAT.ExecutionTokenRef == "" {
			return StatusUnresolved, "pat_credential_reference_missing"
		}
		reason = validatePATCredential(scenario, deadline)
	default:
		return StatusIneligible, "credential_cohort_unsupported"
	}
	if reason != "" {
		return StatusIneligible, reason
	}
	if now.Before(target.Authorization.WindowStart) || !now.Before(target.Authorization.WindowEnd) {
		return StatusIneligible, "authorization_window_inactive"
	}
	return statusEligible, ""
}

func validateAppCredential(scenario Scenario, deadline, evaluationTime time.Time) string {
	app := scenario.Credential.App
	if app.AppID <= 0 || app.AppID != app.PinnedAppID || app.InstallationID <= 0 || app.InstallationID != app.PinnedInstallationID || app.AccountID != scenario.Organization.ID || app.AccountType != "Organization" || app.Suspended == nil || *app.Suspended {
		return "app_installation_identity_invalid"
	}
	if !strings.HasPrefix(app.TokenRef, "synthetic-") || app.ExecutionTokenRef != app.TokenRef {
		return "app_token_reference_not_synthetic"
	}
	if reason := validateAppPermissions(app.Permissions, scenario.Cohort); reason != "" {
		return reason
	}
	if scenario.Cohort == CohortAppAll && (app.RepositorySelection != "all" || len(app.RepositoryIDs) != 0 || len(app.PinnedRepositoryIDs) != 0 || len(app.ExcludedRepositoryIDs) != 0) {
		return "app_all_repository_selection_mismatch"
	}
	// Matching the selected and pinned lists also enforces ID validity for the pinned list.
	if scenario.Cohort == CohortAppSelected && (app.RepositorySelection != "selected" ||
		len(app.RepositoryIDs) == 0 || !positiveUniqueIDs(app.RepositoryIDs) || !sameIDs(app.RepositoryIDs, app.PinnedRepositoryIDs) ||
		len(app.ExcludedRepositoryIDs) == 0 || !positiveUniqueIDs(app.ExcludedRepositoryIDs) || intersects(app.RepositoryIDs, app.ExcludedRepositoryIDs)) {
		return "app_selected_repository_selection_mismatch"
	}
	if app.ExpiresAt.After(evaluationTime.Add(time.Hour)) {
		return "app_token_lifetime_exceeds_maximum"
	}
	if !app.ExpiresAt.After(deadline.Add(expiryWindow)) {
		return "app_token_expiry_runway_insufficient"
	}
	return ""
}

func validateAppPermissions(permissions map[string]string, cohort CredentialCohort) string {
	if permissions["members"] != "write" {
		return "app_members_write_missing"
	}
	for permission, value := range permissions {
		if permission == "members" && value == "write" {
			continue
		}
		if permission == "metadata" && value == "read" && cohort == CohortAppSelected {
			continue
		}
		return "app_permission_outside_ceiling"
	}
	return ""
}

func validatePATCredential(scenario Scenario, deadline time.Time) string {
	pat := scenario.Credential.PAT
	if pat.ActorID <= 0 || pat.ActorID != pat.PinnedActorID || pat.OrganizationID != scenario.Organization.ID {
		return "pat_actor_identity_invalid"
	}
	if !validSyntheticTokenRef(pat.TokenRef) || pat.ExecutionTokenRef != pat.TokenRef {
		return "pat_token_reference_not_synthetic"
	}
	if strings.TrimSpace(pat.ScopesHeader) != "write:org" {
		return "pat_scope_outside_ceiling"
	}
	if pat.TeamRoleVerified && pat.TeamID != scenario.Team.ID {
		return "pat_team_identity_mismatch"
	}
	if pat.SSORequired == nil || pat.SSOAuthorized == nil {
		return "pat_sso_evidence_missing"
	}
	if *pat.SSORequired && !*pat.SSOAuthorized {
		return "pat_sso_not_authorized"
	}
	if !pat.ExpiresAt.After(deadline.Add(expiryWindow)) {
		return "pat_expiry_runway_insufficient"
	}
	return ""
}

func validateAuthorization(manifest Manifest, scenario Scenario, target TargetCase, authorization Authorization, operation string) string {
	if authorizationEvidenceMissing(authorization) {
		return "authorization_evidence_missing"
	}
	if !strings.HasPrefix(authorization.ID, "offline-approval-") {
		return "authorization_not_synthetic"
	}
	if authorization.APIHost != manifest.APIHost || authorization.Cohort != scenario.Cohort ||
		authorization.OrganizationID != scenario.Organization.ID || authorization.TeamID != scenario.Team.ID ||
		authorization.UserID != target.Identity.ID || authorization.Operation != operation {
		return "authorization_binding_mismatch"
	}
	if !authorizationMatchesCredential(scenario.Credential, authorization) {
		return "authorization_credential_mismatch"
	}
	wantEffect := "remove only the pinned direct membership"
	if operation == "restore" {
		wantEffect = "restore only the pinned direct membership"
	}
	if authorization.Effect != wantEffect || authorization.WindowStart.IsZero() || authorization.WindowEnd.IsZero() || !authorization.WindowEnd.After(authorization.WindowStart) || strings.TrimSpace(authorization.ResetPlan) == "" {
		return "authorization_effect_or_recovery_invalid"
	}
	if manifest.EvaluationTime.Before(authorization.WindowStart) || !manifest.EvaluationTime.Before(authorization.WindowEnd) {
		return "authorization_window_inactive"
	}
	return ""
}

func authorizationEvidenceMissing(authorization Authorization) bool {
	return strings.TrimSpace(authorization.ID) == "" || authorization.APIHost == "" || authorization.Cohort == "" ||
		authorization.CredentialKind == "" || authorization.CredentialRef == "" || authorization.OrganizationID == 0 ||
		authorization.TeamID == 0 || authorization.UserID == 0 || authorization.Operation == "" || authorization.Effect == "" ||
		authorization.WindowStart.IsZero() || authorization.WindowEnd.IsZero() || strings.TrimSpace(authorization.ResetPlan) == ""
}

func authorizationFailureStatus(reason string) CaseStatus {
	if reason == "authorization_evidence_missing" {
		return StatusUnresolved
	}
	return StatusIneligible
}

func authorizationMatchesCredential(credential CredentialEvidence, authorization Authorization) bool {
	if authorization.CredentialKind != credential.Kind {
		return false
	}
	switch credential.Kind {
	case CredentialKindApp:
		if credential.App == nil {
			return false
		}
		return authorization.CredentialRef == credential.App.TokenRef &&
			authorization.AppID == credential.App.AppID &&
			authorization.InstallationID == credential.App.InstallationID &&
			authorization.PATActorID == 0
	case CredentialKindPAT:
		if credential.PAT == nil {
			return false
		}
		return authorization.CredentialRef == credential.PAT.TokenRef &&
			authorization.PATActorID == credential.PAT.ActorID &&
			authorization.AppID == 0 && authorization.InstallationID == 0
	default:
		return false
	}
}

func validateRevalidation(scenario Scenario, target TargetCase) string {
	if target.Revalidation == nil {
		return "revalidation_evidence_missing"
	}
	listed := findMembership(scenario.Members, target.Identity)
	if listed == nil {
		return "revalidation_identity_changed"
	}
	r := target.Revalidation
	if !r.ChildrenComplete || r.Children == nil || r.OrganizationID != scenario.Organization.ID || r.TeamID != scenario.Team.ID || !r.ParentID.present || !reflect.DeepEqual(r.ParentID.id, scenario.Team.ParentID) ||
		r.ChildrenComplete != scenario.Team.ChildrenComplete || !sameIDs(r.Children, scenario.Team.Children) {
		return "revalidation_hierarchy_changed"
	}
	if !reflect.DeepEqual(r.Membership, *listed) || r.Membership.UserID != target.Identity.ID || !strings.EqualFold(r.Membership.Login, target.Identity.Login) {
		return "revalidation_membership_changed"
	}
	return ""
}

func scenarioAfterRemoval(scenario Scenario, targets []TargetCase, targetPresent map[int64]bool) Scenario {
	post := scenario
	post.Targets = append([]TargetCase(nil), scenario.Targets...)
	post.Members = make([]MembershipEvidence, 0, len(scenario.Members))
	for _, member := range scenario.Members {
		if isTarget(scenario, member.UserID) && !targetPresent[member.UserID] {
			continue
		}
		post.Members = append(post.Members, member)
	}
	for i := range post.Targets {
		for _, target := range targets {
			if target.Identity.ID == post.Targets[i].Identity.ID && !targetPresent[target.Identity.ID] {
				post.Targets[i].TargetedStatus = http.StatusNotFound
				post.Targets[i].TargetedMembership = nil
				// Revalidation describes membership before the simulated removal.
				post.Targets[i].Revalidation = nil
			}
		}
	}
	return post
}

func targetByID(targets []TargetCase, id int64) (TargetCase, bool) {
	for _, target := range targets {
		if target.Identity.ID == id {
			return target, true
		}
	}
	return TargetCase{}, false
}

func findMembership(members []MembershipEvidence, identity TargetIdentity) *MembershipEvidence {
	for i := range members {
		if members[i].UserID == identity.ID && strings.EqualFold(members[i].Login, identity.Login) {
			return &members[i]
		}
	}
	return nil
}

func statusForMutationResponse(response *http.Response) CaseStatus {
	switch response.StatusCode {
	case http.StatusForbidden, http.StatusFound, http.StatusUnprocessableEntity, http.StatusTooManyRequests:
		return StatusFailed
	case http.StatusNotFound:
		return StatusUncertain
	default:
		if response.StatusCode >= 300 && response.StatusCode < 400 {
			return StatusFailed
		}
		if response.StatusCode >= 400 && response.StatusCode < 500 {
			return StatusFailed
		}
		return StatusUncertain
	}
}

func mutationErrorCode(response *http.Response) string {
	if response == nil {
		return "offline_mutation_response_missing"
	}
	if response.Header.Get("X-GitHub-SSO") != "" {
		return "offline_sso_required"
	}
	return fmt.Sprintf("offline_http_%d", response.StatusCode)
}

func sameIDs(left, right []int64) bool {
	if len(left) != len(right) {
		return false
	}
	a := append([]int64(nil), left...)
	b := append([]int64(nil), right...)
	sort.Slice(a, func(i, j int) bool { return a[i] < a[j] })
	sort.Slice(b, func(i, j int) bool { return b[i] < b[j] })
	return reflect.DeepEqual(a, b)
}

func positiveUniqueIDs(ids []int64) bool {
	seen := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		if _, duplicate := seen[id]; id <= 0 || duplicate {
			return false
		}
		seen[id] = struct{}{}
	}
	return true
}

func intersects(left, right []int64) bool {
	set := make(map[int64]struct{}, len(left))
	for _, id := range left {
		set[id] = struct{}{}
	}
	for _, id := range right {
		if _, ok := set[id]; ok {
			return true
		}
	}
	return false
}
