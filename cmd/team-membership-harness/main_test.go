package main

import (
	"bytes"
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

func TestRunRequiresManifest(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run(nil, &stdout, &stderr); code == 0 || stdout.Len() != 0 || stderr.Len() == 0 {
		t.Fatalf("run without manifest = code %d stdout %q stderr %q", code, stdout.String(), stderr.String())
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
		{"unknown property", "field", strings.NewReplacer(`"schema_version"`, `"`+sentinel+`"`).Replace},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := runModifiedFixture(t, tc.modify)
			if code != 2 || stdout != "" || !strings.Contains(stderr, tc.label) || strings.Contains(stderr, sentinel) {
				t.Errorf("exit %d, stdout empty %t, expected diagnostic %t, disclosed sentinel %t", code, stdout == "", strings.Contains(stderr, tc.label), strings.Contains(stderr, sentinel))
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
