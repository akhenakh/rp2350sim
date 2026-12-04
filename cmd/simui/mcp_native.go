//go:build !js

package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/akhenakh/rp2350sim/internal/board"
	"github.com/akhenakh/rp2350sim/internal/simmcp"
)

var (
	mcpHTTPFlag  string
	mcpStdioFlag bool
)

func registerMCPFlags() {
	flag.StringVar(&mcpHTTPFlag, "mcp-http", "", "serve the MCP server over HTTP on HOST:PORT (127.0.0.1:0 picks a free port)")
	flag.BoolVar(&mcpStdioFlag, "mcp-stdio", false, "serve MCP over stdin/stdout alongside the UI")
}

// uiMCPHost applies MCP-requested changes on the Shirei UI thread.
type uiMCPHost struct{}

func (uiMCPHost) SelectTab(tab string) error {
	if !uiDo(func() { setTab(tab) }) {
		return fmt.Errorf("UI did not process the tab change")
	}
	return nil
}

func (uiMCPHost) BoardSelected(b *board.BoardDef) error {
	if b == nil {
		return nil
	}
	ok := uiDo(func() {
		// Mirror selectBoard: the old board owns MIDI notes and bus
		// terminals, and the scope channels come from the new board.
		releaseBoardResources()
		found := false
		for i := range boards {
			if boards[i].ID == b.ID {
				boards[i] = *b
				found = true
				break
			}
		}
		if !found {
			boards = append(boards, *b)
		}
		selectedBoard = findBoard(b.ID)
		clearInputViews()
		if selectedBoard != nil {
			scopePins = selectedBoard.ScopePins()
		} else {
			scopePins = nil
		}
		activeTab = tabBoard
		frameTab = -1
	})
	if !ok {
		return fmt.Errorf("UI did not process the board change")
	}
	return nil
}

func (uiMCPHost) BusTerminal(listen, tokens string) error {
	// NewBusTerminal retries the dial for up to 2 seconds. Dial on this
	// goroutine and only touch busTerms on the UI thread.
	t, err := NewBusTerminal(listen)
	if err != nil {
		return err
	}
	ok := uiDo(func() {
		if cur := busTerms[listen]; cur != nil {
			t.Close()
			cur.Send(tokens)
			return
		}
		busTerms[listen] = t
		t.Send(tokens)
	})
	if !ok {
		return fmt.Errorf("UI did not process the bus terminal")
	}
	return nil
}

// startMCPIfRequested starts the MCP transports after the board and firmware
// are in place. It never blocks the UI thread.
func startMCPIfRequested() {
	if !mcpStdioFlag && mcpHTTPFlag == "" {
		return
	}
	srv := simmcp.NewServer(emu, uiMCPHost{}, version)
	if mcpStdioFlag {
		go func() {
			if err := simmcp.ServeStdio(srv); err != nil {
				fmt.Fprintln(os.Stderr, "mcp stdio:", err)
			}
		}()
	}
	if mcpHTTPFlag != "" {
		h, err := simmcp.StartHTTP(srv, mcpHTTPFlag)
		if err != nil {
			fmt.Fprintln(os.Stderr, "mcp http:", err)
			os.Exit(2)
		}
		fmt.Fprintf(os.Stderr, "MCP HTTP %s\n", h.MCPURL())
	}
}
