package membershipharness

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"sort"
	"strconv"
	"strings"
)

var errUnexpectedOfflineHost = errors.New("offline transport rejected an unapproved host")

type offlineTransport struct {
	scenario           Scenario
	targetPresent      map[int64]bool
	restoredMembership map[int64]restoredMembershipState
	controls           []MembershipEvidence
	requests           []requestRecord
	fault              fault
}

type restoredMembershipState struct {
	State string `json:"state"`
	Role  string `json:"role"`
}

type requestRecord struct {
	Method string
	Path   string
	Status int
}

func newOfflineTransport(scenario Scenario) *offlineTransport {
	scenario.Targets = append([]TargetCase(nil), scenario.Targets...)
	scenario.Members = append([]MembershipEvidence(nil), scenario.Members...)
	sort.Slice(scenario.Targets, func(i, j int) bool {
		return scenario.Targets[i].Identity.ID < scenario.Targets[j].Identity.ID
	})
	transport := &offlineTransport{
		scenario:           scenario,
		targetPresent:      make(map[int64]bool, len(scenario.Targets)),
		restoredMembership: make(map[int64]restoredMembershipState, len(scenario.Targets)),
		fault:              scenario.fault,
	}
	for _, target := range scenario.Targets {
		transport.targetPresent[target.Identity.ID] = target.TargetedStatus == http.StatusOK && target.TargetedMembership != nil
	}
	for _, member := range scenario.Members {
		if !isTarget(scenario, member.UserID) {
			transport.controls = append(transport.controls, member)
		}
	}
	return transport
}

func (t *offlineTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "https" || req.URL.Host != "api.github.com" {
		return nil, &url.Error{Op: "offline roundtrip", URL: req.URL.String(), Err: errUnexpectedOfflineHost}
	}
	if req.Header.Get("X-GitHub-Api-Version") != apiVersion {
		return nil, errors.New("offline transport rejected an unexpected API version")
	}
	if req.Header.Get("User-Agent") != "octostate-membership-harness/offline" {
		return nil, errors.New("offline transport rejected an unexpected client")
	}
	if req.Method == http.MethodGet && strings.HasPrefix(req.URL.Path, "/users/") {
		return t.identity(req)
	}
	targetIndex, target, ok := t.targetForPath(req.URL.Path)
	if !ok {
		return nil, errors.New("offline transport rejected an unpinned request path")
	}
	if req.Method == http.MethodDelete {
		return t.delete(req, targetIndex, target)
	}
	if req.Method == http.MethodPut {
		return t.restore(targetIndex, target, req)
	}
	return nil, errors.New("offline transport rejected an unapproved HTTP method")
}

func (t *offlineTransport) identity(req *http.Request) (*http.Response, error) {
	login := strings.TrimPrefix(req.URL.Path, "/users/")
	var target *TargetCase
	for i := range t.scenario.Targets {
		if t.scenario.Targets[i].Identity.Login == login {
			target = &t.scenario.Targets[i]
			break
		}
	}
	if target == nil {
		return nil, errors.New("offline transport rejected an unpinned identity path")
	}
	id := target.Identity.ID
	present := t.targetPresent[target.Identity.ID]
	if (t.fault == faultIdentityWrongID && !present) || (t.fault == faultDeleteIdentityWrongID && present) {
		id++
	}
	currentLogin := login
	if (t.fault == faultLoginReassigned && !present) || (t.fault == faultDeleteLoginReassigned && present) {
		currentLogin = "offline-renamed-user"
	}
	data, _ := json.Marshal(struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
	}{ID: id, Login: currentLogin})
	response := responseFor(req, http.StatusOK)
	response.Body = io.NopCloser(strings.NewReader(string(data)))
	t.requests = append(t.requests, requestRecord{Method: http.MethodGet, Path: req.URL.Path, Status: http.StatusOK})
	return response, nil
}

func (t *offlineTransport) delete(req *http.Request, index int, target TargetCase) (*http.Response, error) {
	path := membershipPath(t.scenario.Organization.ID, t.scenario.Team.ID, target.Identity.Login)
	if !t.targetPresent[target.Identity.ID] {
		return nil, errors.New("offline transport received DELETE for an absent target")
	}
	status := http.StatusNoContent
	switch {
	case t.fault == faultHTTP403 || t.fault == faultHTTP403OnSecondTarget && index == 1:
		status = http.StatusForbidden
	case t.fault == faultHTTP404:
		status = http.StatusNotFound
	case t.fault == faultHTTP422:
		status = http.StatusUnprocessableEntity
	case t.fault == faultHTTP429:
		status = http.StatusTooManyRequests
	case t.fault == faultSSO:
		status = http.StatusForbidden
	case t.fault == faultRedirect:
		status = http.StatusFound
	case t.fault == faultUnexpectedDeleteStatus:
		status = http.StatusOK
	case t.fault == faultTimeoutBeforeCommit:
		t.requests = append(t.requests, requestRecord{Method: http.MethodDelete, Path: path})
		return nil, timeoutError{}
	case t.fault == faultTimeoutAfterCommit:
		t.targetPresent[target.Identity.ID] = false
		t.requests = append(t.requests, requestRecord{Method: http.MethodDelete, Path: path})
		return nil, timeoutError{}
	}
	if status == http.StatusNoContent {
		if t.fault != faultDeleteSuccessNoCommit {
			t.targetPresent[target.Identity.ID] = false
			delete(t.restoredMembership, target.Identity.ID)
		}
		if t.fault == faultSecondTargetChanged && index == 0 {
			t.changeSecondTargetRole()
		}
		if t.fault == faultControlChanged || t.fault == faultControlSecondDelete && index == 1 {
			t.changeControlRole()
		}
	}
	response := responseFor(req, status)
	if status == http.StatusFound {
		response.Header.Set("Location", "https://redirect.invalid/organizations/1/team/2/memberships/user")
	}
	if t.fault == faultSSO && status == http.StatusForbidden {
		response.Header.Set("X-GitHub-SSO", "required")
	}
	if t.fault == faultUnexpectedDeleteStatus {
		response.Body = io.NopCloser(strings.NewReader("not-json"))
	}
	t.requests = append(t.requests, requestRecord{Method: http.MethodDelete, Path: path, Status: status})
	return response, nil
}

func (t *offlineTransport) restore(index int, target TargetCase, req *http.Request) (*http.Response, error) {
	path := membershipPath(t.scenario.Organization.ID, t.scenario.Team.ID, target.Identity.Login)
	if t.targetPresent[target.Identity.ID] {
		return nil, errors.New("offline transport received restore for a present target")
	}
	body, err := io.ReadAll(io.LimitReader(req.Body, 1024))
	if err != nil {
		return nil, errors.New("offline transport could not read synthetic restore request")
	}
	if string(body) != `{"role":"member"}` {
		return nil, errors.New("offline transport rejected a restore role other than member")
	}
	switch t.fault {
	case faultRestoreHTTP403:
		t.requests = append(t.requests, requestRecord{Method: http.MethodPut, Path: path, Status: http.StatusForbidden})
		return responseFor(req, http.StatusForbidden), nil
	case faultRestoreTimeoutBefore:
		t.requests = append(t.requests, requestRecord{Method: http.MethodPut, Path: path})
		return nil, timeoutError{}
	case faultRestoreTimeoutAfter:
		t.targetPresent[target.Identity.ID] = true
		t.requests = append(t.requests, requestRecord{Method: http.MethodPut, Path: path})
		return nil, timeoutError{}
	}
	if (t.fault == faultRestore403Second || t.fault == faultRestoreNoCommitThen403 || t.fault == faultRestorePriorChanged) && index == 1 {
		if t.fault == faultRestorePriorChanged {
			priorID := t.scenario.Targets[0].Identity.ID
			priorMembership := t.restoredMembership[priorID]
			priorMembership.Role = "maintainer"
			t.restoredMembership[priorID] = priorMembership
		}
		t.requests = append(t.requests, requestRecord{Method: http.MethodPut, Path: path, Status: http.StatusForbidden})
		return responseFor(req, http.StatusForbidden), nil
	}
	if t.fault == faultControlChangedOnReset || t.fault == faultControlChangedNoCommit {
		t.changeControlRole()
	}
	restoreCommits := true
	switch t.fault {
	case faultRestoreSuccessNoCommit, faultControlChangedNoCommit:
		restoreCommits = false
	case faultRestoreNoCommitThen403:
		restoreCommits = index != 0
	}
	membership := restoredMembershipState{State: "active", Role: "member"}
	if t.fault == faultRestoreWrongMembership {
		membership.State = "pending"
	}
	if restoreCommits {
		t.targetPresent[target.Identity.ID] = true
		t.restoredMembership[target.Identity.ID] = membership
	}
	t.requests = append(t.requests, requestRecord{Method: http.MethodPut, Path: path, Status: http.StatusOK})
	response := responseFor(req, http.StatusOK)
	data, _ := json.Marshal(membership)
	response.Body = io.NopCloser(strings.NewReader(string(data)))
	return response, nil
}

func (t *offlineTransport) targetForPath(got string) (int, TargetCase, bool) {
	for i, target := range t.scenario.Targets {
		if membershipPath(t.scenario.Organization.ID, t.scenario.Team.ID, target.Identity.Login) == got {
			return i, target, true
		}
	}
	return 0, TargetCase{}, false
}

func (t *offlineTransport) deleteRequestCount() int {
	count := 0
	for _, request := range t.requests {
		if request.Method == http.MethodDelete {
			count++
		}
	}
	return count
}

func (t *offlineTransport) restoreRequestCount() int {
	count := 0
	for _, request := range t.requests {
		if request.Method == http.MethodPut {
			count++
		}
	}
	return count
}

func (t *offlineTransport) changeControlRole() {
	for i := range t.scenario.Members {
		member := &t.scenario.Members[i]
		if isTarget(t.scenario, member.UserID) {
			continue
		}
		if member.TeamRole == "member" {
			member.TeamRole = "maintainer"
		} else {
			member.TeamRole = "member"
		}
		return
	}
}

func (t *offlineTransport) changeSecondTargetRole() {
	if len(t.scenario.Targets) < 2 {
		return
	}
	secondTargetID := t.scenario.Targets[1].Identity.ID
	for i := range t.scenario.Members {
		if t.scenario.Members[i].UserID == secondTargetID {
			t.scenario.Members[i].TeamRole = "maintainer"
			return
		}
	}
}

func (t *offlineTransport) controlsUnchanged() bool {
	var current []MembershipEvidence
	for _, member := range t.scenario.Members {
		if !isTarget(t.scenario, member.UserID) {
			current = append(current, member)
		}
	}
	if len(current) != len(t.controls) {
		return false
	}
	for i := range t.controls {
		if !reflect.DeepEqual(current[i], t.controls[i]) {
			return false
		}
	}
	return true
}

func isTarget(s Scenario, id int64) bool {
	for _, target := range s.Targets {
		if target.Identity.ID == id {
			return true
		}
	}
	return false
}

func membershipPath(organizationID, teamID int64, username string) string {
	return "/organizations/" + strconv.FormatInt(organizationID, 10) +
		"/team/" + strconv.FormatInt(teamID, 10) +
		"/memberships/" + username
}

func responseFor(req *http.Request, status int) *http.Response {
	body := io.NopCloser(strings.NewReader(""))
	if status == http.StatusOK && req.Method == http.MethodPut {
		body = io.NopCloser(strings.NewReader(`{"state":"active","role":"member"}`))
	}
	return &http.Response{
		StatusCode: status,
		Header:     make(http.Header),
		Body:       body,
		Request:    req,
	}
}

type timeoutError struct{}

func (timeoutError) Error() string   { return "offline timeout" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return true }

var _ interface {
	Error() string
	Timeout() bool
	Temporary() bool
} = timeoutError{}
