package github

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bradleyfalzon/ghinstallation/v2"
	gh "github.com/google/go-github/v88/github"
	githubclient "github.com/orang-gaboets/octostate/pkg/github/client"
)

const diagnosticMarker = "SYNTHETIC_SENSITIVE_VALUE"

func TestWrapErrorRateLimitDiagnosticsOmitUnsafeText(t *testing.T) {
	reset := time.Date(2026, 12, 28, 18, 0, 0, 0, time.UTC)
	retryAfter := 90 * time.Second
	zeroRetry := time.Duration(0)
	requestURL := mustParseURL(t, "https://api.github.test/orgs/o/teams?access_token="+diagnosticMarker+"&per_page=100")

	tests := []struct {
		name string
		err  error
		want string
	}{
		{
			name: "primary_with_reset",
			err: &gh.RateLimitError{
				Rate:     gh.Rate{Reset: gh.Timestamp{Time: reset}},
				Response: diagnosticResponseWithHeader(http.StatusForbidden, requestURL, `{"message":"`+diagnosticMarker+`"}`, "X-RateLimit-Reset", strconv.FormatInt(reset.Unix(), 10)),
				Message:  diagnosticMarker,
			},
			want: "failed to list teams: primary rate limit exceeded; status 403 Forbidden; reset 2026-12-28T18:00:00Z",
		},
		{
			name: "primary_missing_reset",
			err: &gh.RateLimitError{
				Response: diagnosticResponse(http.StatusTooManyRequests, requestURL, diagnosticMarker),
				Message:  diagnosticMarker,
			},
			want: "failed to list teams: primary rate limit exceeded; status 429 Too Many Requests; reset time unavailable",
		},
		{
			name: "primary_local_cooldown",
			err: &gh.RateLimitError{
				Rate:     gh.Rate{Limit: 5000, Remaining: 0, Reset: gh.Timestamp{Time: reset}},
				Response: sdkCooldownResponse(requestURL),
				Message:  "API rate limit of 5000 still exceeded until " + reset.String() + ", not making remote request.",
			},
			want: "failed to list teams: primary rate limit exceeded; status 403 Forbidden; reset 2026-12-28T18:00:00Z; local cooldown, request not sent",
		},
		{
			name: "primary_remote_marker_is_not_cooldown",
			err: &gh.RateLimitError{
				Rate:     gh.Rate{Reset: gh.Timestamp{Time: reset}},
				Response: diagnosticResponseWithHeader(http.StatusForbidden, requestURL, `{"message":"not making remote request"}`, "X-RateLimit-Reset", strconv.FormatInt(reset.Unix(), 10)),
				Message:  "not making remote request",
			},
			want: "failed to list teams: primary rate limit exceeded; status 403 Forbidden; reset 2026-12-28T18:00:00Z",
		},
		{
			name: "secondary_with_retry_after",
			err: &gh.AbuseRateLimitError{
				Response:   diagnosticResponseWithHeader(http.StatusForbidden, requestURL, diagnosticMarker, "Retry-After", "90"),
				Message:    diagnosticMarker,
				RetryAfter: &retryAfter,
			},
			want: "failed to list teams: secondary rate limit exceeded; status 403 Forbidden; retry after 1m30s",
		},
		{
			name: "secondary_missing_retry",
			err: &gh.AbuseRateLimitError{
				Response: diagnosticResponse(http.StatusForbidden, requestURL, diagnosticMarker),
				Message:  diagnosticMarker,
			},
			want: "failed to list teams: secondary rate limit exceeded; status 403 Forbidden; retry timing unavailable",
		},
		{
			name: "secondary_malformed_retry",
			err: &gh.AbuseRateLimitError{
				Response:   diagnosticResponse(http.StatusForbidden, requestURL, diagnosticMarker),
				Message:    diagnosticMarker,
				RetryAfter: &zeroRetry,
			},
			want: "failed to list teams: secondary rate limit exceeded; status 403 Forbidden; retry timing unavailable",
		},
		{
			name: "secondary_local_cooldown",
			err: &gh.AbuseRateLimitError{
				Response:   sdkCooldownResponse(requestURL),
				Message:    "API secondary rate limit exceeded until " + reset.String() + ", not making remote request.",
				RetryAfter: &retryAfter,
			},
			want: "failed to list teams: secondary rate limit exceeded; status 403 Forbidden; SDK cooldown remaining ~1m30s (server timing unverified); local cooldown, request not sent",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := WrapError(tt.err, "failed to list teams")
			if got := err.Error(); got != tt.want {
				t.Fatalf("error text:\n got %q\nwant %q", got, tt.want)
			}
			assertOmitsMarker(t, err.Error())
			assertRateLimitInspection(t, err, tt.err)
		})
	}
}

func TestWrapErrorTransportAndMintDiagnosticsOmitUnsafeText(t *testing.T) {
	requestURL := "https://api.github.test/orgs/o/teams?access_token=" + diagnosticMarker
	mintURL := "https://api.github.test/app/installations/99/access_tokens?token=" + diagnosticMarker

	transportErr := &url.Error{
		Op:  "Get",
		URL: requestURL,
		Err: errors.New("malformed HTTP status code \"" + diagnosticMarker + "\""),
	}
	timeoutErr := &url.Error{
		Op:  "Get",
		URL: requestURL,
		Err: &timeoutError{msg: diagnosticMarker},
	}
	mintErr := &url.Error{
		Op:  "Post",
		URL: requestURL,
		Err: fmt.Errorf("could not refresh installation id 99's token: %w", &ghinstallation.HTTPError{
			Message:        `received non 2xx response status "401 Unauthorized" when fetching ` + mintURL,
			InstallationID: 99,
			Response:       diagnosticResponse(http.StatusUnauthorized, mustParseURL(t, mintURL), `{"message":"`+diagnosticMarker+`"}`),
		}),
	}
	mintNetworkErr := &url.Error{
		Op:  "Post",
		URL: requestURL,
		Err: fmt.Errorf("could not refresh installation id 99's token: %w", &ghinstallation.HTTPError{
			Message:        "could not get access_tokens from GitHub API for installation ID 99: " + diagnosticMarker + " " + mintURL,
			RootCause:      &url.Error{Op: "Post", URL: mintURL, Err: errors.New(diagnosticMarker)},
			InstallationID: 99,
		}),
	}
	mintRateLimitStatusErr := &ghinstallation.HTTPError{
		Message:        `received non 2xx response status "403 Forbidden" when fetching ` + mintURL,
		InstallationID: 99,
		Response:       diagnosticResponse(http.StatusForbidden, mustParseURL(t, mintURL), `{"message":"API rate limit exceeded `+diagnosticMarker+`"}`),
	}

	tests := []struct {
		name string
		err  error
		want string
	}{
		{
			name: "transport",
			err:  transportErr,
			want: "failed to list teams: network request failed",
		},
		{
			name: "timeout",
			err:  timeoutErr,
			want: "failed to list teams: network request timed out",
		},
		{
			name: "mint_http",
			err:  mintErr,
			want: "failed to list teams: GitHub App installation token mint failed; status 401 Unauthorized",
		},
		{
			name: "mint_network",
			err:  mintNetworkErr,
			want: "failed to list teams: GitHub App installation token mint failed; network error",
		},
		{
			name: "mint_forbidden_is_not_classified_as_rate_limit",
			err:  mintRateLimitStatusErr,
			want: "failed to list teams: GitHub App installation token mint failed; status 403 Forbidden",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := WrapError(tt.err, "failed to list teams")
			if got := err.Error(); got != tt.want {
				t.Fatalf("error text:\n got %q\nwant %q", got, tt.want)
			}
			assertOmitsMarker(t, err.Error())
			if strings.Contains(err.Error(), "api.github.test") || strings.Contains(err.Error(), "access_token") {
				t.Fatalf("diagnostic leaked a request URL: %q", err.Error())
			}
			if !unwrapEquals(err, tt.err) {
				t.Fatalf("original error was not preserved through Unwrap")
			}
			switch original := tt.err.(type) {
			case *url.Error:
				var got *url.Error
				if !errors.As(err, &got) || got != original {
					t.Fatalf("typed *url.Error inspection failed")
				}
			case *ghinstallation.HTTPError:
				var got *ghinstallation.HTTPError
				if !errors.As(err, &got) || got != original {
					t.Fatalf("typed HTTPError inspection failed")
				}
			}
			var rateLimitErr *gh.RateLimitError
			if errors.As(err, &rateLimitErr) {
				t.Fatalf("mint or transport failure was classified as RateLimitError")
			}
			if errors.Is(err, ErrUnauthorized) || errors.Is(err, ErrForbidden) {
				t.Fatalf("mint or transport failure inferred an API sentinel: %v", err)
			}
		})
	}
}

func TestWrapErrorLeavesUnrelatedErrorsUnchanged(t *testing.T) {
	unrelated := errors.New("plain failure")
	if got := WrapError(unrelated, "failed to list teams"); got != unrelated {
		t.Fatalf("WrapError changed an unrelated error: %v", got)
	}
	if got := WrapError(context.Canceled, "failed to list teams"); got != context.Canceled {
		t.Fatalf("WrapError changed context cancellation: %v", got)
	}
	if got := WrapError(context.DeadlineExceeded, "failed to list teams"); got != context.DeadlineExceeded {
		t.Fatalf("WrapError changed a deadline: %v", got)
	}
}

func TestWrapErrorSDKRateLimitAndCooldownFromHTTP(t *testing.T) {
	reset := time.Now().Add(30 * time.Minute).UTC().Truncate(time.Second)
	var hits int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if strings.Contains(r.URL.RawQuery, diagnosticMarker) {
			t.Errorf("unexpected marker in test request query")
		}
		w.Header().Set("X-RateLimit-Limit", "5000")
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", fmt.Sprintf("%d", reset.Unix()))
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"message":"`+diagnosticMarker+`"}`)
	}))
	t.Cleanup(server.Close)

	client := githubClientForServer(t, server)
	_, _, first := client.Teams.ListTeams(context.Background(), "o", nil)
	wrapped := WrapError(first, "failed to list teams for organization o")
	if !strings.Contains(wrapped.Error(), "primary rate limit exceeded") {
		t.Fatalf("first call diagnostic = %q", wrapped.Error())
	}
	if !strings.Contains(wrapped.Error(), "reset "+reset.Format(time.RFC3339)) {
		t.Fatalf("first call omitted valid reset: %q", wrapped.Error())
	}
	assertOmitsMarker(t, wrapped.Error())
	if strings.Contains(wrapped.Error(), server.URL) {
		t.Fatalf("first call leaked server URL: %q", wrapped.Error())
	}
	var rateLimitErr *gh.RateLimitError
	if !errors.As(wrapped, &rateLimitErr) {
		t.Fatalf("wrapped SDK rate-limit error lost typed inspection")
	}

	_, _, second := client.Teams.ListTeams(context.Background(), "o", nil)
	cooldown := WrapError(second, "failed to list teams for organization o")
	if hits != 1 {
		t.Fatalf("local cooldown sent another request: hits=%d", hits)
	}
	if !strings.Contains(cooldown.Error(), "local cooldown, request not sent") {
		t.Fatalf("cooldown diagnostic = %q", cooldown.Error())
	}
	assertOmitsMarker(t, cooldown.Error())
}

func TestWrapErrorRemoteRateLimitMarkerIsNotLocalCooldown(t *testing.T) {
	reset := time.Now().Add(30 * time.Minute).UTC().Truncate(time.Second)
	tests := []struct {
		name    string
		handler http.HandlerFunc
		want    string
	}{
		{
			name: "primary",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("X-RateLimit-Limit", "5000")
				w.Header().Set("X-RateLimit-Remaining", "0")
				w.Header().Set("X-RateLimit-Reset", fmt.Sprintf("%d", reset.Unix()))
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"message":"API rate limit exceeded, not making remote request"}`)
			},
			want: "primary rate limit exceeded",
		},
		{
			name: "secondary",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Retry-After", "60")
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"message":"secondary limit, not making remote request","documentation_url":"https://docs.github.com/rest/overview/rate-limits-for-the-rest-api#about-secondary-rate-limits"}`)
			},
			want: "secondary rate limit exceeded",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var hits int
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits++
				tt.handler(w, r)
			}))
			t.Cleanup(server.Close)

			client := githubClientForServer(t, server)
			_, _, err := client.Teams.ListTeams(context.Background(), "o", nil)
			wrapped := WrapError(err, "failed to list teams for organization o")
			if hits != 1 {
				t.Fatalf("first request hits = %d, want 1", hits)
			}
			if !strings.Contains(wrapped.Error(), tt.want) {
				t.Fatalf("first response diagnostic = %q, want %q", wrapped.Error(), tt.want)
			}
			if strings.Contains(wrapped.Error(), "local cooldown") || strings.Contains(wrapped.Error(), "request not sent") {
				t.Fatalf("remote rate limit reported as local cooldown: %q", wrapped.Error())
			}
		})
	}
}

func TestWrapErrorSDKCooldownIdentifiedWithoutExtraRequest(t *testing.T) {
	reset := time.Now().Add(30 * time.Minute).UTC().Truncate(time.Second)
	tests := []struct {
		name    string
		handler http.HandlerFunc
	}{
		{
			name: "primary",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("X-RateLimit-Limit", "5000")
				w.Header().Set("X-RateLimit-Remaining", "0")
				w.Header().Set("X-RateLimit-Reset", fmt.Sprintf("%d", reset.Unix()))
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"message":"API rate limit exceeded"}`)
			},
		},
		{
			name: "secondary",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Retry-After", "60")
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"message":"secondary limit","documentation_url":"https://docs.github.com/rest/overview/rate-limits-for-the-rest-api#about-secondary-rate-limits"}`)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var hits int
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits++
				tt.handler(w, r)
			}))
			t.Cleanup(server.Close)

			client := githubClientForServer(t, server)
			_, _, first := client.Teams.ListTeams(context.Background(), "o", nil)
			firstWrapped := WrapError(first, "failed to list teams for organization o")
			if strings.Contains(firstWrapped.Error(), "local cooldown") {
				t.Fatalf("first response reported as local cooldown: %q", firstWrapped.Error())
			}

			_, _, second := client.Teams.ListTeams(context.Background(), "o", nil)
			cooldown := WrapError(second, "failed to list teams for organization o")
			if hits != 1 {
				t.Fatalf("genuine cooldown sent another request: hits=%d", hits)
			}
			if !strings.Contains(cooldown.Error(), "local cooldown, request not sent") {
				t.Fatalf("cooldown diagnostic = %q", cooldown.Error())
			}
			if tt.name == "primary" && !strings.Contains(cooldown.Error(), "reset "+reset.Format(time.RFC3339)) {
				t.Fatalf("primary cooldown omitted valid reset: %q", cooldown.Error())
			}
			if tt.name == "secondary" && !strings.Contains(cooldown.Error(), "SDK cooldown remaining ~") {
				t.Fatalf("secondary cooldown omitted cached remaining time: %q", cooldown.Error())
			}
			if tt.name == "secondary" && strings.Contains(cooldown.Error(), "retry after") {
				t.Fatalf("secondary cooldown presented cached timing as server retry guidance: %q", cooldown.Error())
			}
		})
	}
}

func TestWrapErrorOverflowRetryAfterCooldownTimingIsUnverified(t *testing.T) {
	var hits int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		w.Header().Set("Retry-After", "18446744134")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"message":"secondary","documentation_url":"https://docs.github.com/rest/overview/rate-limits-for-the-rest-api#about-secondary-rate-limits"}`)
	}))
	t.Cleanup(server.Close)

	client := githubClientForServer(t, server)
	_, _, first := client.Teams.ListTeams(context.Background(), "o", nil)
	firstWrapped := WrapError(first, "failed to list teams for organization o")
	wantFirst := "failed to list teams for organization o: secondary rate limit exceeded; status 403 Forbidden; retry timing unavailable"
	if firstWrapped.Error() != wantFirst {
		t.Fatalf("first diagnostic = %q, want %q", firstWrapped.Error(), wantFirst)
	}

	_, _, second := client.Teams.ListTeams(context.Background(), "o", nil)
	cooldown := WrapError(second, "failed to list teams for organization o")
	if hits != 1 {
		t.Fatalf("overflow cooldown sent another request: hits=%d", hits)
	}
	got := cooldown.Error()
	if !strings.Contains(got, "local cooldown, request not sent") {
		t.Fatalf("second diagnostic omitted local cooldown: %q", got)
	}
	if !strings.Contains(got, "SDK cooldown remaining ~") || !strings.Contains(got, "(server timing unverified)") {
		t.Fatalf("second diagnostic did not label cached SDK cooldown timing: %q", got)
	}
	if strings.Contains(got, "retry after") {
		t.Fatalf("second diagnostic presented cached cooldown timing as server retry guidance: %q", got)
	}
}

func TestWrapErrorRateLimitTimingRejectsUnreliableHeaders(t *testing.T) {
	validReset := time.Now().Add(30 * time.Minute).UTC().Truncate(time.Second)
	tests := []struct {
		name    string
		handler http.HandlerFunc
		want    string
	}{
		{
			name: "primary_valid_reset",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("X-RateLimit-Remaining", "0")
				w.Header().Set("X-RateLimit-Reset", fmt.Sprintf("%d", validReset.Unix()))
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"message":"primary"}`)
			},
			want: "failed to list teams for organization o: primary rate limit exceeded; status 403 Forbidden; reset " + validReset.Format(time.RFC3339),
		},
		{
			name: "primary_negative_reset",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("X-RateLimit-Remaining", "0")
				w.Header().Set("X-RateLimit-Reset", "-1")
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"message":"primary"}`)
			},
			want: "failed to list teams for organization o: primary rate limit exceeded; status 403 Forbidden; reset time unavailable",
		},
		{
			name: "primary_malformed_reset",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("X-RateLimit-Remaining", "0")
				w.Header().Set("X-RateLimit-Reset", "not-a-timestamp")
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"message":"primary"}`)
			},
			want: "failed to list teams for organization o: primary rate limit exceeded; status 403 Forbidden; reset time unavailable",
		},
		{
			name: "primary_unrepresentable_reset",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("X-RateLimit-Remaining", "0")
				w.Header().Set("X-RateLimit-Reset", "253402300800")
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"message":"primary"}`)
			},
			want: "failed to list teams for organization o: primary rate limit exceeded; status 403 Forbidden; reset time unavailable",
		},
		{
			name: "secondary_valid_retry_after",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Retry-After", "60")
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"message":"secondary","documentation_url":"https://docs.github.com/rest/overview/rate-limits-for-the-rest-api#about-secondary-rate-limits"}`)
			},
			want: "failed to list teams for organization o: secondary rate limit exceeded; status 403 Forbidden; retry after 1m0s",
		},
		{
			name: "secondary_negative_retry_after",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Retry-After", "-1")
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"message":"secondary","documentation_url":"https://docs.github.com/rest/overview/rate-limits-for-the-rest-api#about-secondary-rate-limits"}`)
			},
			want: "failed to list teams for organization o: secondary rate limit exceeded; status 403 Forbidden; retry timing unavailable",
		},
		{
			name: "secondary_malformed_retry_after",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Retry-After", "soon")
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"message":"secondary","documentation_url":"https://docs.github.com/rest/overview/rate-limits-for-the-rest-api#about-secondary-rate-limits"}`)
			},
			want: "failed to list teams for organization o: secondary rate limit exceeded; status 403 Forbidden; retry timing unavailable",
		},
		{
			name: "secondary_overflow_retry_after",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Retry-After", "-9223372037")
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"message":"secondary","documentation_url":"https://docs.github.com/rest/overview/rate-limits-for-the-rest-api#about-secondary-rate-limits"}`)
			},
			want: "failed to list teams for organization o: secondary rate limit exceeded; status 403 Forbidden; retry timing unavailable",
		},
		{
			name: "secondary_negative_reset_fallback",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("X-RateLimit-Reset", "-1")
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"message":"secondary","documentation_url":"https://docs.github.com/rest/overview/rate-limits-for-the-rest-api#about-secondary-rate-limits"}`)
			},
			want: "failed to list teams for organization o: secondary rate limit exceeded; status 403 Forbidden; retry timing unavailable",
		},
		{
			name: "secondary_malformed_reset_fallback",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("X-RateLimit-Reset", "later")
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"message":"secondary","documentation_url":"https://docs.github.com/rest/overview/rate-limits-for-the-rest-api#about-secondary-rate-limits"}`)
			},
			want: "failed to list teams for organization o: secondary rate limit exceeded; status 403 Forbidden; retry timing unavailable",
		},
		{
			name: "secondary_unrepresentable_reset_fallback",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("X-RateLimit-Reset", "253402300800")
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"message":"secondary","documentation_url":"https://docs.github.com/rest/overview/rate-limits-for-the-rest-api#about-secondary-rate-limits"}`)
			},
			want: "failed to list teams for organization o: secondary rate limit exceeded; status 403 Forbidden; retry timing unavailable",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(tt.handler)
			t.Cleanup(server.Close)
			client := githubClientForServer(t, server)
			_, _, err := client.Teams.ListTeams(context.Background(), "o", nil)
			wrapped := WrapError(err, "failed to list teams for organization o")
			if wrapped.Error() != tt.want {
				t.Fatalf("got %q, want %q", wrapped.Error(), tt.want)
			}
		})
	}
}

func TestWrapErrorSDKSecondaryRateLimitWithoutTiming(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"message":"`+diagnosticMarker+`","documentation_url":"https://docs.github.com/rest/overview/rate-limits-for-the-rest-api#about-secondary-rate-limits"}`)
	}))
	t.Cleanup(server.Close)

	client := githubClientForServer(t, server)
	_, _, err := client.Teams.ListTeams(context.Background(), "o", nil)
	wrapped := WrapError(err, "failed to list teams for organization o")
	want := "failed to list teams for organization o: secondary rate limit exceeded; status 403 Forbidden; retry timing unavailable"
	if wrapped.Error() != want {
		t.Fatalf("got %q, want %q", wrapped.Error(), want)
	}
	assertOmitsMarker(t, wrapped.Error())
	var abuse *gh.AbuseRateLimitError
	if !errors.As(wrapped, &abuse) {
		t.Fatalf("wrapped secondary rate-limit error lost typed inspection")
	}
}

func TestWrapErrorSDKTransportFailureOmitsURLAndUpstreamText(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		conn, acceptErr := ln.Accept()
		if acceptErr != nil {
			return
		}
		buf := make([]byte, 4096)
		_, _ = conn.Read(buf)
		_, _ = fmt.Fprintf(conn, "HTTP/1.1 %s\r\n\r\n", diagnosticMarker)
		_ = conn.Close()
	}()

	base := "http://" + ln.Addr().String() + "/"
	client, err := gh.NewClient(gh.WithURLs(&base, &base))
	if err != nil {
		t.Fatal(err)
	}
	_, _, callErr := client.Teams.ListTeams(context.Background(), "o", nil)
	wrapped := WrapError(callErr, "failed to list teams for organization o")
	if wrapped.Error() != "failed to list teams for organization o: network request failed" {
		t.Fatalf("transport diagnostic = %q", wrapped.Error())
	}
	assertOmitsMarker(t, wrapped.Error())
	if strings.Contains(wrapped.Error(), ln.Addr().String()) {
		t.Fatalf("transport diagnostic leaked host: %q", wrapped.Error())
	}
	var urlErr *url.Error
	if !errors.As(wrapped, &urlErr) {
		t.Fatalf("wrapped transport error lost *url.Error inspection")
	}
}

func TestWrapErrorAppMintFailureOmitsURLAndBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/access_tokens") {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"message":"`+diagnosticMarker+`"}`)
			return
		}
		t.Errorf("resource request should not run after mint failure: %s", r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)

	client := appClientForServer(t, server)
	_, _, err := client.Teams.ListTeams(context.Background(), "o", nil)
	wrapped := WrapError(err, "failed to list teams for organization o")
	if !strings.Contains(wrapped.Error(), "GitHub App installation token mint failed") {
		t.Fatalf("mint diagnostic = %q", wrapped.Error())
	}
	if !strings.Contains(wrapped.Error(), "status 401 Unauthorized") {
		t.Fatalf("mint diagnostic omitted status: %q", wrapped.Error())
	}
	assertOmitsMarker(t, wrapped.Error())
	if strings.Contains(wrapped.Error(), server.URL) || strings.Contains(wrapped.Error(), "access_tokens") {
		t.Fatalf("mint diagnostic leaked URL: %q", wrapped.Error())
	}
	var httpErr *ghinstallation.HTTPError
	if !errors.As(wrapped, &httpErr) {
		t.Fatalf("wrapped mint error lost HTTPError inspection")
	}
	var rateLimitErr *gh.RateLimitError
	if errors.As(wrapped, &rateLimitErr) {
		t.Fatalf("mint failure was classified as RateLimitError")
	}
}

func diagnosticResponse(status int, requestURL *url.URL, body string) *http.Response {
	return diagnosticResponseWithHeader(status, requestURL, body, "Authorization", "Bearer "+diagnosticMarker)
}

func diagnosticResponseWithHeader(status int, requestURL *url.URL, body, key, value string) *http.Response {
	return &http.Response{
		Status:        strconv.Itoa(status) + " " + http.StatusText(status),
		StatusCode:    status,
		Proto:         "HTTP/1.1",
		Body:          io.NopCloser(strings.NewReader(body)),
		ContentLength: int64(len(body)),
		Header:        http.Header{http.CanonicalHeaderKey(key): []string{value}},
		Request:       &http.Request{Method: http.MethodGet, URL: requestURL},
	}
}

func sdkCooldownResponse(requestURL *url.URL) *http.Response {
	return &http.Response{
		Status:     http.StatusText(http.StatusForbidden),
		StatusCode: http.StatusForbidden,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader("")),
		Request:    &http.Request{Method: http.MethodGet, URL: requestURL},
	}
}

func mustParseURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func assertOmitsMarker(t *testing.T, text string) {
	t.Helper()
	if strings.Contains(text, diagnosticMarker) {
		t.Fatalf("diagnostic leaked synthetic marker: %q", text)
	}
}

func assertRateLimitInspection(t *testing.T, wrapped, original error) {
	t.Helper()
	var originalRate *gh.RateLimitError
	if errors.As(original, &originalRate) {
		var got *gh.RateLimitError
		if !errors.As(wrapped, &got) || got != originalRate {
			t.Fatalf("typed RateLimitError inspection failed")
		}
		return
	}
	var originalAbuse *gh.AbuseRateLimitError
	if errors.As(original, &originalAbuse) {
		var got *gh.AbuseRateLimitError
		if !errors.As(wrapped, &got) || got != originalAbuse {
			t.Fatalf("typed AbuseRateLimitError inspection failed")
		}
	}
}

func unwrapEquals(err, target error) bool {
	for err != nil {
		if err == target {
			return true
		}
		err = errors.Unwrap(err)
	}
	return false
}

func githubClientForServer(t *testing.T, server *httptest.Server) *gh.Client {
	t.Helper()
	base := server.URL + "/"
	client, err := gh.NewClient(gh.WithHTTPClient(server.Client()), gh.WithURLs(&base, &base))
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func appClientForServer(t *testing.T, server *httptest.Server) *gh.Client {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	tr, err := ghinstallation.New(http.DefaultTransport, 1, 2, pemBytes)
	if err != nil {
		t.Fatal(err)
	}
	tr.BaseURL = server.URL
	base := server.URL + "/"
	client, err := gh.NewClient(gh.WithHTTPClient(&http.Client{Transport: tr, Timeout: githubclient.DefaultTimeout}), gh.WithURLs(&base, &base))
	if err != nil {
		t.Fatal(err)
	}
	return client
}

type timeoutError struct {
	msg string
}

func (e *timeoutError) Error() string   { return e.msg }
func (e *timeoutError) Timeout() bool   { return true }
func (e *timeoutError) Temporary() bool { return true }
