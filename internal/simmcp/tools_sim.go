package simmcp

import (
	"context"
	"strings"
	"time"

	"github.com/akhenakh/rp2350sim/internal/automation"
	"github.com/akhenakh/rp2350sim/internal/rp2350"
	"github.com/akhenakh/rp2350sim/internal/sim"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

func (c *Controller) addSimTools(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("sim_status",
		mcp.WithDescription("Return the machine state: cycles, PC/SP, running/halted, trapped/trap_hit, configured faults, hang explanation, board, firmware, flash size, reset reason/boot entry, low-power mode, PSRAM, BOOTSEL and GDB address."),
	), c.simStatus)

	s.AddTool(mcp.NewTool("sim_control",
		mcp.WithDescription("Control execution: run, pause, reset/reboot, set turbo, set XIP miss latency, or stop the running scenario."),
		mcp.WithString("action", mcp.Required(), mcp.Enum("run", "pause", "reset", "reboot", "set_turbo", "set_xip_latency", "stop_script")),
		mcp.WithBoolean("turbo", mcp.Description("Turbo for action=set_turbo."), mcp.DefaultBool(false)),
		mcp.WithNumber("xip_latency_cycles", mcp.Description("Extra virtual cycles per XIP flash cache miss for action=set_xip_latency."), mcp.Min(0)),
	), c.simControl)

	s.AddTool(mcp.NewTool("read_partitions",
		mcp.WithDescription("Return parsed flash boot metadata: PT25 or picobin partition table entries, boot slot/offset, boot entry, reset reason and picobin IMAGE_DEF."),
	), c.readPartitions)

	s.AddTool(mcp.NewTool("sim_run_for",
		mcp.WithDescription("Advance virtual time synchronously (the background loop steps the machine) and return status and console output."),
		mcp.WithNumber("seconds", mcp.Description("Virtual seconds to advance (mutually exclusive with cycles)."), mcp.Min(0)),
		mcp.WithNumber("cycles", mcp.Description("Virtual cycles to advance."), mcp.Min(0)),
		mcp.WithString("expect", mcp.Description("Stop early once this console text appears.")),
		mcp.WithBoolean("stop_on_expect", mcp.Description("Stop as soon as expect matches."), mcp.DefaultBool(false)),
		mcp.WithString("wall_timeout", mcp.Description("Real-time limit, e.g. 10s (default 10s)."), mcp.DefaultString("10s")),
	), c.simRunFor)

	s.AddTool(mcp.NewTool("load_firmware",
		mcp.WithDescription("Load an ELF/UF2/BIN firmware image (or a .gob snapshot) and optionally start it."),
		mcp.WithString("path", mcp.Required()),
		mcp.WithBoolean("paused", mcp.Description("Load without starting execution."), mcp.DefaultBool(false)),
		mcp.WithString("flash_path", mcp.Description("Raw flash backing image for self-updates.")),
	), c.loadFirmware)

	s.AddTool(mcp.NewTool("load_flash",
		mcp.WithDescription("Load a raw flash image and boot its vector table."),
		mcp.WithString("path", mcp.Required()),
		mcp.WithBoolean("paused", mcp.DefaultBool(false)),
	), c.loadFlash)

	s.AddTool(mcp.NewTool("snapshot_save",
		mcp.WithDescription("Write a full machine snapshot (.gob)."),
		mcp.WithString("path", mcp.Required()),
	), c.snapshotSave)

	s.AddTool(mcp.NewTool("snapshot_load",
		mcp.WithDescription("Restore a full machine snapshot (.gob)."),
		mcp.WithString("path", mcp.Required()),
	), c.snapshotLoad)

	s.AddTool(mcp.NewTool("drive_input",
		mcp.WithDescription("Drive a board control by id: button/switch on/off, ADC volts, encoder steps, BOOTSEL."),
		mcp.WithString("id", mcp.Required()),
		mcp.WithBoolean("on", mcp.Description("Button/switch/BOOTSEL state."), mcp.DefaultBool(true)),
		mcp.WithNumber("volts", mcp.Description("ADC voltage.")),
		mcp.WithNumber("steps", mcp.Description("Signed encoder phase steps.")),
	), c.driveInput)

	s.AddTool(mcp.NewTool("inject_touch",
		mcp.WithDescription("Inject a tap, hold, swipe or named target touch into the board's touch controller."),
		mcp.WithString("target", mcp.Description("Named touch target from boards.yaml.")),
		mcp.WithNumber("x", mcp.Description("Display X (or native X with native=true).")),
		mcp.WithNumber("y", mcp.Description("Display Y (or native Y with native=true).")),
		mcp.WithBoolean("native", mcp.Description("Coordinates are in the controller frame."), mcp.DefaultBool(false)),
		mcp.WithBoolean("pressed", mcp.Description("Only set the contact state (no timed release).")),
		mcp.WithNumber("hold_ms", mcp.Description("Tap hold in ms (default 150)."), mcp.DefaultNumber(150)),
		mcp.WithNumber("to_x", mcp.Description("Swipe destination X.")),
		mcp.WithNumber("to_y", mcp.Description("Swipe destination Y.")),
		mcp.WithNumber("duration_ms", mcp.Description("Swipe duration (default 200)."), mcp.DefaultNumber(200)),
		mcp.WithString("gesture", mcp.Description("click, double, long, up, down, left, right.")),
	), c.injectTouch)

	s.AddTool(mcp.NewTool("run_scenario",
		mcp.WithDescription("List, start, stop or inspect scripted scenarios from boards.yaml or inline DSL steps."),
		mcp.WithString("action", mcp.Required(), mcp.Enum("list", "start", "stop", "status")),
		mcp.WithString("scenario", mcp.Description("Named scenario to start.")),
		mcp.WithArray("steps", mcp.Description("Inline DSL steps, e.g. tap:centre,hold=150ms."), mcp.WithStringItems()),
	), c.runScenario)

	s.AddTool(mcp.NewTool("ui_select_tab",
		mcp.WithDescription("Switch the desktop UI tab (unsupported in the headless CLI)."),
		mcp.WithString("tab", mcp.Required()),
	), c.uiSelectTab)

	s.AddTool(mcp.NewTool("gdb_server",
		mcp.WithDescription("Start, stop or inspect the GDB remote server."),
		mcp.WithString("action", mcp.Required(), mcp.Enum("status", "start", "stop")),
		mcp.WithString("addr", mcp.Description("Listen address; 127.0.0.1:0 picks a free port."), mcp.DefaultString("127.0.0.1:3333")),
	), c.gdbServer)
}

// status is the common state block returned by many tools.
type status struct {
	Cycles         uint64           `json:"cycles"`
	VirtualSeconds float64          `json:"virtual_seconds"`
	PC             uint32           `json:"pc"`
	SP             uint32           `json:"sp"`
	Running        bool             `json:"running"`
	Halted         bool             `json:"halted"`
	Hang           string           `json:"hang,omitempty"`
	BoardID        string           `json:"board_id,omitempty"`
	Package        string           `json:"package"`
	Firmware       string           `json:"firmware,omitempty"`
	FlashPath      string           `json:"flash_path,omitempty"`
	Speed          float64          `json:"speed"`
	Boots          uint64           `json:"boots"`
	FlashWrites    uint64           `json:"flash_writes"`
	PSRAMBytes     uint32           `json:"psram_bytes,omitempty"`
	PSRAMLatency   uint32           `json:"psram_latency_cycles,omitempty"`
	XIPLatency     uint32           `json:"xip_latency_cycles,omitempty"`
	FlashBytes     uint32           `json:"flash_bytes"`
	BootEntry      uint32           `json:"boot_entry,omitempty"`
	BootType       uint8            `json:"boot_type"`
	TBYBPending    bool             `json:"tbyb_pending"`
	ResetReason    string           `json:"reset_reason,omitempty"`
	Power          rp2350.PowerInfo `json:"power"`
	Trapped        bool             `json:"trapped,omitempty"`
	TrapHit        *rp2350.TrapHit  `json:"trap_hit,omitempty"`
	Faults         []sim.FaultState `json:"faults,omitempty"`
	BootselHeld    bool             `json:"bootsel_held"`
	GDBAddr        string           `json:"gdb_addr,omitempty"`
	Err            string           `json:"err,omitempty"`
}

func (c *Controller) simStatus(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return jsonText(c.status())
}

func (c *Controller) readPartitions(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return jsonText(c.Mach.PartitionInfo())
}

func (c *Controller) status() status {
	s := c.Mach.Snapshot()
	st := status{
		Cycles: s.Cycles, VirtualSeconds: float64(s.Cycles) / 150e6,
		PC: s.PC, SP: s.SP, Running: s.Running, Halted: s.Halted,
		Hang: s.Hang, Package: s.Package,
		Firmware: s.Firmware, FlashPath: s.FlashPath,
		Speed: s.Speed, Boots: s.Boots, FlashWrites: s.FlashWrites,
		PSRAMBytes: s.PSRAMBytes, PSRAMLatency: s.PSRAMLatency,
		XIPLatency: s.XIPLatency,
		FlashBytes: s.FlashBytes, BootEntry: s.BootEntry,
		BootType: c.Mach.BootType(), TBYBPending: c.Mach.BootTBYBPending(),
		ResetReason: s.ResetReason, Power: c.Mach.PowerInfo(),
		BootselHeld: s.BootselHeld, GDBAddr: c.Mach.GDBListenAddr(),
		Err: s.Err,
	}
	if b := c.Mach.Board(); b != nil {
		st.BoardID = b.ID
	}
	if hit, ok := c.Mach.TrapHit(); ok {
		st.Trapped = true
		st.TrapHit = &hit
	}
	if faults := c.Mach.FaultStates(); len(faults) > 0 {
		st.Faults = faults
	}
	return st
}

func (c *Controller) simControl(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	action := req.GetString("action", "")
	switch action {
	case "run":
		c.Mach.SetRunning(true)
	case "pause":
		c.Mach.SetRunning(false)
	case "reset", "reboot":
		c.Mach.Reset()
		if !req.GetBool("paused", false) {
			c.Mach.SetRunning(true)
		}
	case "set_turbo":
		c.Mach.SetTurbo(req.GetBool("turbo", false))
	case "set_xip_latency":
		if _, ok := req.GetArguments()["xip_latency_cycles"]; !ok {
			return failf("xip_latency_cycles is required"), nil
		}
		cycles := req.GetInt("xip_latency_cycles", 0)
		if cycles < 0 {
			return failf("xip_latency_cycles must be >= 0"), nil
		}
		c.Mach.SetXIPLatency(uint32(cycles))
	case "stop_script":
		c.Mach.ScriptStop()
	default:
		return failf("unknown action %q", action), nil
	}
	return jsonText(c.status())
}

func (c *Controller) simRunFor(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var cycles uint64
	if secs := req.GetFloat("seconds", 0); secs > 0 {
		cycles = uint64(secs * 150e6)
	} else if n := req.GetInt("cycles", 0); n > 0 {
		cycles = uint64(n)
	}
	if cycles == 0 {
		return failf("seconds or cycles is required"), nil
	}
	timeout, err := time.ParseDuration(req.GetString("wall_timeout", "10s"))
	if err != nil || timeout <= 0 {
		timeout = 10 * time.Second
	}
	expect := req.GetString("expect", "")
	stopOnExpect := req.GetBool("stop_on_expect", false)
	startCycle := c.Mach.Cycles()
	startPos := c.Mach.ConsolePos()
	target := startCycle + cycles
	c.Mach.SetRunning(true)
	deadline := time.Now().Add(timeout)
	matched, cancelled, timedOut := false, false, false
	stalled := ""
	for c.Mach.Cycles() < target {
		select {
		case <-ctx.Done():
			cancelled = true
		default:
		}
		if cancelled {
			break
		}
		if time.Now().After(deadline) {
			timedOut = true
			break
		}
		if expect != "" {
			text, _ := c.Mach.ConsoleSince(startPos)
			if strings.Contains(text, expect) {
				matched = true
				if stopOnExpect {
					break
				}
			}
		}
		// A halted core, a debugger stop or a detected hang freezes the
		// virtual clock; waiting for the wall deadline would hide it. A
		// machine with no runnable image must fail fast instead of sleeping.
		if _, running, halted, stopped, hang := c.Mach.RunState(); !running || halted || stopped || hang != "" {
			switch {
			case hang != "":
				stalled = "hang"
			case halted:
				stalled = "halted"
			case stopped:
				stalled = "debugger"
			default:
				stalled = "not running"
			}
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	// The chunk that reaches the target can also be the one that prints the
	// expected text; check once more after the loop so it is not missed.
	if expect != "" && !matched {
		text, _ := c.Mach.ConsoleSince(startPos)
		if strings.Contains(text, expect) {
			matched = true
		}
	}
	// sim_run_for is synchronous: leave the machine paused so the client can
	// inspect memory, registers and screenshots without the loop moving on.
	c.Mach.SetRunning(false)
	tail, _ := c.Mach.ConsoleSince(startPos)
	if len(tail) > 4096 {
		tail = tail[len(tail)-4096:]
	}
	out := map[string]any{
		"status":              c.status(),
		"expectation_matched": matched,
		"console_tail":        tail,
		"target_cycles":       target,
	}
	if cancelled {
		out["cancelled"] = true
	}
	if timedOut {
		out["timed_out"] = true
	}
	if stalled != "" {
		out["stalled"] = stalled
	}
	return jsonText(out)
}

func (c *Controller) loadFirmware(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	path, err := req.RequireString("path")
	if err != nil {
		return failf("%v", err), nil
	}
	if fp := req.GetString("flash_path", ""); fp != "" {
		c.Mach.SetFlashPath(fp)
	}
	paused := req.GetBool("paused", false)
	if strings.HasSuffix(strings.ToLower(path), ".gob") {
		err = c.Mach.LoadSnapshot(path)
		if err == nil && !paused {
			c.Mach.SetRunning(true)
		}
	} else if paused {
		err = c.Mach.LoadPaused(path)
	} else {
		err = c.Mach.Load(path)
	}
	if err != nil {
		return failf("load firmware: %v", err), nil
	}
	return jsonText(c.status())
}

func (c *Controller) loadFlash(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	path, err := req.RequireString("path")
	if err != nil {
		return failf("%v", err), nil
	}
	if req.GetBool("paused", false) {
		err = c.Mach.LoadFlashPaused(path)
	} else {
		err = c.Mach.LoadFlash(path)
	}
	if err != nil {
		return failf("load flash: %v", err), nil
	}
	return jsonText(c.status())
}

func (c *Controller) snapshotSave(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	path, err := req.RequireString("path")
	if err != nil {
		return failf("%v", err), nil
	}
	if err := c.Mach.SaveSnapshot(path); err != nil {
		return failf("snapshot save: %v", err), nil
	}
	return jsonText(map[string]any{"path": path, "status": c.status()})
}

func (c *Controller) snapshotLoad(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	path, err := req.RequireString("path")
	if err != nil {
		return failf("%v", err), nil
	}
	if err := c.Mach.LoadSnapshot(path); err != nil {
		return failf("snapshot load: %v", err), nil
	}
	return jsonText(c.status())
}

func (c *Controller) driveInput(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	id, err := req.RequireString("id")
	if err != nil {
		return failf("%v", err), nil
	}
	b := c.Mach.Board()
	if b == nil {
		return failf("no board selected"), nil
	}
	var kind string
	for i := range b.Inputs {
		if b.Inputs[i].ID == id {
			kind = b.Inputs[i].Kind
		}
	}
	if kind == "" {
		return failf("board %s has no input %q", b.ID, id), nil
	}
	switch kind {
	case "button", "switch":
		c.Mach.SetInput(id, sim.InputValue{On: req.GetBool("on", true)})
	case "bootsel":
		c.Mach.SetBootsel(req.GetBool("on", true))
	case "adc":
		c.Mach.SetInput(id, sim.InputValue{Volts: float32(req.GetFloat("volts", 0))})
	case "encoder":
		steps := req.GetInt("steps", 0)
		if steps != 0 {
			// Quadrature decoding needs each phase transition, not a jump of
			// N phases at once. Queue them at the scripted 20 ms spacing and
			// wait until the queue drains: comparing the phase modulo 4 would
			// return immediately for a whole detent.
			c.Mach.QueueEncoder(id, steps)
			c.Mach.SetRunning(true)
			// The queue drains one step per 20 ms of virtual time. The
			// interpreter runs well below the 150 MHz virtual rate (and a
			// loaded CI runner can be much slower still), so bound the wait
			// by the run state and a generous wall-clock safety net rather
			// than assuming real-time pacing.
			deadline := time.Now().Add(30 * time.Second)
			for time.Now().Before(deadline) {
				if c.Mach.PendingEncoderSteps(id) == 0 {
					break
				}
				if _, running, halted, stopped, hang := c.Mach.RunState(); !running || halted || stopped || hang != "" {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
		}
	default:
		return failf("unsupported input kind %q", kind), nil
	}
	return jsonText(map[string]any{"id": id, "kind": kind, "status": c.status()})
}

func (c *Controller) injectTouch(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if c.Mach.Board() == nil || !c.Mach.TouchAvailable() {
		return failf("board has no touch controller"), nil
	}
	target := req.GetString("target", "")
	native := req.GetBool("native", false)
	if req.Params.Arguments != nil {
		if _, ok := req.GetArguments()["pressed"]; ok && target == "" {
			c.Mach.SetTouch(req.GetInt("x", 0), req.GetInt("y", 0), req.GetBool("pressed", true))
			return jsonText(map[string]any{"contact": req.GetBool("pressed", true), "status": c.status()})
		}
	}
	gesture, err := automation.ParseGesture(req.GetString("gesture", ""))
	if err != nil {
		return failf("%v", err), nil
	}
	hold := time.Duration(req.GetInt("hold_ms", 150)) * time.Millisecond
	wait := hold
	var steps []automation.Step
	if _, ok := req.GetArguments()["to_x"]; ok {
		dur := time.Duration(req.GetInt("duration_ms", 200)) * time.Millisecond
		wait = dur
		steps = []automation.Step{{
			Kind:     automation.KindDrag,
			Point:    automation.Point{X: req.GetInt("x", 0), Y: req.GetInt("y", 0), Native: native, Target: target},
			To:       automation.Point{X: req.GetInt("to_x", 0), Y: req.GetInt("to_y", 0), Native: native},
			Duration: dur, Gesture: gesture,
		}}
	} else {
		steps = []automation.Step{{
			Kind:  automation.KindTap,
			Point: automation.Point{X: req.GetInt("x", 0), Y: req.GetInt("y", 0), Native: native, Target: target},
			Hold:  hold, Gesture: gesture,
		}}
	}
	// A tap is driven by the 1 ms script hook, which only runs while the
	// machine steps. Starting here matches the LCD target/gesture buttons.
	c.Mach.SetRunning(true)
	if err := c.Mach.RunSteps(steps); err != nil {
		return failf("inject touch: %v", err), nil
	}
	// Wait on the virtual clock: a fixed wall sleep wastes time in turbo and
	// can return before the release on slow firmware. Scale the wall bound so
	// a machine running well below 1x still completes the tap.
	deadline := time.Now().Add(wait*10 + 2*time.Second)
	for time.Now().Before(deadline) {
		if !c.Mach.QuickRunning() {
			break
		}
		if _, running, halted, stopped, hang := c.Mach.RunState(); !running || halted || stopped || hang != "" {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	return jsonText(map[string]any{"status": c.status()})
}

func (c *Controller) runScenario(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	action := req.GetString("action", "status")
	switch action {
	case "list":
		b := c.Mach.Board()
		if b == nil {
			return jsonText(map[string]any{"scenarios": []any{}})
		}
		list := make([]map[string]any, 0, len(b.Scenarios))
		for _, sc := range b.Scenarios {
			list = append(list, map[string]any{
				"name": sc.Name, "description": sc.Description, "steps": len(sc.Steps),
			})
		}
		return jsonText(map[string]any{"board": b.ID, "scenarios": list})
	case "start":
		var steps []automation.Step
		name := req.GetString("scenario", "")
		if name != "" {
			b := c.Mach.Board()
			if b == nil {
				return failf("no board selected"), nil
			}
			sc, err := automation.FindScenario(b.Scenarios, name)
			if err != nil {
				return failf("%v", err), nil
			}
			steps = append(steps, sc.Steps...)
		}
		if raw := req.GetStringSlice("steps", nil); len(raw) > 0 {
			parsed, err := automation.ParseDSL(raw)
			if err != nil {
				return failf("%v", err), nil
			}
			steps = append(steps, parsed...)
			if name == "" {
				name = "inline"
			}
		}
		if err := c.Mach.ScriptStart(name, steps); err != nil {
			return failf("scenario: %v", err), nil
		}
		c.Mach.SetRunning(true)
		time.Sleep(20 * time.Millisecond)
		return c.scriptResult(name)
	case "stop":
		c.Mach.ScriptStop()
		return jsonText(map[string]any{"stopped": true})
	case "status":
		name, st, ok := c.Mach.ScriptState()
		if !ok {
			return jsonText(map[string]any{"running": false})
		}
		return jsonText(map[string]any{
			"name": name, "step": st.Position, "steps": st.Steps,
			"done": st.Done, "failed": st.Failed, "current": st.Current,
			"logs": st.Logs,
		})
	}
	return failf("unknown action %q", action), nil
}

func (c *Controller) scriptResult(name string) (*mcp.CallToolResult, error) {
	_, st, ok := c.Mach.ScriptState()
	if !ok {
		return jsonText(map[string]any{"name": name, "status": c.status()})
	}
	return jsonText(map[string]any{
		"name": name, "step": st.Position, "steps": st.Steps,
		"done": st.Done, "failed": st.Failed, "current": st.Current,
		"status": c.status(),
	})
}

func (c *Controller) uiSelectTab(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	tab, err := req.RequireString("tab")
	if err != nil {
		return failf("%v", err), nil
	}
	if err := c.Host.SelectTab(tab); err != nil {
		return failf("%v", err), nil
	}
	return jsonText(map[string]any{"tab": tab})
}

func (c *Controller) gdbServer(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	switch req.GetString("action", "status") {
	case "status":
		return jsonText(map[string]any{"running": c.Mach.GDBRunning(), "addr": c.Mach.GDBListenAddr()})
	case "start":
		addr, err := c.Mach.StartGDB(req.GetString("addr", "127.0.0.1:3333"))
		if err != nil {
			return failf("gdb start: %v", err), nil
		}
		return jsonText(map[string]any{"running": true, "addr": addr})
	case "stop":
		c.Mach.StopGDB()
		return jsonText(map[string]any{"running": false})
	}
	return failf("unknown action"), nil
}
