package membershipharness

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

func newOfflineHTTPClient(transport http.RoundTripper) (*http.Client, error) {
	if transport == nil {
		return nil, errors.New("offline transport is required")
	}
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}, nil
}

func newDeleteRequest(organizationID, teamID int64, username string) (*http.Request, error) {
	return newMembershipRequest(http.MethodDelete, organizationID, teamID, username, nil)
}

func newRestoreRequest(organizationID, teamID int64, username string) (*http.Request, error) {
	body, err := json.Marshal(struct {
		Role string `json:"role"`
	}{Role: "member"})
	if err != nil {
		return nil, fmt.Errorf("encode offline restore request: %w", err)
	}
	return newMembershipRequest(http.MethodPut, organizationID, teamID, username, body)
}

func newIdentityRequest(username string) (*http.Request, error) {
	if !validLogin(username) {
		return nil, errors.New("offline identity request has invalid pinned login")
	}
	u := url.URL{Scheme: "https", Host: "api.github.com", Path: "/users/" + url.PathEscape(username)}
	req, err := http.NewRequest(http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("create offline identity request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
	req.Header.Set("User-Agent", "octostate-membership-harness/offline")
	return req, nil
}

func newMembershipRequest(method string, organizationID, teamID int64, username string, body []byte) (*http.Request, error) {
	if organizationID <= 0 || teamID <= 0 || !validLogin(username) {
		return nil, errors.New("offline membership request has invalid pinned identity")
	}
	path := "/organizations/" + strconv.FormatInt(organizationID, 10) +
		"/team/" + strconv.FormatInt(teamID, 10) +
		"/memberships/" + url.PathEscape(username)
	u := url.URL{Scheme: "https", Host: "api.github.com", Path: path}
	var requestBody *bytes.Reader
	if body == nil {
		requestBody = bytes.NewReader(nil)
	} else {
		requestBody = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, u.String(), requestBody)
	if err != nil {
		return nil, fmt.Errorf("create offline membership request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
	req.Header.Set("User-Agent", "octostate-membership-harness/offline")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}
