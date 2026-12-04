package main

import (
	"bytes"
	"encoding/json"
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
