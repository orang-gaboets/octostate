// Package teamcreation decides which desired teams can be created, shared by
// the live planner and the offline diff so both report the same actions.
package teamcreation

import (
	"fmt"

	"github.com/orang-gaboets/octostate/pkg/gitops/config"
	"github.com/orang-gaboets/octostate/pkg/gitops/internal/resourceid"
	"github.com/orang-gaboets/octostate/pkg/gitops/state"
)

// Blocked returns, keyed by resourceid.TeamKey, every desired team that is
// absent from live state and cannot be created, with a diagnostic. A new team
// needs an explicit privacy, and a new child team needs a creatable parent.
// Existing teams are never blocked: an omitted privacy only leaves it
// unmanaged.
func Blocked(desired []config.TeamSpec, live []state.Team) map[string]string {
	existing := make(map[string]struct{}, len(live))
	for _, team := range live {
		existing[resourceid.TeamKey(team.Slug)] = struct{}{}
	}
	pending := make(map[string]config.TeamSpec, len(desired))
	for _, team := range desired {
		key := resourceid.TeamKey(team.Slug)
		if _, ok := existing[key]; !ok {
			pending[key] = team
		}
	}

	blocked := make(map[string]string)
	decided := make(map[string]bool, len(pending))
	var check func(key string) bool
	check = func(key string) bool {
		team, ok := pending[key]
		if !ok {
			return false
		}
		if isBlocked, ok := decided[key]; ok {
			return isBlocked
		}
		// Validation rejects parent cycles; this guard only stops recursion.
		decided[key] = false
		switch parent := resourceid.TeamKey(team.ParentSlug); {
		case team.Privacy == "":
			blocked[key] = fmt.Sprintf("team %s cannot be created because privacy is not declared (set closed or secret)", resourceid.TeamID(team.Slug))
		case team.ParentSlug != "" && check(parent):
			blocked[key] = fmt.Sprintf("team %s cannot be created because parent team %s cannot be created", resourceid.TeamID(team.Slug), resourceid.TeamID(team.ParentSlug))
		}
		_, isBlocked := blocked[key]
		decided[key] = isBlocked
		return isBlocked
	}
	for key := range pending {
		check(key)
	}
	return blocked
}
