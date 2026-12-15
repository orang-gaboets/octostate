package config_test

import (
	"bytes"
	"net/http"
	"testing"

	configcmd "github.com/orang-gaboets/octostate/cmd/octostate/config"
	"github.com/orang-gaboets/octostate/cmd/octostate/internal/exitcode"
	gitopsconfig "github.com/orang-gaboets/octostate/pkg/gitops/config"
)

type failingTransport struct{ t *testing.T }

func (f failingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	f.t.Fatal("config export made a network request")
	return nil, nil
}

func runExport(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	cmd := configcmd.ExportConfigCmd()
	var out, errBuf bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errBuf)
	cmd.SetArgs(args)
	err = cmd.Execute()
	return out.String(), errBuf.String(), err
}

// Not parallel: it replaces process-wide network and token settings.
func TestExportConfigCmdWritesLibraryExportWithoutCredentialsOrNetwork(t *testing.T) {
	t.Setenv("OCTOSTATE_GITHUB_TOKEN", "ghp_must_not_be_used")
	previous := http.DefaultTransport
	http.DefaultTransport = failingTransport{t}
	t.Cleanup(func() { http.DefaultTransport = previous })

	configDir := t.TempDir()
	writeOrganizationYAML(t, configDir, `
organization: orang-gaboets
members:
  - username: " alice "
    role: member
`)

	stdout, stderr, err := runExport(t, "--config-dir", configDir, "--format", "json")
	if err != nil {
		t.Fatalf("export: %v (stderr %q)", err, stderr)
	}
	cfg, err := gitopsconfig.LoadDir(configDir)
	if err != nil {
		t.Fatal(err)
	}
	want, err := gitopsconfig.ExportJSON(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if stdout != string(want) || stderr != "" {
		t.Fatalf("stdout = %q, stderr = %q; want the library export and no stderr", stdout, stderr)
	}
}

func TestExportConfigCmdInvalidConfigWritesValidationReportToStderrOnly(t *testing.T) {
	t.Parallel()

	configDir := t.TempDir()
	writeOrganizationYAML(t, configDir, `
organization: orang-gaboets
members:
  - username: alice
    role: superuser
`)

	stdout, stderr, err := runExport(t, "--config-dir", configDir)
	if code, ok := exitcode.Code(err); !ok || code != 2 {
		t.Fatalf("exit code = %d, %t (err %v); want 2 like config validate", code, ok, err)
	}
	if stdout != "" {
		t.Fatalf("invalid config wrote to stdout: %q", stdout)
	}
	if report := decodeReport(t, []byte(stderr)); report.Valid || report.Summary.Errors == 0 {
		t.Fatalf("stderr report = %#v, want the validation errors", report)
	}
}

func TestExportConfigCmdLoadFailureExitsOneWithoutStdout(t *testing.T) {
	t.Parallel()

	configDir := t.TempDir()
	writeOrganizationYAML(t, configDir, "organization: [unclosed\n")

	stdout, _, err := runExport(t, "--config-dir", configDir)
	if code, ok := exitcode.Code(err); !ok || code != 1 {
		t.Fatalf("exit code = %d, %t (err %v); want 1 for a load failure", code, ok, err)
	}
	if stdout != "" {
		t.Fatalf("load failure wrote to stdout: %q", stdout)
	}
}

func TestExportConfigCmdRejectsUnsupportedFormat(t *testing.T) {
	t.Parallel()

	configDir := t.TempDir()
	writeOrganizationYAML(t, configDir, "organization: orang-gaboets\n")

	stdout, _, err := runExport(t, "--config-dir", configDir, "--format", "yaml")
	if err == nil || stdout != "" {
		t.Fatalf("export --format yaml = (%q, %v), want an error and no stdout", stdout, err)
	}
}
