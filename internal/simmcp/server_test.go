package simmcp

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	neturl "net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/akhenakh/rp2350sim/internal/board"
	"github.com/akhenakh/rp2350sim/internal/rp2350"
	"github.com/akhenakh/rp2350sim/internal/sim"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/mcp"
)

// testMachine selects a board and loads a tiny raw image whose reset vector
// spins in place, so the machine is runnable without a toolchain.
func testMachine(t *testing.T, boardID string) *sim.Machine {
	t.Helper()
	m := sim.New(sim.Options{})
	t.Cleanup(func() { m.Close() })
	t.Cleanup(func() { m.StopGDB() })
	bs, err := board.Load()
	if err != nil {
		t.Fatalf("board.Load: %v", err)
	}
	b, err := board.Find(bs, boardID)
	if err != nil {
		t.Fatal(err)
	}
	m.SetBoard(b)
	path := filepath.Join(t.TempDir(), "spin.bin")
	img := make([]byte, 16)
	binary.LittleEndian.PutUint32(img[0:], 0x20080000) // SP
	binary.LittleEndian.PutUint32(img[4:], 0x10000009) // reset vector, thumb
	binary.LittleEndian.PutUint16(img[8:], 0xE7FE)     // b .
	if err := os.WriteFile(path, img, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := m.Load(path); err != nil {
		t.Fatalf("load spin image: %v", err)
	}
	return m
}

func mcpClient(t *testing.T, m *sim.Machine) *client.Client {
	t.Helper()
	srv := NewServer(m, NoopHost{}, "test")
	c, err := client.NewInProcessClient(srv)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := c.Start(ctx); err != nil {
		t.Fatal(err)
	}
	req := mcp.InitializeRequest{}
	req.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
	req.Params.ClientInfo = mcp.Implementation{Name: "test", Version: "1"}
	req.Params.Capabilities = mcp.ClientCapabilities{}
	if _, err := c.Initialize(ctx, req); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func call(t *testing.T, c *client.Client, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	req := mcp.CallToolRequest{}
	req.Params.Name = name
	req.Params.Arguments = args
	res, err := c.CallTool(context.Background(), req)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if res.IsError {
		t.Fatalf("%s returned an error: %+v", name, res.Content)
	}
	return res
}

func textOf(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

func TestSimStatusExposesTrapsAndFaults(t *testing.T) {
	m := testMachine(t, "pico2")
	bs, err := board.ParseYAML([]byte(`boards:
  - id: mcp-trap
    traps:
      - 0x10000008
    faults:
      - { pc: 0x10000020, kind: skip }
`), "")
	if err != nil {
		t.Fatal(err)
	}
	m.SetBoard(&bs[0])
	c := mcpClient(t, m)
	out := textOf(call(t, c, "sim_run_for", map[string]any{"seconds": 0.001}))
	for _, want := range []string{`"trapped": true`, `"trap_hit"`, `"pc": 268435464`, `"faults"`, `"kind": "skip"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("sim_run_for missing %q:\n%s", want, out)
		}
	}
	status := textOf(call(t, c, "sim_status", map[string]any{}))
	for _, want := range []string{`"trapped": true`, `"trap_hit"`, `"faults"`} {
		if !strings.Contains(status, want) {
			t.Fatalf("sim_status missing %q:\n%s", want, status)
		}
	}
}

func TestServerTools(t *testing.T) {
	m := testMachine(t, "touch-lcd2")
	c := mcpClient(t, m)

	if out := textOf(call(t, c, "sim_status", map[string]any{})); !strings.Contains(out, `"board_id": "touch-lcd2"`) {
		t.Fatalf("sim_status = %s", out)
	} else if !strings.Contains(out, `"flash_bytes": 16777216`) || !strings.Contains(out, `"power"`) || !strings.Contains(out, `"mode": "active"`) {
		t.Fatalf("sim_status boot metadata = %s", out)
	}
	out := textOf(call(t, c, "list_boards", map[string]any{"limit": 5}))
	if !strings.Contains(out, `"returned": 5`) || !strings.Contains(out, `"truncated": true`) {
		t.Fatalf("list_boards pagination = %s", out)
	}
	if out := textOf(call(t, c, "read_gpio", map[string]any{"limit": 4})); !strings.Contains(out, `"returned": 4`) {
		t.Fatalf("read_gpio = %s", out)
	}
	res := call(t, c, "screenshot_lcd", map[string]any{})
	found := false
	for _, content := range res.Content {
		if img, ok := content.(mcp.ImageContent); ok && img.MIMEType == "image/png" && len(img.Data) > 100 {
			found = true
		}
	}
	if !found {
		t.Fatal("screenshot_lcd returned no PNG")
	}
	bad := textOf(call(t, c, "validate_board_yaml", map[string]any{"yaml": "boards:\n  - id: x\n    nope: 1\n"}))
	if !strings.Contains(bad, `"valid": false`) {
		t.Fatalf("validate_board_yaml = %s", bad)
	}
	yamlDoc := "boards:\n  - id: made\n    name: Made\n    description: test\n"
	created := textOf(call(t, c, "create_board", map[string]any{"yaml": yamlDoc, "load": true}))
	if !strings.Contains(created, `"id": "made"`) {
		t.Fatalf("create_board = %s", created)
	}
	if m.Board().ID != "made" {
		t.Fatalf("loaded board = %s", m.Board().ID)
	}
}

func TestScreenshotsAndRun(t *testing.T) {
	m := testMachine(t, "pico2-analog")
	c := mcpClient(t, m)
	call(t, c, "configure_scope", map[string]any{"pins": []any{26}, "signal_pin": 26, "signal_wave": "sine"})
	run := textOf(call(t, c, "sim_run_for", map[string]any{"seconds": 0.02}))
	if !strings.Contains(run, `"cycles"`) {
		t.Fatalf("sim_run_for = %s", run)
	}
	res := call(t, c, "screenshot_scope", map[string]any{"width": 320, "height": 120})
	found := false
	for _, c := range res.Content {
		if img, ok := c.(mcp.ImageContent); ok {
			if img.MIMEType != "image/png" || len(img.Data) < 100 {
				t.Fatalf("scope image = %d bytes %s", len(img.Data), img.MIMEType)
			}
			found = true
		}
	}
	if !found {
		t.Fatal("screenshot_scope returned no image")
	}
}

func TestDebuggerAndGDB(t *testing.T) {
	m := testMachine(t, "pico2")
	c := mcpClient(t, m)
	call(t, c, "debugger_control", map[string]any{"action": "pause"})
	state := textOf(call(t, c, "debugger_state", map[string]any{}))
	if !strings.Contains(state, `"pc"`) {
		t.Fatalf("debugger_state = %s", state)
	}
	out := textOf(call(t, c, "gdb_server", map[string]any{"action": "start", "addr": "127.0.0.1:0"}))
	if !strings.Contains(out, `"running": true`) {
		t.Fatalf("gdb start = %s", out)
	}
	if !m.GDBRunning() {
		t.Fatal("GDB server not running")
	}
	call(t, c, "gdb_server", map[string]any{"action": "stop"})
	if m.GDBRunning() {
		t.Fatal("GDB server still running")
	}
}

func TestHTTPTransport(t *testing.T) {
	m := sim.New(sim.Options{})
	srv := NewServer(m, NoopHost{}, "test")
	h, err := StartHTTP(srv, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	c, err := client.NewStreamableHttpClient(h.MCPURL())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := c.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	req := mcp.InitializeRequest{}
	req.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
	req.Params.ClientInfo = mcp.Implementation{Name: "test", Version: "1"}
	if _, err := c.Initialize(ctx, req); err != nil {
		t.Fatal(err)
	}
	out := textOf(call(t, c, "sim_status", map[string]any{}))
	if !strings.Contains(out, `"cycles"`) {
		t.Fatalf("http sim_status = %s", out)
	}
}

func TestRunForPausesMachine(t *testing.T) {
	m := testMachine(t, "pico2")
	c := mcpClient(t, m)
	out := textOf(call(t, c, "sim_run_for", map[string]any{"seconds": 0.01}))
	if !strings.Contains(out, `"status"`) {
		t.Fatalf("sim_run_for = %s", out)
	}
	if m.Snapshot().Running {
		t.Fatal("sim_run_for left the machine running")
	}
}

func TestReadConsoleCursorReset(t *testing.T) {
	m := testMachine(t, "pico2")
	c := mcpClient(t, m)
	// A cursor past ConsolePos (after a clear or reload) must clamp, not
	// slice the retained buffer out of range.
	out := textOf(call(t, c, "read_console", map[string]any{"since_pos": 999999}))
	if !strings.Contains(out, `"pos"`) {
		t.Fatalf("read_console = %s", out)
	}
}

func TestLoadFirmwareSnapshot(t *testing.T) {
	m := testMachine(t, "pico2")
	c := mcpClient(t, m)
	path := filepath.Join(t.TempDir(), "state.gob")
	call(t, c, "snapshot_save", map[string]any{"path": path})
	out := textOf(call(t, c, "load_firmware", map[string]any{"path": path}))
	if !strings.Contains(out, `"cycles"`) {
		t.Fatalf("load_firmware snapshot = %s", out)
	}
	if !m.Snapshot().Running {
		t.Fatal("load_firmware .gob did not start the machine")
	}
}

func TestWriteMemoryZero(t *testing.T) {
	m := testMachine(t, "pico2")
	c := mcpClient(t, m)
	addr := "0x2007fff0"
	out := textOf(call(t, c, "write_memory", map[string]any{"address": addr, "value": 0}))
	if !strings.Contains(out, `"written": 4`) {
		t.Fatalf("write_memory = %s", out)
	}
	read := textOf(call(t, c, "read_memory", map[string]any{"address": addr, "size": 4, "format": "words32"}))
	if !strings.Contains(read, "0x00000000") {
		t.Fatalf("read_memory = %s", read)
	}
}

func TestStartHTTPAutoIncrementsBusyPort(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	port := busy.Addr().(*net.TCPAddr).Port
	if port > 65535-HTTPPortAttempts {
		t.Skip("ephemeral port too close to the end")
	}
	srv := NewServer(sim.New(sim.Options{}), NoopHost{}, "test")
	h, err := StartHTTPAuto(srv, fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatalf("StartHTTPAuto: %v", err)
	}
	defer h.Close()
	u, err := neturl.Parse(h.URL)
	if err != nil {
		t.Fatal(err)
	}
	got, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	if got == port {
		t.Fatalf("kept busy port %d", port)
	}
	if got <= port || got > port+HTTPPortAttempts {
		t.Fatalf("chosen port %d is outside (%d, %d]", got, port, port+HTTPPortAttempts)
	}
}

func TestTraceGrouping(t *testing.T) {
	ev := []rp2350.TraceEvent{
		{Cycle: 1, Kind: "itm", Port: 0, Text: "h"},
		{Cycle: 2, Kind: "itm", Port: 0, Text: "i\n"},
		{Cycle: 3, Kind: "itm", Port: 1, Text: "x\n"},
		{Cycle: 4, Kind: "dwt", PC: 0x1000},
	}
	lines := traceLines(ev, -1)
	if len(lines) != 3 {
		t.Fatalf("lines = %+v", lines)
	}
	if lines[0].Text != "hi" || lines[1].Text != "x" || lines[2].Kind != "dwt" {
		t.Fatalf("lines = %+v", lines)
	}
	if got := traceLines(ev, 1); len(got) != 1 || got[0].Text != "x" {
		t.Fatalf("port filter = %+v", got)
	}
}

func TestDriveEncoderSteps(t *testing.T) {
	m := testMachine(t, "pico2-inputs")
	m.SetRunning(false)
	c := mcpClient(t, m)
	call(t, c, "drive_input", map[string]any{"id": "enc1", "steps": 2})
	if got := m.Snapshot().Inputs["enc1"].Phase; got != 2 {
		t.Fatalf("encoder phase = %d, want 2", got)
	}
}

func TestInjectTouchRunsPausedMachine(t *testing.T) {
	m := testMachine(t, "touch-lcd2")
	m.SetRunning(false)
	c := mcpClient(t, m)
	call(t, c, "inject_touch", map[string]any{"target": "centre", "hold_ms": 120})
	snap := m.Snapshot()
	if snap.Touch == nil {
		t.Fatal("no touch state after target tap")
	}
	b := m.Board()
	wantX, wantY := b.TouchGeometry().Native(160, 120)
	if snap.Touch.X != wantX || snap.Touch.Y != wantY {
		t.Fatalf("target touch = %d,%d, want %d,%d", snap.Touch.X, snap.Touch.Y, wantX, wantY)
	}
}

func TestPaginationCaps(t *testing.T) {
	items := make([]int, 250)
	for i := range items {
		items[i] = i
	}
	p := paginateRecent(items, 100, 0)
	if p.Returned != 100 || p.Total != 250 || !p.Truncated || p.Items[0] != 150 || p.Items[99] != 249 {
		t.Fatalf("page = %+v", p)
	}
	if got := getLimit(mcp.CallToolRequest{}); got != DefaultLimit {
		t.Fatalf("default limit = %d", got)
	}
	_ = time.Second
}

func TestNRF24PeripheralTools(t *testing.T) {
	m := testMachine(t, "pico2-nrf24")
	c := mcpClient(t, m)

	out := textOf(call(t, c, "read_peripherals", map[string]any{"kind": "nrf24"}))
	if !strings.Contains(out, `"present": true`) || !strings.Contains(out, `"channel": 76`) {
		t.Fatalf("read_peripherals nrf24 = %s", out)
	}
	out = textOf(call(t, c, "peripheral_control", map[string]any{
		"action": "nrf24_inject", "nrf24_pipe": 0, "nrf24_hex": "de ad",
	}))
	if !strings.Contains(out, `"bytes": 2`) {
		t.Fatalf("nrf24_inject = %s", out)
	}
	out = textOf(call(t, c, "peripheral_control", map[string]any{
		"action": "nrf24_ack", "nrf24_ack": false,
	}))
	if !strings.Contains(out, `"ack": false`) {
		t.Fatalf("nrf24_ack = %s", out)
	}
}

func TestNewFeaturePeripheralViews(t *testing.T) {
	m := testMachine(t, "pico2-pcm5102a")
	c := mcpClient(t, m)

	out := textOf(call(t, c, "read_peripherals", map[string]any{"kind": "audio"}))
	if !strings.Contains(out, `"present": true`) || !strings.Contains(out, `"kind": "i2s"`) ||
		!strings.Contains(out, `"format": "left-justified"`) || !strings.Contains(out, `"bits": 16`) {
		t.Fatalf("read_peripherals audio = %s", out)
	}
	out = textOf(call(t, c, "read_peripherals", map[string]any{"kind": "usb"}))
	if !strings.Contains(out, `"usb"`) || !strings.Contains(out, `"attached": false`) || !strings.Contains(out, `"host_state": "detached"`) {
		t.Fatalf("read_peripherals usb = %s", out)
	}
	out = textOf(call(t, c, "sim_control", map[string]any{"action": "set_xip_latency", "xip_latency_cycles": 4}))
	if !strings.Contains(out, `"xip_latency_cycles": 4`) {
		t.Fatalf("set_xip_latency = %s", out)
	}
}

func TestReadPartitions(t *testing.T) {
	m := testMachine(t, "pico2")
	c := mcpClient(t, m)
	out := textOf(call(t, c, "read_partitions", map[string]any{}))
	if !strings.Contains(out, `"type": "none"`) || !strings.Contains(out, `"boot_slot": -1`) {
		t.Fatalf("read_partitions flat = %s", out)
	}

	flash := make([]byte, 0x21000)
	binary.LittleEndian.PutUint32(flash[0:], 0x50543235) // PT25
	binary.LittleEndian.PutUint32(flash[4:], 1)
	binary.LittleEndian.PutUint32(flash[8:], 2)
	binary.LittleEndian.PutUint32(flash[12:], 0)
	entry := func(off, lo, size, flags, version uint32) {
		binary.LittleEndian.PutUint32(flash[off:], lo)
		binary.LittleEndian.PutUint32(flash[off+4:], size)
		binary.LittleEndian.PutUint32(flash[off+8:], flags)
		binary.LittleEndian.PutUint32(flash[off+12:], version)
	}
	entry(0x20, 0x1000, 0x10000, 1, 1<<16)
	entry(0x30, 0x11000, 0x10000, 3, 2<<16)
	binary.LittleEndian.PutUint32(flash[0x11000:], rp2350.SRAMBase+0x1000)
	binary.LittleEndian.PutUint32(flash[0x11004:], rp2350.FlashBase+8+1)
	binary.LittleEndian.PutUint16(flash[0x11008:], 0xe7fe)
	path := filepath.Join(t.TempDir(), "pt25.bin")
	if err := os.WriteFile(path, flash, 0o644); err != nil {
		t.Fatal(err)
	}
	call(t, c, "load_flash", map[string]any{"path": path, "paused": true})
	out = textOf(call(t, c, "read_partitions", map[string]any{}))
	if !strings.Contains(out, `"type": "pt25"`) || !strings.Contains(out, `"boot_slot": 1`) ||
		!strings.Contains(out, `"boot_offset": 69632`) || !strings.Contains(out, `"b_slot": true`) ||
		!strings.Contains(out, `"version": 131072`) {
		t.Fatalf("read_partitions PT25 = %s", out)
	}
}

func TestSDFormatAndSyncAction(t *testing.T) {
	m := testMachine(t, "pico2")
	c := mcpClient(t, m)
	dir := filepath.Join(t.TempDir(), "card")
	doc := fmt.Sprintf("boards:\n  - id: sd32\n    name: SD32\n    package: qfn60\n    flash_size_mb: 8\n    sd:\n      spi: 0\n      cs: 23\n      dir: %s\n      format: fat32\n", dir)
	created := textOf(call(t, c, "create_board", map[string]any{"yaml": doc, "load": true}))
	if !strings.Contains(created, `"flash_bytes": 8388608`) {
		t.Fatalf("create_board flash size = %s", created)
	}
	out := textOf(call(t, c, "read_peripherals", map[string]any{"kind": "sensors"}))
	if !strings.Contains(out, `"Format": "fat32"`) {
		t.Fatalf("read_peripherals sensors sd = %s", out)
	}
	out = textOf(call(t, c, "peripheral_control", map[string]any{"action": "sync_sd"}))
	if !strings.Contains(out, `"synced": true`) {
		t.Fatalf("sync_sd = %s", out)
	}
}
