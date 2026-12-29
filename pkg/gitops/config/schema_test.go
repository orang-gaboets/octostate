package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func TestOrganizationSchemaIsDraft07AndHasExpectedStructure(t *testing.T) {
	t.Parallel()

	schema := loadOrganizationSchema(t)
	if got, want := schema["$schema"], "http://json-schema.org/draft-07/schema#"; got != want {
		t.Fatalf("schema dialect = %v, want %q", got, want)
	}
	if got, want := schema["type"], "object"; got != want {
		t.Fatalf("top-level type = %v, want %q", got, want)
	}

	if !containsString(stringSlice(t, schema["required"]), "organization") {
		t.Fatal("top-level required fields do not include organization")
	}

	for _, path := range [][]string{
		{"properties", "organization"},
		{"properties", "members", "items", "properties", "username"},
		{"properties", "invites", "items", "properties", "user_id"},
		{"properties", "repositories", "items", "properties", "template", "properties", "include_all_branches"},
		{"properties", "teams", "items", "properties", "members", "items", "properties", "role"},
		{"properties", "teams", "items", "properties", "repositories", "items", "properties", "permission"},
	} {
		if _, ok := objectAt(t, schema, path...); !ok {
			t.Errorf("schema path %q is missing or is not an object", path)
		}
	}
}

func loadOrganizationSchema(t *testing.T) map[string]any {
	t.Helper()

	path := filepath.Join("..", "..", "..", "schema", "organization.schema.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read organization schema: %v", err)
	}

	var schema map[string]any
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatalf("parse organization schema JSON: %v", err)
	}
	return schema
}

func objectAt(t *testing.T, root map[string]any, path ...string) (map[string]any, bool) {
	t.Helper()

	var current any = root
	for _, key := range path {
		object, ok := current.(map[string]any)
		if !ok {
			return nil, false
		}
		current, ok = object[key]
		if !ok {
			return nil, false
		}
	}
	object, ok := current.(map[string]any)
	return object, ok
}

func stringSlice(t *testing.T, value any) []string {
	t.Helper()

	items, ok := value.([]any)
	if !ok {
		t.Fatalf("value %v is not a JSON array", value)
	}

	result := make([]string, 0, len(items))
	for _, item := range items {
		text, ok := item.(string)
		if !ok {
			t.Fatalf("array item %v is not a string", item)
		}
		result = append(result, text)
	}
	return result
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestOrganizationSchemaMatchesConfigTypesAndYAMLKeys(t *testing.T) {
	t.Parallel()

	schema := loadOrganizationSchema(t)
	mappings := organizationSchemaTypeMappings()
	knownTypes := make(map[reflect.Type]struct{}, len(mappings))
	for _, mapping := range mappings {
		knownTypes[mapping.configType] = struct{}{}
		if err := compareSchemaTypeProperties(schema, mapping); err != nil {
			t.Errorf("%s: %v", mapping.name, err)
		}
		if parent, ok := schemaMapAt(schema, mapping.path[:len(mapping.path)-1]...); !ok || parent["additionalProperties"] != false {
			t.Errorf("%s schema object does not reject unknown properties", mapping.name)
		}
	}

	for _, mapping := range mappings {
		if mapping.customKeys != nil {
			continue
		}
		for i := 0; i < mapping.configType.NumField(); i++ {
			field := mapping.configType.Field(i)
			if yamlFieldName(field) == "" {
				continue
			}
			fieldType := field.Type
			for fieldType.Kind() == reflect.Slice || fieldType.Kind() == reflect.Array || fieldType.Kind() == reflect.Pointer {
				fieldType = fieldType.Elem()
			}
			if fieldType.Kind() == reflect.Struct {
				if _, ok := knownTypes[fieldType]; !ok {
					t.Errorf("%s.%s contains unmapped nested config type %s", mapping.configType.Name(), field.Name, fieldType)
				}
			}
		}
	}

	for _, input := range []struct {
		name string
		yaml string
	}{
		{
			name: "plain struct",
			yaml: "organization: acme\nunexpected: true\n",
		},
		{
			name: "custom invite",
			yaml: "organization: acme\ninvites:\n  - username: octocat\n    unexpected: true\n",
		},
		{
			name: "custom repository",
			yaml: "organization: acme\nrepositories:\n  - name: app\n    visibility: private\n    unexpected: true\n",
		},
		{
			name: "custom template",
			yaml: "organization: acme\nrepositories:\n  - name: app\n    visibility: private\n    template:\n      owner: acme\n      name: base\n      unexpected: true\n",
		},
	} {
		t.Run("unknown key rejected in "+input.name, func(t *testing.T) {
			if _, err := loadOrganizationYAML(t, input.yaml); err == nil {
				t.Fatal("LoadFile accepted an unknown YAML key")
			}
		})
	}
}

func TestOrganizationSchemaMatchesEnumMaps(t *testing.T) {
	t.Parallel()

	schema := loadOrganizationSchema(t)
	for _, mapping := range []struct {
		name   string
		path   []string
		values map[string]struct{}
	}{
		{"member role", []string{"properties", "members", "items", "properties", "role"}, validOrganizationMemberRoles},
		{"invite role", []string{"properties", "invites", "items", "properties", "role"}, validInviteRoles},
		{"repository visibility", []string{"properties", "repositories", "items", "properties", "visibility"}, validRepositoryVisibility},
		{"team privacy", []string{"properties", "teams", "items", "properties", "privacy"}, validTeamPrivacy},
		{"team member role", []string{"properties", "teams", "items", "properties", "members", "items", "properties", "role"}, validTeamMemberRoles},
		{"team repository permission", []string{"properties", "teams", "items", "properties", "repositories", "items", "properties", "permission"}, validTeamRepositoryPermissions},
	} {
		got, err := schemaCanonicalEnums(schema, mapping.path...)
		if err != nil {
			t.Errorf("%s: %v", mapping.name, err)
			continue
		}
		want := make([]string, 0, len(mapping.values))
		for value := range mapping.values {
			want = append(want, value)
		}
		sort.Strings(want)
		if !equalStrings(got, want) {
			t.Errorf("%s enum = %v, want %v", mapping.name, got, want)
		}
	}
}

func TestOrganizationSchemaGitHubUsernamePatterns(t *testing.T) {
	t.Parallel()

	const wantPattern = `^\s*(?=.{1,39}\s*$)(?!.*--)[A-Za-z0-9]+(?:-[A-Za-z0-9]+)*\s*$`
	for _, path := range [][]string{
		{"properties", "members", "items", "properties", "username"},
		{"properties", "invites", "items", "properties", "username"},
		{"properties", "teams", "items", "properties", "members", "items", "properties", "username"},
	} {
		property, ok := schemaMapAt(loadOrganizationSchema(t), path...)
		if !ok {
			t.Errorf("username schema path %q is missing", path)
			continue
		}
		if got := property["pattern"]; got != wantPattern {
			t.Errorf("username schema pattern at %q = %v, want %q", path, got, wantPattern)
		}
	}
}

func TestOrganizationSchemaLoaderAndValidatorProbes(t *testing.T) {
	t.Parallel()

	schema := loadOrganizationSchema(t)
	for _, path := range [][]string{
		{"properties", "members"},
		{"properties", "invites"},
		{"properties", "repositories"},
		{"properties", "repositories", "items", "properties", "topics"},
		{"properties", "teams"},
		{"properties", "teams", "items", "properties", "members"},
		{"properties", "teams", "items", "properties", "repositories"},
		{"properties", "invites", "items", "properties", "team_slugs"},
		{"properties", "repositories", "items", "properties", "is_template"},
	} {
		if !schemaTypeIncludes(schema, path, "null") {
			t.Errorf("schema path %q does not preserve accepted null values", path)
		}
	}
	if schemaTypeIncludes(schema, []string{"properties", "repositories", "items", "properties", "description"}, "null") {
		t.Error("repository description schema allows null even though validation rejects it")
	}
	teamSlugItem, ok := schemaMapAt(schema, "properties", "invites", "items", "properties", "team_slugs", "items")
	if !ok || teamSlugItem["pattern"] != `\S` {
		t.Errorf("invite team slug item pattern = %v, want a nonblank string pattern", teamSlugItem["pattern"])
	}

	for _, mapping := range organizationSchemaRequiredFieldMappings() {
		if err := compareSchemaRequiredFields(schema, mapping); err != nil {
			t.Error(err)
		}
	}
	invite, ok := schemaMapAt(schema, "properties", "invites", "items")
	if !ok {
		t.Fatal("invite item schema is missing")
	}
	identityBranches, ok := invite["oneOf"].([]any)
	if !ok || len(identityBranches) != 3 {
		t.Fatalf("invite identity oneOf = %v, want exactly three identity branches", invite["oneOf"])
	}
	for index, identity := range []string{"username", "email", "user_id"} {
		branch, ok := identityBranches[index].(map[string]any)
		if !ok {
			t.Errorf("invite identity branch %d is not an object", index)
			continue
		}
		required, ok := branch["required"].([]any)
		if !ok || len(required) != 1 || required[0] != identity {
			t.Errorf("invite identity branch %d requires %v, want only %q", index, branch["required"], identity)
		}
	}

	assertSchemaDescriptionsAndNoDefaults(t, schema, nil)

	for _, input := range []struct {
		name          string
		yaml          string
		wantLoadError bool
		wantValid     bool
	}{
		{
			name:      "minimal config",
			yaml:      "organization: acme\n",
			wantValid: true,
		},
		{
			name:      "organization is required",
			yaml:      "members: []\n",
			wantValid: false,
		},
		{
			name:      "null collections normalize as empty",
			yaml:      "organization: acme\nmembers: null\ninvites: null\nrepositories: null\nteams: null\n",
			wantValid: true,
		},
		{
			name:      "trimmed canonical enum values",
			yaml:      "organization: acme\nmembers:\n  - username: octocat\n    role: ' member '\nrepositories:\n  - name: app\n    visibility: ' private '\nteams:\n  - slug: platform\n    name: Platform\n    privacy: ' closed '\n",
			wantValid: true,
		},
		{
			name: "all custom unmarshal keys are accepted",
			yaml: `organization: acme
members:
  - username: alice
    role: member
invites:
  - username: octocat
    role: direct_member
    team_slugs: [platform]
  - email: invitee@example.com
    role: admin
  - user_id: 123
    role: billing_manager
repositories:
  - owner: acme
    name: app
    template:
      owner: acme
      name: base
      include_all_branches: true
    visibility: private
    description: Example repository
    homepage: https://example.com/app
    topics: [schema]
    allow_forking: false
    archived: false
    is_template: false
teams:
  - slug: platform
    name: Platform
    privacy: closed
    members:
      - username: alice
        role: maintainer
    repositories:
      - owner: acme
        name: app
        permission: push
`,
			wantValid: true,
		},
		{
			name:      "optional empty invite role",
			yaml:      "organization: acme\ninvites:\n  - username: octocat\n    role: ''\n",
			wantValid: true,
		},
		{
			name:      "optional null invite role",
			yaml:      "organization: acme\ninvites:\n  - username: octocat\n    role: null\n",
			wantValid: true,
		},
		{
			name: "optional null team member role and omitted team privacy",
			yaml: `organization: acme
members:
  - username: alice
    role: member
teams:
  - slug: platform
    name: Platform
    members:
      - username: alice
        role: null
`,
			wantValid: true,
		},
		{
			name:      "privacy null becomes empty and validates",
			yaml:      "organization: acme\nteams:\n  - slug: platform\n    name: Platform\n    privacy: null\n",
			wantValid: true,
		},
		{
			name:      "organization member username is required",
			yaml:      "organization: acme\nmembers:\n  - role: member\n",
			wantValid: false,
		},
		{
			name:      "organization member role is required",
			yaml:      "organization: acme\nmembers:\n  - username: alice\n",
			wantValid: false,
		},
		{
			name:      "invite identity is required",
			yaml:      "organization: acme\ninvites:\n  - role: admin\n",
			wantValid: false,
		},
		{
			name:      "invite identity null is rejected semantically",
			yaml:      "organization: acme\ninvites:\n  - username: null\n",
			wantValid: false,
		},
		{
			name:      "multiple invite identities are rejected semantically",
			yaml:      "organization: acme\ninvites:\n  - username: octocat\n    email: octocat@example.com\n",
			wantValid: false,
		},
		{
			name:      "whitespace-only invite team slug is rejected semantically",
			yaml:      "organization: acme\ninvites:\n  - username: octocat\n    team_slugs: [' ']\n",
			wantValid: false,
		},
		{
			name:      "template owner and name are conditional",
			yaml:      "organization: acme\nrepositories:\n  - name: app\n    visibility: private\n    template:\n      name: base\n",
			wantValid: false,
		},
		{
			name:      "complete template pair is valid",
			yaml:      "organization: acme\nrepositories:\n  - name: app\n    visibility: private\n    template:\n      owner: acme\n      name: base\n",
			wantValid: true,
		},
		{
			name:      "repository name is required",
			yaml:      "organization: acme\nrepositories:\n  - visibility: private\n",
			wantValid: false,
		},
		{
			name:      "repository visibility is required",
			yaml:      "organization: acme\nrepositories:\n  - name: app\n",
			wantValid: false,
		},
		{
			name:      "empty template fields are treated as omitted",
			yaml:      "organization: acme\nrepositories:\n  - name: app\n    visibility: private\n    template:\n      owner: ''\n      name: ''\n",
			wantValid: true,
		},
		{
			name:      "include all branches requires a template pair",
			yaml:      "organization: acme\nrepositories:\n  - name: app\n    visibility: private\n    template:\n      include_all_branches: true\n",
			wantValid: false,
		},
		{
			name:      "team slug is required",
			yaml:      "organization: acme\nteams:\n  - name: Platform\n",
			wantValid: false,
		},
		{
			name:      "team name is required",
			yaml:      "organization: acme\nteams:\n  - slug: platform\n",
			wantValid: false,
		},
		{
			name: "team member username is required",
			yaml: `organization: acme
members:
  - username: alice
    role: member
teams:
  - slug: platform
    name: Platform
    members:
      - role: maintainer
`,
			wantValid: false,
		},
		{
			name:      "team repository name is required",
			yaml:      "organization: acme\nteams:\n  - slug: platform\n    name: Platform\n    repositories:\n      - owner: acme\n        permission: push\n",
			wantValid: false,
		},
		{
			name:      "team repository permission is required",
			yaml:      "organization: acme\nteams:\n  - slug: platform\n    name: Platform\n    repositories:\n      - owner: acme\n        name: app\n",
			wantValid: false,
		},
		{
			name:      "repository description null is rejected semantically",
			yaml:      "organization: acme\nrepositories:\n  - name: app\n    visibility: private\n    description: null\n",
			wantValid: false,
		},
		{
			name:      "repository is_template null is allowed",
			yaml:      "organization: acme\nrepositories:\n  - name: app\n    visibility: private\n    is_template: null\n",
			wantValid: true,
		},
		{
			name:      "numeric YAML scalar decodes into a string field",
			yaml:      "organization: acme\nrepositories:\n  - name: 123\n    visibility: private\n",
			wantValid: true,
		},
		{
			name:      "YAML 1.1 yes decodes as a boolean",
			yaml:      "organization: acme\nrepositories:\n  - name: app\n    visibility: private\n    archived: yes\n",
			wantValid: true,
		},
		{
			name:          "multiple YAML documents are loader-only rejection",
			yaml:          "organization: acme\n---\norganization: another\n",
			wantLoadError: true,
		},
	} {
		t.Run(input.name, func(t *testing.T) {
			cfg, err := loadOrganizationYAML(t, input.yaml)
			if input.wantLoadError {
				if err == nil {
					t.Fatal("LoadFile accepted a loader-only invalid input")
				}
				return
			}
			if err != nil {
				t.Fatalf("LoadFile() error = %v", err)
			}
			if got := Validate(cfg).Valid; got != input.wantValid {
				t.Errorf("Validate().Valid = %t, want %t", got, input.wantValid)
			}
		})
	}
}

func TestOrganizationSchemaRequiresCompleteRepositoryTemplate(t *testing.T) {
	t.Parallel()

	schema := loadOrganizationSchema(t)
	template, ok := schemaMapAt(schema, "properties", "repositories", "items", "properties", "template")
	if !ok {
		t.Fatal("repository template schema is missing")
	}
	conditions, ok := template["allOf"].([]any)
	if !ok || len(conditions) != 1 {
		t.Fatalf("template conditional schemas = %v, want one allOf entry", template["allOf"])
	}
	condition, ok := conditions[0].(map[string]any)
	if !ok {
		t.Fatalf("template conditional schema = %T, want object", conditions[0])
	}
	ifSchema, ok := schemaMapAt(condition, "if")
	if !ok {
		t.Fatal("template conditional schema has no if clause")
	}
	thenSchema, ok := schemaMapAt(condition, "then")
	if !ok {
		t.Fatal("template conditional schema has no then clause")
	}

	triggers, ok := ifSchema["anyOf"].([]any)
	if !ok || len(triggers) != 3 {
		t.Fatalf("template condition triggers = %v, want owner, name, and include_all_branches", ifSchema["anyOf"])
	}
	for index, field := range []string{"owner", "name"} {
		trigger, ok := triggers[index].(map[string]any)
		if !ok || !schemaRequires(trigger, nil, field) {
			t.Errorf("template condition trigger %d does not require %q", index, field)
			continue
		}
		if err := compareRequiredFieldSet(trigger, []string{field}); err != nil {
			t.Errorf("template condition trigger %q: %v", field, err)
		}
		property, ok := schemaMapAt(trigger, "properties", field)
		if !ok || property["pattern"] != `\S` {
			t.Errorf("template condition trigger %q does not require a nonblank value", field)
		}
	}
	includeBranches, ok := triggers[2].(map[string]any)
	if !ok || !schemaRequires(includeBranches, nil, "include_all_branches") {
		t.Error("include_all_branches trigger is not required")
	} else if property, ok := schemaMapAt(includeBranches, "properties", "include_all_branches"); !ok || property["const"] != true {
		t.Error("include_all_branches trigger does not require true")
	} else if err := compareRequiredFieldSet(includeBranches, []string{"include_all_branches"}); err != nil {
		t.Errorf("include_all_branches template trigger: %v", err)
	}

	if err := compareRequiredFieldSet(thenSchema, []string{"owner", "name"}); err != nil {
		t.Errorf("template conditional requirements: %v", err)
	}
	for _, field := range []string{"owner", "name"} {
		if !schemaRequires(thenSchema, nil, field) {
			t.Errorf("template then clause does not require %q", field)
		}
		property, ok := schemaMapAt(thenSchema, "properties", field)
		if !ok || property["pattern"] != `\S` {
			t.Errorf("template then clause does not require a nonblank %q", field)
		}
	}
}

func TestOrganizationSchemaDriftCheckDetectsMissingProperty(t *testing.T) {
	t.Parallel()

	schema := loadOrganizationSchema(t)
	encoded, err := json.Marshal(schema)
	if err != nil {
		t.Fatalf("marshal schema copy: %v", err)
	}
	var broken map[string]any
	if err := json.Unmarshal(encoded, &broken); err != nil {
		t.Fatalf("parse schema copy: %v", err)
	}
	properties, ok := schemaMapAt(broken, "properties", "teams", "items", "properties")
	if !ok {
		t.Fatal("team schema properties are missing")
	}
	delete(properties, "name")

	var teamMapping organizationSchemaTypeMapping
	for _, mapping := range organizationSchemaTypeMappings() {
		if mapping.configType == reflect.TypeOf(TeamSpec{}) {
			teamMapping = mapping
			break
		}
	}
	if teamMapping.configType == nil {
		t.Fatal("TeamSpec schema mapping is missing")
	}
	if err := compareSchemaTypeProperties(broken, teamMapping); err == nil || !strings.Contains(err.Error(), "name") {
		t.Fatalf("drift check error = %v, want missing TeamSpec.name", err)
	}
}

func TestOrganizationSchemaDriftCheckDetectsWrongPropertyType(t *testing.T) {
	t.Parallel()

	schema := loadOrganizationSchema(t)
	name, ok := schemaMapAt(schema, "properties", "repositories", "items", "properties", "name")
	if !ok {
		t.Fatal("repository name schema is missing")
	}
	name["type"] = "integer"

	var repositoryMapping organizationSchemaTypeMapping
	for _, mapping := range organizationSchemaTypeMappings() {
		if mapping.configType == reflect.TypeOf(RepositorySpec{}) {
			repositoryMapping = mapping
			break
		}
	}
	if repositoryMapping.configType == nil {
		t.Fatal("RepositorySpec schema mapping is missing")
	}
	if err := compareSchemaTypeProperties(schema, repositoryMapping); err == nil {
		t.Fatal("schema drift check accepted an integer repository name")
	}
}

func TestOrganizationSchemaDriftCheckDetectsRequiredPrivacy(t *testing.T) {
	t.Parallel()

	schema := loadOrganizationSchema(t)
	encoded, err := json.Marshal(schema)
	if err != nil {
		t.Fatalf("marshal schema copy: %v", err)
	}
	var broken map[string]any
	if err := json.Unmarshal(encoded, &broken); err != nil {
		t.Fatalf("parse schema copy: %v", err)
	}
	team, ok := schemaMapAt(broken, "properties", "teams", "items")
	if !ok {
		t.Fatal("team schema is missing")
	}
	required, ok := team["required"].([]any)
	if !ok {
		t.Fatalf("team required fields = %v, want an array", team["required"])
	}
	team["required"] = append(required, "privacy")

	var teamMapping organizationSchemaRequiredFieldMapping
	for _, mapping := range organizationSchemaRequiredFieldMappings() {
		if mapping.name == "TeamSpec" {
			teamMapping = mapping
			break
		}
	}
	if teamMapping.name == "" {
		t.Fatal("TeamSpec required-field mapping is missing")
	}
	if err := compareSchemaRequiredFields(broken, teamMapping); err == nil || !strings.Contains(err.Error(), "privacy") {
		t.Fatalf("required-field drift error = %v, want extra privacy field", err)
	}
}

func TestOrganizationSchemaDriftCheckDetectsNewCustomYAMLField(t *testing.T) {
	t.Parallel()

	schema := loadOrganizationSchema(t)
	var inviteMapping organizationSchemaTypeMapping
	for _, mapping := range organizationSchemaTypeMappings() {
		if mapping.name == "InviteSpec" {
			inviteMapping = mapping
			break
		}
	}
	if inviteMapping.configType == nil {
		t.Fatal("InviteSpec schema mapping is missing")
	}

	fields := make([]reflect.StructField, inviteMapping.configType.NumField()+1)
	for index := 0; index < inviteMapping.configType.NumField(); index++ {
		fields[index] = inviteMapping.configType.Field(index)
	}
	fields[len(fields)-1] = reflect.StructField{
		Name: "ExternalID",
		Type: reflect.TypeOf(""),
		Tag:  reflect.StructTag(`yaml:"external_id"`),
	}
	inviteMapping.configType = reflect.StructOf(fields)

	if err := compareSchemaTypeProperties(schema, inviteMapping); err == nil || !strings.Contains(err.Error(), "external_id") {
		t.Fatalf("drift check error = %v, want unmapped external_id field", err)
	}
}

type organizationSchemaTypeMapping struct {
	name       string
	configType reflect.Type
	path       []string
	customKeys []string
}

type organizationSchemaRequiredFieldMapping struct {
	name     string
	path     []string
	required []string
}

func organizationSchemaRequiredFieldMappings() []organizationSchemaRequiredFieldMapping {
	return []organizationSchemaRequiredFieldMapping{
		{"OrganizationConfig", nil, []string{"organization"}},
		{"OrganizationMemberSpec", []string{"properties", "members", "items"}, []string{"username", "role"}},
		{"InviteSpec", []string{"properties", "invites", "items"}, nil},
		{"RepositorySpec", []string{"properties", "repositories", "items"}, []string{"name", "visibility"}},
		{"TemplateSpec", []string{"properties", "repositories", "items", "properties", "template"}, nil},
		{"TeamSpec", []string{"properties", "teams", "items"}, []string{"slug", "name"}},
		{"TeamMemberSpec", []string{"properties", "teams", "items", "properties", "members", "items"}, []string{"username"}},
		{"TeamRepositorySpec", []string{"properties", "teams", "items", "properties", "repositories", "items"}, []string{"name", "permission"}},
	}
}

func compareSchemaRequiredFields(schema map[string]any, mapping organizationSchemaRequiredFieldMapping) error {
	object, ok := schemaMapAt(schema, mapping.path...)
	if !ok {
		return fmt.Errorf("%s schema path %q is missing", mapping.name, mapping.path)
	}
	if err := compareRequiredFieldSet(object, mapping.required); err != nil {
		return fmt.Errorf("%s: %w", mapping.name, err)
	}
	return nil
}

func compareRequiredFieldSet(object map[string]any, want []string) error {
	var got []string
	if raw, exists := object["required"]; exists {
		items, ok := raw.([]any)
		if !ok {
			return fmt.Errorf("required fields = %v, want an array", raw)
		}
		got = make([]string, 0, len(items))
		for _, item := range items {
			field, ok := item.(string)
			if !ok {
				return fmt.Errorf("required field %v is not a string", item)
			}
			got = append(got, field)
		}
	}
	want = append([]string(nil), want...)
	sort.Strings(got)
	sort.Strings(want)
	if !equalStrings(got, want) {
		return fmt.Errorf("required fields = %v, want %v", got, want)
	}
	return nil
}

func organizationSchemaTypeMappings() []organizationSchemaTypeMapping {
	return []organizationSchemaTypeMapping{
		{"OrganizationConfig", reflect.TypeOf(OrganizationConfig{}), []string{"properties"}, nil},
		{"OrganizationMemberSpec", reflect.TypeOf(OrganizationMemberSpec{}), []string{"properties", "members", "items", "properties"}, nil},
		{"InviteSpec", reflect.TypeOf(InviteSpec{}), []string{"properties", "invites", "items", "properties"}, []string{"username", "email", "user_id", "role", "team_slugs"}},
		{"RepositorySpec", reflect.TypeOf(RepositorySpec{}), []string{"properties", "repositories", "items", "properties"}, []string{"owner", "name", "template", "visibility", "description", "homepage", "topics", "allow_forking", "archived", "is_template"}},
		{"TemplateSpec", reflect.TypeOf(TemplateSpec{}), []string{"properties", "repositories", "items", "properties", "template", "properties"}, []string{"owner", "name", "include_all_branches"}},
		{"TeamSpec", reflect.TypeOf(TeamSpec{}), []string{"properties", "teams", "items", "properties"}, nil},
		{"TeamMemberSpec", reflect.TypeOf(TeamMemberSpec{}), []string{"properties", "teams", "items", "properties", "members", "items", "properties"}, nil},
		{"TeamRepositorySpec", reflect.TypeOf(TeamRepositorySpec{}), []string{"properties", "teams", "items", "properties", "repositories", "items", "properties"}, nil},
	}
}

func compareSchemaTypeProperties(schema map[string]any, mapping organizationSchemaTypeMapping) error {
	properties, ok := schemaMapAt(schema, mapping.path...)
	if !ok {
		return fmt.Errorf("schema path %q is missing", mapping.path)
	}

	fieldKeys := make([]string, 0, mapping.configType.NumField())
	for i := 0; i < mapping.configType.NumField(); i++ {
		if key := yamlFieldName(mapping.configType.Field(i)); key != "" {
			fieldKeys = append(fieldKeys, key)
		}
	}
	sort.Strings(fieldKeys)
	if mapping.customKeys != nil {
		customKeys := append([]string(nil), mapping.customKeys...)
		sort.Strings(customKeys)
		if !equalStrings(customKeys, fieldKeys) {
			return fmt.Errorf("%s custom YAML key mapping = %v, want exported YAML-tagged fields %v", mapping.name, customKeys, fieldKeys)
		}
	}
	want := fieldKeys
	got := make([]string, 0, len(properties))
	for key := range properties {
		got = append(got, key)
	}
	sort.Strings(want)
	sort.Strings(got)
	if !equalStrings(got, want) {
		return fmt.Errorf("schema properties = %v, want %v", got, want)
	}

	for name, rawProperty := range properties {
		property, ok := rawProperty.(map[string]any)
		if !ok {
			return fmt.Errorf("schema property %q is not an object", name)
		}
		field, ok := configFieldByYAMLName(mapping.configType, name)
		if !ok {
			return fmt.Errorf("config type %s has no YAML field for property %q", mapping.configType, name)
		}
		wantTypes, err := configSchemaTypes(field.Type)
		if err != nil {
			return fmt.Errorf("%s.%s: %w", mapping.name, field.Name, err)
		}
		if mapping.configType == reflect.TypeOf(RepositorySpec{}) && name == "is_template" {
			wantTypes = append(wantTypes, "null")
		}
		gotTypes := schemaTypes(property)
		sort.Strings(wantTypes)
		sort.Strings(gotTypes)
		if !equalStrings(gotTypes, wantTypes) {
			return fmt.Errorf("%s.%s schema types = %v, want %v", mapping.name, field.Name, gotTypes, wantTypes)
		}
	}
	return nil
}

func configFieldByYAMLName(configType reflect.Type, name string) (reflect.StructField, bool) {
	for index := 0; index < configType.NumField(); index++ {
		field := configType.Field(index)
		if yamlFieldName(field) == name {
			return field, true
		}
	}
	return reflect.StructField{}, false
}

func configSchemaTypes(fieldType reflect.Type) ([]string, error) {
	switch fieldType.Kind() {
	case reflect.Pointer:
		types, err := configSchemaTypes(fieldType.Elem())
		if err != nil {
			return nil, err
		}
		return append(types, "null"), nil
	case reflect.String:
		return []string{"string"}, nil
	case reflect.Bool:
		return []string{"boolean"}, nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return []string{"integer"}, nil
	case reflect.Slice, reflect.Array:
		return []string{"array", "null"}, nil
	case reflect.Struct:
		switch fieldType {
		case reflect.TypeOf(OptionalString{}):
			return []string{"string"}, nil
		case reflect.TypeOf(OptionalInt64{}):
			return []string{"integer"}, nil
		default:
			return []string{"object"}, nil
		}
	default:
		return nil, fmt.Errorf("unsupported config field type %s", fieldType)
	}
}

func schemaTypes(property map[string]any) []string {
	types := make([]string, 0, 2)
	switch value := property["type"].(type) {
	case string:
		types = append(types, value)
	case []any:
		for _, item := range value {
			if name, ok := item.(string); ok {
				types = append(types, name)
			}
		}
	}
	if enum, ok := property["enum"].([]any); ok {
		for _, value := range enum {
			switch value.(type) {
			case string:
				types = append(types, "string")
			case bool:
				types = append(types, "boolean")
			case float64:
				types = append(types, "number")
			}
		}
	}
	for _, keyword := range []string{"anyOf", "oneOf"} {
		branches, ok := property[keyword].([]any)
		if !ok {
			continue
		}
		for _, branch := range branches {
			if branchObject, ok := branch.(map[string]any); ok {
				types = append(types, schemaTypes(branchObject)...)
			}
		}
	}
	return uniqueSortedStrings(types)
}

func uniqueSortedStrings(values []string) []string {
	sort.Strings(values)
	if len(values) < 2 {
		return values
	}
	unique := values[:1]
	for _, value := range values[1:] {
		if value != unique[len(unique)-1] {
			unique = append(unique, value)
		}
	}
	return unique
}

func yamlFieldName(field reflect.StructField) string {
	if !field.IsExported() {
		return ""
	}
	name := strings.Split(field.Tag.Get("yaml"), ",")[0]
	if name == "" || name == "-" {
		return ""
	}
	return name
}

func schemaCanonicalEnums(schema map[string]any, path ...string) ([]string, error) {
	property, ok := schemaMapAt(schema, path...)
	if !ok {
		return nil, fmt.Errorf("schema path %q is missing", path)
	}
	branches, ok := property["anyOf"].([]any)
	if !ok {
		return nil, fmt.Errorf("schema path %q does not use anyOf", path)
	}
	for _, branch := range branches {
		branchObject, ok := branch.(map[string]any)
		if !ok {
			continue
		}
		enum, ok := branchObject["enum"].([]any)
		if !ok {
			continue
		}
		values := make([]string, 0, len(enum))
		for _, value := range enum {
			text, ok := value.(string)
			if !ok {
				return nil, fmt.Errorf("schema enum at %q contains non-string value %v", path, value)
			}
			values = append(values, text)
		}
		sort.Strings(values)
		return values, nil
	}
	return nil, fmt.Errorf("schema path %q has no canonical enum branch", path)
}

func schemaTypeIncludes(schema map[string]any, path []string, want string) bool {
	property, ok := schemaMapAt(schema, path...)
	if !ok {
		return false
	}
	switch value := property["type"].(type) {
	case string:
		return value == want
	case []any:
		for _, item := range value {
			if item == want {
				return true
			}
		}
	}
	return false
}

func schemaRequires(schema map[string]any, path []string, want string) bool {
	object, ok := schemaMapAt(schema, path...)
	if !ok {
		return false
	}
	required, ok := object["required"].([]any)
	if !ok {
		return false
	}
	for _, item := range required {
		if item == want {
			return true
		}
	}
	return false
}

func schemaMapAt(root any, path ...string) (map[string]any, bool) {
	var current = root
	for _, key := range path {
		object, ok := current.(map[string]any)
		if !ok {
			return nil, false
		}
		current, ok = object[key]
		if !ok {
			return nil, false
		}
	}
	object, ok := current.(map[string]any)
	return object, ok
}

func equalStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func assertSchemaDescriptionsAndNoDefaults(t *testing.T, value any, path []string) {
	t.Helper()

	switch node := value.(type) {
	case map[string]any:
		if _, exists := node["default"]; exists {
			t.Errorf("schema path %q declares a default keyword", path)
		}
		if rawProperties, exists := node["properties"]; exists {
			properties, ok := rawProperties.(map[string]any)
			if !ok {
				t.Errorf("schema properties at %q are not an object", path)
				return
			}
			for name, rawProperty := range properties {
				property, ok := rawProperty.(map[string]any)
				propertyPath := append(append([]string(nil), path...), name)
				if !ok {
					t.Errorf("schema property %q is not an object", propertyPath)
					continue
				}
				description, ok := property["description"].(string)
				if !ok || strings.TrimSpace(description) == "" {
					t.Errorf("schema property %q has no description", propertyPath)
				}
				assertSchemaDescriptionsAndNoDefaults(t, property, propertyPath)
			}
		}
		for _, key := range []string{"items", "anyOf", "oneOf", "allOf", "not", "if", "then", "else"} {
			if nested, exists := node[key]; exists {
				assertSchemaDescriptionsAndNoDefaults(t, nested, append(append([]string(nil), path...), key))
			}
		}
	case []any:
		for index, item := range node {
			assertSchemaDescriptionsAndNoDefaults(t, item, append(append([]string(nil), path...), fmt.Sprint(index)))
		}
	}
}

func loadOrganizationYAML(t *testing.T, source string) (OrganizationConfig, error) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "organization.yaml")
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatalf("write organization YAML probe: %v", err)
	}
	return LoadFile(path)
}
