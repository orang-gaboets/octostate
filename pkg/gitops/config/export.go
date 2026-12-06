package config

import (
	"bytes"
	"encoding/json"
	"fmt"

	"gopkg.in/yaml.v3"
)

// ExportFormatVersion is the version of the JSON document ExportJSON writes.
const ExportFormatVersion = 1

// ExportJSON returns cfg's validated, normalized desired state as
// deterministic, indented JSON with a trailing newline. The config object is
// a direct translation of the canonical YAML that DesiredStateIdentity hashes,
// so it keeps the same key order, list order and field presence: an omitted
// optional field is absent, an explicit YAML null is JSON null. The document
// also carries the identity config plan reports for the same config.
func ExportJSON(cfg OrganizationConfig) ([]byte, error) {
	identity, err := DesiredStateIdentity(cfg)
	if err != nil {
		return nil, err
	}
	canonical, err := EncodeYAML(cfg)
	if err != nil {
		return nil, err
	}
	var root yaml.Node
	if err := yaml.Unmarshal(canonical, &root); err != nil {
		return nil, fmt.Errorf("export desired state: %w", err)
	}
	if root.Kind != yaml.DocumentNode || len(root.Content) != 1 {
		return nil, fmt.Errorf("export desired state: canonical YAML is not one document")
	}

	var compact bytes.Buffer
	fmt.Fprintf(&compact, `{"format_version":%d,"desired_config_identity":`, ExportFormatVersion)
	if err := writeJSONString(&compact, identity); err != nil {
		return nil, err
	}
	compact.WriteString(`,"config":`)
	if err := writeJSONNode(&compact, root.Content[0]); err != nil {
		return nil, err
	}
	compact.WriteByte('}')

	var out bytes.Buffer
	if err := json.Indent(&out, compact.Bytes(), "", "  "); err != nil {
		return nil, fmt.Errorf("export desired state: %w", err)
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

func writeJSONNode(out *bytes.Buffer, node *yaml.Node) error {
	switch node.Kind {
	case yaml.MappingNode:
		out.WriteByte('{')
		for i := 0; i < len(node.Content); i += 2 {
			if i > 0 {
				out.WriteByte(',')
			}
			if err := writeJSONString(out, node.Content[i].Value); err != nil {
				return err
			}
			out.WriteByte(':')
			if err := writeJSONNode(out, node.Content[i+1]); err != nil {
				return err
			}
		}
		out.WriteByte('}')
	case yaml.SequenceNode:
		out.WriteByte('[')
		for i, item := range node.Content {
			if i > 0 {
				out.WriteByte(',')
			}
			if err := writeJSONNode(out, item); err != nil {
				return err
			}
		}
		out.WriteByte(']')
	case yaml.ScalarNode:
		switch node.ShortTag() {
		case "!!null":
			out.WriteString("null")
		case "!!str":
			return writeJSONString(out, node.Value)
		case "!!bool", "!!int":
			var value any
			if err := node.Decode(&value); err != nil {
				return fmt.Errorf("export desired state: %w", err)
			}
			encoded, err := json.Marshal(value)
			if err != nil {
				return fmt.Errorf("export desired state: %w", err)
			}
			out.Write(encoded)
		default:
			return fmt.Errorf("export desired state: unsupported scalar tag %s", node.ShortTag())
		}
	default:
		return fmt.Errorf("export desired state: unsupported YAML node kind %d", node.Kind)
	}
	return nil
}

func writeJSONString(out *bytes.Buffer, value string) error {
	encoder := json.NewEncoder(out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return fmt.Errorf("export desired state: %w", err)
	}
	out.Truncate(out.Len() - 1) // Encode appends a newline.
	return nil
}
