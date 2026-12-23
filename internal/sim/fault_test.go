package sim

import (
	"bytes"
	"encoding/binary"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akhenakh/rp2350sim/internal/automation"
	"github.com/akhenakh/rp2350sim/internal/board"
	"github.com/akhenakh/rp2350sim/internal/faultinj"
	"github.com/akhenakh/rp2350sim/internal/m33"
	"github.com/akhenakh/rp2350sim/internal/rp2350"
	"github.com/akhenakh/rp2350sim/internal/trap"
)

func writeFaultLoopFirmware(t *testing.T) string {
	t.Helper()
	data := make([]byte, 16)
	binary.LittleEndian.PutUint32(data[0:], rp2350.SRAMBase+0x70000)
	binary.LittleEndian.PutUint32(data[4:], rp2350.FlashBase+8+1)
	binary.LittleEndian.PutUint16(data[8:], 0x3001)  // adds r0, #1
	binary.LittleEndian.PutUint16(data[10:], 0xe7fd) // b back to 0x10000008
	path := filepath.Join(t.TempDir(), "fault-loop.bin")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestMachineBoardFaultsInstallAndReset(t *testing.T) {
	e := &Machine{debugger: rp2350.NewDebugger(), chip: rp2350.New()}
	b := &board.BoardDef{
		ID: "fault-board",
		Faults: []faultinj.Spec{
			{PC: "0x10000008", Kind: "reg-zero", Reg: "r0", When: "after", Nth: 1},
		},
	}
	e.SetBoard(b)
	if err := e.Load(writeFaultLoopFirmware(t)); err != nil {
		t.Fatalf("Load: %v", err)
	}
	e.SetRunning(false)
	e.RunFor(4) // add (faulted to 0), branch, add, branch
	e.mu.Lock()
	r0 := e.chip.CPU0.R[0]
	plan := e.chip.CPU0.Faults()
	e.mu.Unlock()
	if r0 != 1 {
		t.Fatalf("faulted loop r0 = %d, want 1", r0)
	}
	if plan == nil {
		t.Fatal("board fault plan missing")
	}
	st := plan.Status()
	if len(st) != 1 || !st[0].Fired || st[0].Seen != 1 || st[0].PC != 0x10000008 {
		t.Fatalf("board fault status = %+v", st)
	}

	// Reset builds a fresh chip and re-arms the board's declared faults.
	e.Reset()
	e.mu.Lock()
	plan = e.chip.CPU0.Faults()
	e.mu.Unlock()
	if plan == nil {
		t.Fatal("board fault plan missing after Reset")
	}
	st = plan.Status()
	if len(st) != 1 || st[0].Fired || st[0].Seen != 0 {
		t.Fatalf("fault progress not reset with the chip: %+v", st)
	}
}

func TestMachineLoggerReceivesFaultAndTrapLogs(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	e := New(Options{Logger: logger})
	defer e.Close()
	bit := 0
	e.SetBoard(&board.BoardDef{
		ID: "log-board",
		Faults: []faultinj.Spec{
			{PC: "0x10000008", Kind: "opcode-bitflip", Bit: &bit, Nth: 1},
		},
		Traps: []trap.Spec{
			{PC: "0x1000000a", Label: "loop_guard"},
		},
	})
	if err := e.LoadPaused(writeFaultLoopFirmware(t)); err != nil {
		t.Fatalf("LoadPaused: %v", err)
	}
	e.RunFor(4)
	out := buf.String()
	for _, want := range []string{
		"msg=\"fault injected\"", "kind=opcode-bitflip",
		"old_opcode=3001", "new_opcode=3000",
		"msg=\"trap hit\"", "label=loop_guard",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("log missing %q:\n%s", want, out)
		}
	}
}

func TestMachineScenarioFaultStep(t *testing.T) {
	bs, err := board.Load()
	if err != nil {
		t.Fatal(err)
	}
	b, err := board.Find(bs, "pico2-inputs")
	if err != nil {
		t.Fatal(err)
	}
	e := &Machine{debugger: rp2350.NewDebugger(), chip: rp2350.New(), board: b}
	if err := e.Load(writeFaultLoopFirmware(t)); err != nil {
		t.Fatalf("Load: %v", err)
	}
	e.SetRunning(false)
	bit := 0
	steps := []automation.Step{
		{Kind: automation.KindFault, Fault: faultinj.Spec{
			PC: "0x10000008", Kind: "reg-zero", Reg: "r0", When: "after", Nth: 1,
		}},
		{Kind: automation.KindFault, Fault: faultinj.Spec{
			PC: "0x10000000", Kind: "opcode-bitflip", Bit: &bit, Nth: 1,
		}},
	}
	if err := e.ScriptStart("scenario-fault", steps); err != nil {
		t.Fatalf("ScriptStart: %v", err)
	}
	e.RunFor(2_000_000)
	if _, st, ok := e.ScriptState(); !ok || !st.Done {
		t.Fatalf("scenario did not finish: ok=%v state=%+v", ok, st)
	}
	e.mu.Lock()
	plan := e.chip.CPU0.Faults()
	e.mu.Unlock()
	if plan == nil {
		t.Fatal("no plan after scenario fault steps")
	}
	status := plan.Status()
	if len(status) != 2 {
		t.Fatalf("scenario plan = %+v", status)
	}
	foundFired := false
	for _, s := range status {
		if s.PC == 0x10000008 && s.Fired && s.Seen == 1 && s.Kind == m33.FaultRegZero {
			foundFired = true
		}
	}
	if !foundFired {
		t.Fatalf("scenario fault status = %+v", status)
	}

	// A bad symbol fails the scenario instead of crashing the machine.
	bad := []automation.Step{{
		Kind:  automation.KindFault,
		Fault: faultinj.Spec{PC: "missing_symbol", Kind: "skip", Nth: 1},
	}}
	if err := e.ScriptStart("bad-fault", bad); err != nil {
		t.Fatalf("bad fault compile: %v", err)
	}
	e.RunFor(200_000)
	_, st, ok := e.ScriptState()
	if !ok || !strings.Contains(st.Failed, "known symbol") && !strings.Contains(st.Failed, "no debug info") {
		t.Fatalf("bad scenario state = ok=%v %+v", ok, st)
	}
}
