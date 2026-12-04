package simmcp

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/akhenakh/rp2350sim/internal/board"
	"github.com/akhenakh/rp2350sim/internal/devices"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

func (c *Controller) addBoardTools(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("list_boards",
		mcp.WithDescription("List board definitions from boards.yaml (id, name, description, package, scenario names)."),
		mcp.WithString("boards_path", mcp.Description("Optional boards.yaml path; defaults to RP2350SIM_BOARDS or the embedded list.")),
		limitSchema("boards"), offsetSchema(),
	), c.listBoards)

	s.AddTool(mcp.NewTool("get_board_spec",
		mcp.WithDescription("Return one board's full definition and its boards.yaml source."),
		mcp.WithString("board_id", mcp.Description("Board id; defaults to the loaded board.")),
		mcp.WithString("boards_path", mcp.Description("Optional boards.yaml path.")),
		mcp.WithString("format", mcp.Description("json, yaml or both (default both)."), mcp.Enum("json", "yaml", "both"), mcp.DefaultString("both")),
	), c.getBoardSpec)

	s.AddTool(mcp.NewTool("get_board_schema",
		mcp.WithDescription("Return the boards.yaml JSON Schema."),
	), c.getBoardSchema)

	s.AddTool(mcp.NewTool("list_presets",
		mcp.WithDescription("List the built-in I2C/SPI device presets."),
		limitSchema("presets"), offsetSchema(),
	), c.listPresets)

	s.AddTool(mcp.NewTool("validate_board_yaml",
		mcp.WithDescription("Validate a boards.yaml document and return line/column diagnostics with fixes."),
		mcp.WithString("yaml", mcp.Required()),
		mcp.WithString("base_dir", mcp.Description("Directory for relative paths.")),
	), c.validateBoardYAML)

	s.AddTool(mcp.NewTool("create_board",
		mcp.WithDescription("Validate and optionally save/load a new board. Provide boards YAML or id/name fields."),
		mcp.WithString("yaml", mcp.Description("One board mapping or a boards: document.")),
		mcp.WithString("id", mcp.Description("Board id when yaml is omitted.")),
		mcp.WithString("name"),
		mcp.WithString("description"),
		mcp.WithString("package", mcp.Enum("qfn60", "qfn80"), mcp.DefaultString("qfn60")),
		mcp.WithString("save_path", mcp.Description("Write into this boards.yaml file.")),
		mcp.WithBoolean("replace", mcp.Description("Replace an existing board with the same id."), mcp.DefaultBool(false)),
		mcp.WithBoolean("include_embedded", mcp.Description("Seed a new file with the embedded board list."), mcp.DefaultBool(true)),
		mcp.WithBoolean("load", mcp.Description("Select the new board on the machine."), mcp.DefaultBool(true)),
	), c.createBoard)

	s.AddTool(mcp.NewTool("load_board",
		mcp.WithDescription("Select a board and attach its devices."),
		mcp.WithString("board_id", mcp.Required()),
		mcp.WithString("boards_path", mcp.Description("Optional boards.yaml path.")),
	), c.loadBoard)
}

func (c *Controller) boardList(path string) ([]board.BoardDef, error) {
	if path != "" {
		return board.LoadFile(path)
	}
	return board.Load()
}

func (c *Controller) listBoards(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	bs, err := c.boardList(req.GetString("boards_path", ""))
	if err != nil {
		return failf("%v", err), nil
	}
	type info struct {
		ID          string   `json:"id"`
		Name        string   `json:"name"`
		Description string   `json:"description"`
		Package     string   `json:"package"`
		Scenarios   []string `json:"scenarios,omitempty"`
	}
	all := make([]info, 0, len(bs))
	for i := range bs {
		b := &bs[i]
		in := info{ID: b.ID, Name: b.Name, Description: b.Description, Package: b.Package}
		for _, sc := range b.Scenarios {
			in.Scenarios = append(in.Scenarios, sc.Name)
		}
		all = append(all, in)
	}
	p := paginateForward(all, getLimit(req), getOffset(req))
	return jsonText(p)
}

func (c *Controller) getBoardSpec(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	id := req.GetString("board_id", "")
	path := req.GetString("boards_path", "")
	if path == "" {
		path = board.SourcePath()
	}
	if id == "" {
		if b := c.Mach.Board(); b != nil {
			id = b.ID
		}
	}
	if id == "" {
		return failf("no board selected; pass board_id"), nil
	}
	bs, err := c.boardList(path)
	if err != nil {
		return failf("%v", err), nil
	}
	b, err := board.Find(bs, id)
	if err != nil {
		if mem := c.memoryBoard(id); mem != nil {
			return jsonText(map[string]any{"board": mem})
		}
		return failf("%v", err), nil
	}
	format := req.GetString("format", "both")
	out := map[string]any{"id": b.ID}
	if format == "json" || format == "both" {
		out["board"] = b
	}
	if format == "yaml" || format == "both" {
		yamlText, err := board.BoardYAML(path, id)
		if err != nil {
			out["yaml_error"] = err.Error()
		} else {
			out["yaml"] = yamlText
		}
	}
	return jsonText(out)
}

func (c *Controller) getBoardSchema(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return mcp.NewToolResultText(string(board.Schema())), nil
}

func (c *Controller) listPresets(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	type item struct {
		Name        string `json:"name"`
		Kind        string `json:"kind"`
		Addresses   []int  `json:"addresses,omitempty"`
		Description string `json:"description"`
	}
	list := devices.BusPresetList()
	all := make([]item, 0, len(list))
	for _, p := range list {
		it := item{Name: p.Name, Description: p.Description}
		if p.Kind == devices.BusI2C {
			it.Kind = "i2c"
		} else {
			it.Kind = "spi"
		}
		for _, a := range p.Addresses {
			it.Addresses = append(it.Addresses, int(a))
		}
		all = append(all, it)
	}
	return jsonText(paginateForward(all, getLimit(req), getOffset(req)))
}

func (c *Controller) validateBoardYAML(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	doc, err := req.RequireString("yaml")
	if err != nil {
		return failf("%v", err), nil
	}
	doc = asBoardsDoc(doc)
	res := board.Check([]byte(doc), req.GetString("base_dir", ""))
	issues := make([]map[string]any, 0, len(res.Issues))
	for _, is := range res.Issues {
		issues = append(issues, map[string]any{
			"line": is.Line, "column": is.Column, "message": is.Message, "fix": is.Fix,
		})
	}
	return jsonText(map[string]any{
		"valid": len(res.Issues) == 0, "boards": res.Boards, "issues": issues,
	})
}

func (c *Controller) createBoard(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	doc := req.GetString("yaml", "")
	if doc == "" {
		id, err := req.RequireString("id")
		if err != nil {
			return failf("yaml or id is required"), nil
		}
		name := req.GetString("name", id)
		desc := req.GetString("description", "")
		pkg := req.GetString("package", "qfn60")
		doc = fmt.Sprintf("- id: %s\n  name: %q\n  description: %q\n  package: %s\n", id, name, desc, pkg)
	}
	doc = asBoardsDoc(doc)
	res := board.Check([]byte(doc), req.GetString("base_dir", ""))
	if len(res.Issues) > 0 {
		issues := make([]map[string]any, 0, len(res.Issues))
		for _, is := range res.Issues {
			issues = append(issues, map[string]any{
				"line": is.Line, "column": is.Column, "message": is.Message, "fix": is.Fix,
			})
		}
		return jsonText(map[string]any{"valid": false, "issues": issues})
	}
	parsed, err := board.ParseYAML([]byte(doc), req.GetString("base_dir", ""))
	if err != nil {
		return failf("%v", err), nil
	}
	if len(parsed) != 1 {
		return failf("yaml must contain exactly one board (got %d)", len(parsed)), nil
	}
	b := parsed[0]
	savePath := req.GetString("save_path", "")
	if savePath != "" {
		base := []byte(nil)
		if data, err := os.ReadFile(savePath); err == nil {
			base = data
		} else if req.GetBool("include_embedded", true) {
			base = board.EmbeddedYAML()
		}
		replace := ""
		if req.GetBool("replace", false) {
			replace = b.ID
		}
		updated, err := board.UpsertBoardYAML(base, doc, replace)
		if err != nil {
			return failf("upsert: %v", err), nil
		}
		if err := board.WriteBoardFile(savePath, updated); err != nil {
			return failf("write: %v", err), nil
		}
	}
	c.Mu.Lock()
	copyBoard := b
	c.Boards[b.ID] = &copyBoard
	c.Mu.Unlock()
	if req.GetBool("load", true) {
		c.Mach.SetBoard(&copyBoard)
		_ = c.Host.BoardSelected(&copyBoard)
	}
	return jsonText(map[string]any{
		"valid": true, "id": b.ID, "save_path": savePath, "loaded": req.GetBool("load", true),
		"status": c.status(),
	})
}

func asBoardsDoc(doc string) string {
	trimmed := strings.TrimSpace(doc)
	if strings.HasPrefix(trimmed, "boards:") || trimmed == "" {
		return doc
	}
	var b strings.Builder
	b.WriteString("boards:\n")
	for line := range strings.SplitSeq(doc, "\n") {
		if strings.TrimSpace(line) == "" {
			b.WriteByte('\n')
			continue
		}
		b.WriteString("  ")
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return b.String()
}

func (c *Controller) memoryBoard(id string) *board.BoardDef {
	c.Mu.Lock()
	defer c.Mu.Unlock()
	return c.Boards[id]
}

func (c *Controller) loadBoard(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	id, err := req.RequireString("board_id")
	if err != nil {
		return failf("%v", err), nil
	}
	if mem := c.memoryBoard(id); mem != nil {
		c.Mach.SetBoard(mem)
		_ = c.Host.BoardSelected(mem)
		return jsonText(c.status())
	}
	bs, err := c.boardList(req.GetString("boards_path", ""))
	if err != nil {
		return failf("%v", err), nil
	}
	b, err := board.Find(bs, id)
	if err != nil {
		return failf("%v", err), nil
	}
	c.Mach.SetBoard(b)
	_ = c.Host.BoardSelected(b)
	return jsonText(c.status())
}
