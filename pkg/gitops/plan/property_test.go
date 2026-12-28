package plan

// Property tests for the planner (#403, #419). The generator and the oracle
// below are written from the documented planning contract and use no planner
// code, so a planner bug cannot hide in a shared helper.
//
// Generator assumptions: one organization; a closed vocabulary of four users,
// two existing standalone closed teams and two existing repositories; every
// user is a live organization member. Differences are therefore limited to
// organization roles, team memberships (direct, inherited or unknown origin)
// and team repository permissions. Creates of teams and repositories, invites
// and team hierarchy are not generated.

import (
	"context"
	"fmt"
	"maps"
	"math/rand/v2"
	"reflect"
	"slices"
	"sort"
	"testing"

	githubpkg "github.com/orang-gaboets/octostate/pkg/github"
	"github.com/orang-gaboets/octostate/pkg/gitops/config"
	"github.com/orang-gaboets/octostate/pkg/gitops/state"
)

var (
	pUsers = []string{"alice", "bob", "carol", "dave"}
	pTeams = []string{"core", "web"}
	pRepos = []string{"app", "lib"}
	pPerms = []string{"pull", "triage", "push", "maintain", "admin"}
)

// byteSource hands out bounded choices from fuzz bytes; exhausted input reads 0.
type byteSource struct{ data []byte }

func (b *byteSource) pick(n int) int {
	if len(b.data) == 0 {
		return 0
	}
	v := int(b.data[0]) % n
	b.data = b.data[1:]
	return v
}

type propertyModel struct {
	desired config.OrganizationConfig
	actual  state.OrganizationState
	seed    uint64
}

// generatePropertyModel builds a valid desired config and a live state over a closed
// vocabulary. Every user is a live member and every team and repo exists, so
// all differences are role, membership and permission changes.
func generatePropertyModel(data []byte) propertyModel {
	src := &byteSource{data: data}
	m := propertyModel{seed: uint64(src.pick(256))}
	m.desired.Organization, m.actual.Organization = "acme", "acme"
	inDesired := map[string]bool{}
	for i, u := range pUsers {
		m.actual.Members = append(m.actual.Members, state.OrganizationMember{ID: int64(i + 1), Username: u, Role: []string{"admin", "member"}[src.pick(2)]})
		if c := src.pick(3); c > 0 {
			inDesired[u] = true
			m.desired.Members = append(m.desired.Members, config.OrganizationMemberSpec{Username: u, Role: []string{"admin", "member"}[c-1]})
		}
	}
	for _, r := range pRepos {
		m.actual.Repositories = append(m.actual.Repositories, state.Repository{Owner: "acme", Name: r, Visibility: "private"})
		m.desired.Repositories = append(m.desired.Repositories, config.RepositorySpec{Owner: "acme", Name: r, Visibility: "private"})
	}
	for i, t := range pTeams {
		m.actual.Teams = append(m.actual.Teams, state.Team{ID: int64(100 + i), Slug: t, Name: t, Privacy: "closed"})
		team := config.TeamSpec{Slug: t, Name: t, Privacy: "closed"}
		for _, u := range pUsers {
			switch src.pick(5) {
			case 1:
				m.actual.TeamMembers = append(m.actual.TeamMembers, state.TeamMember{TeamSlug: t, Username: u, Role: "member", Origin: githubpkg.TeamMembershipOriginDirect})
			case 2:
				m.actual.TeamMembers = append(m.actual.TeamMembers, state.TeamMember{TeamSlug: t, Username: u, Role: "maintainer", Origin: githubpkg.TeamMembershipOriginDirect})
			case 3:
				m.actual.TeamMembers = append(m.actual.TeamMembers, state.TeamMember{TeamSlug: t, Username: u, Role: "member", Origin: githubpkg.TeamMembershipOriginInherited})
			case 4:
				m.actual.TeamMembers = append(m.actual.TeamMembers, state.TeamMember{TeamSlug: t, Username: u, Role: "member", Origin: githubpkg.TeamMembershipOriginUnknown})
			}
			if c := src.pick(3); c > 0 && inDesired[u] {
				team.Members = append(team.Members, config.TeamMemberSpec{Username: u, Role: []string{"member", "maintainer"}[c-1]})
			}
		}
		for _, r := range pRepos {
			if c := src.pick(len(pPerms) + 1); c > 0 {
				m.actual.TeamRepositoryPermissions = append(m.actual.TeamRepositoryPermissions, state.TeamRepositoryPermission{TeamSlug: t, Owner: "acme", Name: r, Permission: pPerms[c-1]})
			}
			if c := src.pick(len(pPerms) + 1); c > 0 {
				team.Repositories = append(team.Repositories, config.TeamRepositorySpec{Owner: "acme", Name: r, Permission: pPerms[c-1]})
			}
		}
		m.desired.Teams = append(m.desired.Teams, team)
	}
	return m
}

// propertyOracle derives the executable actions from the documented contract alone:
// role and permission differences update, missing or inherited-only desired
// memberships create a direct one, unknown origin is unresolved, and nothing
// is ever removed. An update key carries its target as "field:from->to"; a
// create carries none, because apply reads the target from desired config.
func propertyOracle(m propertyModel) []string {
	var want []string
	actualRole := map[string]string{}
	for _, mem := range m.actual.Members {
		actualRole[mem.Username] = mem.Role
	}
	for _, mem := range m.desired.Members {
		if actualRole[mem.Username] != mem.Role {
			want = append(want, "organization_member update "+mem.Username+" role:"+actualRole[mem.Username]+"->"+mem.Role)
		}
	}
	actualTM := map[string]state.TeamMember{}
	for _, tm := range m.actual.TeamMembers {
		actualTM[tm.TeamSlug+"/"+tm.Username] = tm
	}
	actualTP := map[string]string{}
	for _, tp := range m.actual.TeamRepositoryPermissions {
		actualTP[tp.TeamSlug+"/acme/"+tp.Name] = tp.Permission
	}
	for _, team := range m.desired.Teams {
		for _, mem := range team.Members {
			key := team.Slug + "/" + mem.Username
			got, ok := actualTM[key]
			switch {
			case ok && got.Origin == githubpkg.TeamMembershipOriginUnknown:
			case !ok || got.Origin == githubpkg.TeamMembershipOriginInherited:
				want = append(want, "team_member create "+key)
			case got.Role != mem.Role:
				want = append(want, "team_member update "+key+" role:"+got.Role+"->"+mem.Role)
			}
		}
		for _, p := range team.Repositories {
			key := team.Slug + "/acme/" + p.Name
			if got, ok := actualTP[key]; !ok {
				want = append(want, "team_repo_permission create "+key)
			} else if got != p.Permission {
				want = append(want, "team_repo_permission update "+key+" permission:"+got+"->"+p.Permission)
			}
		}
	}
	sort.Strings(want)
	return want
}

func executableActionKeys(r *Report) []string {
	var got []string
	for _, a := range r.Actions {
		if a.Executable {
			key := fmt.Sprintf("%s %s %s", a.ResourceType, a.Operation, a.ResourceID)
			for _, c := range a.Changes {
				key += fmt.Sprintf(" %s:%v->%v", c.Field, c.From, c.To)
			}
			got = append(got, key)
		}
	}
	sort.Strings(got)
	return got
}

func buildPropertyPlan(t *testing.T, m propertyModel) *Report {
	t.Helper()
	actual := m.actual
	r, err := Build(context.Background(), Options{Desired: m.desired, Actual: &actual})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return r
}

// permutePropertyModel returns a semantically equivalent model with every list shuffled.
func permutePropertyModel(m propertyModel) propertyModel {
	rng := rand.New(rand.NewPCG(m.seed, 403))
	shuffle := func(n int, swap func(i, j int)) { rng.Shuffle(n, swap) }
	p := m
	p.desired.Members = slices.Clone(m.desired.Members)
	shuffle(len(p.desired.Members), func(i, j int) {
		p.desired.Members[i], p.desired.Members[j] = p.desired.Members[j], p.desired.Members[i]
	})
	p.desired.Teams = slices.Clone(m.desired.Teams)
	for i := range p.desired.Teams {
		p.desired.Teams[i].Members = slices.Clone(p.desired.Teams[i].Members)
		ms := p.desired.Teams[i].Members
		shuffle(len(ms), func(a, b int) { ms[a], ms[b] = ms[b], ms[a] })
		p.desired.Teams[i].Repositories = slices.Clone(p.desired.Teams[i].Repositories)
		rs := p.desired.Teams[i].Repositories
		shuffle(len(rs), func(a, b int) { rs[a], rs[b] = rs[b], rs[a] })
	}
	shuffle(len(p.desired.Teams), func(i, j int) { p.desired.Teams[i], p.desired.Teams[j] = p.desired.Teams[j], p.desired.Teams[i] })
	p.actual.Members = slices.Clone(m.actual.Members)
	shuffle(len(p.actual.Members), func(i, j int) { p.actual.Members[i], p.actual.Members[j] = p.actual.Members[j], p.actual.Members[i] })
	p.actual.TeamMembers = slices.Clone(m.actual.TeamMembers)
	shuffle(len(p.actual.TeamMembers), func(i, j int) {
		p.actual.TeamMembers[i], p.actual.TeamMembers[j] = p.actual.TeamMembers[j], p.actual.TeamMembers[i]
	})
	p.actual.TeamRepositoryPermissions = slices.Clone(m.actual.TeamRepositoryPermissions)
	shuffle(len(p.actual.TeamRepositoryPermissions), func(i, j int) {
		p.actual.TeamRepositoryPermissions[i], p.actual.TeamRepositoryPermissions[j] = p.actual.TeamRepositoryPermissions[j], p.actual.TeamRepositoryPermissions[i]
	})
	return p
}

// applyPropertyModel applies the oracle's changes to a copy of live state.
func applyPropertyModel(m propertyModel) propertyModel {
	next := m
	next.actual.Members = slices.Clone(m.actual.Members)
	desiredRole := map[string]string{}
	for _, mem := range m.desired.Members {
		desiredRole[mem.Username] = mem.Role
	}
	for i, mem := range next.actual.Members {
		if role, ok := desiredRole[mem.Username]; ok {
			next.actual.Members[i].Role = role
		}
	}
	tm := map[string]state.TeamMember{}
	for _, x := range m.actual.TeamMembers {
		tm[x.TeamSlug+"/"+x.Username] = x
	}
	tp := map[string]state.TeamRepositoryPermission{}
	for _, x := range m.actual.TeamRepositoryPermissions {
		tp[x.TeamSlug+"/"+x.Name] = x
	}
	for _, team := range m.desired.Teams {
		for _, mem := range team.Members {
			key := team.Slug + "/" + mem.Username
			if cur, ok := tm[key]; ok && cur.Origin == githubpkg.TeamMembershipOriginUnknown {
				continue
			}
			tm[key] = state.TeamMember{TeamSlug: team.Slug, Username: mem.Username, Role: mem.Role, Origin: githubpkg.TeamMembershipOriginDirect}
		}
		for _, p := range team.Repositories {
			tp[team.Slug+"/"+p.Name] = state.TeamRepositoryPermission{TeamSlug: team.Slug, Owner: "acme", Name: p.Name, Permission: p.Permission}
		}
	}
	// Rebuild in stable key order; P4 owns intentional permutation.
	next.actual.TeamMembers = nil
	for _, key := range slices.Sorted(maps.Keys(tm)) {
		next.actual.TeamMembers = append(next.actual.TeamMembers, tm[key])
	}
	next.actual.TeamRepositoryPermissions = nil
	for _, key := range slices.Sorted(maps.Keys(tp)) {
		next.actual.TeamRepositoryPermissions = append(next.actual.TeamRepositoryPermissions, tp[key])
	}
	return next
}

// unknownOriginKeys lists every unknown-origin membership in live state,
// whether or not desired config mentions it.
func unknownOriginKeys(actual state.OrganizationState) []string {
	var keys []string
	for _, tm := range actual.TeamMembers {
		if tm.Origin == githubpkg.TeamMembershipOriginUnknown {
			keys = append(keys, tm.TeamSlug+"/"+tm.Username)
		}
	}
	sort.Strings(keys)
	return keys
}

func unresolvedKeys(r *Report) []string {
	var keys []string
	for _, tm := range r.UnresolvedTeamMemberships {
		keys = append(keys, tm.TeamSlug+"/"+tm.Username)
	}
	sort.Strings(keys)
	return keys
}

func FuzzPlanProperties(f *testing.F) {
	// Seeds cover no differences, mixed roles and permissions, and inherited
	// and unknown-origin memberships. They run on every plain go test.
	f.Add([]byte{})
	f.Add([]byte{1, 2, 1, 2, 0, 1, 2, 3, 4, 1, 2, 3, 4, 5, 0, 1, 2, 3, 4, 1, 2, 3, 4, 5, 1, 2, 3})
	f.Add([]byte{7, 0, 1, 1, 2, 0, 1, 1, 2, 3, 1, 3, 2, 3, 1, 4, 2, 4, 2, 0, 5, 5, 3, 2, 3, 1, 1, 4, 1})
	f.Add([]byte{9, 1, 2, 1, 1, 1, 2, 1, 2, 4, 2, 4, 1, 3, 1, 1, 0, 2, 1, 3, 2, 3, 2, 4, 2, 0, 0, 5, 4})
	f.Fuzz(func(t *testing.T, data []byte) {
		checkPlanProperties(t, generatePropertyModel(data))
	})
}

// checkPlanProperties asserts P1-P5 for one generated model.
func checkPlanProperties(t *testing.T, m propertyModel) {
	t.Helper()
	r := buildPropertyPlan(t, m)

	// P1: executable actions equal the contract oracle.
	if got, want := executableActionKeys(r), propertyOracle(m); !slices.Equal(got, want) {
		t.Fatalf("executable actions\n got %q\nwant %q", got, want)
	}
	// P2: omission never yields an executable delete or remove.
	for _, a := range r.Actions {
		if (a.Operation == ActionOperationDelete || a.Operation == ActionOperationRemove) && a.Executable {
			t.Fatalf("executable %s %s %s", a.ResourceType, a.Operation, a.ResourceID)
		}
	}
	// P3: every unknown-origin membership, including ones desired config
	// omits, is reported as unresolved and never acted on.
	wantUnresolved := unknownOriginKeys(m.actual)
	if got := unresolvedKeys(r); !slices.Equal(got, wantUnresolved) {
		t.Fatalf("unresolved memberships\n got %q\nwant %q", got, wantUnresolved)
	}
	if r.Summary.UnresolvedMemberships != len(wantUnresolved) || r.Summary.HasUnresolved != (len(wantUnresolved) > 0) {
		t.Fatalf("unresolved summary = (%d, %t), want (%d, %t)", r.Summary.UnresolvedMemberships, r.Summary.HasUnresolved, len(wantUnresolved), len(wantUnresolved) > 0)
	}
	for _, tm := range m.actual.TeamMembers {
		if tm.Origin != githubpkg.TeamMembershipOriginUnknown {
			continue
		}
		for _, a := range r.Actions {
			if a.ResourceType == ActionResourceTypeTeamMember && a.ResourceID == tm.TeamSlug+"/"+tm.Username {
				t.Fatalf("action for unknown-origin membership: %+v", a)
			}
		}
	}
	// P4: equivalent permuted input gives an identical report.
	if p := buildPropertyPlan(t, permutePropertyModel(m)); !reflect.DeepEqual(p, r) {
		t.Fatalf("permutation changed the report\n got %+v\nwant %+v", p.Actions, r.Actions)
	}
	// P5: after the modeled apply, a fresh plan has nothing left to execute,
	// but unknown-origin memberships are still reported: zero executable
	// actions is not full convergence. The modeled apply is not evidence
	// of GitHub API behavior.
	applied := applyPropertyModel(m)
	again := buildPropertyPlan(t, applied)
	if again.Summary.ExecutableActions != 0 {
		t.Fatalf("not converged: %q", executableActionKeys(again))
	}
	if got, want := unresolvedKeys(again), unknownOriginKeys(applied.actual); !slices.Equal(got, want) || !slices.Equal(got, wantUnresolved) {
		t.Fatalf("unresolved memberships after apply\n got %q\nwant %q (before %q)", got, want, wantUnresolved)
	}
}

// The generator must only produce valid configs, and must reach the cases the
// properties are about, or the fuzz target would pass vacuously. Every
// generated model is also checked against P1-P5, so plain go test exercises
// the properties well beyond the fuzz seeds.
func TestPlanPropertyGeneratorCoverage(t *testing.T) {
	t.Parallel()

	rng := rand.New(rand.NewPCG(1, 2))
	executable, unresolved, inherited := 0, 0, 0
	for range 2000 {
		data := make([]byte, 40)
		for j := range data {
			data[j] = byte(rng.IntN(256))
		}
		m := generatePropertyModel(data)
		if report := config.Validate(m.desired); !report.Valid {
			t.Fatalf("generator produced an invalid config: %v", report.Errors)
		}
		checkPlanProperties(t, m)
		r := buildPropertyPlan(t, m)
		if r.Summary.ExecutableActions > 0 {
			executable++
		}
		if r.Summary.HasUnresolved {
			unresolved++
		}
		for _, tm := range m.actual.TeamMembers {
			if tm.Origin == githubpkg.TeamMembershipOriginInherited {
				inherited++
				break
			}
		}
	}
	if executable == 0 || unresolved == 0 || inherited == 0 {
		t.Fatalf("generator coverage too narrow: executable=%d unresolved=%d inherited=%d", executable, unresolved, inherited)
	}
}

// Two permission changes in one team must plan identically in either desired order.
func TestPlanPropertyRepositoryPermissionOrder(t *testing.T) {
	t.Parallel()

	m := generatePropertyModel(nil)
	m.actual.TeamRepositoryPermissions = []state.TeamRepositoryPermission{
		{TeamSlug: "core", Owner: "acme", Name: "app", Permission: "pull"},
		{TeamSlug: "core", Owner: "acme", Name: "lib", Permission: "pull"},
	}
	m.desired.Teams[0].Repositories = []config.TeamRepositorySpec{
		{Owner: "acme", Name: "app", Permission: "push"},
		{Owner: "acme", Name: "lib", Permission: "admin"},
	}
	reversed := m
	reversed.desired.Teams = slices.Clone(m.desired.Teams)
	reversed.desired.Teams[0].Repositories = []config.TeamRepositorySpec{
		m.desired.Teams[0].Repositories[1],
		m.desired.Teams[0].Repositories[0],
	}

	first, second := buildPropertyPlan(t, m), buildPropertyPlan(t, reversed)
	if first.Summary.ExecutableActions != 2 {
		t.Fatalf("executable actions = %d, want the two permission updates", first.Summary.ExecutableActions)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("desired permission order changed the report\n got %+v\nwant %+v", second.Actions, first.Actions)
	}
}
