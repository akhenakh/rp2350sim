package board

import (
	"encoding/json"
	"fmt"
	"sync"

	"gopkg.in/yaml.v3"
)

// schemaIssues performs the structural part of the JSON Schema check: it
// catches unknown fields and object/array shape errors with source positions.
// Value ranges and cross-field rules stay in parseBoards.
func schemaIssues(data []byte) []Issue {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil
	}
	doc := documentRoot(&root)
	if doc == nil {
		return nil
	}
	schema := schemaDocument()
	if schema == nil {
		return nil
	}
	var out []Issue
	checkSchemaNode(doc, schema, &out)
	return out
}

var (
	schemaOnce sync.Once
	schemaRoot map[string]any
)

func schemaDocument() map[string]any {
	schemaOnce.Do(func() {
		_ = json.Unmarshal(boardsSchemaJSON, &schemaRoot)
	})
	return schemaRoot
}

func checkSchemaNode(node *yaml.Node, schema map[string]any, out *[]Issue) {
	if node == nil || schema == nil {
		return
	}
	schema = resolveSchema(schema)
	if schema == nil {
		return
	}
	if branches, ok := schema["oneOf"].([]any); ok {
		if branch := matchingBranch(node, branches); branch != nil {
			checkSchemaNode(node, branch, out)
		}
		return
	}
	if branches, ok := schema["anyOf"].([]any); ok {
		if branch := matchingBranch(node, branches); branch != nil {
			checkSchemaNode(node, branch, out)
		}
		return
	}

	switch schemaType(schema) {
	case "object":
		if node.Kind != yaml.MappingNode {
			*out = append(*out, schemaIssue(node, "expected a mapping", "use key: value pairs"))
			return
		}
		props, _ := schema["properties"].(map[string]any)
		ap := schema["additionalProperties"]
		for i := 0; i+1 < len(node.Content); i += 2 {
			key := node.Content[i]
			value := node.Content[i+1]
			prop, known := props[key.Value]
			if known {
				if child, ok := prop.(map[string]any); ok {
					checkSchemaNode(value, child, out)
				}
				continue
			}
			switch extra := ap.(type) {
			case bool:
				if !extra {
					*out = append(*out, schemaIssue(key,
						fmt.Sprintf("unknown field %q", key.Value),
						"remove it or check the spelling"))
				}
			case map[string]any:
				checkSchemaNode(value, extra, out)
			}
		}
	case "array":
		if node.Kind != yaml.SequenceNode {
			*out = append(*out, schemaIssue(node, "expected a list", "wrap the entries in [ ] or - items"))
			return
		}
		item, _ := schema["items"].(map[string]any)
		for _, child := range node.Content {
			checkSchemaNode(child, item, out)
		}
	case "string":
		if node.Kind != yaml.ScalarNode {
			*out = append(*out, schemaIssue(node, "expected a string", ""))
		}
	case "integer", "number":
		if node.Kind != yaml.ScalarNode {
			*out = append(*out, schemaIssue(node, "expected a number", ""))
		}
	case "boolean":
		if node.Kind != yaml.ScalarNode {
			*out = append(*out, schemaIssue(node, "expected true or false", ""))
		}
	}
}

func resolveSchema(schema map[string]any) map[string]any {
	ref, _ := schema["$ref"].(string)
	if ref == "" {
		return schema
	}
	const prefix = "#/$defs/"
	if len(ref) <= len(prefix) || ref[:len(prefix)] != prefix {
		return nil
	}
	root := schemaDocument()
	defs, _ := root["$defs"].(map[string]any)
	def, _ := defs[ref[len(prefix):]].(map[string]any)
	return def
}

func matchingBranch(node *yaml.Node, branches []any) map[string]any {
	want := ""
	switch node.Kind {
	case yaml.MappingNode:
		want = "object"
	case yaml.SequenceNode:
		want = "array"
	case yaml.ScalarNode:
		want = "string"
	}
	for _, raw := range branches {
		branch, _ := raw.(map[string]any)
		if branch == nil {
			continue
		}
		if schemaType(branch) == want {
			return branch
		}
	}
	return nil
}

func schemaType(schema map[string]any) string {
	t, _ := schema["type"].(string)
	return t
}

func schemaIssue(node *yaml.Node, msg, fix string) Issue {
	line, col := node.Line, node.Column
	if line == 0 {
		line, col = 1, 1
	}
	return Issue{Line: line, Column: col, Message: msg, Fix: fix}
}
