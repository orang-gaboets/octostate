package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orang-gaboets/octostate/internal/membershipharness"
)

func TestRunEmitsOfflineReportAsJSON(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"--manifest", "../../testdata/team-membership-harness/v1/manifest.json"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run exit code = %d, stderr=%q", code, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty on success", stderr.String())
	}
	var report membershipharness.Report
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("stdout is not a JSON report: %v\n%s", err, stdout.String())
	}
	if len(report.Cases) != 3 {
		t.Fatalf("report case count = %d, want 3", len(report.Cases))
	}
	if report.EvidenceMode != "predecoded_offline_fixture" {
		t.Fatalf("evidence mode = %q, want predecoded_offline_fixture", report.EvidenceMode)
	}
	if strings.Contains(stdout.String(), "synthetic-app-") || strings.Contains(stdout.String(), "synthetic-classic-pat-") || strings.Contains(stdout.String(), "write:org") {
		t.Fatalf("stdout contains credential references: %s", stdout.String())
	}
}

func TestRunRejectsAnyLiveOrCredentialOption(t *testing.T) {
	for _, option := range []string{"--live", "--api-host", "--token", "--app-key-path"} {
		t.Run(option, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run([]string{option, "value", "--manifest", "../../testdata/team-membership-harness/v1/manifest.json"}, &stdout, &stderr)
			if code == 0 || stdout.Len() != 0 || stderr.Len() == 0 {
				t.Fatalf("run(%q) = code %d stdout %q stderr %q, want rejected option", option, code, stdout.String(), stderr.String())
			}
		})
	}
}

func TestRunSanitizesRejectedCredentialArgumentsAndPreservesHelp(t *testing.T) {
	const canary = "ghp_synthetic_do_not_print_1234567890"
	for _, arg := range []string{"--token=" + canary, "--" + canary} {
		var stdout, stderr bytes.Buffer
		code := run([]string{arg}, &stdout, &stderr)
		if code != 2 || stdout.Len() != 0 || stderr.Len() == 0 || strings.Contains(stderr.String(), canary) {
			t.Fatalf("rejected credential argument = code %d stdout %q stderr %q, want sanitized error", code, stdout.String(), stderr.String())
		}
	}

	var stdout, stderr bytes.Buffer
	if code := run([]string{"--help"}, &stdout, &stderr); code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "-manifest") {
		t.Fatalf("help = code %d stdout %q stderr %q, want safe usage on stderr", code, stdout.String(), stderr.String())
	}
}

func TestRunRequiresManifest(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run(nil, &stdout, &stderr); code == 0 || stdout.Len() != 0 || stderr.Len() == 0 {
		t.Fatalf("run without manifest = code %d stdout %q stderr %q", code, stdout.String(), stderr.String())
	}
}

func TestRunDoesNotEchoCredentialShapedManifestPath(t *testing.T) {
	const sentinel = "ghp_synthetic_path_non_disclosing_test"
	path := filepath.Join(t.TempDir(), sentinel)
	var stdout, stderr bytes.Buffer
	code := run([]string{"--manifest", path}, &stdout, &stderr)
	if code != 2 || stdout.Len() != 0 || stderr.Len() == 0 || strings.Contains(stderr.String(), sentinel) {
		t.Fatalf("missing manifest path = code %d stdout %q stderr %q, want safe diagnostic", code, stdout.String(), stderr.String())
	}
}

func TestRunWithCanceledContextEmitsPartialJSONReport(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var stdout, stderr bytes.Buffer
	code := runWithContext(ctx, []string{"--manifest", "../../testdata/team-membership-harness/v1/manifest.json"}, &stdout, &stderr)
	if code != 2 || stderr.Len() == 0 {
		t.Fatalf("runWithContext exit = %d, stderr = %q, want cancellation error and exit 2", code, stderr.String())
	}
	var report membershipharness.Report
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("stdout is not a partial JSON report: %v\n%s", err, stdout.String())
	}
	if len(report.Cases) != 3 {
		t.Fatalf("partial report case count = %d, want 3 unattempted cases", len(report.Cases))
	}
	for _, result := range report.Cases {
		if result.Status != membershipharness.StatusUnattempted || result.Reason != "offline_run_canceled" {
			t.Errorf("case = %#v, want unattempted cancellation result", result)
		}
	}
	if strings.Contains(stdout.String(), "synthetic-app-") || strings.Contains(stdout.String(), "synthetic-classic-pat-") {
		t.Fatalf("partial report contains synthetic credential references: %s", stdout.String())
	}
}

func runModifiedFixture(t *testing.T, modify func(string) string) (int, string, string) {
	t.Helper()
	data, err := os.ReadFile("../../testdata/team-membership-harness/v1/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	modified := modify(string(data))
	if modified == string(data) {
		t.Fatal("fixture modification matched no input")
	}
	path := filepath.Join(t.TempDir(), "manifest.json")
	if err := os.WriteFile(path, []byte(modified), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := run([]string{"--manifest", path}, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func marshalJSONForTest(t *testing.T, value any) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func removeCredentialField(t *testing.T, fixture string, caseIndex int, evidenceField, field string) string {
	t.Helper()
	var manifest map[string]json.RawMessage
	if err := json.Unmarshal([]byte(fixture), &manifest); err != nil {
		t.Fatal(err)
	}
	var cases []map[string]json.RawMessage
	if err := json.Unmarshal(manifest["cases"], &cases); err != nil {
		t.Fatal(err)
	}
	var credential map[string]json.RawMessage
	if err := json.Unmarshal(cases[caseIndex]["credential"], &credential); err != nil {
		t.Fatal(err)
	}
	var evidence map[string]json.RawMessage
	if err := json.Unmarshal(credential[evidenceField], &evidence); err != nil {
		t.Fatal(err)
	}
	if _, exists := evidence[field]; !exists {
		t.Fatalf("fixture has no %s.%s", evidenceField, field)
	}
	delete(evidence, field)
	credential[evidenceField] = marshalJSONForTest(t, evidence)
	cases[caseIndex]["credential"] = marshalJSONForTest(t, credential)
	manifest["cases"] = marshalJSONForTest(t, cases)
	return string(marshalJSONForTest(t, manifest))
}

func removeTargetField(t *testing.T, fixture string, caseIndex int, field string) string {
	t.Helper()
	var manifest map[string]json.RawMessage
	if err := json.Unmarshal([]byte(fixture), &manifest); err != nil {
		t.Fatal(err)
	}
	var cases []map[string]json.RawMessage
	if err := json.Unmarshal(manifest["cases"], &cases); err != nil {
		t.Fatal(err)
	}
	var targets []map[string]json.RawMessage
	if err := json.Unmarshal(cases[caseIndex]["targets"], &targets); err != nil {
		t.Fatal(err)
	}
	if len(targets) == 0 {
		t.Fatal("fixture has no target")
	}
	if _, exists := targets[0][field]; !exists {
		t.Fatalf("fixture has no target field %s", field)
	}
	delete(targets[0], field)
	cases[caseIndex]["targets"] = marshalJSONForTest(t, targets)
	manifest["cases"] = marshalJSONForTest(t, cases)
	return string(marshalJSONForTest(t, manifest))
}

func TestRunReportsMissingCredentialEvidencePerCohort(t *testing.T) {
	cohorts := []membershipharness.CredentialCohort{
		membershipharness.CohortAppAll, membershipharness.CohortAppSelected, membershipharness.CohortClassicPAT,
	}
	for _, tc := range []struct {
		name       string
		caseIndex  int
		credential json.RawMessage
		reason     string
	}{
		{"missing PAT evidence", 2, json.RawMessage(`{"kind":"classic-pat"}`), "pat_credential_evidence_missing"},
		{"missing App evidence", 1, json.RawMessage(`{"kind":"github-app"}`), "app_credential_evidence_missing"},
		{"omitted credential object", 0, nil, "app_credential_evidence_missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := runModifiedFixture(t, func(fixture string) string {
				var manifest struct {
					membershipharness.Manifest
					Cases []map[string]json.RawMessage `json:"cases"`
				}
				if err := json.Unmarshal([]byte(fixture), &manifest); err != nil {
					t.Fatal(err)
				}
				if tc.credential == nil {
					delete(manifest.Cases[tc.caseIndex], "credential")
				} else {
					manifest.Cases[tc.caseIndex]["credential"] = tc.credential
				}
				data, err := json.Marshal(manifest)
				if err != nil {
					t.Fatal(err)
				}
				return string(data)
			})
			if code != 1 || stderr != "" {
				t.Fatalf("exit = %d, stderr = %q, want exit 1 with empty stderr", code, stderr)
			}
			for _, value := range []string{"synthetic-app-", "synthetic-classic-pat-", "write:org", "offline-approval-"} {
				if strings.Contains(stdout, value) {
					t.Error("stdout contains credential or approval evidence")
				}
			}
			var report membershipharness.Report
			if err := json.Unmarshal([]byte(stdout), &report); err != nil {
				t.Fatal(err)
			}
			if len(report.Cases) != len(cohorts) {
				t.Fatalf("report case count = %d, want %d", len(report.Cases), len(cohorts))
			}
			for i, result := range report.Cases {
				if result.Cohort != cohorts[i] || result.ID != string(cohorts[i]) {
					t.Errorf("report case %d identity = %q/%q, want %q", i, result.Cohort, result.ID, cohorts[i])
				}
				if i == tc.caseIndex {
					if result.Status != membershipharness.StatusUnresolved || result.Reason != tc.reason || result.DeleteRequests != 0 || result.RestoreRequests != 0 {
						t.Errorf("case with missing evidence = %#v, want unresolved (%s) with zero writes", result, tc.reason)
					}
				} else if result.Status != membershipharness.StatusSimulatedPass || result.DeleteRequests != 1 || result.RestoreRequests != 1 {
					t.Errorf("independent case = %#v, want simulated pass with one removal and restore", result)
				}
			}
		})
	}
}

func TestRunReportsMissingAppPrincipalIDsPerCohort(t *testing.T) {
	for _, field := range []string{"app_id", "installation_id"} {
		t.Run(field, func(t *testing.T) {
			code, stdout, stderr := runModifiedFixture(t, func(fixture string) string {
				var manifest struct {
					membershipharness.Manifest
					Cases []struct {
						membershipharness.Scenario
						Credential struct {
							Kind membershipharness.CredentialKind `json:"kind"`
							App  map[string]json.RawMessage       `json:"app,omitempty"`
							PAT  json.RawMessage                  `json:"pat,omitempty"`
						} `json:"credential"`
					} `json:"cases"`
				}
				if err := json.Unmarshal([]byte(fixture), &manifest); err != nil {
					t.Fatal(err)
				}
				for i := range manifest.Cases {
					delete(manifest.Cases[i].Credential.App, field)
				}
				data, err := json.Marshal(manifest)
				if err != nil {
					t.Fatal(err)
				}
				return string(data)
			})
			if code != 1 || stderr != "" {
				t.Fatalf("exit = %d, stderr = %q, want exit 1 with empty stderr", code, stderr)
			}
			var report membershipharness.Report
			if err := json.Unmarshal([]byte(stdout), &report); err != nil {
				t.Fatal(err)
			}
			if len(report.Cases) != 3 {
				t.Fatalf("report cases = %d, want 3", len(report.Cases))
			}
			cohorts := []membershipharness.CredentialCohort{
				membershipharness.CohortAppAll, membershipharness.CohortAppSelected, membershipharness.CohortClassicPAT,
			}
			for i, result := range report.Cases {
				if result.Cohort != cohorts[i] || result.ID != string(cohorts[i]) {
					t.Errorf("report case %d identity = %q/%q, want %q", i, result.Cohort, result.ID, cohorts[i])
				}
				if result.Cohort == membershipharness.CohortClassicPAT {
					if result.Status != membershipharness.StatusSimulatedPass || result.DeleteRequests != 1 || result.RestoreRequests != 1 {
						t.Errorf("PAT result = %#v, want simulated pass with one removal and restore", result)
					}
				} else if result.Status != membershipharness.StatusUnresolved || result.Reason != "app_installation_identity_invalid" || result.DeleteRequests != 0 || result.RestoreRequests != 0 {
					t.Errorf("App result = %#v, want unresolved identity with zero writes", result)
				}
			}
		})
	}
}

func TestRunReportsMissingCredentialReferencesPerCohort(t *testing.T) {
	for _, tc := range []struct {
		name          string
		caseIndex     int
		evidenceField string
		field         string
		reason        string
	}{
		{"missing App token reference", 0, "app", "token_ref", "app_credential_reference_missing"},
		{"missing App execution token reference", 0, "app", "execution_token_ref", "app_credential_reference_missing"},
		{"missing PAT execution token reference", 2, "pat", "execution_token_ref", "pat_credential_reference_missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := runModifiedFixture(t, func(fixture string) string {
				return removeCredentialField(t, fixture, tc.caseIndex, tc.evidenceField, tc.field)
			})
			if code != 1 || stderr != "" {
				t.Fatalf("exit = %d, stderr = %q, want exit 1 with empty stderr", code, stderr)
			}
			var report membershipharness.Report
			if err := json.Unmarshal([]byte(stdout), &report); err != nil {
				t.Fatal(err)
			}
			cohorts := []membershipharness.CredentialCohort{
				membershipharness.CohortAppAll,
				membershipharness.CohortAppSelected,
				membershipharness.CohortClassicPAT,
			}
			if len(report.Cases) != len(cohorts) {
				t.Fatalf("report case count = %d, want %d", len(report.Cases), len(cohorts))
			}
			for i, result := range report.Cases {
				if result.Cohort != cohorts[i] || result.ID != string(cohorts[i]) {
					t.Errorf("report case %d identity = %q/%q, want %q", i, result.Cohort, result.ID, cohorts[i])
				}
				if i == tc.caseIndex {
					if result.Status != membershipharness.StatusUnresolved || result.Reason != tc.reason || result.DeleteRequests != 0 || result.RestoreRequests != 0 {
						t.Errorf("missing reference result = %#v, want unresolved with zero writes", result)
					}
				} else if result.Status != membershipharness.StatusSimulatedPass || result.DeleteRequests != 1 || result.RestoreRequests != 1 {
					t.Errorf("independent result = %#v, want simulated pass", result)
				}
			}
		})
	}
}

func TestRunReportsMissingAuthorizationPerCohort(t *testing.T) {
	for _, tc := range []struct {
		name   string
		field  string
		reason string
	}{
		{"missing remove authorization", "authorization", "authorization_evidence_missing"},
		{"missing reset authorization", "reset_authorization", "reset_authorization_evidence_missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := runModifiedFixture(t, func(fixture string) string {
				return removeTargetField(t, fixture, 0, tc.field)
			})
			if code != 1 || stderr != "" {
				t.Fatalf("exit = %d, stderr = %q, want exit 1 with empty stderr", code, stderr)
			}
			var report membershipharness.Report
			if err := json.Unmarshal([]byte(stdout), &report); err != nil {
				t.Fatal(err)
			}
			cohorts := []membershipharness.CredentialCohort{
				membershipharness.CohortAppAll,
				membershipharness.CohortAppSelected,
				membershipharness.CohortClassicPAT,
			}
			if len(report.Cases) != len(cohorts) {
				t.Fatalf("report case count = %d, want %d", len(report.Cases), len(cohorts))
			}
			for i, result := range report.Cases {
				if result.Cohort != cohorts[i] || result.ID != string(cohorts[i]) {
					t.Errorf("report case %d identity = %q/%q, want %q", i, result.Cohort, result.ID, cohorts[i])
				}
				if i == 0 {
					if result.Status != membershipharness.StatusUnresolved || result.Reason != tc.reason || result.DeleteRequests != 0 || result.RestoreRequests != 0 {
						t.Errorf("missing authorization result = %#v, want unresolved with zero writes", result)
					}
				} else if result.Status != membershipharness.StatusSimulatedPass || result.DeleteRequests != 1 || result.RestoreRequests != 1 {
					t.Errorf("independent result = %#v, want simulated pass", result)
				}
			}
		})
	}
}

func TestRunRedactsInvalidManifestDiagnostics(t *testing.T) {
	const sentinel = "offline-private-sentinel"
	for _, tc := range []struct {
		name   string
		label  string
		modify func(string) string
	}{
		{"evaluation time", "evaluation_time", strings.NewReplacer("2026-12-05T04:00:00Z", sentinel).Replace},
		{"duplicate authorization", "authorization ID", strings.NewReplacer("offline-approval-remove-app-all", sentinel, "offline-approval-restore-app-all", sentinel).Replace},
		{"duplicate member", "member login", strings.NewReplacer("offline-member-app-all", sentinel, "offline-control-app-all", sentinel).Replace},
		{"cross-cohort target logins", "target or control login", strings.NewReplacer("offline-member-app-all", sentinel, "offline-member-app-selected", strings.ToUpper(sentinel)).Replace},
		{"cross-cohort control logins", "target or control login", strings.NewReplacer("offline-control-app-all", sentinel, "offline-control-app-selected", strings.ToUpper(sentinel)).Replace},
		{"cross-cohort target and control login", "target or control login", strings.NewReplacer("offline-member-app-all", sentinel, "offline-control-app-selected", strings.ToUpper(sentinel)).Replace},
		{"unknown property", "field", strings.NewReplacer(`"schema_version"`, `"`+sentinel+`"`).Replace},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := runModifiedFixture(t, tc.modify)
			disclosed := strings.Contains(strings.ToLower(stderr), sentinel)
			if code != 2 || stdout != "" || !strings.Contains(stderr, tc.label) || disclosed {
				t.Errorf("exit %d, stdout empty %t, expected diagnostic %t, disclosed sentinel %t", code, stdout == "", strings.Contains(stderr, tc.label), disclosed)
			}
		})
	}
}

func TestRunReportsTargetByIDWithoutDisclosingLogin(t *testing.T) {
	const reference = "synthetic-app-all-reference"
	code, stdout, stderr := runModifiedFixture(t, func(fixture string) string {
		var manifest membershipharness.Manifest
		if err := json.Unmarshal([]byte(fixture), &manifest); err != nil {
			t.Fatal(err)
		}
		manifest.Cases[0].Targets[0].Identity.Login = reference
		data, err := json.Marshal(manifest)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	})
	if code != 1 || stderr != "" || strings.Contains(stdout, reference) {
		t.Fatalf("exit %d, stderr empty %t, disclosed login %t", code, stderr == "", strings.Contains(stdout, reference))
	}
	var report membershipharness.Report
	if err := json.Unmarshal([]byte(stdout), &report); err != nil {
		t.Fatal(err)
	}
	first := report.Cases[0]
	if first.Status != membershipharness.StatusUnresolved || first.Targets[0].UserID != 408000201 {
		t.Errorf("expected unresolved result identifying the numeric target")
	}
}

func TestRunRejectsDuplicateJSONPropertiesBeforeDecoding(t *testing.T) {
	const sentinel = "offline-private-sentinel"
	const token = `"token_ref": "synthetic-app-all-reference"`
	for _, tc := range []struct{ name, old, replacement string }{
		{"nested credential", token, `"token_ref": "` + sentinel + `", ` + token},
		{"case variant credential", token, `"TOKEN_REF": "` + sentinel + `", ` + token},
		{"escaped credential key", token, `"to\u006ben_ref": "` + sentinel + `", ` + token},
		{"unicode case variant credential", token, `"to\u212Aen_ref": "` + sentinel + `", ` + token},
		{"root property", `"schema_version":`, `"schema_version": false, "schema_version":`},
		{"unknown key", `"schema_version":`, `"` + sentinel + `": false, "` + sentinel + `": true, "schema_version":`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := runModifiedFixture(t, func(data string) string {
				return strings.Replace(data, tc.old, tc.replacement, 1)
			})
			if code != 2 || stdout != "" || !strings.Contains(stderr, "duplicate") || strings.Contains(stderr, sentinel) {
				t.Fatalf("exit %d, stdout empty %t, duplicate diagnostic %t, disclosed sentinel %t", code, stdout == "", strings.Contains(stderr, "duplicate"), strings.Contains(stderr, sentinel))
			}
		})
	}
}
