package rp2350

import (
	"strings"
	"testing"
)

func writeTrapProgram(c *Chip, base uint32) {
	c.SRAM[base-SRAMBase] = 0x01
	c.SRAM[base-SRAMBase+1] = 0x30 // adds r0, #1
	c.SRAM[base-SRAMBase+2] = 0x02
	c.SRAM[base-SRAMBase+3] = 0x30 // adds r0, #2
}

func TestTrapStopsBeforeExecution(t *testing.T) {
	c := New()
	writeTrapProgram(c, SRAMBase)
	c.CPU0.R[15] = SRAMBase
	c.CPU0.R[13] = SRAMBase + 0x10000
	c.CPU1.Parked = true
	c.SetTraps([]Trap{{PC: SRAMBase + 2, Core: 0, Label: "sled-end"}})
	events := 0
	c.OnTrap = func(hit TrapHit) {
		events++
		if hit.PC != SRAMBase+2 || hit.Core != 0 || hit.Cycle != 2 || hit.Label != "sled-end" {
			t.Fatalf("trap callback = %+v", hit)
		}
	}
	ran := c.Run(100)
	if ran != 2 || c.Cycles != 2 {
		t.Fatalf("Run = %d, cycles = %d, want 2", ran, c.Cycles)
	}
	if c.CPU0.R[0] != 1 {
		t.Fatalf("r0 = %d, want 1 (trap instruction must not execute)", c.CPU0.R[0])
	}
	if !c.Halted {
		t.Fatal("trap hit did not stop the chip")
	}
	hit, ok := c.TrapHit()
	if !ok || hit.PC != SRAMBase+2 || hit.Core != 0 || hit.Cycle != 2 || hit.Label != "sled-end" {
		t.Fatalf("TrapHit = %+v, %v", hit, ok)
	}
	if events != 1 {
		t.Fatalf("OnTrap called %d times, want 1", events)
	}
	if ran2 := c.Run(100); ran2 != 0 {
		t.Fatalf("Run after trap consumed %d cycles", ran2)
	}
}

func TestTrapCoreFilterAndAny(t *testing.T) {
	c := New()
	// Only core 1 traps at the shared address.
	c.SRAM[0], c.SRAM[1] = 0x01, 0x30 // adds r0, #1
	c.SRAM[2], c.SRAM[3] = 0x01, 0x31 // adds r1, #1
	c.CPU0.R[15] = SRAMBase
	c.CPU1.R[15] = SRAMBase
	c.SetTraps([]Trap{{PC: SRAMBase, Core: 1, Label: "core1"}})
	c.Run(1)
	if hit, ok := c.TrapHit(); !ok || hit.Core != 1 || hit.PC != SRAMBase {
		t.Fatalf("core-1 trap = %+v, %v", hit, ok)
	}
	if c.CPU0.R[0] != 1 || c.CPU1.R[1] != 0 {
		t.Fatalf("core registers after trap: r0=%d r1=%d", c.CPU0.R[0], c.CPU1.R[1])
	}

	// Any-core traps match core 0.
	c2 := New()
	c2.SRAM[0], c2.SRAM[1] = 0x01, 0x30
	c2.CPU0.R[15] = SRAMBase
	c2.CPU1.Parked = true
	c2.SetTraps([]Trap{{PC: SRAMBase, Core: -1, Label: "both"}})
	c2.Run(1)
	if hit, ok := c2.TrapHit(); !ok || hit.Core != 0 || hit.PC != SRAMBase {
		t.Fatalf("any-core trap = %+v, %v", hit, ok)
	}
	if c2.CPU0.R[0] != 0 {
		t.Fatalf("core 0 executed trapped instruction: r0=%d", c2.CPU0.R[0])
	}
}

func TestTrapStopsOtherCoreSameCycle(t *testing.T) {
	c := New()
	const base0 = SRAMBase
	const base1 = SRAMBase + 0x10
	c.Write16(base0, 0xBF00) // nop (trap fires before it)
	c.Write16(base1, 0x3101) // adds r1, #1 on core 1
	c.CPU0.R[15] = base0
	c.CPU1.R[15] = base1
	c.SetTraps([]Trap{{PC: base0, Core: 0, Label: "guard"}})

	if ran := c.Run(1); ran != 1 {
		t.Fatalf("Run = %d, want 1", ran)
	}
	if hit, ok := c.TrapHit(); !ok || hit.Core != 0 || hit.PC != base0 {
		t.Fatalf("TrapHit = %+v, %v", hit, ok)
	}
	if c.CPU1.R[1] != 0 || c.CPU1.R[15] != base1 {
		t.Fatalf("core 1 executed in the trap cycle: r1=%d pc=%#x", c.CPU1.R[1], c.CPU1.R[15])
	}
}

func TestTrapAddDuplicateAndReset(t *testing.T) {
	c := New()
	if err := c.AddTraps(Trap{PC: SRAMBase, Core: -1, Label: "a"}); err != nil {
		t.Fatal(err)
	}
	if err := c.AddTraps(Trap{PC: SRAMBase, Core: 0, Label: "b"}); err == nil ||
		!strings.Contains(err.Error(), "duplicate trap") {
		t.Fatalf("overlapping any/core duplicate error = %v", err)
	}
	if err := c.AddTraps(Trap{PC: SRAMBase + 2, Core: 1, Label: "b"}); err != nil {
		t.Fatal(err)
	}
	if got := len(c.Traps()); got != 2 {
		t.Fatalf("traps = %+v", c.Traps())
	}

	c.SetTraps([]Trap{{PC: SRAMBase, Core: 0, Label: "hit"}})
	c.CPU0.R[15] = SRAMBase
	c.CPU1.Parked = true
	c.Run(1)
	if _, ok := c.TrapHit(); !ok {
		t.Fatal("expected trap hit before reset")
	}
	c.Reset()
	if _, ok := c.TrapHit(); ok {
		t.Fatal("Reset kept a trap hit")
	}
	if c.Halted {
		t.Fatal("Reset left chip halted")
	}
	if got := c.Traps(); len(got) != 1 || got[0].Label != "hit" {
		t.Fatalf("Reset lost trap config: %+v", got)
	}
	c.SetTraps(nil)
	if c.Traps() != nil {
		t.Fatalf("SetTraps(nil) kept traps: %+v", c.Traps())
	}
}

func TestTrapSnapshotClearsHitKeepsConfig(t *testing.T) {
	c := New()
	c.SetTraps([]Trap{{PC: SRAMBase, Core: 0, Label: "sentinel"}})
	c.SRAM[0], c.SRAM[1] = 0x01, 0x30
	c.CPU0.R[15] = SRAMBase
	c.CPU1.Parked = true
	c.Run(1)
	if _, ok := c.TrapHit(); !ok {
		t.Fatal("expected trap hit")
	}
	snap := c.Snapshot()
	c2 := New()
	c2.SetTraps([]Trap{{PC: SRAMBase, Core: 0, Label: "sentinel"}})
	c2.Restore(snap)
	if _, ok := c2.TrapHit(); ok {
		t.Fatal("Restore kept a trap hit")
	}
	if got := c2.Traps(); len(got) != 1 || got[0].Label != "sentinel" {
		t.Fatalf("Restore lost host trap config: %+v", got)
	}
}
