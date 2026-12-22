package diff

import (
	"fmt"

	githubpkg "github.com/orang-gaboets/octostate/pkg/github"
	"github.com/orang-gaboets/octostate/pkg/gitops/config"
	"github.com/orang-gaboets/octostate/pkg/gitops/state"
)

func (b builder) planTeams() []Action {
	actions := make([]Action, 0)
	actualTeams := make(map[string]state.Team, len(b.actual.Teams))
	for _, team := range b.actual.Teams {
		actualTeams[teamKey(team.Slug)] = team
	}

	desiredTeams := make(map[string]config.TeamSpec, len(b.desired.Teams))
	for _, team := range b.desired.Teams {
		key := teamKey(team.Slug)
		desiredTeams[key] = team
		actualTeam, ok := actualTeams[key]
		if !ok {
			message := fmt.Sprintf("create team %s", teamID(team.Slug))
			diagnostic, blocked := b.blockedTeams[key]
			if blocked {
				message = diagnostic
			}
			actions = append(actions, Action{
				ResourceType: ActionResourceTypeTeam,
				Operation:    ActionOperationCreate,
				ResourceID:   teamID(team.Slug),
				Executable:   !blocked,
				Message:      message,
			})
			continue
		}

		changes := make([]FieldChange, 0, 4)
		if actualTeam.Name != team.Name {
			changes = append(changes, FieldChange{Field: "name", From: actualTeam.Name, To: team.Name})
		}
		if actualTeam.Description != team.Description {
			changes = append(changes, FieldChange{Field: "description", From: actualTeam.Description, To: team.Description})
		}
		// An omitted privacy leaves the existing team's privacy unmanaged.
		if team.Privacy != "" && actualTeam.Privacy != team.Privacy {
			changes = append(changes, FieldChange{Field: "privacy", From: actualTeam.Privacy, To: team.Privacy})
		}
		if actualTeam.ParentSlug != team.ParentSlug {
			changes = append(changes, FieldChange{Field: "parent_slug", From: actualTeam.ParentSlug, To: team.ParentSlug})
		}
		if len(changes) == 0 {
			continue
		}

		message := fmt.Sprintf("update team %s", teamID(team.Slug))
		diagnostic, blocked := b.blockedTeams[teamKey(team.ParentSlug)]
		blocked = blocked && actualTeam.ParentSlug != team.ParentSlug
		if blocked {
			message = fmt.Sprintf("update team %s is not executable: %s", teamID(team.Slug), diagnostic)
		}
		actions = append(actions, Action{
			ResourceType: ActionResourceTypeTeam,
			Operation:    ActionOperationUpdate,
			ResourceID:   teamID(team.Slug),
			Executable:   !blocked,
			Message:      message,
			Changes:      changes,
		})
	}

	for _, team := range b.actual.Teams {
		key := teamKey(team.Slug)
		if _, ok := desiredTeams[key]; ok {
			continue
		}
		actions = append(actions, Action{
			ResourceType: ActionResourceTypeTeam,
			Operation:    ActionOperationDelete,
			ResourceID:   teamID(team.Slug),
			Executable:   false,
			Message:      fmt.Sprintf("team %s exists in snapshot state but is not declared in desired config", teamID(team.Slug)),
		})
	}

	return actions
}

func (b builder) planTeamMembers() []Action {
	actions := make([]Action, 0)
	actualMembers := make(map[string]state.TeamMember, len(b.actual.TeamMembers))
	for _, member := range b.actual.TeamMembers {
		actualMembers[teamMemberKey(member.TeamSlug, member.Username)] = member
	}
	// A member is available to a team membership if it already exists live or
	// if this desired state declares it, since a declared member yields an
	// executable create in the same report. Mirrors the same-plan availability
	// the live planner computes.
	availableOrganizationMembers := make(map[string]struct{}, len(b.actual.Members)+len(b.desired.Members))
	for _, member := range b.actual.Members {
		availableOrganizationMembers[organizationMemberKey(member.Username)] = struct{}{}
	}
	for _, member := range b.desired.Members {
		availableOrganizationMembers[organizationMemberKey(member.Username)] = struct{}{}
	}

	desiredMembers := make(map[string]config.TeamMemberSpec)
	for _, team := range b.desired.Teams {
		for _, member := range team.Members {
			key := teamMemberKey(team.Slug, member.Username)
			desiredMembers[key] = member
			actualMember, ok := actualMembers[key]
			if ok && actualMember.Origin == githubpkg.TeamMembershipOriginUnknown {
				continue
			}
			if !ok || actualMember.Origin == githubpkg.TeamMembershipOriginInherited {
				_, organizationMemberExists := availableOrganizationMembers[organizationMemberKey(member.Username)]
				executable := organizationMemberExists
				message := fmt.Sprintf("add team membership %s", teamMemberID(team.Slug, member.Username))
				if !organizationMemberExists {
					message = fmt.Sprintf(
						"team membership %s requires organization member %s to exist first",
						teamMemberID(team.Slug, member.Username),
						organizationMemberID(member.Username),
					)
				}
				if diagnostic, blocked := b.blockedTeams[teamKey(team.Slug)]; blocked {
					executable = false
					message = fmt.Sprintf("team membership %s is not executable: %s", teamMemberID(team.Slug, member.Username), diagnostic)
				}
				actions = append(actions, Action{
					ResourceType: ActionResourceTypeTeamMember,
					Operation:    ActionOperationCreate,
					ResourceID:   teamMemberID(team.Slug, member.Username),
					Executable:   executable,
					Message:      message,
				})
				continue
			}
			if actualMember.Role == member.Role {
				continue
			}
			actions = append(actions, Action{
				ResourceType: ActionResourceTypeTeamMember,
				Operation:    ActionOperationUpdate,
				ResourceID:   teamMemberID(team.Slug, member.Username),
				Executable:   true,
				Message:      fmt.Sprintf("update team membership %s", teamMemberID(team.Slug, member.Username)),
				Changes: []FieldChange{{
					Field: "role",
					From:  actualMember.Role,
					To:    member.Role,
				}},
			})
		}
	}

	for _, member := range b.actual.TeamMembers {
		if member.Origin != githubpkg.TeamMembershipOriginDirect {
			continue
		}
		key := teamMemberKey(member.TeamSlug, member.Username)
		if _, ok := desiredMembers[key]; ok {
			continue
		}
		actions = append(actions, Action{
			ResourceType: ActionResourceTypeTeamMember,
			Operation:    ActionOperationRemove,
			ResourceID:   teamMemberID(member.TeamSlug, member.Username),
			Executable:   false,
			Message:      fmt.Sprintf("team membership %s exists in snapshot state but is not declared in desired config", teamMemberID(member.TeamSlug, member.Username)),
		})
	}

	return actions
}

func (b builder) planTeamRepositoryPermissions() []Action {
	actions := make([]Action, 0)
	snapshotRepositories := make(map[string]struct{}, len(b.actual.Repositories))
	for _, repository := range b.actual.Repositories {
		snapshotRepositories[repositoryKey(repository.Owner, repository.Name)] = struct{}{}
	}
	desiredRepositories := make(map[string]config.RepositorySpec, len(b.desired.Repositories))
	for _, repository := range b.desired.Repositories {
		desiredRepositories[repositoryKey(repository.Owner, repository.Name)] = repository
	}
	repositoryAvailabilityForPermission := func(owner, name string) (bool, string) {
		id := repositoryID(owner, name)
		if _, ok := snapshotRepositories[repositoryKey(owner, name)]; ok {
			return true, ""
		}
		_, ok := desiredRepositories[repositoryKey(owner, name)]
		if !ok {
			return false, fmt.Sprintf("repository %s is absent from snapshot and desired state", id)
		}
		return true, ""
	}
	actualPermissions := make(map[string]state.TeamRepositoryPermission, len(b.actual.TeamRepositoryPermissions))
	for _, permission := range b.actual.TeamRepositoryPermissions {
		actualPermissions[teamRepositoryPermissionKey(permission.TeamSlug, permission.Owner, permission.Name)] = permission
	}

	desiredPermissions := make(map[string]config.TeamRepositorySpec)
	for _, team := range b.desired.Teams {
		for _, permission := range team.Repositories {
			key := teamRepositoryPermissionKey(team.Slug, permission.Owner, permission.Name)
			desiredPermissions[key] = permission
			actualPermission, ok := actualPermissions[key]
			if !ok {
				executable, diagnostic := repositoryAvailabilityForPermission(permission.Owner, permission.Name)
				message := fmt.Sprintf("create team repository permission %s", teamRepositoryPermissionID(team.Slug, permission.Owner, permission.Name))
				if !executable {
					message = fmt.Sprintf(
						"team repository permission %s requires repository %s to be available: %s",
						teamRepositoryPermissionID(team.Slug, permission.Owner, permission.Name),
						repositoryID(permission.Owner, permission.Name),
						diagnostic,
					)
				}
				if diagnostic, blocked := b.blockedTeams[teamKey(team.Slug)]; blocked {
					executable = false
					message = fmt.Sprintf("team repository permission %s is not executable: %s", teamRepositoryPermissionID(team.Slug, permission.Owner, permission.Name), diagnostic)
				}
				actions = append(actions, Action{
					ResourceType: ActionResourceTypeTeamRepositoryPermission,
					Operation:    ActionOperationCreate,
					ResourceID:   teamRepositoryPermissionID(team.Slug, permission.Owner, permission.Name),
					Executable:   executable,
					Message:      message,
				})
				continue
			}
			if actualPermission.Permission == permission.Permission {
				continue
			}
			executable, diagnostic := repositoryAvailabilityForPermission(permission.Owner, permission.Name)
			message := fmt.Sprintf("update team repository permission %s", teamRepositoryPermissionID(team.Slug, permission.Owner, permission.Name))
			if !executable {
				message = fmt.Sprintf(
					"team repository permission %s requires repository %s to be available: %s",
					teamRepositoryPermissionID(team.Slug, permission.Owner, permission.Name),
					repositoryID(permission.Owner, permission.Name),
					diagnostic,
				)
			}
			actions = append(actions, Action{
				ResourceType: ActionResourceTypeTeamRepositoryPermission,
				Operation:    ActionOperationUpdate,
				ResourceID:   teamRepositoryPermissionID(team.Slug, permission.Owner, permission.Name),
				Executable:   executable,
				Message:      message,
				Changes: []FieldChange{{
					Field: "permission",
					From:  actualPermission.Permission,
					To:    permission.Permission,
				}},
			})
		}
	}

	for _, permission := range b.actual.TeamRepositoryPermissions {
		key := teamRepositoryPermissionKey(permission.TeamSlug, permission.Owner, permission.Name)
		if _, ok := desiredPermissions[key]; ok {
			continue
		}
		actions = append(actions, Action{
			ResourceType: ActionResourceTypeTeamRepositoryPermission,
			Operation:    ActionOperationRemove,
			ResourceID:   teamRepositoryPermissionID(permission.TeamSlug, permission.Owner, permission.Name),
			Executable:   false,
			Message:      fmt.Sprintf("team repository permission %s exists in snapshot state but is not declared in desired config", teamRepositoryPermissionID(permission.TeamSlug, permission.Owner, permission.Name)),
		})
	}

	return actions
}
