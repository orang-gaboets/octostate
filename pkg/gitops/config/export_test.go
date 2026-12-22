package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"gopkg.in/yaml.v3"
)

type exportedDocument struct {
	FormatVersion         int            `json:"format_version"`
	DesiredConfigIdentity string         `json:"desired_config_identity"`
	Config                map[string]any `json:"config"`
}

func exportYAML(t *testing.T, source string) []byte {
	t.Helper()
	var cfg OrganizationConfig
	if err := yaml.Unmarshal([]byte(source), &cfg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	out, err := ExportJSON(cfg)
	if err != nil {
		t.Fatalf("ExportJSON: %v", err)
	}
	return out
}

func decodeExport(t *testing.T, out []byte) exportedDocument {
	t.Helper()
	var doc exportedDocument
	decoder := json.NewDecoder(bytes.NewReader(out))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&doc); err != nil {
		t.Fatalf("decode export %s: %v", out, err)
	}
	return doc
}

func TestExportJSONUsesNormalizedValuesAndPlanIdentity(t *testing.T) {
	t.Parallel()

	cfg, err := LoadDir("testdata/valid/full")
	if err != nil {
		t.Fatalf("LoadDir: %v", err)
	}
	out, err := ExportJSON(cfg)
	if err != nil {
		t.Fatalf("ExportJSON: %v", err)
	}
	doc := decodeExport(t, out)

	identity, err := DesiredStateIdentity(cfg)
	if err != nil {
		t.Fatalf("DesiredStateIdentity: %v", err)
	}
	if doc.FormatVersion != 1 || doc.DesiredConfigIdentity != identity {
		t.Fatalf("header = (%d, %q), want (1, %q)", doc.FormatVersion, doc.DesiredConfigIdentity, identity)
	}
	repository := doc.Config["repositories"].([]any)[0].(map[string]any)
	want := map[string]any{
		"name":        "octostate",
		"visibility":  "private",
		"description": "GitHub organization operations CLI",
		"topics":      []any{"go", "gitops"},
	}
	for key, value := range want {
		if !reflect.DeepEqual(repository[key], value) {
			t.Errorf("repositories[0].%s = %#v, want %#v", key, repository[key], value)
		}
	}
	team := doc.Config["teams"].([]any)[0].(map[string]any)
	if team["privacy"] != "closed" || team["slug"] != "platform" {
		t.Errorf("team = %#v, want trimmed slug and privacy", team)
	}
	if !bytes.HasSuffix(out, []byte("}\n")) {
		t.Errorf("export does not end with a newline")
	}
}

func TestExportJSONIsByteIdenticalAcrossKeyOrder(t *testing.T) {
	t.Parallel()

	first := exportYAML(t, `
organization: org-a
members:
  - username: alice
    role: member
repositories:
  - name: app
    visibility: private
    is_template: null
    archived: false
teams:
  - slug: platform
    name: Platform
`)
	second := exportYAML(t, `
# Same desired state, keys reordered.
teams:
  - name: " Platform "
    slug: platform
repositories:
  - archived: false
    is_template: null
    visibility: " private "
    name: app
members:
  - role: member
    username: alice
organization: org-a
`)
	if !bytes.Equal(first, second) {
		t.Fatalf("exports differ:\n%s\n---\n%s", first, second)
	}
}

func TestExportJSONKeepsFieldPresenceVisible(t *testing.T) {
	t.Parallel()

	doc := decodeExport(t, exportYAML(t, `
organization: org-a
members:
  - username: alice
    role: member
invites:
  - username: octocat
    role: direct_member
  - user_id: 42
    role: direct_member
repositories:
  - name: omitted
    visibility: private
  - name: nulls
    visibility: private
    is_template: null
  - name: values
    visibility: private
    description: ""
    homepage: https://example.com
    allow_forking: false
    archived: false
    is_template: true
teams:
  - slug: unmanaged-privacy
    name: Unmanaged privacy
`))

	repositories := doc.Config["repositories"].([]any)
	optional := []string{"description", "homepage", "allow_forking", "archived", "is_template"}
	cases := []struct {
		index int
		want  map[string]any
	}{
		{0, map[string]any{}},
		{1, map[string]any{"is_template": nil}},
		{2, map[string]any{"description": "", "homepage": "https://example.com", "allow_forking": false, "archived": false, "is_template": true}},
	}
	for _, tc := range cases {
		repository := repositories[tc.index].(map[string]any)
		for _, field := range optional {
			value, present := repository[field]
			want, wantPresent := tc.want[field]
			if present != wantPresent || !reflect.DeepEqual(value, want) {
				t.Errorf("repositories[%d].%s = (%#v, present=%t), want (%#v, present=%t)", tc.index, field, value, present, want, wantPresent)
			}
		}
	}

	invites := doc.Config["invites"].([]any)
	first := invites[0].(map[string]any)
	if first["username"] != "octocat" {
		t.Errorf("invites[0].username = %#v, want octocat", first["username"])
	}
	if _, present := first["user_id"]; present {
		t.Errorf("invites[0].user_id is present, want omitted")
	}
	second := invites[1].(map[string]any)
	if second["user_id"] != float64(42) {
		t.Errorf("invites[1].user_id = %#v, want 42", second["user_id"])
	}
	if _, present := second["username"]; present {
		t.Errorf("invites[1].username is present, want omitted")
	}

	// Team privacy is a plain string, so an omitted privacy is exported as the
	// empty string that the planner treats as unmanaged.
	team := doc.Config["teams"].([]any)[0].(map[string]any)
	if privacy, present := team["privacy"]; !present || privacy != "" {
		t.Errorf("omitted team privacy exported as (%#v, present=%t), want present empty string", privacy, present)
	}
}

func TestExportJSONKeepsExplicitValuesAndOmitsSameOrgOwner(t *testing.T) {
	t.Parallel()

	doc := decodeExport(t, exportYAML(t, `
organization: org-a
members:
  - username: alice
    role: member
invites:
  - email: new@example.com
    role: direct_member
repositories:
  - name: app
    owner: org-a
    visibility: private
    is_template: false
teams:
  - slug: platform
    name: Platform
    privacy: secret
`))

	repository := doc.Config["repositories"].([]any)[0].(map[string]any)
	if _, present := repository["owner"]; present {
		t.Errorf("owner equal to the organization is exported as %#v, want omitted", repository["owner"])
	}
	if value, present := repository["is_template"]; !present || value != false {
		t.Errorf("is_template = (%#v, present=%t), want explicit false", value, present)
	}
	invite := doc.Config["invites"].([]any)[0].(map[string]any)
	if invite["email"] != "new@example.com" {
		t.Errorf("invites[0].email = %#v, want new@example.com", invite["email"])
	}
	team := doc.Config["teams"].([]any)[0].(map[string]any)
	if team["privacy"] != "secret" {
		t.Errorf("team privacy = %#v, want secret", team["privacy"])
	}
}

func TestExportJSONPreservesListOrder(t *testing.T) {
	t.Parallel()

	firstCfg := OrganizationConfig{
		Organization: "orang-gaboets",
		Members: []OrganizationMemberSpec{
			{Username: "alice", Role: "member"},
			{Username: "bob", Role: "member"},
		},
	}
	secondCfg := OrganizationConfig{
		Organization: "orang-gaboets",
		Members: []OrganizationMemberSpec{
			{Username: "bob", Role: "member"},
			{Username: "alice", Role: "member"},
		},
	}

	first, err := ExportJSON(firstCfg)
	if err != nil {
		t.Fatalf("ExportJSON: %v", err)
	}
	second, err := ExportJSON(secondCfg)
	if err != nil {
		t.Fatalf("ExportJSON reordered: %v", err)
	}
	if bytes.Equal(first, second) {
		t.Fatal("reordered member lists exported identically")
	}

	firstDoc := decodeExport(t, first)
	secondDoc := decodeExport(t, second)
	if firstDoc.DesiredConfigIdentity == secondDoc.DesiredConfigIdentity {
		t.Fatalf("list reordering did not change identity: %q", firstDoc.DesiredConfigIdentity)
	}
	members := firstDoc.Config["members"].([]any)
	if len(members) != 2 ||
		members[0].(map[string]any)["username"] != "alice" ||
		members[1].(map[string]any)["username"] != "bob" {
		t.Fatalf("members = %#v, want alice then bob", members)
	}
}

func TestExportJSONRejectsInvalidConfig(t *testing.T) {
	t.Parallel()

	out, err := ExportJSON(OrganizationConfig{Organization: "org-a", Members: []OrganizationMemberSpec{{Username: "alice", Role: "superuser"}}})
	var validationErr *ValidationError
	if !errors.As(err, &validationErr) || out != nil {
		t.Fatalf("ExportJSON = (%q, %v), want nil output and a validation error", out, err)
	}
}
