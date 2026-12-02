package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/akhenakh/rp2350sim/internal/board"
	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"

	. "go.hasen.dev/shirei"
	. "go.hasen.dev/shirei/widgets"
)

// boardEditorState is the YAML linter/editor shown from the board picker.
type boardEditorState struct {
	open       bool
	id         string // board being edited, "" for a new board
	sourcePath string // file the board came from, "" for the embedded list
	doc        TextDocument
	issues     []board.Issue
	issueLines map[int]bool
	spans      map[int][]StyleSpan
	savePath   string
	status     string
}

var boardEd boardEditorState

// boardPickerNote is shown under the board list after a save or a load error.
var boardPickerNote string

func boardTemplate() string {
	return `# rp2350sim board definition. See docs/boards-yaml.md.
boards:
  - id: my-board
    name: My board
    description: RP2350A with a custom device
    # Add devices here, for example:
    # lcd: { spi: 0, cs: 9, dc: 8, rst: 12, width: 240, height: 320 }
    scope: [0, 1]
`
}

func defaultBoardSavePath() string {
	if boardsSource != "" {
		return boardsSource
	}
	return "boards.yaml"
}

func openNewBoardEditor() {
	boardPickerNote = ""
	boardEd = boardEditorState{open: true, savePath: defaultBoardSavePath()}
	boardEd.doc.SetText(boardTemplate())
	boardEd.revalidate()
	RequestNextFrame()
}

func openBoardEditor(b *BoardDef) {
	if boardsSource == "" {
		boardPickerNote = "Built-in boards are read-only; use “Create a new board” to start from a template."
		RequestNextFrame()
		return
	}
	text, err := board.BoardYAML(boardsSource, b.ID)
	if err != nil {
		boardPickerNote = err.Error()
		RequestNextFrame()
		return
	}
	boardPickerNote = ""
	boardEd = boardEditorState{
		open:       true,
		id:         b.ID,
		sourcePath: boardsSource,
		savePath:   boardsSource,
	}
	boardEd.doc.SetText(text)
	boardEd.revalidate()
	RequestNextFrame()
}

func closeBoardEditor() {
	boardEd.open = false
}

func (e *boardEditorState) revalidate() {
	e.issues = nil
	e.issueLines = map[int]bool{}
	base := "."
	if e.savePath != "" {
		base = filepath.Dir(e.savePath)
	}
	res := board.Check([]byte(e.doc.Text()), base)
	e.issues = res.Issues
	for _, issue := range res.Issues {
		if issue.Line > 0 {
			e.issueLines[issue.Line] = true
		}
	}
}

func (e *boardEditorState) save() {
	path := strings.TrimSpace(e.savePath)
	if path == "" {
		path = defaultBoardSavePath()
		e.savePath = path
	}
	e.revalidate()
	if len(e.issues) > 0 {
		e.status = "Fix the YAML errors before saving."
		return
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			e.status = err.Error()
			return
		}
		// A new board saved to a new file starts from the built-in list, so
		// the picker keeps every board.
		if e.id == "" {
			data = board.EmbeddedYAML()
		}
	}
	updated, err := board.UpsertBoardYAML(data, e.doc.Text(), e.id)
	if err != nil {
		e.status = err.Error()
		return
	}
	if res := board.Check(updated, filepath.Dir(path)); len(res.Issues) > 0 {
		e.issues = res.Issues
		e.issueLines = map[int]bool{}
		for _, issue := range res.Issues {
			if issue.Line > 0 {
				e.issueLines[issue.Line] = true
			}
		}
		e.status = "The saved file would be invalid."
		return
	}
	if err := board.WriteBoardFile(path, updated); err != nil {
		e.status = err.Error()
		return
	}
	customBoardsPath = path
	if err := reloadBoards(); err != nil {
		e.status = err.Error()
		return
	}
	boardPickerNote = fmt.Sprintf("Saved board to %s", path)
	e.open = false
}

func boardEditorModal() {
	if !boardEd.open {
		return
	}
	Modal(1040, closeBoardEditor, func() {
		Container(Attrs(Gap(10), Pad(16)), func() {
			title := "Create a board"
			if boardEd.id != "" {
				title = "Edit " + boardEd.id
			}
			Label(title, FontSize(20), FontWeight(700))
			if boardEd.sourcePath != "" {
				Label(boardEd.sourcePath, FontSize(11), TextColor(220, 6, 62, 1))
			} else {
				Label("Save to a boards.yaml file to add it to the picker.", FontSize(11), TextColor(220, 6, 62, 1))
			}

			Container(Attrs(Row, CrossMid, Gap(8)), func() {
				if Button(NoIcon, "Validate") {
					boardEd.revalidate()
					if len(boardEd.issues) == 0 {
						boardEd.status = "YAML is valid."
					} else {
						boardEd.status = fmt.Sprintf("%d error(s).", len(boardEd.issues))
					}
				}
				if Button(NoIcon, "Save") {
					boardEd.save()
				}
				if Button(NoIcon, "Close") {
					closeBoardEditor()
				}
				if boardEd.status != "" {
					Label(boardEd.status, FontSize(11), TextColor(200, 30, 72, 1))
				}
			})

			Container(Attrs(FixHeight(540), Grow(1), Expand, Clip, BorderWidth(1), BorderColor(220, 8, 26, 1),
				Background(220, 8, 9, 1)), func() {
				st := TextEditorStyled(&boardEd.doc, TextEditorAttrs{
					TextStyle:      TextStyle(Fonts(Monospace...), FontSize(13)),
					LineNumbers:    true,
					LineSpans:      boardEditorSpans,
					LineBackground: boardEditorLineBackground,
				}, CurrentColorScheme.TextInput, CurrentColorScheme.ScrollBar)
				if st.Changed {
					boardEd.spans = nil
					boardEd.revalidate()
					boardEd.status = ""
				}
			})

			Container(Attrs(Row, CrossMid, Gap(8)), func() {
				Label("Save to", FontSize(12), FontWeight(600))
				attrs := DefaultTextInputAttrs()
				attrs.MinWidth = 620
				TextInputExt(&boardEd.savePath, attrs)
				if Button(NoIcon, "Save board") {
					boardEd.save()
				}
			})

			if len(boardEd.issues) > 0 {
				Container(Attrs(Gap(3), FixHeight(82), Clip, Viewport, Pad(6), Background(0, 60, 12, 1)), func() {
					ScrollOnInput()
					for _, issue := range boardEd.issues {
						Container(Attrs(Row, Gap(8), CrossMid), func() {
							if Button(NoIcon, fmt.Sprintf("line %d", issue.Line)) {
								line := max(0, issue.Line-1)
								TextEditorScrollToLine(&boardEd.doc, line, 0.3)
							}
							Label(issue.Message, FontSize(11), TextColor(0, 60, 70, 1))
							if issue.Fix != "" {
								Label("fix: "+issue.Fix, FontSize(11), TextColor(200, 30, 72, 1))
							}
						})
					}
				})
			} else {
				Label("YAML is valid.", FontSize(11), TextColor(120, 45, 70, 1))
			}
		})
	})
}

func boardEditorLineBackground(line int) Vec4 {
	if boardEd.issueLines[line] {
		return Vec4{0, 70, 55, 0.12}
	}
	return Vec4{}
}

func boardEditorSpans(line int, _ TextStyleAttrs) []StyleSpan {
	if boardEd.spans == nil {
		boardEd.spans = yamlSpans(boardEd.doc.Text())
	}
	return boardEd.spans[line]
}

// yamlSpans tokenises the whole document and maps Chroma tokens to rune spans
// per logical line. The editor paints only the token colors.
func yamlSpans(text string) map[int][]StyleSpan {
	out := map[int][]StyleSpan{}
	lexer := lexers.Get("yaml")
	if lexer == nil {
		return out
	}
	iter, err := lexer.Tokenise(nil, text)
	if err != nil {
		return out
	}
	line, col := 0, 0
	for _, tok := range iter.Tokens() {
		color := yamlTokenColor(tok.Type)
		parts := strings.Split(tok.Value, "\n")
		for i, part := range parts {
			if i > 0 {
				line++
				col = 0
			}
			n := utf8.RuneCountInString(part)
			if n > 0 {
				out[line] = append(out[line], StyleSpan{
					From:  col,
					To:    col + n,
					Style: TextStyleAttrs{TextColor: color},
				})
			}
			col += n
		}
	}
	return out
}

func yamlTokenColor(t chroma.TokenType) Vec4 {
	switch {
	case t.InCategory(chroma.Comment):
		return Vec4{210, 8, 52, 1}
	case t.InCategory(chroma.Keyword):
		return Vec4{280, 42, 76, 1}
	case t == chroma.NameTag || t == chroma.NameAttribute:
		return Vec4{205, 55, 74, 1}
	case t.InCategory(chroma.LiteralString):
		return Vec4{120, 42, 72, 1}
	case t.InCategory(chroma.LiteralNumber):
		return Vec4{30, 70, 72, 1}
	case t.InCategory(chroma.Operator) || t.InCategory(chroma.Punctuation):
		return Vec4{220, 8, 64, 1}
	case t == chroma.Error:
		return Vec4{0, 70, 65, 1}
	}
	return Vec4{220, 6, 80, 1}
}
