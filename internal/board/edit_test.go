package board

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckEmbedded(t *testing.T) {
	res := Check(EmbeddedYAML(), "")
	if len(res.Issues) != 0 {
		t.Fatalf("embedded boards: %+v", res.Issues)
	}
	if res.Boards == 0 {
		t.Fatal("embedded boards: no boards")
	}
}

func TestCheckYAMLAnchorsAndMergeKeys(t *testing.T) {
	data := []byte(`templates:
  base: &base
    package: qfn80
    sd: &sd
      spi: 0
      cs: 23
boards:
  - <<: *base
    id: node-ok
    name: Healthy
    sd: *sd
  - <<: *base
    id: node-low
    name: Low
    sd:
      <<: *sd
      cs: 24
`)
	res := Check(data, "")
	if len(res.Issues) != 0 {
		t.Fatalf("issues = %+v", res.Issues)
	}
	if res.Boards != 2 {
		t.Fatalf("boards = %d, want 2", res.Boards)
	}
}

func TestCheckMergeKeyInheritsValidation(t *testing.T) {
	data := []byte(`templates:
  base: &base
    bogus: true
boards:
  - <<: *base
    id: merged
`)
	res := Check(data, "")
	var found bool
	for _, issue := range res.Issues {
		if strings.Contains(issue.Message, `unknown field "bogus"`) {
			found = true
		}
	}
	if !found {
		t.Fatalf("merged unknown field not reported: %+v", res.Issues)
	}
}

func TestCheckDuplicateIDLineAndFix(t *testing.T) {
	data := []byte(`boards:
  - id: dup
    name: First
  - id: dup
    name: Second
`)
	res := Check(data, "")
	if len(res.Issues) != 1 {
		t.Fatalf("issues = %+v", res.Issues)
	}
	issue := res.Issues[0]
	if issue.Line != 4 {
		t.Fatalf("line = %d, want 4 (%+v)", issue.Line, issue)
	}
	if !strings.Contains(issue.Fix, "rename") {
		t.Fatalf("fix = %q", issue.Fix)
	}
}

func TestCheckBadPin(t *testing.T) {
	data := []byte(`boards:
  - id: bad
    scope: [60]
`)
	res := Check(data, "")
	if len(res.Issues) != 1 {
		t.Fatalf("issues = %+v", res.Issues)
	}
	if res.Issues[0].Line != 2 {
		t.Fatalf("line = %d, want 2", res.Issues[0].Line)
	}
}

func TestUpsertAndExtractBoard(t *testing.T) {
	edited := `boards:
  - id: custom
    name: Custom board
    description: test
    scope: [0, 1]
`
	data, err := UpsertBoardYAML(EmbeddedYAML(), edited, "")
	if err != nil {
		t.Fatal(err)
	}
	res := Check(data, "")
	if len(res.Issues) != 0 {
		t.Fatalf("upserted boards: %+v", res.Issues)
	}
	if res.Boards == 0 {
		t.Fatal("upserted boards: none")
	}

	// Replace instead of appending a second copy.
	edited = strings.Replace(edited, "Custom board", "Renamed board", 1)
	data, err = UpsertBoardYAML(data, edited, "custom")
	if err != nil {
		t.Fatal(err)
	}
	boards, err := parseBoards(data, "")
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, b := range boards {
		if b.ID == "custom" {
			count++
			if b.Name != "Renamed board" {
				t.Fatalf("name = %q", b.Name)
			}
		}
	}
	if count != 1 {
		t.Fatalf("custom boards = %d, want 1", count)
	}

	snippet, err := BoardYAML("", "pico2")
	if err != nil {
		t.Fatal(err)
	}
	snippetBoards, err := parseBoards([]byte(snippet), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(snippetBoards) != 1 || snippetBoards[0].ID != "pico2" {
		t.Fatalf("snippet = %+v", snippetBoards)
	}
}

func TestWriteBoardFileValidates(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "boards.yaml")
	if err := WriteBoardFile(path, []byte("boards:\n  - id: dup\n  - id: dup\n")); err == nil {
		t.Fatal("invalid board file was written")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("invalid file exists: %v", err)
	}
	valid := []byte("boards:\n  - id: ok\n    name: OK\n")
	if err := WriteBoardFile(path, valid); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFile(path); err != nil {
		t.Fatal(err)
	}
}

func TestCheckSyntaxErrorLine(t *testing.T) {
	res := Check([]byte("boards:\n  - id: [\n"), "")
	if len(res.Issues) != 1 {
		t.Fatalf("issues = %+v", res.Issues)
	}
	if res.Issues[0].Line != 2 {
		t.Fatalf("line = %d, want 2 (%+v)", res.Issues[0].Line, res.Issues[0])
	}
}

func TestCheckUnknownWifiKindFix(t *testing.T) {
	res := Check([]byte("boards:\n  - id: bad\n    wifi: {kind: nope}\n"), "")
	if len(res.Issues) != 1 || !strings.Contains(res.Issues[0].Fix, "ch9120") {
		t.Fatalf("issues = %+v", res.Issues)
	}
}

func TestSchemaJSON(t *testing.T) {
	var schema struct {
		Defs map[string]json.RawMessage `json:"$defs"`
	}
	if err := json.Unmarshal(Schema(), &schema); err != nil {
		t.Fatal(err)
	}
	var board struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(schema.Defs["board"], &board); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"id", "lcd", "wifi", "ble", "inputs", "scope", "otp", "faults", "traps"} {
		if _, ok := board.Properties[key]; !ok {
			t.Fatalf("schema board has no %q", key)
		}
	}
}

func TestCheckUnknownFieldAndShape(t *testing.T) {
	res := Check([]byte(`boards:
  - id: x
    widht: 3
    lcd: 4
`), "")
	if len(res.Issues) < 2 {
		t.Fatalf("issues = %+v", res.Issues)
	}
	foundUnknown := false
	foundShape := false
	for _, issue := range res.Issues {
		if issue.Line == 3 && strings.Contains(issue.Message, "unknown field") {
			foundUnknown = true
		}
		if issue.Line == 4 && strings.Contains(issue.Message, "mapping") {
			foundShape = true
		}
	}
	if !foundUnknown || !foundShape {
		t.Fatalf("issues = %+v", res.Issues)
	}
}
