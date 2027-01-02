package github

import (
	"context"
	"errors"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/bradleyfalzon/ghinstallation/v2"
	gh "github.com/google/go-github/v88/github"
)

const (
	maxRFC3339Year    = 9999
	maxRetryAfterSecs = math.MaxInt64 / int64(time.Second)
)

// diagnosticError is a reviewed presentation of a GitHub client failure.
// Error omits untrusted upstream text; Unwrap keeps the original error for
// errors.Is and errors.As.
type diagnosticError struct {
	text string
	err  error
}

func (e *diagnosticError) Error() string { return e.text }

func (e *diagnosticError) Unwrap() error { return e.err }

func newDiagnosticError(err error) error {
	if err == nil {
		return nil
	}
	if text := rateLimitDiagnostic(err); text != "" {
		return &diagnosticError{text: text, err: err}
	}
	if text := installationTokenDiagnostic(err); text != "" {
		return &diagnosticError{text: text, err: err}
	}
	if text := transportDiagnostic(err); text != "" {
		return &diagnosticError{text: text, err: err}
	}
	return nil
}

func rateLimitDiagnostic(err error) string {
	var rateLimitErr *gh.RateLimitError
	if errors.As(err, &rateLimitErr) && rateLimitErr != nil {
		return formatPrimaryRateLimit(rateLimitErr)
	}
	var abuseRateLimitErr *gh.AbuseRateLimitError
	if errors.As(err, &abuseRateLimitErr) && abuseRateLimitErr != nil {
		return formatSecondaryRateLimit(abuseRateLimitErr)
	}
	return ""
}

func formatPrimaryRateLimit(err *gh.RateLimitError) string {
	var b strings.Builder
	b.WriteString("primary rate limit exceeded")
	writeStatus(&b, responseStatus(err.Response))
	if reset, ok := primaryReset(err); ok {
		b.WriteString("; reset ")
		b.WriteString(reset.UTC().Format(time.RFC3339))
	} else {
		b.WriteString("; reset time unavailable")
	}
	writeLocalCooldown(&b, err.Response)
	return b.String()
}

func formatSecondaryRateLimit(err *gh.AbuseRateLimitError) string {
	var b strings.Builder
	b.WriteString("secondary rate limit exceeded")
	writeStatus(&b, responseStatus(err.Response))
	if retryAfter, ok := secondaryRetryAfter(err); ok {
		if isSDKLocalCooldown(err.Response) {
			b.WriteString("; SDK cooldown remaining ~")
			b.WriteString(retryAfter.Round(time.Second).String())
			b.WriteString(" (server timing unverified)")
		} else {
			b.WriteString("; retry after ")
			b.WriteString(retryAfter.Round(time.Second).String())
		}
	} else {
		b.WriteString("; retry timing unavailable")
	}
	writeLocalCooldown(&b, err.Response)
	return b.String()
}

func primaryReset(err *gh.RateLimitError) (time.Time, bool) {
	if isSDKLocalCooldown(err.Response) {
		return validResetTime(err.Rate.Reset.Time)
	}
	if err.Response == nil {
		return time.Time{}, false
	}
	return parseResetHeader(err.Response.Header.Get(gh.HeaderRateReset))
}

func secondaryRetryAfter(err *gh.AbuseRateLimitError) (time.Duration, bool) {
	if isSDKLocalCooldown(err.Response) {
		if err.RetryAfter == nil {
			return 0, false
		}
		return validRetryDuration(*err.RetryAfter)
	}
	if err.Response == nil {
		return 0, false
	}
	if raw := err.Response.Header.Get("Retry-After"); raw != "" {
		return parseRetryAfterHeader(raw)
	}
	reset, ok := parseResetHeader(err.Response.Header.Get(gh.HeaderRateReset))
	if !ok {
		return 0, false
	}
	return validRetryDuration(time.Until(reset))
}

func isSDKLocalCooldown(resp *http.Response) bool {
	if resp == nil {
		return false
	}
	return resp.StatusCode == http.StatusForbidden &&
		resp.Status == http.StatusText(http.StatusForbidden) &&
		resp.Proto == "" &&
		len(resp.Header) == 0 &&
		resp.ContentLength == 0
}

func parseResetHeader(raw string) (time.Time, bool) {
	if raw == "" {
		return time.Time{}, false
	}
	seconds, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || seconds <= 0 {
		return time.Time{}, false
	}
	return validResetTime(time.Unix(seconds, 0))
}

func parseRetryAfterHeader(raw string) (time.Duration, bool) {
	seconds, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || seconds <= 0 || seconds > maxRetryAfterSecs {
		return 0, false
	}
	return validRetryDuration(time.Duration(seconds) * time.Second)
}

func validResetTime(reset time.Time) (time.Time, bool) {
	if reset.IsZero() {
		return time.Time{}, false
	}
	year := reset.UTC().Year()
	if year < 1 || year > maxRFC3339Year {
		return time.Time{}, false
	}
	return reset, true
}

func validRetryDuration(retryAfter time.Duration) (time.Duration, bool) {
	if retryAfter <= 0 || retryAfter > time.Duration(maxRetryAfterSecs)*time.Second {
		return 0, false
	}
	return retryAfter, true
}

func installationTokenDiagnostic(err error) string {
	var httpErr *ghinstallation.HTTPError
	if !errors.As(err, &httpErr) || httpErr == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("GitHub App installation token mint failed")
	writeStatus(&b, responseStatus(httpErr.Response))
	if httpErr.Response == nil && isTransportFailure(httpErr.RootCause) {
		b.WriteString("; network error")
	}
	return b.String()
}

func transportDiagnostic(err error) string {
	if !isTransportFailure(err) {
		return ""
	}
	if isTimeout(err) {
		return "network request timed out"
	}
	return "network request failed"
}

func isTransportFailure(err error) bool {
	if err == nil {
		return false
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr != nil {
		return true
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr != nil
}

func isTimeout(err error) bool {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr != nil && netErr.Timeout() {
		return true
	}
	var urlErr *url.Error
	return errors.As(err, &urlErr) && urlErr != nil && urlErr.Timeout()
}

func responseStatus(resp *http.Response) int {
	if resp == nil {
		return 0
	}
	return resp.StatusCode
}

func writeStatus(b *strings.Builder, status int) {
	if status <= 0 {
		return
	}
	b.WriteString("; status ")
	b.WriteString(strconv.Itoa(status))
	if text := http.StatusText(status); text != "" {
		b.WriteString(" ")
		b.WriteString(text)
	}
}

func writeLocalCooldown(b *strings.Builder, resp *http.Response) {
	if isSDKLocalCooldown(resp) {
		b.WriteString("; local cooldown, request not sent")
	}
}
