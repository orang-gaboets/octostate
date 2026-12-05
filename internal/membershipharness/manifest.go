package membershipharness

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"
)

const maxManifestBytes = 1 << 20

// DecodeManifest decodes a versioned offline fixture manifest and rejects
// unknown fields so credential material cannot be smuggled into the harness.
func DecodeManifest(r io.Reader) (Manifest, error) {
	if r == nil {
		return Manifest{}, errors.New("manifest reader is nil")
	}
	data, err := io.ReadAll(io.LimitReader(r, maxManifestBytes+1))
	if err != nil {
		return Manifest{}, fmt.Errorf("read offline manifest: %w", err)
	}
	if len(data) > maxManifestBytes {
		return Manifest{}, errors.New("offline manifest exceeds 1 MiB limit")
	}
	// Check syntax (including the decoder's nesting limit) and require exactly one value.
	if !json.Valid(data) {
		return Manifest{}, errors.New("invalid offline manifest JSON")
	}
	keys := json.NewDecoder(bytes.NewReader(data))
	keys.UseNumber()
	if err := checkUniqueFields(keys); err != nil {
		return Manifest{}, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var wire struct {
		Manifest
		EvaluationTime json.RawMessage `json:"evaluation_time"`
	}
	if err := dec.Decode(&wire); err != nil {
		// Decoder errors can quote arbitrary property names and timestamp values.
		return Manifest{}, errors.New("offline manifest contains an invalid field or value")
	}
	manifest := wire.Manifest
	if wire.EvaluationTime != nil {
		if err := json.Unmarshal(wire.EvaluationTime, &manifest.EvaluationTime); err != nil {
			return Manifest{}, errors.New("offline manifest evaluation_time is invalid")
		}
	}
	if err := manifest.Validate(); err != nil {
		return Manifest{}, err
	}
	return manifest, nil
}

// checkUniqueFields consumes one value, keeping a separate set of names per
// object. Fold property names because encoding/json matches struct tags with
// Unicode simple case folding.
func checkUniqueFields(dec *json.Decoder) error {
	token, err := dec.Token()
	if err != nil {
		return errors.New("invalid offline manifest JSON value")
	}
	if token != json.Delim('{') && token != json.Delim('[') {
		return nil
	}
	names := make(map[string]struct{})
	for dec.More() {
		if token == json.Delim('{') {
			key, err := dec.Token()
			name, ok := key.(string)
			if err != nil || !ok {
				return errors.New("invalid offline manifest property")
			}
			name = strings.Map(foldPropertyRune, name)
			if _, exists := names[name]; exists {
				return errors.New("offline manifest contains a duplicate property")
			}
			names[name] = struct{}{}
		}
		if err := checkUniqueFields(dec); err != nil {
			return err
		}
	}
	if _, err := dec.Token(); err != nil {
		return errors.New("invalid offline manifest JSON container")
	}
	return nil
}

// Each simple-fold cycle wraps to its smallest rune.
func foldPropertyRune(r rune) rune {
	for {
		next := unicode.SimpleFold(r)
		if next <= r {
			return next
		}
		r = next
	}
}

// LoadManifest reads a local, versioned fixture file. It never resolves a URL.
func LoadManifest(path string) (Manifest, error) {
	if strings.TrimSpace(path) == "" {
		return Manifest{}, errors.New("manifest path is required")
	}
	f, err := os.Open(path)
	if err != nil {
		return Manifest{}, fmt.Errorf("open offline manifest: %w", err)
	}
	defer func() { _ = f.Close() }()
	return DecodeManifest(f)
}

// Validate checks manifest integrity and the safety of supplied fixture references.
func (m Manifest) Validate() error {
	if m.SchemaVersion != ManifestSchemaVersion {
		return fmt.Errorf("unsupported offline manifest schema version %d", m.SchemaVersion)
	}
	if m.APIHost != githubAPIHost {
		return fmt.Errorf("offline manifest API host must be %s", githubAPIHost)
	}
	if m.EvaluationTime.IsZero() {
		return errors.New("offline manifest evaluation_time is required")
	}
	if err := validateOrganizationAllowlist(m.AllowedOrganizationIDs); err != nil {
		return err
	}
	return validateCases(m.Cases)
}

func validateOrganizationAllowlist(ids []int64) error {
	if len(ids) == 0 {
		return errors.New("offline manifest test organization allowlist is empty")
	}
	allowed := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		if id <= 0 || id == known247OrgID {
			return fmt.Errorf("offline manifest contains forbidden organization ID %d", id)
		}
		if _, exists := allowed[id]; exists {
			return fmt.Errorf("offline manifest repeats organization ID %d", id)
		}
		allowed[id] = struct{}{}
	}
	return nil
}

func validateCases(cases []Scenario) error {
	if len(cases) == 0 {
		return errors.New("offline manifest contains no credential cases")
	}
	caseIDs := make(map[string]struct{}, len(cases))
	cohorts := make(map[CredentialCohort]struct{}, 3)
	authorizationIDs := make(map[string]struct{})
	teamIDs := make(map[int64]string, len(cases))
	fixtureUserIDs := make(map[int64]string)
	fixtureUserLogins := make(map[string]string)
	organizationLoginsByID := make(map[int64]string)
	organizationIDsByLogin := make(map[string]int64)
	for _, scenario := range cases {
		if err := validateScenario(scenario, caseIDs, cohorts, authorizationIDs, teamIDs, fixtureUserIDs, fixtureUserLogins); err != nil {
			return err
		}
		if err := recordOrganizationIdentity(scenario, organizationLoginsByID, organizationIDsByLogin); err != nil {
			return err
		}
	}
	if err := validateCohortPrincipalIDs(cases, fixtureUserIDs); err != nil {
		return err
	}
	if len(cohorts) != 3 {
		return errors.New("offline manifest must include App-all, App-selected, and classic PAT cohorts independently")
	}
	return nil
}

func recordOrganizationIdentity(scenario Scenario, loginsByID map[int64]string, idsByLogin map[string]int64) error {
	login := strings.ToLower(strings.TrimSpace(scenario.Organization.Login))
	if !validLogin(login) {
		return nil
	}
	if previous, exists := loginsByID[scenario.Organization.ID]; exists && previous != login {
		return errors.New("offline manifest has conflicting organization identities")
	}
	if previous, exists := idsByLogin[login]; exists && previous != scenario.Organization.ID {
		return errors.New("offline manifest has conflicting organization identities")
	}
	loginsByID[scenario.Organization.ID] = login
	idsByLogin[login] = scenario.Organization.ID
	return nil
}

func validateCohortPrincipalIDs(cases []Scenario, fixtureUserIDs map[int64]string) error {
	appIDs := make(map[int64]string, 2)
	installationIDs := make(map[int64]string, 2)
	credentialRefs := make(map[string]string, len(cases))
	for _, scenario := range cases {
		var credentialRef string
		switch scenario.Cohort {
		case CohortAppAll, CohortAppSelected:
			app := scenario.Credential.App
			if app == nil {
				continue
			}
			if app.AppID > 0 {
				if previous, exists := appIDs[app.AppID]; exists {
					return fmt.Errorf("offline manifest cases %q and %q reuse an App ID", previous, scenario.ID)
				}
				appIDs[app.AppID] = scenario.ID
			}
			if app.InstallationID > 0 {
				if previous, exists := installationIDs[app.InstallationID]; exists {
					return fmt.Errorf("offline manifest cases %q and %q reuse an installation ID", previous, scenario.ID)
				}
				installationIDs[app.InstallationID] = scenario.ID
			}
			credentialRef = app.TokenRef
		case CohortClassicPAT:
			pat := scenario.Credential.PAT
			if pat == nil {
				continue
			}
			if owner, exists := fixtureUserIDs[pat.ActorID]; exists && owner != scenario.ID {
				return fmt.Errorf("offline manifest PAT actor in case %q reuses fixture user ID from case %q", scenario.ID, owner)
			}
			if _, target := targetIdentityByID(scenario.Targets, pat.ActorID); target {
				return fmt.Errorf("offline manifest case %q PAT actor must be separate from target identities", scenario.ID)
			}
			credentialRef = pat.TokenRef
		}
		if previous, exists := credentialRefs[credentialRef]; credentialRef != "" && exists {
			return fmt.Errorf("offline manifest cases %q and %q reuse a credential reference", previous, scenario.ID)
		}
		if credentialRef != "" {
			credentialRefs[credentialRef] = scenario.ID
		}
	}
	return nil
}

func targetIdentityByID(targets []TargetCase, id int64) (TargetIdentity, bool) {
	for _, target := range targets {
		if target.Identity.ID == id {
			return target.Identity, true
		}
	}
	return TargetIdentity{}, false
}

func validateScenario(scenario Scenario, caseIDs map[string]struct{}, cohorts map[CredentialCohort]struct{}, authorizationIDs map[string]struct{}, teamIDs, fixtureUserIDs map[int64]string, fixtureUserLogins map[string]string) error {
	if strings.TrimSpace(scenario.ID) == "" {
		return errors.New("offline manifest case ID is empty")
	}
	if _, exists := caseIDs[scenario.ID]; exists {
		return fmt.Errorf("offline manifest repeats case ID %q", scenario.ID)
	}
	caseIDs[scenario.ID] = struct{}{}
	if scenario.Cohort != CohortAppAll && scenario.Cohort != CohortAppSelected && scenario.Cohort != CohortClassicPAT {
		return errors.New("offline manifest has unsupported credential cohort")
	}
	if scenario.ID != string(scenario.Cohort) {
		return fmt.Errorf("offline manifest case ID must match credential cohort %q", scenario.Cohort)
	}
	if _, exists := cohorts[scenario.Cohort]; exists {
		return fmt.Errorf("offline manifest repeats credential cohort %q", scenario.Cohort)
	}
	cohorts[scenario.Cohort] = struct{}{}
	if scenario.Organization.ID <= 0 || scenario.Team.ID <= 0 || scenario.Team.OrganizationID <= 0 {
		return fmt.Errorf("offline manifest case %q has invalid pinned resource IDs", scenario.ID)
	}
	if previous, exists := teamIDs[scenario.Team.ID]; exists {
		return fmt.Errorf("offline manifest cases %q and %q reuse a team ID", previous, scenario.ID)
	}
	teamIDs[scenario.Team.ID] = scenario.ID
	login := strings.ToLower(strings.TrimSpace(scenario.Organization.Login))
	if login == "orang-gaboets" || login == "octostate-test" || scenario.Organization.ID == known247OrgID {
		return fmt.Errorf("offline manifest case %q targets a forbidden organization", scenario.ID)
	}
	if !validLogin(scenario.Team.Slug) {
		return fmt.Errorf("offline manifest case %q has an invalid team slug", scenario.ID)
	}
	if len(scenario.Targets) == 0 {
		return fmt.Errorf("offline manifest case %q has no pinned target identities", scenario.ID)
	}
	targetIDs := make(map[int64]struct{}, len(scenario.Targets))
	targetLogins := make(map[string]struct{}, len(scenario.Targets))
	for _, target := range scenario.Targets {
		if err := validateTarget(scenario.ID, target, targetIDs, targetLogins, authorizationIDs); err != nil {
			return err
		}
		if err := recordFixtureUser(scenario.ID, target.Identity.ID, target.Identity.Login, fixtureUserIDs, fixtureUserLogins); err != nil {
			return err
		}
	}
	if err := validateMemberIdentities(scenario); err != nil {
		return err
	}
	for _, member := range scenario.Members {
		if err := recordFixtureUser(scenario.ID, member.UserID, member.Login, fixtureUserIDs, fixtureUserLogins); err != nil {
			return err
		}
	}
	if err := validateSyntheticCredential(scenario); err != nil {
		return fmt.Errorf("offline manifest case %q: %w", scenario.ID, err)
	}
	return nil
}

func recordFixtureUser(caseID string, id int64, login string, ids map[int64]string, logins map[string]string) error {
	if previous, exists := ids[id]; exists && previous != caseID {
		return fmt.Errorf("offline manifest cases %q and %q reuse a target or control user ID", previous, caseID)
	}
	login = strings.ToLower(login)
	if previous, exists := logins[login]; exists && previous != caseID {
		return fmt.Errorf("offline manifest cases %q and %q reuse a target or control login", previous, caseID)
	}
	ids[id] = caseID
	logins[login] = caseID
	return nil
}

func validateMemberIdentities(scenario Scenario) error {
	memberIDs := make(map[int64]struct{}, len(scenario.Members))
	memberLogins := make(map[string]struct{}, len(scenario.Members))
	for _, member := range scenario.Members {
		if member.UserID <= 0 || !validLogin(member.Login) {
			return fmt.Errorf("offline manifest case %q has an invalid listed member identity", scenario.ID)
		}
		if _, exists := memberIDs[member.UserID]; exists {
			return fmt.Errorf("offline manifest case %q repeats listed member ID %d", scenario.ID, member.UserID)
		}
		login := strings.ToLower(member.Login)
		if _, exists := memberLogins[login]; exists {
			return fmt.Errorf("offline manifest case %q repeats listed member login", scenario.ID)
		}
		memberIDs[member.UserID] = struct{}{}
		memberLogins[login] = struct{}{}
	}
	return nil
}

func validateTarget(caseID string, target TargetCase, targetIDs map[int64]struct{}, targetLogins, authorizationIDs map[string]struct{}) error {
	if target.Identity.ID <= 0 || !validLogin(target.Identity.Login) {
		return fmt.Errorf("offline manifest case %q has an invalid target identity", caseID)
	}
	if _, exists := targetIDs[target.Identity.ID]; exists {
		return fmt.Errorf("offline manifest case %q repeats target ID %d", caseID, target.Identity.ID)
	}
	login := strings.ToLower(target.Identity.Login)
	if _, exists := targetLogins[login]; exists {
		return fmt.Errorf("offline manifest case %q repeats target login", caseID)
	}
	targetIDs[target.Identity.ID] = struct{}{}
	targetLogins[login] = struct{}{}
	for _, authorization := range []Authorization{target.Authorization, target.ResetAuthorization} {
		if authorization.CredentialRef != "" && !validSyntheticTokenRef(authorization.CredentialRef) {
			return fmt.Errorf("offline manifest case %q: authorization credential reference must be a non-secret synthetic identifier", caseID)
		}
		if strings.TrimSpace(authorization.ID) == "" {
			continue
		}
		if _, exists := authorizationIDs[authorization.ID]; exists {
			return errors.New("offline manifest repeats authorization ID")
		}
		authorizationIDs[authorization.ID] = struct{}{}
	}
	return nil
}

func validateSyntheticCredential(s Scenario) error {
	credential := s.Credential
	if credential == (CredentialEvidence{}) {
		// An omitted credential object decodes to the zero value.
		return nil
	}
	switch s.Cohort {
	case CohortAppAll, CohortAppSelected:
		if credential.Kind != CredentialKindApp || credential.PAT != nil {
			return errors.New("app cohort must contain only synthetic App evidence")
		}
		if credential.App == nil {
			return nil
		}
		if credential.App.TokenRef != "" && !validSyntheticTokenRef(credential.App.TokenRef) {
			return errors.New("app token reference must be a non-secret synthetic identifier")
		}
		if credential.App.ExecutionTokenRef != "" && !validSyntheticTokenRef(credential.App.ExecutionTokenRef) {
			return errors.New("app execution token reference must be a non-secret synthetic identifier")
		}
	case CohortClassicPAT:
		if credential.Kind != CredentialKindPAT || credential.App != nil {
			return errors.New("classic PAT cohort must contain only synthetic PAT evidence")
		}
		if credential.PAT == nil {
			return nil
		}
		if credential.PAT.TokenRef != "" && !validSyntheticTokenRef(credential.PAT.TokenRef) {
			return errors.New("PAT token reference must be a non-secret synthetic identifier")
		}
		if credential.PAT.ExecutionTokenRef != "" && !validSyntheticTokenRef(credential.PAT.ExecutionTokenRef) {
			return errors.New("PAT execution token reference must be a non-secret synthetic identifier")
		}
	default:
		return errors.New("unsupported credential cohort")
	}
	return nil
}

func validSyntheticTokenRef(value string) bool {
	if !strings.HasPrefix(value, "synthetic-") || len(value) <= len("synthetic-") || len(value) > 80 {
		return false
	}
	for _, r := range value[len("synthetic-"):] {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			continue
		}
		return false
	}
	return true
}

func validLogin(value string) bool {
	if len(value) == 0 || len(value) > 39 {
		return false
	}
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' {
			continue
		}
		return false
	}
	return true
}
