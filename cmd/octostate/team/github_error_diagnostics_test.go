package team_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bradleyfalzon/ghinstallation/v2"
	gh "github.com/google/go-github/v88/github"
	"github.com/orang-gaboets/octostate/cmd/octostate/internal/auth"
	teamcmd "github.com/orang-gaboets/octostate/cmd/octostate/team"
	ghlogging "github.com/orang-gaboets/octostate/pkg/github/logging"
)

const cliDiagnosticMarker = "SYNTHETIC_SENSITIVE_VALUE"

type failingGetTeamService struct {
	auth.MockTeamsService
	err error
}

func (s failingGetTeamService) GetTeamBySlug(context.Context, string, string) (*gh.Team, *gh.Response, error) {
	return nil, nil, s.err
}

func TestGetTeamCmdOmitsUnsafeGitHubDiagnostics(t *testing.T) {
	reset := time.Date(2026, 12, 28, 18, 0, 0, 0, time.UTC)
	retryAfter := 45 * time.Second
	requestURL := mustCLIURL(t, "https://api.github.test/orgs/o/teams/s?access_token="+cliDiagnosticMarker)
	mintURL := "https://api.github.test/app/installations/7/access_tokens?token=" + cliDiagnosticMarker

	tests := []struct {
		name string
		err  error
		want string
	}{
		{
			name: "primary_rate_limit",
			err: &gh.RateLimitError{
				Rate: gh.Rate{Reset: gh.Timestamp{Time: reset}},
				Response: &http.Response{
					StatusCode: http.StatusForbidden,
					Header:     http.Header{"X-Ratelimit-Reset": []string{strconv.FormatInt(reset.Unix(), 10)}},
					Body:       io.NopCloser(strings.NewReader(`{"message":"` + cliDiagnosticMarker + `"}`)),
					Request:    &http.Request{Method: http.MethodGet, URL: requestURL},
				},
				Message: cliDiagnosticMarker,
			},
			want: "failed to get team o/s: primary rate limit exceeded; status 403 Forbidden; reset 2026-12-28T18:00:00Z",
		},
		{
			name: "secondary_rate_limit",
			err: &gh.AbuseRateLimitError{
				Response: &http.Response{
					StatusCode: http.StatusForbidden,
					Header:     http.Header{"Retry-After": []string{"45"}},
					Body:       io.NopCloser(strings.NewReader(cliDiagnosticMarker)),
					Request:    &http.Request{Method: http.MethodGet, URL: requestURL},
				},
				Message:    cliDiagnosticMarker,
				RetryAfter: &retryAfter,
			},
			want: "failed to get team o/s: secondary rate limit exceeded; status 403 Forbidden; retry after 45s",
		},
		{
			name: "transport",
			err: &url.Error{
				Op:  "Get",
				URL: requestURL.String(),
				Err: errors.New("malformed HTTP status \"" + cliDiagnosticMarker + "\""),
			},
			want: "failed to get team o/s: network request failed",
		},
		{
			name: "installation_token_mint",
			err: &url.Error{
				Op:  "Post",
				URL: requestURL.String(),
				Err: fmt.Errorf("could not refresh installation id 7's token: %w", &ghinstallation.HTTPError{
					Message:        `received non 2xx response status "401 Unauthorized" when fetching ` + mintURL,
					InstallationID: 7,
					Response: &http.Response{
						StatusCode: http.StatusUnauthorized,
						Body:       io.NopCloser(strings.NewReader(`{"message":"` + cliDiagnosticMarker + `"}`)),
					},
				}),
			},
			want: "failed to get team o/s: GitHub App installation token mint failed; status 401 Unauthorized",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var verbose bytes.Buffer
			cmd := teamcmd.GetTeamBySlugCmd(failingGetTeamService{err: tt.err})
			cmd.SetArgs([]string{"--org", "o", "--slug", "s"})
			cmd.SetContext(ghlogging.WithVerbose(context.Background(), true, &verbose))
			cmd.SetErr(&verbose)

			err := cmd.Execute()
			if err == nil {
				t.Fatal("expected command error")
			}
			stderr := fmt.Sprintf("Error: %v\n", err)
			if err.Error() != tt.want {
				t.Fatalf("command error:\n got %q\nwant %q", err.Error(), tt.want)
			}
			for _, output := range []string{err.Error(), stderr, verbose.String()} {
				if strings.Contains(output, cliDiagnosticMarker) || strings.Contains(output, "api.github.test") || strings.Contains(output, "access_token") || strings.Contains(output, "access_tokens") {
					t.Fatalf("CLI diagnostic leaked unsafe text: %q", output)
				}
			}
			if !strings.Contains(verbose.String(), "verbose: get team o/s") {
				t.Fatalf("verbose log = %q, want operation context", verbose.String())
			}
		})
	}
}

func mustCLIURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}
