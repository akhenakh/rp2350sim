package main

import (
	"testing"

	"github.com/akhenakh/rp2350sim/internal/board"
)

// drainForTest simulates the RootView drain so uiDo can run without a window.
func drainForTest(t *testing.T) {
	t.Helper()
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case fn := <-uiActions:
				fn()
			case <-stop:
				return
			}
		}
	}()
	t.Cleanup(func() {
		close(stop)
		<-done
	})
}

func TestUIMCPHostMarshalsState(t *testing.T) {
	drainForTest(t)
	oldBoards, oldSelected, oldTab := boards, selectedBoard, activeTab
	t.Cleanup(func() {
		boards, selectedBoard, activeTab = oldBoards, oldSelected, oldTab
		clearInputViews()
	})

	b := &board.BoardDef{ID: "mcp-test", Name: "MCP test"}
	boards = []BoardDef{*b}
	selectedBoard = &boards[0]
	if err := (uiMCPHost{}).SelectTab("console"); err != nil {
		t.Fatalf("SelectTab: %v", err)
	}
	if activeTab != tabConsole {
		t.Fatalf("activeTab = %d, want console", activeTab)
	}

	updated := &board.BoardDef{ID: "mcp-test", Name: "MCP test", Description: "updated"}
	if err := (uiMCPHost{}).BoardSelected(updated); err != nil {
		t.Fatalf("BoardSelected: %v", err)
	}
	if selectedBoard == nil || selectedBoard.Description != "updated" {
		t.Fatalf("selectedBoard = %+v", selectedBoard)
	}
	if activeTab != tabBoard {
		t.Fatalf("board selection left tab %d", activeTab)
	}
}
