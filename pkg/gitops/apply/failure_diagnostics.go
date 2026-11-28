package apply

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"

	gh "github.com/google/go-github/v88/github"
	githubpkg "github.com/orang-gaboets/octostate/pkg/github"
	gitopsplan "github.com/orang-gaboets/octostate/pkg/gitops/plan"
)

// ExecutionFailureCause is a safe, stable classification of an apply failure.
type ExecutionFailureCause string

const (
	// ExecutionFailureCauseUnauthorized reports an authentication failure.
	ExecutionFailureCauseUnauthorized ExecutionFailureCause = "unauthorized"
	// ExecutionFailureCauseForbidden reports a permission failure.
	ExecutionFailureCauseForbidden ExecutionFailureCause = "forbidden"
	// ExecutionFailureCauseNotFound reports a missing resource.
	ExecutionFailureCauseNotFound ExecutionFailureCause = "not_found"
	// ExecutionFailureCauseValidationFailed reports a validation failure.
	ExecutionFailureCauseValidationFailed ExecutionFailureCause = "validation_failed"
	// ExecutionFailureCauseRateLimited reports a GitHub API rate limit.
	ExecutionFailureCauseRateLimited ExecutionFailureCause = "rate_limited"
	// ExecutionFailureCauseCanceled reports a canceled context.
	ExecutionFailureCauseCanceled ExecutionFailureCause = "canceled"
	// ExecutionFailureCauseDeadlineExceeded reports an expired context deadline.
	ExecutionFailureCauseDeadlineExceeded ExecutionFailureCause = "deadline_exceeded"
	// ExecutionFailureCauseNetwork reports a network error.
	ExecutionFailureCauseNetwork ExecutionFailureCause = "network"
	// ExecutionFailureCauseOther reports an unclassified error.
	ExecutionFailureCauseOther ExecutionFailureCause = "other"
)

func classifyExecutionFailureCause(err error) ExecutionFailureCause {
	switch {
	case errors.Is(err, context.Canceled):
		return ExecutionFailureCauseCanceled
	case errors.Is(err, context.DeadlineExceeded):
		return ExecutionFailureCauseDeadlineExceeded
	}

	var rateLimitErr *gh.RateLimitError
	if errors.As(err, &rateLimitErr) && rateLimitErr != nil {
		return ExecutionFailureCauseRateLimited
	}
	var abuseRateLimitErr *gh.AbuseRateLimitError
	if errors.As(err, &abuseRateLimitErr) && abuseRateLimitErr != nil {
		return ExecutionFailureCauseRateLimited
	}

	switch {
	case errors.Is(err, githubpkg.ErrUnauthorized):
		return ExecutionFailureCauseUnauthorized
	case errors.Is(err, githubpkg.ErrForbidden):
		return ExecutionFailureCauseForbidden
	case errors.Is(err, githubpkg.ErrNotFound):
		return ExecutionFailureCauseNotFound
	case errors.Is(err, githubpkg.ErrValidationFailed),
		errors.Is(err, githubpkg.ErrInvalidFieldValue),
		errors.Is(err, githubpkg.ErrMissingRequiredField):
		return ExecutionFailureCauseValidationFailed
	}

	var networkErr net.Error
	if errors.As(err, &networkErr) && networkErr != nil {
		return ExecutionFailureCauseNetwork
	}

	return ExecutionFailureCauseOther
}

func formatExecutionError(report ExecutionReport) string {
	cause := safeExecutionFailureCause(report.FailureCause)
	if index := report.FailedActionIndex; index >= 0 && index < len(report.ActionOutcomes) {
		outcome := report.ActionOutcomes[index]
		return fmt.Sprintf(
			"apply execution failed at plan index %d (%s %s, resource_id=\"%s\"): %s",
			index,
			safeActionOperation(outcome.Operation),
			safeResourceType(outcome.ResourceType),
			outcome.ResourceID,
			cause,
		)
	}
	if phase := safeExecutionFailurePhase(report.FailurePhase); phase != "" {
		return fmt.Sprintf("apply execution failed during %s: %s", phase, cause)
	}
	return fmt.Sprintf("apply execution failed: %s", cause)
}

func safeExecutionFailureCause(cause ExecutionFailureCause) ExecutionFailureCause {
	switch cause {
	case ExecutionFailureCauseUnauthorized,
		ExecutionFailureCauseForbidden,
		ExecutionFailureCauseNotFound,
		ExecutionFailureCauseValidationFailed,
		ExecutionFailureCauseRateLimited,
		ExecutionFailureCauseCanceled,
		ExecutionFailureCauseDeadlineExceeded,
		ExecutionFailureCauseNetwork,
		ExecutionFailureCauseOther:
		return cause
	default:
		return ExecutionFailureCauseOther
	}
}

func safeExecutionFailurePhase(phase ExecutionFailurePhase) ExecutionFailurePhase {
	switch phase {
	case ExecutionFailurePhaseInviteUsernameResolution,
		ExecutionFailurePhaseTeamCreateDependencyResolution:
		return phase
	default:
		return ""
	}
}

func safeActionResourceID(resourceType gitopsplan.ActionResourceType, operation gitopsplan.ActionOperation, resourceID string) string {
	const emailPrefix = "email:"
	if len(resourceID) >= len(emailPrefix) && strings.EqualFold(resourceID[:len(emailPrefix)], emailPrefix) {
		return "email:<redacted>"
	}
	if safeResourceType(resourceType) == "unknown" || safeActionOperation(operation) == "unknown" {
		return ""
	}

	quoted := strconv.QuoteToGraphic(resourceID)
	return quoted[1 : len(quoted)-1]
}
