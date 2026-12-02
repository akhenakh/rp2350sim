package board

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// SourcePath returns the board file selected by RP2350SIM_BOARDS, or "" when
// the embedded list is in use.
func SourcePath() string { return os.Getenv("RP2350SIM_BOARDS") }

// LoadWithSource loads the board list and reports the file it came from.
func LoadWithSource() ([]BoardDef, string, error) {
	if path := SourcePath(); path != "" {
		boards, err := LoadFile(path)
		return boards, path, err
	}
	boards, err := parseBoards(embeddedBoards, "")
	return boards, "", err
}

// EmbeddedYAML returns the embedded boards.yaml bytes.
func EmbeddedYAML() []byte { return append([]byte(nil), embeddedBoards...) }

//go:embed boards.schema.json
var boardsSchemaJSON []byte

// Schema returns the JSON schema for boards.yaml.
func Schema() []byte { return append([]byte(nil), boardsSchemaJSON...) }

// Issue is one board-file diagnostic. Line and Column are one-based; zero
// means the whole document.
type Issue struct {
	Line    int
	Column  int
	Message string
	// Fix is an optional short suggestion for the error.
	Fix string
}

// CheckResult is the outcome of validating a board document.
type CheckResult struct {
	Boards int
	Issues []Issue
}

// Check parses and validates a boards.yaml document without writing anything.
// Relative paths resolve against baseDir, like LoadFile.
func Check(data []byte, baseDir string) CheckResult {
	lines := collectBoardLines(data)
	issues := schemaIssues(data)
	boards, err := parseBoards(data, baseDir)
	if err != nil {
		issue := Issue{Line: 1, Column: 1, Message: err.Error()}
		if line, ok := lines.lineFor(err.Error()); ok {
			issue.Line = line
		}
		issue.Fix = suggestFix(err.Error())
		issues = append(issues, issue)
	}
	return CheckResult{Boards: len(boards), Issues: issues}
}

// BoardYAML returns a boards.yaml document containing only the requested
// board. An empty path reads the embedded list.
func BoardYAML(path, id string) (string, error) {
	data := embeddedBoards
	if path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		data = b
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return "", err
	}
	node := findBoardNode(&root, id)
	if node == nil {
		return "", fmt.Errorf("boards: board %q not found in %s", id, sourceLabel(path))
	}
	doc := &yaml.Node{
		Kind: yaml.DocumentNode,
		Content: []*yaml.Node{{
			Kind: yaml.MappingNode,
			Content: []*yaml.Node{
				{Kind: yaml.ScalarNode, Value: "boards"},
				{Kind: yaml.SequenceNode, Content: []*yaml.Node{node}},
			},
		}},
	}
	out, err := marshalYAML(doc)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// UpsertBoardYAML adds the board in boardYAML to data. replaceID, when set,
// names the existing board to replace (allowing an id rename); otherwise a
// duplicate id is an error. boardYAML may be a single board mapping or a
// one-board boards.yaml document. Empty data starts a new document.
func UpsertBoardYAML(data []byte, boardYAML, replaceID string) ([]byte, error) {
	var addRoot yaml.Node
	if err := yaml.Unmarshal([]byte(boardYAML), &addRoot); err != nil {
		return nil, fmt.Errorf("board yaml: %w", err)
	}
	boardNode, id, err := extractBoardNode(&addRoot)
	if err != nil {
		return nil, err
	}

	var target yaml.Node
	if len(bytes.TrimSpace(data)) == 0 {
		target = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{
			Kind:    yaml.MappingNode,
			Content: []*yaml.Node{{Kind: yaml.ScalarNode, Value: "boards"}, {Kind: yaml.SequenceNode}},
		}}}
	} else if err := yaml.Unmarshal(data, &target); err != nil {
		return nil, fmt.Errorf("existing boards: %w", err)
	}
	root := documentRoot(&target)
	if root == nil || root.Kind != yaml.MappingNode {
		return nil, errors.New("existing boards: root must be a mapping with a boards list")
	}
	boards := mappingValue(root, "boards")
	if boards == nil {
		boards = &yaml.Node{Kind: yaml.SequenceNode}
		root.Content = append(root.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Value: "boards"}, boards)
	}
	if boards.Kind != yaml.SequenceNode {
		return nil, errors.New("existing boards: boards must be a list")
	}
	for i, item := range boards.Content {
		itemID := itemID(item)
		if replaceID != "" && itemID == replaceID {
			boards.Content[i] = boardNode
			out, err := marshalYAML(&target)
			if err != nil {
				return nil, err
			}
			return out, nil
		}
		if replaceID == "" && itemID == id {
			return nil, fmt.Errorf("board id %q already exists", id)
		}
	}
	boards.Content = append(boards.Content, boardNode)
	out, err := marshalYAML(&target)
	if err != nil {
		return nil, err
	}
	return out, nil
}

func marshalYAML(node *yaml.Node) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(node); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// WriteBoardFile atomically writes a validated board document.
func WriteBoardFile(path string, data []byte) error {
	if issues := Check(data, filepath.Dir(path)).Issues; len(issues) > 0 {
		return fmt.Errorf("%s:%d:%d: %s", path, issues[0].Line, issues[0].Column, issues[0].Message)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".boards-*.yaml")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

func sourceLabel(path string) string {
	if path == "" {
		return "the embedded list"
	}
	return path
}

func documentRoot(doc *yaml.Node) *yaml.Node {
	if doc == nil || len(doc.Content) == 0 {
		return nil
	}
	if doc.Kind == yaml.DocumentNode {
		return doc.Content[0]
	}
	return doc
}

func mappingValue(node *yaml.Node, key string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}

func itemID(node *yaml.Node) string {
	if v := mappingValue(node, "id"); v != nil {
		return v.Value
	}
	return ""
}

func findBoardNode(root *yaml.Node, id string) *yaml.Node {
	doc := documentRoot(root)
	boards := mappingValue(doc, "boards")
	if boards == nil || boards.Kind != yaml.SequenceNode {
		return nil
	}
	for _, item := range boards.Content {
		if itemID(item) == id {
			return item
		}
	}
	return nil
}

func extractBoardNode(root *yaml.Node) (*yaml.Node, string, error) {
	doc := documentRoot(root)
	if doc == nil {
		return nil, "", errors.New("board yaml is empty")
	}
	node := doc
	if boards := mappingValue(doc, "boards"); boards != nil {
		if boards.Kind != yaml.SequenceNode || len(boards.Content) != 1 {
			return nil, "", errors.New("board yaml must contain exactly one board")
		}
		node = boards.Content[0]
	}
	if node.Kind != yaml.MappingNode {
		return nil, "", errors.New("board yaml must be a mapping")
	}
	id := itemID(node)
	if id == "" {
		return nil, "", errors.New("board yaml has no id")
	}
	return node, id, nil
}

var yamlLineRE = regexp.MustCompile(`line (\d+)`)

func yamlErrorLine(err error) int {
	if m := yamlLineRE.FindStringSubmatch(err.Error()); m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil {
			return n
		}
	}
	return 1
}

// boardLineMap maps board ids to their source lines so semantic errors from
// the loader can be shown at the right place in the editor.
type boardLineMap map[string][]int

func collectBoardLines(data []byte) boardLineMap {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil
	}
	out := boardLineMap{}
	doc := documentRoot(&root)
	boards := mappingValue(doc, "boards")
	if boards == nil || boards.Kind != yaml.SequenceNode {
		return out
	}
	for _, item := range boards.Content {
		id := itemID(item)
		if id == "" {
			continue
		}
		line := item.Line
		if v := mappingValue(item, "id"); v != nil && v.Line > 0 {
			line = v.Line
		}
		out[id] = append(out[id], line)
	}
	return out
}

func (l boardLineMap) lineFor(msg string) (int, bool) {
	if line := yamlErrorLine(errors.New(msg)); line > 1 || strings.Contains(msg, "line ") {
		return line, true
	}
	id := ""
	switch {
	case strings.HasPrefix(msg, "boards: duplicate id "):
		id = strings.Trim(strings.TrimPrefix(msg, "boards: duplicate id "), `"`)
		if lines := l[id]; len(lines) > 0 {
			return lines[len(lines)-1], true
		}
	case strings.HasPrefix(msg, "boards: "):
		rest := strings.TrimPrefix(msg, "boards: ")
		if i := strings.IndexByte(rest, ':'); i > 0 {
			id = rest[:i]
			if lines := l[id]; len(lines) > 0 {
				return lines[0], true
			}
		}
	}
	return 1, false
}

func suggestFix(msg string) string {
	switch {
	case strings.Contains(msg, "duplicate id"):
		return "rename one of the boards or remove the duplicate entry"
	case strings.Contains(msg, "mutually exclusive"):
		return "keep one transport: wifi kind cyw43439 or ble"
	case strings.Contains(msg, "conflicts with"):
		return "move one of the devices to a different GPIO"
	case strings.Contains(msg, "outside the selected package"),
		strings.Contains(msg, "must be 0..47"):
		return "use a GPIO in 0..47"
	case strings.Contains(msg, "unknown wifi kind"):
		return `use kind "ch9120" or "cyw43439"`
	case strings.Contains(msg, "unknown board"):
		return "check the board id or add it to the file"
	}
	return ""
}
