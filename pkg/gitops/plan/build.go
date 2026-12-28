package plan

import (
	"context"
	"fmt"
	"strings"

	"golang.org/x/sync/errgroup"

	githubpkg "github.com/orang-gaboets/octostate/pkg/github"
	ghlogging "github.com/orang-gaboets/octostate/pkg/github/logging"
	ghusers "github.com/orang-gaboets/octostate/pkg/github/users"
	"github.com/orang-gaboets/octostate/pkg/gitops/config"
	"github.com/orang-gaboets/octostate/pkg/gitops/internal/teamcreation"
	"github.com/orang-gaboets/octostate/pkg/gitops/state"
)

// Options defines the desired and actual state inputs required to build one
// GitOps reconciliation plan.
type Options struct {
	Desired     config.OrganizationConfig
	Actual      *state.OrganizationState
	UserService ghusers.Service
}

// Validate checks if the planner inputs are usable.
func (opt *Options) Validate() error {
	desiredOrg := strings.TrimSpace(opt.Desired.Organization)
	switch {
	case desiredOrg == "":
		return fmt.Errorf("organization is required: %w", githubpkg.ErrMissingRequiredField)
	case opt.Actual == nil:
		return fmt.Errorf("actual state is required: %w", githubpkg.ErrMissingRequiredField)
	case opt.Actual.Organization != "" && !strings.EqualFold(opt.Actual.Organization, desiredOrg):
		return fmt.Errorf(
			"actual organization %q does not match desired organization %q: %w",
			opt.Actual.Organization,
			desiredOrg,
			githubpkg.ErrInvalidFieldValue,
		)
	}

	if err := config.ValidateAndError(opt.Desired); err != nil {
		return err
	}
	return nil
}

// Build computes a deterministic, read-only reconciliation plan from desired
// GitOps configuration and collected live GitHub state. It does not bind the
// target to a caller-authorized organization; use BuildForOrganization when
// that boundary is required.
func Build(ctx context.Context, opt Options) (*Report, error) {
	if err := opt.Validate(); err != nil {
		return nil, err
	}
	desired := config.NormalizeDesiredState(opt.Desired)
	actual := *opt.Actual
	teamMembers, err := state.CanonicalTeamMembers(opt.Actual.TeamMembers)
	if err != nil {
		return nil, fmt.Errorf("normalize actual team memberships: %w", err)
	}
	actual.TeamMembers = teamMembers
	unresolvedTeamMemberships := make([]state.TeamMember, 0)
	for _, member := range actual.TeamMembers {
		if member.Origin == githubpkg.TeamMembershipOriginUnknown {
			unresolvedTeamMemberships = append(unresolvedTeamMemberships, member)
		}
	}

	planner := planner{
		ctx:            ctx,
		desired:        desired,
		actual:         &actual,
		userService:    opt.UserService,
		userLoginsByID: map[int64]string{},
		blockedTeams:   teamcreation.Blocked(desired.Teams, actual.Teams),
	}

	report := &Report{
		Organization:              desired.Organization,
		UnresolvedTeamMemberships: unresolvedTeamMemberships,
	}

	actions, err := planner.buildActions()
	if err != nil {
		return nil, err
	}
	report.Actions = append(report.Actions, actions...)
	report.Normalize()
	ghlogging.Debugf(ctx, "plan built for %s: actions=%d executable=%d unresolved_memberships=%d",
		ghlogging.SafeField(report.Organization), report.Summary.Actions, report.Summary.ExecutableActions, report.Summary.UnresolvedMemberships)
	return report, nil
}

// BuildForOrganization builds a plan only when the desired organization
// matches the independently supplied expected organization.
func BuildForOrganization(ctx context.Context, opt Options, expectedOrganization string) (*Report, error) {
	if err := config.CheckExpectedOrganization(opt.Desired.Organization, expectedOrganization); err != nil {
		return nil, err
	}
	return Build(ctx, opt)
}

type planner struct {
	ctx            context.Context
	desired        config.OrganizationConfig
	actual         *state.OrganizationState
	userService    ghusers.Service
	userLoginsByID map[int64]string
	blockedTeams   map[string]string
}

const planPhaseConcurrency = 6

type planBuildResult struct {
	repositoryPlan                  repositoryPlan
	organizationMemberPlan          organizationMemberPlan
	teamActions                     []Action
	inviteActions                   []Action
	teamMemberActions               []Action
	teamRepositoryPermissionActions []Action
}

func (p planner) buildActions() ([]Action, error) {
	result := planBuildResult{
		repositoryPlan:         p.computeRepositoryPlan(),
		organizationMemberPlan: p.computeOrganizationMemberPlan(),
	}
	g, groupCtx := errgroup.WithContext(p.ctx)
	g.SetLimit(planPhaseConcurrency)
	g.Go(func() error {
		result.teamActions = p.planTeams()
		return nil
	})
	g.Go(func() error {
		invitePlanner := p
		invitePlanner.ctx = groupCtx

		inviteActions, err := invitePlanner.appendInviteActions(nil)
		if err != nil {
			return err
		}
		result.inviteActions = inviteActions
		return nil
	})
	g.Go(func() error {
		result.teamMemberActions = p.planTeamMembers(result.organizationMemberPlan)
		return nil
	})
	g.Go(func() error {
		result.teamRepositoryPermissionActions = p.planTeamRepositoryPermissions(result.repositoryPlan)
		return nil
	})

	if err := g.Wait(); err != nil {
		return nil, err
	}

	actions := make([]Action, 0,
		len(result.repositoryPlan.actions)+
			len(result.teamActions)+
			len(result.organizationMemberPlan.actions)+
			len(result.inviteActions)+
			len(result.teamMemberActions)+
			len(result.teamRepositoryPermissionActions),
	)
	actions = append(actions, result.repositoryPlan.actions...)
	actions = append(actions, result.teamActions...)
	actions = append(actions, result.organizationMemberPlan.actions...)
	actions = append(actions, result.inviteActions...)
	actions = append(actions, result.teamMemberActions...)
	actions = append(actions, result.teamRepositoryPermissionActions...)
	return actions, nil
}
