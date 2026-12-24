package config

import (
	"encoding/json"
	"os"
	"path/filepath"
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
