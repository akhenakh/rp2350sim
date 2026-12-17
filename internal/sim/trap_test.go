package sim

import (
	"strings"
	"testing"

	"github.com/akhenakh/rp2350sim/internal/automation"
	"github.com/akhenakh/rp2350sim/internal/board"
	"github.com/akhenakh/rp2350sim/internal/rp2350"
	"github.com/akhenakh/rp2350sim/internal/trap"
)

func TestMachineBoardTrapsInstallAndReset(t *testing.T) {
	e := &Machine{debugger: rp2350.NewDebugger(), chip: rp2350.New()}
	b := &board.BoardDef{
		ID: "trap-board",
		Traps: []trap.Spec{
			{PC: "0x1000000a", Label: "sled_guard"},
		},
	}
	e.SetBoard(b)
	if err := e.Load(writeFaultLoopFirmware(t)); err != nil {
		t.Fatalf("Load: %v", err)
	}
	e.SetRunning(false)
	e.RunFor(4) // add, then trap before branch
	e.mu.Lock()
	halted := e.chip.Halted
	r0 := e.chip.CPU0.R[0]
	hit, hitOK := e.chip.TrapHit()
	traps := e.chip.Traps()
	e.mu.Unlock()
	if !halted || !hitOK {
		t.Fatalf("board trap did not stop: halted=%v hit=%+v,%v", halted, hit, hitOK)
	}
	if hit.PC != 0x1000000A || hit.Core != 0 || hit.Label != "sled_guard" || r0 != 1 {
		t.Fatalf("board trap hit = %+v r0=%d", hit, r0)
	}
	if len(traps) != 1 || traps[0].PC != 0x1000000A {
		t.Fatalf("board trap config = %+v", traps)
	}

	// Reset creates a fresh chip, clears the hit, and re-arms board traps.
	e.Reset()
	e.mu.Lock()
	hit, hitOK = e.chip.TrapHit()
	traps = e.chip.Traps()
	halted = e.chip.Halted
	e.mu.Unlock()
	if hitOK || halted {
		t.Fatalf("Reset kept trap hit/halt: hit=%+v ok=%v halted=%v", hit, hitOK, halted)
	}
	if len(traps) != 1 || traps[0].Label != "sled_guard" {
		t.Fatalf("Reset lost board trap config: %+v", traps)
	}
}

func TestMachineScenarioTrapStep(t *testing.T) {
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
	steps := []automation.Step{
		{Kind: automation.KindTrap, Trap: trap.Spec{PC: "0x1000000a", Label: "late_guard"}},
	}
	if err := e.ScriptStart("scenario-trap", steps); err != nil {
		t.Fatalf("ScriptStart: %v", err)
	}
	e.RunFor(2_000_000)
	e.mu.Lock()
	hit, hitOK := e.chip.TrapHit()
	traps := e.chip.Traps()
	e.mu.Unlock()
	if !hitOK || hit.PC != 0x1000000A || hit.Label != "late_guard" {
		t.Fatalf("scenario trap hit = %+v, ok=%v", hit, hitOK)
	}
	if len(traps) != 1 || traps[0].Label != "late_guard" {
		t.Fatalf("scenario traps = %+v", traps)
	}

	// A bad symbol fails the scenario step.
	e2 := &Machine{debugger: rp2350.NewDebugger(), chip: rp2350.New(), board: b}
	if err := e2.Load(writeFaultLoopFirmware(t)); err != nil {
		t.Fatal(err)
	}
	e2.SetRunning(false)
	bad := []automation.Step{{Kind: automation.KindTrap, Trap: trap.Spec{PC: "missing_symbol"}}}
	if err := e2.ScriptStart("bad-trap", bad); err != nil {
		t.Fatal(err)
	}
	e2.RunFor(200_000)
	_, st, ok := e2.ScriptState()
	if !ok || !strings.Contains(st.Failed, "known symbol") && !strings.Contains(st.Failed, "no debug info") {
		t.Fatalf("bad trap scenario state = ok=%v %+v", ok, st)
	}
}
