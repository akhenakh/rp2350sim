//go:build !js

package main

import (
	"flag"
	"fmt"
	"os"
	"sync"

	"github.com/akhenakh/rp2350sim/internal/board"
	"github.com/akhenakh/rp2350sim/internal/simmcp"

	"github.com/mark3labs/mcp-go/server"
	. "go.hasen.dev/shirei/widgets"
)

var (
	mcpHTTPFlag  string
	mcpStdioFlag bool
)

// mcpDefaultAddr is where the toolbar MCP button listens. A fixed port keeps
// MCP client configs stable; StartHTTPAuto increments it when it is busy (a
// second UI instance, a leftover listener) and the status line shows the
// resolved URL.
const mcpDefaultAddr = "127.0.0.1:8899"

// uiMCP owns the shared MCP server and the optional HTTP listener. The server
// is shared with --mcp-stdio; the HTTP listener can be toggled at runtime.
var uiMCP struct {
	mu   sync.Mutex
	srv  *server.MCPServer
	http *simmcp.HTTPServer
	url  string
}

func registerMCPFlags() {
	flag.StringVar(&mcpHTTPFlag, "mcp-http", "", "serve the MCP server over HTTP on HOST:PORT (a busy port is incremented; 127.0.0.1:0 picks a free port)")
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

func mcpServerShared() *server.MCPServer {
	uiMCP.mu.Lock()
	defer uiMCP.mu.Unlock()
	if uiMCP.srv == nil {
		uiMCP.srv = simmcp.NewServer(emu, uiMCPHost{}, version)
	}
	return uiMCP.srv
}

// mcpStartHTTP starts the Streamable HTTP endpoint and returns the resolved
// /mcp URL. It is a no-op when HTTP is already running.
func mcpStartHTTP(addr string) error {
	uiMCP.mu.Lock()
	defer uiMCP.mu.Unlock()
	if uiMCP.http != nil {
		return nil
	}
	if uiMCP.srv == nil {
		uiMCP.srv = simmcp.NewServer(emu, uiMCPHost{}, version)
	}
	h, err := simmcp.StartHTTPAuto(uiMCP.srv, addr)
	if err != nil {
		return err
	}
	uiMCP.http = h
	uiMCP.url = h.MCPURL()
	return nil
}

// mcpStopHTTP drops the listener immediately and shuts it down off the UI
// thread, so a connected client cannot stall a frame.
func mcpStopHTTP() {
	uiMCP.mu.Lock()
	h := uiMCP.http
	uiMCP.http = nil
	uiMCP.url = ""
	uiMCP.mu.Unlock()
	if h != nil {
		go func() {
			if err := h.Close(); err != nil {
				fmt.Fprintln(os.Stderr, "mcp stop:", err)
			}
		}()
	}
}

func mcpHTTPRunning() bool {
	uiMCP.mu.Lock()
	defer uiMCP.mu.Unlock()
	return uiMCP.http != nil
}

func mcpHTTPURL() string {
	uiMCP.mu.Lock()
	defer uiMCP.mu.Unlock()
	return uiMCP.url
}

// mcpToolbarButton renders the MCP toggle next to GDB. The button starts
// Streamable HTTP on 127.0.0.1:8899, incrementing the port when it is busy;
// --mcp-stdio keeps its own server.
func mcpToolbarButton() {
	if mcpHTTPRunning() {
		if Button(NoIcon, "Stop MCP") {
			mcpStopHTTP()
		}
		return
	}
	if Button(NoIcon, "MCP") {
		if err := mcpStartHTTP(mcpDefaultAddr); err != nil {
			fmt.Fprintln(os.Stderr, "mcp:", err)
			return
		}
		fmt.Fprintf(os.Stderr, "MCP HTTP %s\n", mcpHTTPURL())
	}
}

// startMCPIfRequested starts the MCP transports after the board and firmware
// are in place. It never blocks the UI thread.
func startMCPIfRequested() {
	if !mcpStdioFlag && mcpHTTPFlag == "" {
		return
	}
	srv := mcpServerShared()
	if mcpStdioFlag {
		go func() {
			if err := simmcp.ServeStdio(srv); err != nil {
				fmt.Fprintln(os.Stderr, "mcp stdio:", err)
			}
		}()
	}
	if mcpHTTPFlag != "" {
		if err := mcpStartHTTP(mcpHTTPFlag); err != nil {
			fmt.Fprintln(os.Stderr, "mcp http:", err)
			os.Exit(2)
		}
		fmt.Fprintf(os.Stderr, "MCP HTTP %s\n", mcpHTTPURL())
	}
}
