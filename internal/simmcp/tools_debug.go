package simmcp

import (
	"context"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"

	"github.com/akhenakh/rp2350sim/internal/coverage"
	"github.com/akhenakh/rp2350sim/internal/debug"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

func (c *Controller) addDebugTools(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("debugger_state",
		mcp.WithDescription("Return registers, fault status, stop reason, breakpoints, watches, source location and DWARF variables."),
	), c.debuggerState)

	s.AddTool(mcp.NewTool("debugger_control",
		mcp.WithDescription("Pause, resume, single-step or run to a cycle/address."),
		mcp.WithString("action", mcp.Required(), mcp.Enum("pause", "resume", "step", "run_cycles", "run_to_cycle", "run_to_address")),
		mcp.WithNumber("core", mcp.DefaultNumber(0), mcp.Min(0), mcp.Max(1)),
		mcp.WithNumber("cycles", mcp.DefaultNumber(0)),
		mcp.WithString("target", mcp.Description("Hex address or ELF symbol.")),
	), c.debuggerControl)

	s.AddTool(mcp.NewTool("debugger_breakpoints",
		mcp.WithDescription("List, add or remove execution breakpoints and write watchpoints."),
		mcp.WithString("action", mcp.Required(), mcp.Enum("list", "add", "remove", "add_watch", "remove_watch")),
		mcp.WithString("target", mcp.Description("Hex address or ELF symbol.")),
		mcp.WithNumber("size", mcp.DefaultNumber(4), mcp.Min(1), mcp.Max(64)),
	), c.debuggerBreakpoints)

	s.AddTool(mcp.NewTool("debugger_variables",
		mcp.WithDescription("Evaluate DWARF locals and globals at the current PC."),
		mcp.WithString("scope", mcp.Enum("all", "locals", "globals"), mcp.DefaultString("all")),
		mcp.WithString("filter", mcp.Description("Name substring.")),
		limitSchema("variables"),
	), c.debuggerVariables)

	s.AddTool(mcp.NewTool("debugger_symbols",
		mcp.WithDescription("List ELF symbols/functions."),
		mcp.WithString("query", mcp.Description("Name substring.")),
		limitSchema("symbols"), offsetSchema(),
	), c.debuggerSymbols)

	s.AddTool(mcp.NewTool("read_memory",
		mcp.WithDescription("Read memory side-effect free (ROM, flash, SRAM, PSRAM and modeled MMIO)."),
		mcp.WithString("address", mcp.Required(), mcp.Description("Hex address or ELF symbol.")),
		mcp.WithNumber("size", mcp.DefaultNumber(128), mcp.Min(1), mcp.Max(65536)),
		mcp.WithString("format", mcp.Enum("hexdump", "hex", "words32"), mcp.DefaultString("hexdump")),
	), c.readMemory)

	s.AddTool(mcp.NewTool("write_memory",
		mcp.WithDescription("Write a word or hex bytes through the live bus."),
		mcp.WithString("address", mcp.Required()),
		mcp.WithNumber("value", mcp.Description("32-bit word value.")),
		mcp.WithString("hex_bytes", mcp.Description("Hex byte string.")),
	), c.writeMemory)

	s.AddTool(mcp.NewTool("profiler_control",
		mcp.WithDescription("Start, stop, clear or export the profiler."),
		mcp.WithString("action", mcp.Required(), mcp.Enum("status", "start", "stop", "clear", "export")),
		mcp.WithNumber("sample_cycles", mcp.DefaultNumber(2048), mcp.Min(1)),
		mcp.WithBoolean("coverage", mcp.DefaultBool(true)),
		mcp.WithString("lcov_path"),
		mcp.WithString("json_path"),
	), c.profilerControl)

	s.AddTool(mcp.NewTool("read_profiler",
		mcp.WithDescription("Return the profile summary and hottest functions."),
		mcp.WithString("sort_by", mcp.Enum("cycles", "hits", "executed"), mcp.DefaultString("cycles")),
		mcp.WithString("filter", mcp.Description("Function name substring.")),
		mcp.WithBoolean("include_zero", mcp.DefaultBool(false)),
		mcp.WithBoolean("include_lines", mcp.DefaultBool(false)),
		mcp.WithString("line_file", mcp.Description("Filter lines by source file substring.")),
		mcp.WithNumber("line_limit", mcp.DefaultNumber(100), mcp.Min(1), mcp.Max(10000)),
		limitSchema("functions"),
	), c.readProfiler)
}

func (c *Controller) debuggerState(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	s := c.Mach.DebugSnapshot()
	return jsonText(map[string]any{
		"pc": s.PC, "sp": s.SP, "registers": s.Registers,
		"apsr": s.APSR, "ipsr": s.IPSR, "control": s.CONTROL,
		"msp": s.MSP, "psp": s.PSP, "fpscr": s.FPSCR, "fpu_active": s.FPUActive,
		"cfsr": s.CFSR, "hfsr": s.HFSR, "mmfar": s.MMFAR, "bfar": s.BFAR,
		"cycles": s.Cycles, "stopped": s.Stopped, "stop_reason": s.StopReason,
		"stop_pc": s.StopPC, "stop_core": s.StopCore,
		"function": s.Function, "source_file": s.SourceFile, "source_line": s.SourceLine,
		"source_lines": s.SourceLines, "breakpoints": s.Breakpoints, "watches": s.Watches,
		"has_symbols": s.HasSymbols,
	})
}

func (c *Controller) debuggerControl(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	core := req.GetInt("core", 0)
	switch req.GetString("action", "") {
	case "pause":
		c.Mach.SetRunning(false)
	case "resume":
		c.Mach.SetRunning(true)
	case "step":
		c.Mach.StepDebug(core)
	case "run_cycles":
		c.Mach.RunCycles(uint64(req.GetInt("cycles", 0)))
	case "run_to_cycle":
		c.Mach.RunToCycle(uint64(req.GetInt("cycles", 0)))
	case "run_to_address":
		target, err := req.RequireString("target")
		if err != nil {
			return failf("%v", err), nil
		}
		if err := c.Mach.RunToAddress(target); err != nil {
			return failf("%v", err), nil
		}
	default:
		return failf("unknown action"), nil
	}
	return jsonText(map[string]any{"status": c.status()})
}

func (c *Controller) debuggerBreakpoints(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	action := req.GetString("action", "list")
	target := req.GetString("target", "")
	switch action {
	case "list":
		s := c.Mach.DebugSnapshot()
		return jsonText(map[string]any{"breakpoints": s.Breakpoints, "watches": s.Watches})
	case "add":
		addr, err := c.Mach.AddBreakpoint(target)
		if err != nil {
			return failf("%v", err), nil
		}
		return jsonText(map[string]any{"addr": fmt.Sprintf("%#08x", addr), "breakpoints": c.Mach.DebugSnapshot().Breakpoints})
	case "remove":
		addr, err := c.Mach.Resolve(target)
		if err != nil {
			return failf("%v", err), nil
		}
		c.Mach.RemoveBreakpoint(addr)
		return jsonText(map[string]any{"removed": fmt.Sprintf("%#08x", addr)})
	case "add_watch":
		addr, err := c.Mach.AddWatch(target, req.GetInt("size", 4))
		if err != nil {
			return failf("%v", err), nil
		}
		return jsonText(map[string]any{"addr": fmt.Sprintf("%#08x", addr), "watches": c.Mach.DebugSnapshot().Watches})
	case "remove_watch":
		addr, err := c.Mach.Resolve(target)
		if err != nil {
			return failf("%v", err), nil
		}
		c.Mach.RemoveWatch(addr)
		return jsonText(map[string]any{"removed": fmt.Sprintf("%#08x", addr)})
	}
	return failf("unknown action"), nil
}

func (c *Controller) debuggerVariables(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	s := c.Mach.DebugSnapshot()
	scope := req.GetString("scope", "all")
	filter := strings.ToLower(req.GetString("filter", ""))
	var all []debug.Variable
	if scope != "globals" {
		all = append(all, s.Locals...)
	}
	if scope != "locals" {
		all = append(all, s.Globals...)
	}
	filtered := make([]debug.Variable, 0, len(all))
	for _, v := range all {
		if filter == "" || strings.Contains(strings.ToLower(v.Name), filter) {
			filtered = append(filtered, v)
		}
	}
	return jsonText(map[string]any{
		"pc": s.PC, "function": s.Function, "source_file": s.SourceFile, "source_line": s.SourceLine,
		"variables": paginateForward(filtered, getLimit(req), getOffset(req)),
	})
}

func (c *Controller) debuggerSymbols(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	fns := c.Mach.DebugFunctions()
	query := strings.ToLower(req.GetString("query", ""))
	type sym struct {
		Name string `json:"name"`
		Addr string `json:"addr"`
		Size uint32 `json:"size"`
		File string `json:"file,omitempty"`
		Line int    `json:"line,omitempty"`
	}
	all := make([]sym, 0, len(fns))
	for _, fn := range fns {
		if query != "" && !strings.Contains(strings.ToLower(fn.Name), query) {
			continue
		}
		all = append(all, sym{Name: fn.Name, Addr: fmt.Sprintf("%#08x", fn.Addr), Size: fn.Size, File: fn.File, Line: fn.Line})
	}
	return jsonText(paginateForward(all, getLimit(req), getOffset(req)))
}

func (c *Controller) readMemory(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	spec, err := req.RequireString("address")
	if err != nil {
		return failf("%v", err), nil
	}
	addr, err := c.Mach.Resolve(spec)
	if err != nil {
		return failf("%v", err), nil
	}
	size := req.GetInt("size", 128)
	data, ok := c.Mach.ReadMemory(addr, size)
	if !ok {
		return failf("address %#08x is not readable side-effect free", addr), nil
	}
	format := req.GetString("format", "hexdump")
	out := map[string]any{"address": fmt.Sprintf("%#08x", addr), "size": len(data)}
	switch format {
	case "hex":
		out["hex"] = hex.EncodeToString(data)
	case "words32":
		words := make([]string, 0, (len(data)+3)/4)
		for i := 0; i < len(data); i += 4 {
			var v uint32
			for j := 0; j < 4 && i+j < len(data); j++ {
				v |= uint32(data[i+j]) << (8 * j)
			}
			words = append(words, fmt.Sprintf("%#08x", v))
		}
		out["words"] = words
	default:
		out["hexdump"] = hexdump(addr, data)
	}
	return jsonText(out)
}

func hexdump(addr uint32, data []byte) string {
	var b strings.Builder
	for i := 0; i < len(data); i += 16 {
		end := min(i+16, len(data))
		fmt.Fprintf(&b, "%08x  ", addr+uint32(i))
		for j := range 16 {
			if i+j < end {
				fmt.Fprintf(&b, "%02x ", data[i+j])
			} else {
				b.WriteString("   ")
			}
			if j == 7 {
				b.WriteByte(' ')
			}
		}
		b.WriteString(" |")
		for j := i; j < end; j++ {
			c := data[j]
			if c < 0x20 || c >= 0x7f {
				c = '.'
			}
			b.WriteByte(c)
		}
		b.WriteString("|\n")
	}
	return b.String()
}

func (c *Controller) writeMemory(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	spec, err := req.RequireString("address")
	if err != nil {
		return failf("%v", err), nil
	}
	addr, err := c.Mach.Resolve(spec)
	if err != nil {
		return failf("%v", err), nil
	}
	var data []byte
	if h := req.GetString("hex_bytes", ""); h != "" {
		data, err = hex.DecodeString(strings.NewReplacer("0x", "", " ", "", ",", "").Replace(h))
		if err != nil {
			return failf("hex_bytes: %v", err), nil
		}
	} else if _, ok := req.GetArguments()["value"]; ok {
		v := req.GetInt("value", 0)
		data = []byte{byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)}
	} else {
		return failf("value or hex_bytes is required"), nil
	}
	if err := c.Mach.WriteMemory(addr, data); err != nil {
		return failf("%v", err), nil
	}
	return jsonText(map[string]any{"address": fmt.Sprintf("%#08x", addr), "written": len(data)})
}

func (c *Controller) profilerControl(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	switch req.GetString("action", "status") {
	case "status":
		return jsonText(map[string]any{"active": c.Mach.Profiling(), "status": c.status()})
	case "start":
		c.Mach.SetProfileConfig(uint64(req.GetInt("sample_cycles", 2048)), req.GetBool("coverage", true))
		return jsonText(map[string]any{"active": true})
	case "stop":
		c.Mach.SetProfiling(false)
		return jsonText(map[string]any{"active": false})
	case "clear":
		c.Mach.ClearProfile()
		return jsonText(map[string]any{"cleared": true})
	case "export":
		if err := c.Mach.ExportProfile(req.GetString("lcov_path", ""), req.GetString("json_path", "")); err != nil {
			return failf("%v", err), nil
		}
		return jsonText(map[string]any{"lcov": req.GetString("lcov_path", ""), "json": req.GetString("json_path", "")})
	}
	return failf("unknown action"), nil
}

func (c *Controller) readProfiler(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	rep := c.Mach.ProfileReport()
	if rep == nil {
		return failf("no profile data (start the profiler and run the machine)"), nil
	}
	filter := strings.ToLower(req.GetString("filter", ""))
	sortBy := req.GetString("sort_by", "cycles")
	functions := append([]coverage.FunctionStat(nil), rep.Functions...)
	sort.SliceStable(functions, func(i, j int) bool {
		a, b := functions[i], functions[j]
		switch sortBy {
		case "hits":
			return a.Hits > b.Hits
		case "executed":
			return a.Executed > b.Executed
		default:
			return a.Cycles > b.Cycles
		}
	})
	fns := make([]any, 0, len(functions))
	for _, fn := range functions {
		if !req.GetBool("include_zero", false) && fn.Hits == 0 && fn.Samples == 0 {
			continue
		}
		if filter != "" && !strings.Contains(strings.ToLower(fn.Name), filter) {
			continue
		}
		fns = append(fns, fn)
	}
	out := map[string]any{
		"elapsed_cycles":        rep.ElapsedCycles,
		"virtual_ms":            float64(rep.ElapsedCycles) / 150e3,
		"total_samples":         rep.TotalSamples,
		"total_instructions":    rep.TotalInstructions,
		"executed_instructions": rep.ExecutedInstructions,
		"instruction_cover_pct": func() float64 {
			if rep.TotalInstructions == 0 {
				return 0
			}
			return 100 * float64(rep.ExecutedInstructions) / float64(rep.TotalInstructions)
		}(),
		"irq_count": rep.IRQCount, "irq_slowest": rep.IRQSlowest, "irq_hist": rep.IRQHist,
		"stack": rep.Stack, "symbolized": rep.Symbolized,
		"functions": paginateForward(fns, getLimit(req), getOffset(req)),
	}
	if req.GetBool("include_lines", false) {
		lines := rep.Lines
		lineFile := req.GetString("line_file", "")
		if lineFile != "" {
			filtered := lines[:0]
			for _, l := range lines {
				if strings.Contains(l.File, lineFile) {
					filtered = append(filtered, l)
				}
			}
			lines = filtered
		}
		out["lines"] = paginateRecent(lines, req.GetInt("line_limit", 100), 0)
	}
	return jsonText(out)
}
