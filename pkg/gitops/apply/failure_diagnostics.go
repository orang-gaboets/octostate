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
	"github.com/orang-gaboets/octostate/pkg/gitops/config"
	"github.com/orang-gaboets/octostate/pkg/gitops/internal/resourceid"
	gitopsplan "github.com/orang-gaboets/octostate/pkg/gitops/plan"
	"github.com/orang-gaboets/octostate/pkg/gitops/state"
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

type trustedActionResourceIDs map[gitopsplan.ActionResourceType]map[string]struct{}

func knownExecutionResourceIDs(desired config.OrganizationConfig, actual *state.OrganizationState) trustedActionResourceIDs {
	ids := trustedActionResourceIDs{}
	for _, repository := range desired.Repositories {
		ids.add(gitopsplan.ActionResourceTypeRepository, repositoryResourceID(repository.Owner, repository.Name))
	}
	for _, member := range desired.Members {
		ids.add(gitopsplan.ActionResourceTypeOrganizationMember, organizationMemberResourceID(member.Username))
	}
	for _, team := range desired.Teams {
		ids.add(gitopsplan.ActionResourceTypeTeam, teamResourceID(team.Slug))
		for _, member := range team.Members {
			ids.add(gitopsplan.ActionResourceTypeTeamMember, teamMemberResourceID(team.Slug, member.Username))
		}
		for _, repository := range team.Repositories {
			ids.add(gitopsplan.ActionResourceTypeTeamRepositoryPermission, teamRepoPermissionResourceID(team.Slug, repository.Owner, repository.Name))
		}
	}
	for _, invite := range desired.Invites {
		if id, err := desiredInviteResourceID(invite); err == nil {
			ids.add(gitopsplan.ActionResourceTypeInvite, id)
		}
	}

	if actual == nil {
		return ids
	}
	for _, repository := range actual.Repositories {
		ids.add(gitopsplan.ActionResourceTypeRepository, repositoryResourceID(repository.Owner, repository.Name))
	}
	for _, member := range actual.Members {
		ids.add(gitopsplan.ActionResourceTypeOrganizationMember, organizationMemberResourceID(member.Username))
	}
	for _, invitation := range actual.PendingInvitations {
		ids.add(gitopsplan.ActionResourceTypeInvite, resourceid.PendingInvitationID(invitation))
	}
	for _, team := range actual.Teams {
		ids.add(gitopsplan.ActionResourceTypeTeam, teamResourceID(team.Slug))
	}
	for _, member := range actual.TeamMembers {
		ids.add(gitopsplan.ActionResourceTypeTeamMember, teamMemberResourceID(member.TeamSlug, member.Username))
	}
	for _, permission := range actual.TeamRepositoryPermissions {
		ids.add(gitopsplan.ActionResourceTypeTeamRepositoryPermission, teamRepoPermissionResourceID(permission.TeamSlug, permission.Owner, permission.Name))
	}
	return ids
}

func (ids trustedActionResourceIDs) add(resourceType gitopsplan.ActionResourceType, resourceID string) {
	if resourceID == "" {
		return
	}
	if ids[resourceType] == nil {
		ids[resourceType] = map[string]struct{}{}
	}
	ids[resourceType][resourceID] = struct{}{}
}

func safeActionResourceID(resourceType gitopsplan.ActionResourceType, operation gitopsplan.ActionOperation, resourceID string, trustedIDs trustedActionResourceIDs) string {
	const emailPrefix = "email:"
	if len(resourceID) >= len(emailPrefix) && strings.EqualFold(resourceID[:len(emailPrefix)], emailPrefix) {
		return "email:<redacted>"
	}
	if safeResourceType(resourceType) == "unknown" || safeActionOperation(operation) == "unknown" {
		return ""
	}
	if _, ok := trustedIDs[resourceType][resourceID]; !ok {
		return ""
	}

	quoted := strconv.QuoteToGraphic(resourceID)
	return quoted[1 : len(quoted)-1]
}
