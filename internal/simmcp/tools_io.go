package simmcp

import (
	"context"
	"encoding/hex"
	"strings"

	"github.com/akhenakh/rp2350sim/internal/automation"
	"github.com/akhenakh/rp2350sim/internal/rp2350"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

func (c *Controller) addIOTools(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("read_console",
		mcp.WithDescription("Read the firmware console (USB CDC + UART), newest last, with an optional incremental cursor."),
		mcp.WithNumber("limit_lines", mcp.Description("Maximum number of most recent lines to return (default 100). Higher values can return a lot of data."), mcp.DefaultNumber(100), mcp.Min(1), mcp.Max(10000)),
		mcp.WithNumber("since_pos", mcp.Description("Only return bytes after this ConsolePos offset."), mcp.DefaultNumber(0)),
		mcp.WithBoolean("clear", mcp.DefaultBool(false)),
	), c.readConsole)

	s.AddTool(mcp.NewTool("send_console",
		mcp.WithDescription("Send text to USB CDC and UART0. Escapes are expanded unless raw=true."),
		mcp.WithString("text", mcp.Required()),
		mcp.WithBoolean("raw", mcp.DefaultBool(false)),
	), c.sendConsole)

	s.AddTool(mcp.NewTool("read_uart",
		mcp.WithDescription("Read hardware UART bytes, optionally grouped into lines with ASCII and hex."),
		mcp.WithNumber("bus", mcp.Description("-1 for both, 0 or 1."), mcp.DefaultNumber(-1), mcp.Min(-1), mcp.Max(1)),
		mcp.WithString("direction", mcp.Enum("all", "tx", "rx"), mcp.DefaultString("all")),
		mcp.WithBoolean("grouped", mcp.DefaultBool(true)),
		mcp.WithNumber("since_cycle", mcp.DefaultNumber(0)),
		mcp.WithBoolean("clear", mcp.DefaultBool(false)),
		limitSchema("UART entries"),
	), c.readUART)

	s.AddTool(mcp.NewTool("send_uart",
		mcp.WithDescription("Send bytes to a hardware UART as text or hex."),
		mcp.WithNumber("bus", mcp.Required(), mcp.Min(0), mcp.Max(1)),
		mcp.WithString("text"),
		mcp.WithString("hex", mcp.Description("Hex bytes, e.g. 48 65 6c 6c 6f.")),
	), c.sendUART)

	s.AddTool(mcp.NewTool("read_otp",
		mcp.WithDescription("Read OTP rows and page locks."),
		mcp.WithNumber("page", mcp.Description("Optional 0..63 page selector.")),
		mcp.WithNumber("start_row", mcp.DefaultNumber(0), mcp.Min(0), mcp.Max(4095)),
		mcp.WithBoolean("include_blank", mcp.DefaultBool(false)),
		limitSchema("OTP rows"), offsetSchema(),
	), c.readOTP)

	s.AddTool(mcp.NewTool("read_gpio",
		mcp.WithDescription("Read every GPIO's function, direction, level, pulls and analog voltage."),
		mcp.WithBoolean("active_only", mcp.DefaultBool(false)),
	), c.readGPIO)

	s.AddTool(mcp.NewTool("read_traces",
		mcp.WithDescription("Read ITM stimulus trace events."),
		mcp.WithBoolean("grouped", mcp.DefaultBool(true)),
		mcp.WithNumber("port", mcp.Description("Optional ITM stimulus port."), mcp.DefaultNumber(-1)),
		mcp.WithBoolean("clear", mcp.DefaultBool(false)),
		limitSchema("trace lines"),
	), c.readTraces)

	s.AddTool(mcp.NewTool("read_unhandled_mmio",
		mcp.WithDescription("Report unmapped peripheral accesses and their counts."),
		limitSchema("addresses"),
	), c.readUnhandled)
}

func (c *Controller) readConsole(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	// ConsoleSince uses the full 64 KiB retained buffer and avoids cloning the
	// whole machine state for a console poll.
	text, pos := c.Mach.ConsoleSince(int64(req.GetInt("since_pos", 0)))
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	p := paginateRecent(lines, req.GetInt("limit_lines", 100), 0)
	if req.GetBool("clear", false) {
		c.Mach.ClearConsole()
	}
	return jsonText(map[string]any{
		"pos": pos, "items": p.Items, "returned": p.Returned,
		"total": p.Total, "truncated": p.Truncated,
	})
}

func (c *Controller) sendConsole(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	text, err := req.RequireString("text")
	if err != nil {
		return failf("%v", err), nil
	}
	if !req.GetBool("raw", false) {
		text = automation.Unescape(text)
	}
	c.Mach.SendInput([]byte(text))
	return jsonText(map[string]any{"sent": len(text)})
}

func (c *Controller) readUART(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	bus := req.GetInt("bus", -1)
	dir := req.GetString("direction", "all")
	since := uint64(req.GetInt("since_cycle", 0))
	events := c.Mach.UARTEvents()
	filtered := make([]simUART, 0, len(events))
	for _, ev := range events {
		if bus >= 0 && ev.Bus != bus {
			continue
		}
		if dir == "tx" && ev.In {
			continue
		}
		if dir == "rx" && !ev.In {
			continue
		}
		if ev.Cycle < since {
			continue
		}
		filtered = append(filtered, simUART{Bus: ev.Bus, Cycle: ev.Cycle, In: ev.In, Data: ev.Data})
	}
	if req.GetBool("clear", false) {
		c.Mach.ClearUARTEvents()
	}
	if req.GetBool("grouped", true) {
		lines := groupUART(filtered)
		return jsonText(paginateRecent(lines, getLimit(req), getOffset(req)))
	}
	return jsonText(paginateRecent(filtered, getLimit(req), getOffset(req)))
}

type simUART struct {
	Bus   int    `json:"bus"`
	Cycle uint64 `json:"cycle"`
	In    bool   `json:"in"`
	Data  byte   `json:"data"`
}

type uartLine struct {
	Bus   int    `json:"bus"`
	Cycle uint64 `json:"cycle"`
	In    bool   `json:"in"`
	Text  string `json:"text"`
	Hex   string `json:"hex"`
	Bytes int    `json:"bytes"`
}

func groupUART(events []simUART) []uartLine {
	var out []uartLine
	var cur *uartLine
	var data []byte
	flush := func() {
		if cur == nil {
			return
		}
		cur.Bytes = len(data)
		cur.Text = printable(data)
		cur.Hex = hex.EncodeToString(data)
		out = append(out, *cur)
		cur = nil
		data = nil
	}
	for _, ev := range events {
		if cur == nil || cur.Bus != ev.Bus || cur.In != ev.In || len(data) >= 64 {
			flush()
			cur = &uartLine{Bus: ev.Bus, Cycle: ev.Cycle, In: ev.In}
		}
		data = append(data, ev.Data)
		if ev.Data == '\n' || len(data) >= 64 {
			flush()
		}
	}
	flush()
	return out
}

func printable(data []byte) string {
	var b strings.Builder
	for _, c := range data {
		switch c {
		case '\n':
			b.WriteString("\\n")
		case '\r':
			b.WriteString("\\r")
		case '\t':
			b.WriteString("\\t")
		default:
			if c >= 0x20 && c < 0x7f {
				b.WriteByte(c)
			} else {
				b.WriteByte('.')
			}
		}
	}
	return b.String()
}

func (c *Controller) sendUART(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	bus, err := req.RequireInt("bus")
	if err != nil {
		return failf("%v", err), nil
	}
	var data []byte
	if h := req.GetString("hex", ""); h != "" {
		clean := strings.NewReplacer("0x", "", " ", "", ",", "", ":", "").Replace(h)
		data, err = hex.DecodeString(clean)
		if err != nil {
			return failf("hex: %v", err), nil
		}
	} else {
		data = []byte(req.GetString("text", ""))
	}
	c.Mach.SendUART(bus, data)
	return jsonText(map[string]any{"sent": len(data)})
}

func (c *Controller) readOTP(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	s := c.Mach.Snapshot()
	o := s.OTP
	if o == nil {
		return failf("no OTP state"), nil
	}
	start := req.GetInt("start_row", 0)
	if p := req.GetInt("page", -1); p >= 0 && p < 64 {
		start = p * rp2350.OTPPageRows
	}
	type row struct {
		Row  int    `json:"row"`
		Raw  uint32 `json:"raw"`
		Data uint16 `json:"data,omitempty"`
	}
	var rows []row
	for i := start; i < len(o.Rows); i++ {
		if o.Rows[i] == 0 && !req.GetBool("include_blank", false) {
			continue
		}
		r := row{Row: i, Raw: o.Rows[i]}
		if data, ok := otpDecode(o.Rows[i]); ok {
			r.Data = data
		}
		rows = append(rows, r)
	}
	meta := map[string]any{
		"writes": o.Writes, "programmed_rows": o.Programmed, "last_write_row": o.LastWrite,
		"seed_source": o.SeedSource, "seed_rows": o.SeedRows, "pages": o.Pages,
	}
	return jsonText(map[string]any{
		"summary": meta,
		"rows":    paginateForward(rows, getLimit(req), getOffset(req)),
	})
}

func otpDecode(raw uint32) (uint16, bool) {
	return rp2350.OTPDecodeRow(raw)
}

func (c *Controller) readGPIO(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	s := c.Mach.Snapshot()
	type pin struct {
		Pin    int     `json:"pin"`
		Func   uint8   `json:"func"`
		OE     bool    `json:"output"`
		Level  bool    `json:"level"`
		PullUp bool    `json:"pull_up"`
		PullDn bool    `json:"pull_down"`
		Volts  float32 `json:"volts"`
	}
	all := make([]pin, 0, s.GPIOs)
	for i := 0; i < s.GPIOs; i++ {
		in := s.Pins[i]
		if req.GetBool("active_only", false) && in.Func == 0x1f && !in.OE {
			continue
		}
		all = append(all, pin{
			Pin: i, Func: in.Func, OE: in.OE, Level: in.Level,
			PullUp: in.PullUp, PullDn: in.PullDown,
			Volts: c.Mach.PinVoltage(i),
		})
	}
	return jsonText(paginateForward(all, getLimit(req), getOffset(req)))
}

type traceLine struct {
	Cycle uint64 `json:"cycle"`
	Port  int    `json:"port,omitempty"`
	Kind  string `json:"kind,omitempty"`
	Text  string `json:"text,omitempty"`
	PC    uint32 `json:"pc,omitempty"`
}

func (c *Controller) readTraces(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	port := req.GetInt("port", -1)
	ev := c.Mach.TraceEvents()
	if req.GetBool("clear", false) {
		c.Mach.ClearTrace()
	}
	if req.GetBool("grouped", true) {
		return jsonText(paginateRecent(traceLines(ev, port), getLimit(req), getOffset(req)))
	}
	type event struct {
		Cycle uint64 `json:"cycle"`
		Port  int    `json:"port"`
		Value uint32 `json:"value"`
		Kind  string `json:"kind,omitempty"`
		Text  string `json:"text,omitempty"`
		PC    uint32 `json:"pc,omitempty"`
	}
	all := make([]event, 0, len(ev))
	for _, e := range ev {
		if port >= 0 && e.Port != port {
			continue
		}
		all = append(all, event{Cycle: e.Cycle, Port: e.Port, Value: e.Data,
			Kind: e.Kind, Text: e.Text, PC: e.PC})
	}
	return jsonText(paginateRecent(all, getLimit(req), getOffset(req)))
}

// traceLines groups ITM character writes into lines, matching the Trace tab.
// Non-ITM events flush the current line and stand alone.
func traceLines(ev []rp2350.TraceEvent, port int) []traceLine {
	const maxTraceLine = 4096
	var out []traceLine
	var cur *traceLine
	flush := func() {
		if cur != nil && (cur.Text != "" || cur.Kind != "") {
			out = append(out, *cur)
		}
		cur = nil
	}
	for _, e := range ev {
		if port >= 0 && e.Port != port {
			continue
		}
		if e.Kind == "itm" {
			if cur == nil {
				cur = &traceLine{Cycle: e.Cycle, Port: e.Port}
			}
			cur.Text += e.Text
			if strings.HasSuffix(cur.Text, "\n") {
				cur.Text = strings.TrimRight(cur.Text, "\r\n")
				flush()
			} else if len(cur.Text) >= maxTraceLine {
				// A firmware that streams without a newline must not grow a
				// single line without bound; split it like the Trace tab.
				flush()
			}
			continue
		}
		flush()
		out = append(out, traceLine{Cycle: e.Cycle, Port: e.Port, Kind: e.Kind,
			Text: e.Text, PC: e.PC})
	}
	flush()
	return out
}

func (c *Controller) readUnhandled(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	rep := c.Mach.Unhandled()
	if rep == "" {
		return jsonText(map[string]any{"items": []any{}, "total": 0})
	}
	lines := strings.Split(rep, "\n")
	return jsonText(paginateRecent(lines, getLimit(req), getOffset(req)))
}
