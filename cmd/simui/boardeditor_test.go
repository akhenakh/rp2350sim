package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akhenakh/rp2350sim/internal/board"
)

func TestBoardTemplateValid(t *testing.T) {
	res := board.Check([]byte(boardTemplate()), "")
	if len(res.Issues) != 0 {
		t.Fatalf("template: %+v", res.Issues)
	}
}

func TestYAMLSpans(t *testing.T) {
	spans := yamlSpans("boards:\n  - id: x # comment\n")
	if len(spans[0]) == 0 {
		t.Fatal("no spans on the boards line")
	}
	if len(spans[1]) == 0 {
		t.Fatal("no spans on the board line")
	}
}

func TestBoardEditorSaveAppends(t *testing.T) {
	oldCustom, oldBoards, oldSource, oldEd := customBoardsPath, boards, boardsSource, boardEd
	defer func() {
		customBoardsPath, boards, boardsSource, boardEd = oldCustom, oldBoards, oldSource, oldEd
	}()
	customBoardsPath = ""
	dir := t.TempDir()
	path := filepath.Join(dir, "boards.yaml")
	boardEd = boardEditorState{open: true, savePath: path}
	boardEd.doc.SetText(boardTemplate())

	boardEd.save()
	if boardEd.open {
		t.Fatalf("editor stayed open: %s", boardEd.status)
	}
	loaded, err := board.LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, b := range loaded {
		if b.ID == "my-board" {
			found = true
		}
	}
	if !found {
		t.Fatalf("my-board not in %s", path)
	}
	if boardsSource != path {
		t.Fatalf("boardsSource = %q, want %q", boardsSource, path)
	}
}

func TestBoardEditorRejectsInvalid(t *testing.T) {
	oldEd := boardEd
	defer func() { boardEd = oldEd }()
	dir := t.TempDir()
	path := filepath.Join(dir, "boards.yaml")
	boardEd = boardEditorState{open: true, savePath: path}
	boardEd.doc.SetText("boards:\n  - id: dup\n  - id: dup\n")
	boardEd.save()
	if !boardEd.open {
		t.Fatal("editor closed on invalid YAML")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("invalid file was written: %v", err)
	}
}

func TestBoardEditorEditsExisting(t *testing.T) {
	oldCustom, oldBoards, oldSource, oldEd := customBoardsPath, boards, boardsSource, boardEd
	defer func() {
		customBoardsPath, boards, boardsSource, boardEd = oldCustom, oldBoards, oldSource, oldEd
	}()
	dir := t.TempDir()
	path := filepath.Join(dir, "boards.yaml")
	if err := os.WriteFile(path, []byte("boards:\n  - id: x\n    name: Old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	customBoardsPath = path
	boardEd = boardEditorState{open: true, id: "x", sourcePath: path, savePath: path}
	boardEd.doc.SetText("boards:\n  - id: x\n    name: New name\n")
	boardEd.save()
	if boardEd.open {
		t.Fatalf("editor stayed open: %s", boardEd.status)
	}
	loaded, err := board.LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded) != 1 || loaded[0].Name != "New name" {
		t.Fatalf("loaded = %+v", loaded)
	}
	if !strings.Contains(boardPickerNote, path) {
		t.Fatalf("note = %q", boardPickerNote)
	}
}
