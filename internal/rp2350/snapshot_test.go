package rp2350

import (
	"os"
	"testing"
)

func TestSnapshotRoundTrip(t *testing.T) {
	c := New()
	// Set some state.
	c.Cycles = 12345
	c.SRAM[0] = 0xAB
	c.SRAM[100] = 0xCD
	c.Flash[0] = 0x12
	c.Pins.Out = 0xDEADBEEF
	c.Pins.PullUp[3] = true
	c.bootselHeld = true
	c.packageSel = 0
	c.unhandledWrite(0x50000000, 0x42)
	// write a register
	c.Write32(0x40000000, 0x12345678)

	// CPU state
	c.CPU0.R[0] = 0x11111111
	c.CPU0.R[15] = 0x20000000
	c.CPU0.APSR = 0x80000000
	c.CPU1.Parked = true

	path := t.TempDir() + "/snap.gob"
	if err := c.SaveSnapshot(path); err != nil {
		t.Fatal(err)
	}

	c2 := New()
	if err := c2.LoadSnapshot(path); err != nil {
		t.Fatal(err)
	}

	// verify
	if c2.Cycles != 12345 {
		t.Fatalf("Cycles = %d", c2.Cycles)
	}
	if c2.SRAM[0] != 0xAB || c2.SRAM[100] != 0xCD {
		t.Fatalf("SRAM mismatch")
	}
	if c2.Flash[0] != 0x12 {
		t.Fatalf("Flash mismatch")
	}
	if c2.Pins.Out != 0xDEADBEEF {
		t.Fatalf("Pins.Out = %#x", c2.Pins.Out)
	}
	if !c2.Pins.PullUp[3] {
		t.Fatal("PullUp[3] not restored")
	}
	if !c2.bootselHeld {
		t.Fatal("bootselHeld not restored")
	}
	if c2.packageSel != 0 {
		t.Fatalf("packageSel = %d", c2.packageSel)
	}
	if c2.CPU0.R[0] != 0x11111111 || c2.CPU0.R[15] != 0x20000000 {
		t.Fatalf("CPU0 regs not restored")
	}
	if c2.CPU0.APSR != 0x80000000 {
		t.Fatalf("APSR not restored")
	}
	if !c2.CPU1.Parked {
		t.Fatal("CPU1.Parked not restored")
	}

	// Unhandled map
	if c2.Unhandled[0x50000000] != 1 {
		t.Fatalf("Unhandled not restored: %v", c2.Unhandled)
	}
	_ = os.Remove(path)
}
