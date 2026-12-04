// Package simmcp exposes a running sim.Machine over the Model Context Protocol
// (stdio or HTTP). The same tool set drives the headless CLI and the desktop
// UI; UI-only actions go through the Host interface.
package simmcp

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"sync"

	"github.com/akhenakh/rp2350sim/internal/board"
	"github.com/akhenakh/rp2350sim/internal/sim"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// DefaultLimit is the cap every list/log tool applies unless the caller asks
// for more. It keeps a tool result readable for an LLM.
const DefaultLimit = 100

// Host handles actions that only the process front end can perform.
type Host interface {
	// SelectTab changes the visible UI tab; the CLI returns an error.
	SelectTab(tab string) error
	// BusTerminal queues Bus Pirate tokens to a UI terminal.
	BusTerminal(listen, tokens string) error
	// BoardSelected lets the UI update its picker state after a load.
	BoardSelected(b *board.BoardDef) error
}

// NoopHost is the CLI host.
type NoopHost struct{}

func (NoopHost) SelectTab(string) error              { return fmt.Errorf("no UI in this process") }
func (NoopHost) BusTerminal(string, string) error    { return fmt.Errorf("no UI in this process") }
func (NoopHost) BoardSelected(*board.BoardDef) error { return nil }

// Controller owns the MCP server's session state (in-memory boards).
type Controller struct {
	Mu     sync.Mutex
	Mach   *sim.Machine
	Host   Host
	Boards map[string]*board.BoardDef
}

// NewServer builds the MCP server and registers every tool.
func NewServer(m *sim.Machine, host Host, version string) *server.MCPServer {
	if host == nil {
		host = NoopHost{}
	}
	c := &Controller{Mach: m, Host: host, Boards: map[string]*board.BoardDef{}}
	srv := server.NewMCPServer("rp2350sim", version,
		server.WithToolCapabilities(true),
	)
	c.addSimTools(srv)
	c.addBoardTools(srv)
	c.addScreenshotTools(srv)
	c.addIOTools(srv)
	c.addAnalyzerTools(srv)
	c.addDebugTools(srv)
	c.addPeripheralTools(srv)
	return srv
}

// --- result helpers ---------------------------------------------------------

func jsonText(v any) (*mcp.CallToolResult, error) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return mcp.NewToolResultText(string(data)), nil
}

func failf(format string, args ...any) *mcp.CallToolResult {
	return mcp.NewToolResultError(fmt.Sprintf(format, args...))
}

func imageResult(meta any, img *image.RGBA, savePath string) (*mcp.CallToolResult, error) {
	if img == nil {
		return failf("no image available"), nil
	}
	var buf bytes.Buffer
	bounds := img.Bounds()
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	if savePath != "" {
		if err := writePNG(savePath, img); err != nil {
			return failf("save png: %v", err), nil
		}
	}
	text, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return nil, err
	}
	return mcp.NewToolResultImage(string(text)+fmt.Sprintf("\nwidth: %d\nheight: %d\npng_bytes: %d",
		bounds.Dx(), bounds.Dy(), buf.Len()),
		base64.StdEncoding.EncodeToString(buf.Bytes()), "image/png"), nil
}

func writePNG(path string, img *image.RGBA) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(f, img); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// page is the common envelope for list/log results.
type page[T any] struct {
	Items     []T  `json:"items"`
	Returned  int  `json:"returned"`
	Total     int  `json:"total"`
	Truncated bool `json:"truncated"`
}

// paginateRecent returns at most limit of the newest items, skipping offset
// from the newest end, and reports the full count.
func paginateRecent[T any](items []T, limit, offset int) page[T] {
	if limit <= 0 {
		limit = DefaultLimit
	}
	if offset < 0 {
		offset = 0
	}
	total := len(items)
	end := max(total-offset, 0)
	start := max(end-limit, 0)
	out := append([]T(nil), items[start:end]...)
	return page[T]{Items: out, Returned: len(out), Total: total, Truncated: start > 0 || end < total}
}

// paginateForward returns items[offset:offset+limit] and reports the total.
func paginateForward[T any](items []T, limit, offset int) page[T] {
	if limit <= 0 {
		limit = DefaultLimit
	}
	if offset < 0 {
		offset = 0
	}
	if offset > len(items) {
		offset = len(items)
	}
	end := min(offset+limit, len(items))
	out := append([]T(nil), items[offset:end]...)
	return page[T]{Items: out, Returned: len(out), Total: len(items), Truncated: offset > 0 || end < len(items)}
}

// limitSchema is the shared limit option description.
func limitSchema(what string) mcp.ToolOption {
	return mcp.WithNumber("limit",
		mcp.Description(fmt.Sprintf("Maximum number of most recent %s to return (default %d). Higher values can return a lot of data.", what, DefaultLimit)),
		mcp.Min(1), mcp.Max(10000), mcp.DefaultNumber(DefaultLimit))
}

func offsetSchema() mcp.ToolOption {
	return mcp.WithNumber("offset",
		mcp.Description("Skip this many of the newest entries before returning (default 0)."),
		mcp.Min(0), mcp.DefaultNumber(0))
}

func getLimit(req mcp.CallToolRequest) int {
	limit := req.GetInt("limit", DefaultLimit)
	if limit <= 0 {
		limit = DefaultLimit
	}
	if limit > 10000 {
		limit = 10000
	}
	return limit
}

func getOffset(req mcp.CallToolRequest) int {
	off := max(req.GetInt("offset", 0), 0)
	return off
}

// sortedNames is used by list tools that want stable output.
