// Package membershipharness implements a deterministic, offline-only
// membership-removal safety harness.
package membershipharness

import (
	"bytes"
	"encoding/json"
	"time"
)

// ManifestSchemaVersion is the version required by offline fixture manifests.
const (
	ManifestSchemaVersion = 1
	apiVersion            = "2022-11-28"
	githubAPIHost         = "https://api.github.com"
	// offlineFixtureOrgID keeps the offline manifest allowlist code-pinned.
	offlineFixtureOrgID    int64 = 408000001
	known247OrgID          int64 = 321418529
	expiryWindow                 = time.Minute
	evidenceModePredecoded       = "predecoded_offline_fixture"
)

// CredentialCohort identifies one isolated credential configuration.
type CredentialCohort string

const (
	// CohortAppAll uses an App installation selected for all repositories.
	CohortAppAll CredentialCohort = "app-all"
	// CohortAppSelected uses an App installation selected for specific repositories.
	CohortAppSelected CredentialCohort = "app-selected"
	// CohortClassicPAT uses a classic personal access token.
	CohortClassicPAT CredentialCohort = "classic-pat"
)

// CredentialKind identifies the synthetic credential evidence in a case.
type CredentialKind string

const (
	// CredentialKindApp identifies GitHub App evidence.
	CredentialKindApp CredentialKind = "github-app"
	// CredentialKindPAT identifies classic PAT evidence.
	CredentialKindPAT CredentialKind = "classic-pat"
)

// CaseStatus describes the result of one offline cohort simulation.
type CaseStatus string

const (
	// StatusSimulatedPass means the synthetic removal, no-op, and reset passed.
	StatusSimulatedPass CaseStatus = "simulated_pass"
	// StatusSatisfiedAbsent means complete evidence showed the target was absent.
	StatusSatisfiedAbsent CaseStatus = "satisfied_absent"
	// StatusIneligible means the fixture violates a safety eligibility rule.
	StatusIneligible CaseStatus = "ineligible"
	// StatusUnresolved means fixture evidence is incomplete or inconsistent.
	StatusUnresolved CaseStatus = "unresolved"
	// StatusFailed means a simulated request returned a fail-stop response.
	StatusFailed CaseStatus = "failed"
	// StatusUncertain means the simulated outcome could not be verified.
	StatusUncertain CaseStatus = "uncertain"
	// StatusUnattempted means cancellation prevented this case from running.
	StatusUnattempted CaseStatus = "unattempted"
)

// TargetStatus describes the outcome for one pinned user identity.
type TargetStatus string

const (
	// TargetSatisfiedAbsent means complete evidence showed no direct membership.
	TargetSatisfiedAbsent TargetStatus = "satisfied_absent"
	// TargetCompleted means the simulated mutation and its postconditions were verified.
	TargetCompleted TargetStatus = "completed"
	// TargetFailed means the simulated removal returned a fail-stop response.
	TargetFailed TargetStatus = "failed"
	// TargetUncertain means the simulated write outcome is unknown.
	TargetUncertain TargetStatus = "uncertain"
	// TargetUnattempted means fail-stop behavior prevented this write.
	TargetUnattempted TargetStatus = "unattempted"
)

// Manifest contains versioned, synthetic inputs for offline simulations.
type Manifest struct {
	SchemaVersion          int        `json:"schema_version"`
	APIHost                string     `json:"api_host"`
	AllowedOrganizationIDs []int64    `json:"allowed_organization_ids"`
	EvaluationTime         time.Time  `json:"evaluation_time"`
	Cases                  []Scenario `json:"cases"`
}

// Scenario describes one isolated credential cohort and its synthetic state.
type Scenario struct {
	ID                   string               `json:"id"`
	Cohort               CredentialCohort     `json:"cohort"`
	Credential           CredentialEvidence   `json:"credential"`
	Organization         OrganizationEvidence `json:"organization"`
	Team                 TeamEvidence         `json:"team"`
	Members              []MembershipEvidence `json:"members"`
	MembersComplete      bool                 `json:"members_complete"`
	RestrictedVisibility *bool                `json:"restricted_visibility"`
	Targets              []TargetCase         `json:"targets"`
	fault                fault
}

// CredentialEvidence holds the credential facts checked during preflight.
type CredentialEvidence struct {
	Kind CredentialKind         `json:"kind"`
	App  *AppCredentialEvidence `json:"app,omitempty"`
	PAT  *PATCredentialEvidence `json:"pat,omitempty"`
}

// AppCredentialEvidence records pinned GitHub App and installation facts.
type AppCredentialEvidence struct {
	AppID                 int64             `json:"app_id"`
	PinnedAppID           int64             `json:"pinned_app_id"`
	InstallationID        int64             `json:"installation_id"`
	PinnedInstallationID  int64             `json:"pinned_installation_id"`
	AccountID             int64             `json:"account_id"`
	AccountType           string            `json:"account_type"`
	Suspended             *bool             `json:"suspended"`
	RepositorySelection   string            `json:"repository_selection"`
	RepositoryIDs         []int64           `json:"repository_ids,omitempty"`
	PinnedRepositoryIDs   []int64           `json:"pinned_repository_ids,omitempty"`
	ExcludedRepositoryIDs []int64           `json:"excluded_repository_ids,omitempty"`
	Permissions           map[string]string `json:"permissions"`
	ExpiresAt             time.Time         `json:"expires_at"`
	TokenRef              string            `json:"token_ref"`
	ExecutionTokenRef     string            `json:"execution_token_ref"`
}

// PATCredentialEvidence records the pinned classic PAT actor, exact team role,
// scope ceiling, synthetic reference, and SSO and expiry facts.
type PATCredentialEvidence struct {
	ActorID                  int64     `json:"actor_id"`
	PinnedActorID            int64     `json:"pinned_actor_id"`
	OrganizationID           int64     `json:"organization_id"`
	ScopesHeader             string    `json:"scopes_header"`
	OrganizationRole         string    `json:"organization_role"`
	OrganizationRoleVerified bool      `json:"organization_role_verified"`
	TeamID                   int64     `json:"team_id"`
	TeamRole                 string    `json:"team_role"`
	TeamRoleVerified         bool      `json:"team_role_verified"`
	TokenRef                 string    `json:"token_ref"`
	ExecutionTokenRef        string    `json:"execution_token_ref"`
	SSORequired              *bool     `json:"sso_required"`
	SSOAuthorized            *bool     `json:"sso_authorized"`
	ExpiresAt                time.Time `json:"expires_at"`
}

// OrganizationEvidence identifies the synthetic organization under test.
type OrganizationEvidence struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
}

// TeamEvidence records team identity, hierarchy, visibility, and management.
type TeamEvidence struct {
	ID                 int64  `json:"id"`
	OrganizationID     int64  `json:"organization_id"`
	Slug               string `json:"slug"`
	CanonicalSlug      string `json:"canonical_slug"`
	ParentFieldPresent bool   `json:"parent_field_present"`
	ParentID           *int64 `json:"parent_id"`
	parentIDPresent    bool
	Children           []int64 `json:"children"`
	ChildrenComplete   bool    `json:"children_complete"`
	Privacy            string  `json:"privacy"`
	ExternalManagement string  `json:"external_management"`
}

// UnmarshalJSON records whether the parent_id property was explicitly supplied.
func (t *TeamEvidence) UnmarshalJSON(data []byte) error {
	type plain TeamEvidence
	var decoded plain
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&decoded); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	*t = TeamEvidence(decoded)
	_, t.parentIDPresent = fields["parent_id"]
	return nil
}

// TargetIdentity pins the numeric GitHub user ID and login together.
type TargetIdentity struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
}

// MembershipEvidence describes the observed organization and team membership.
type MembershipEvidence struct {
	UserID            int64  `json:"user_id"`
	Login             string `json:"login"`
	OrganizationState string `json:"organization_state"`
	OrganizationRole  string `json:"organization_role"`
	TeamState         string `json:"team_state"`
	TeamRole          string `json:"team_role"`
	Inherited         *bool  `json:"inherited"`
}

// TargetCase binds evidence and separate removal/reset authorizations to a user.
type TargetCase struct {
	Identity           TargetIdentity        `json:"identity"`
	TargetedStatus     int                   `json:"targeted_status"`
	TargetedMembership *MembershipEvidence   `json:"targeted_membership,omitempty"`
	Revalidation       *RevalidationEvidence `json:"revalidation,omitempty"`
	Authorization      Authorization         `json:"authorization"`
	ResetAuthorization Authorization         `json:"reset_authorization"`
}

// RevalidationEvidence captures the immediate pre-mutation state comparison.
type RevalidationEvidence struct {
	OrganizationID   int64              `json:"organization_id"`
	TeamID           int64              `json:"team_id"`
	ParentID         observedParentID   `json:"parent_id,omitzero"`
	Children         []int64            `json:"children"`
	ChildrenComplete bool               `json:"children_complete"`
	Membership       MembershipEvidence `json:"membership"`
}

// UnmarshalJSON decodes the immediate revalidation evidence fields.
func (r *RevalidationEvidence) UnmarshalJSON(data []byte) error {
	type plain RevalidationEvidence
	var decoded plain
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&decoded); err != nil {
		return err
	}
	*r = RevalidationEvidence(decoded)
	return nil
}

// observedParentID distinguishes an explicit null (a standalone team) from
// an omitted parent field (unknown hierarchy).
type observedParentID struct {
	id      *int64
	present bool
}

func (p *observedParentID) UnmarshalJSON(data []byte) error {
	if err := json.Unmarshal(data, &p.id); err != nil {
		return err
	}
	p.present = true
	return nil
}

func (p observedParentID) MarshalJSON() ([]byte, error) {
	return json.Marshal(p.id)
}

// Authorization is a synthetic receipt bound to one exact operation.
type Authorization struct {
	ID             string           `json:"id"`
	APIHost        string           `json:"api_host"`
	Cohort         CredentialCohort `json:"cohort"`
	CredentialKind CredentialKind   `json:"credential_kind"`
	CredentialRef  string           `json:"credential_ref"`
	AppID          int64            `json:"app_id,omitempty"`
	InstallationID int64            `json:"installation_id,omitempty"`
	PATActorID     int64            `json:"pat_actor_id,omitempty"`
	OrganizationID int64            `json:"organization_id"`
	TeamID         int64            `json:"team_id"`
	UserID         int64            `json:"user_id"`
	Operation      string           `json:"operation"`
	Effect         string           `json:"effect"`
	WindowStart    time.Time        `json:"window_start"`
	WindowEnd      time.Time        `json:"window_end"`
	ResetPlan      string           `json:"reset_plan"`
}

// Report is the deterministic machine-readable output of an offline run and
// identifies that its read evidence was already decoded from the fixture.
type Report struct {
	SchemaVersion int          `json:"schema_version"`
	EvidenceMode  string       `json:"evidence_mode"`
	Cases         []CaseResult `json:"cases"`
}

// CaseResult reports one credential cohort's simulated safety outcome.
type CaseResult struct {
	ID                string           `json:"id"`
	Cohort            CredentialCohort `json:"cohort"`
	Status            CaseStatus       `json:"status"`
	Reason            string           `json:"reason,omitempty"`
	Targets           []TargetResult   `json:"targets"`
	TargetRemoved     bool             `json:"target_removed"`
	ControlsUnchanged bool             `json:"controls_unchanged"`
	RepeatNoop        bool             `json:"repeat_noop"`
	Restored          bool             `json:"restored"`
	DeleteRequests    int              `json:"delete_requests"`
	RestoreRequests   int              `json:"restore_requests"`
}

// TargetResult reports the result for one numeric user identity.
type TargetResult struct {
	UserID      int64        `json:"user_id"`
	Status      TargetStatus `json:"status"`
	ResetStatus TargetStatus `json:"reset_status"`
}

type fault string

const (
	faultNone                   fault = ""
	faultHTTP403                fault = "http_403"
	faultHTTP404                fault = "http_404"
	faultRedirect               fault = "redirect"
	faultHTTP422                fault = "http_422"
	faultHTTP429                fault = "http_429"
	faultSSO                    fault = "sso"
	faultUnexpectedDeleteStatus fault = "unexpected_delete_status"
	faultTimeoutBeforeCommit    fault = "timeout_before_commit"
	faultTimeoutAfterCommit     fault = "timeout_after_commit"
	faultHTTP403OnSecondTarget  fault = "http_403_on_second_target"
	faultControlChanged         fault = "control_changed"
	faultRestoreHTTP403         fault = "restore_http_403"
	faultRestoreTimeoutBefore   fault = "restore_timeout_before"
	faultRestoreTimeoutAfter    fault = "restore_timeout_after"
	faultControlChangedOnReset  fault = "control_changed_on_reset"
	faultRestore403Second       fault = "restore_403_second"
	faultRestoreSuccessNoCommit fault = "restore_success_no_commit"
	faultRestorePriorChanged    fault = "restore_prior_membership_changed"
	faultControlChangedNoCommit fault = "control_changed_no_restore_commit"
	faultRestoreNoCommitThen403 fault = "restore_no_commit_then_403"
	faultLoginReassigned        fault = "login_reassigned_before_restore"
	faultRestoreWrongMembership fault = "restore_wrong_membership"
	faultIdentityWrongID        fault = "identity_wrong_id"
	faultDeleteLoginReassigned  fault = "delete_login_reassigned"
	faultDeleteIdentityWrongID  fault = "delete_identity_wrong_id"
	faultDeleteSuccessNoCommit  fault = "delete_success_no_commit"
	faultControlSecondDelete    fault = "control_changed_on_second_delete"
	faultSecondTargetChanged    fault = "second_target_changed_before_delete"
)
