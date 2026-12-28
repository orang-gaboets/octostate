package github

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/bradleyfalzon/ghinstallation/v2"
	gh "github.com/google/go-github/v88/github"
)

const localCooldownMarker = "not making remote request"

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
	if reset := err.Rate.Reset.Time; !reset.IsZero() {
		b.WriteString("; reset ")
		b.WriteString(reset.UTC().Format(time.RFC3339))
	} else {
		b.WriteString("; reset time unavailable")
	}
	writeLocalCooldown(&b, err.Message)
	return b.String()
}

func formatSecondaryRateLimit(err *gh.AbuseRateLimitError) string {
	var b strings.Builder
	b.WriteString("secondary rate limit exceeded")
	writeStatus(&b, responseStatus(err.Response))
	if err.RetryAfter != nil && *err.RetryAfter > 0 {
		b.WriteString("; retry after ")
		b.WriteString(err.RetryAfter.Round(time.Second).String())
	} else {
		b.WriteString("; retry timing unavailable")
	}
	writeLocalCooldown(&b, err.Message)
	return b.String()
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

func writeLocalCooldown(b *strings.Builder, message string) {
	if strings.Contains(message, localCooldownMarker) {
		b.WriteString("; local cooldown, request not sent")
	}
}
