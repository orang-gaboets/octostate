package main

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	gh "github.com/google/go-github/v88/github"
	"github.com/orang-gaboets/octostate/cmd/octostate/internal/exitcode"
	"github.com/orang-gaboets/octostate/pkg/github"
)

func TestRunReturnsZeroWhenExecuteSucceeds(t *testing.T) {
	restore := setMainTestHooks(
		func() error { return nil },
		func() io.Writer { t.Fatal("stderrFn should not be called for successful execution"); return nil },
		func(int) { t.Fatal("exitFn should not be called by run") },
	)
	defer restore()

	code := run()
	if code != 0 {
		t.Fatalf("expected exit code 0, got %d", code)
	}
}

func TestRunReturnsTypedExitCode(t *testing.T) {
	restore := setMainTestHooks(
		func() error { return exitcode.New(2, errors.New("invalid config")) },
		func() io.Writer { t.Fatal("stderrFn should not be called for typed exit errors"); return nil },
		func(int) { t.Fatal("exitFn should not be called by run") },
	)
	defer restore()

	code := run()
	if code != 2 {
		t.Fatalf("expected exit code 2, got %d", code)
	}
}

func TestRunFallsBackToExitCodeOneForRegularErrors(t *testing.T) {
	sentinel := errors.New("boom")

	var stderr bytes.Buffer
	restore := setMainTestHooks(
		func() error { return sentinel },
		func() io.Writer { return &stderr },
		func(int) { t.Fatal("exitFn should not be called by run") },
	)
	defer restore()

	code := run()
	if code != 1 {
		t.Fatalf("expected fallback exit code 1, got %d", code)
	}
	if !strings.Contains(stderr.String(), "Error: boom") {
		t.Fatalf("expected stderr to contain error line, got %q", stderr.String())
	}
}

func TestRunPrintsSafeGitHubDiagnosticsAndKeepsExitCode(t *testing.T) {
	const marker = "SYNTHETIC_SENSITIVE_VALUE"
	err := github.WrapError(&gh.RateLimitError{
		Response: &http.Response{
			StatusCode: http.StatusForbidden,
			Body:       io.NopCloser(strings.NewReader(`{"message":"` + marker + `"}`)),
			Request: &http.Request{
				Method: http.MethodGet,
				URL:    &url.URL{Scheme: "https", Host: "api.github.test", Path: "/orgs/o/teams", RawQuery: "access_token=" + marker},
			},
		},
		Message: marker,
	}, "failed to list teams for organization o")

	var stderr bytes.Buffer
	restore := setMainTestHooks(
		func() error { return err },
		func() io.Writer { return &stderr },
		func(int) { t.Fatal("exitFn should not be called by run") },
	)
	defer restore()

	code := run()
	if code != 1 {
		t.Fatalf("expected fallback exit code 1, got %d", code)
	}
	got := stderr.String()
	if !strings.Contains(got, "Error: failed to list teams for organization o: primary rate limit exceeded; status 403 Forbidden; reset time unavailable") {
		t.Fatalf("stderr = %q, want safe rate-limit diagnostic", got)
	}
	if strings.Contains(got, marker) || strings.Contains(got, "api.github.test") || strings.Contains(got, "access_token") {
		t.Fatalf("stderr leaked unsafe GitHub diagnostic text: %q", got)
	}
}

func TestRunWithCobraRequiredFlagErrorPrintsSingleLine(t *testing.T) {
	restore := setMainTestHooks(
		func() error {
			cmd := newRootCmd()
			cmd.SetArgs([]string{"config", "validate"})
			return cmd.Execute()
		},
		func() io.Writer { return &bytes.Buffer{} },
		func(int) { t.Fatal("exitFn should not be called by run") },
	)
	defer restore()

	var stderr bytes.Buffer
	stderrRestore := setMainStderr(&stderr)
	defer stderrRestore()

	code := run()
	if code != 1 {
		t.Fatalf("expected fallback exit code 1, got %d", code)
	}

	line := strings.TrimSpace(stderr.String())
	if line != `Error: required flag(s) "config-dir" not set` {
		t.Fatalf("unexpected stderr line: %q", line)
	}
}

func setMainTestHooks(
	execute func() error,
	stderr func() io.Writer,
	exit func(int),
) func() {
	originalExecute := executeFn
	originalStderr := stderrFn
	originalExit := exitFn

	executeFn = execute
	stderrFn = stderr
	exitFn = exit

	return func() {
		executeFn = originalExecute
		stderrFn = originalStderr
		exitFn = originalExit
	}
}

func setMainStderr(w io.Writer) func() {
	originalStderr := stderrFn
	stderrFn = func() io.Writer { return w }
	return func() {
		stderrFn = originalStderr
	}
}
