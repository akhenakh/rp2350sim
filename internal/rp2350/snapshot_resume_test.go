package rp2350

import (
	"encoding/binary"
	"testing"
)

func TestRestoreClearsHangTracking(t *testing.T) {
	c := New()
	snap := c.Snapshot()
	c.hang[0].reported = true
	c.Hang = &HangInfo{Core: 0}
	c.Restore(snap)
	if c.hang[0].reported {
		t.Fatal("hang reported flag survived restore")
	}
	if c.Hang != nil {
		t.Fatalf("Hang survived restore: %+v", c.Hang)
	}
}

// TestSnapshotResumeSysTick takes a snapshot while a SysTick-driven handler is
// running, restores it into a fresh machine and checks that the restored
// interrupt controller and timer keep firing.
func TestSnapshotResumeSysTick(t *testing.T) {
	const base = 0x20000000
	c := New()
	c.CPU1.Parked = true

	// Main loop: b . ; SysTick handler increments a RAM counter.
	binary.LittleEndian.PutUint16(c.SRAM[0:], 0xE7FE)
	binary.LittleEndian.PutUint16(c.SRAM[0x100:], 0x6811) // ldr r1, [r2]
	binary.LittleEndian.PutUint16(c.SRAM[0x102:], 0x3101) // adds r1, #1
	binary.LittleEndian.PutUint16(c.SRAM[0x104:], 0x6011) // str r1, [r2]
	binary.LittleEndian.PutUint16(c.SRAM[0x106:], 0x4770) // bx lr

	// Vector table: initial MSP, reset, ..., SysTick (exception 15).
	binary.LittleEndian.PutUint32(c.SRAM[0x200:], 0x2003F000)
	binary.LittleEndian.PutUint32(c.SRAM[0x204:], base|1)
	binary.LittleEndian.PutUint32(c.SRAM[0x200+15*4:], 0x20000101)

	c.CPU0.VTOR = 0x20000200
	c.CPU0.R[15] = base
	c.CPU0.R[2] = 0x20000300 // counter address, preserved across the handler
	c.CPU0.MSP = 0x2003F000
	c.CPU0.R[13] = 0x2003F000
	c.ppb[0].write(0x14, 20) // SysTick RVR
	c.ppb[0].write(0x10, 7)  // ENABLE|TICKINT|CLKSOURCE
	c.Run(500)

	before := binary.LittleEndian.Uint32(c.SRAM[0x300:])
	if before < 2 {
		t.Fatalf("SysTick handler ran %d times before the snapshot", before)
	}

	path := t.TempDir() + "/tick.gob"
	if err := c.SaveSnapshot(path); err != nil {
		t.Fatal(err)
	}

	c2 := New()
	if err := c2.LoadSnapshot(path); err != nil {
		t.Fatal(err)
	}
	if got := binary.LittleEndian.Uint32(c2.SRAM[0x300:]); got != before {
		t.Fatalf("restored R0 = %d, want %d", got, before)
	}
	if !c2.ppb[0].tick.enabled() {
		t.Fatal("SysTick not restored enabled")
	}

	c2.Run(500)
	if got := binary.LittleEndian.Uint32(c2.SRAM[0x300:]); got <= before {
		t.Fatalf("restored SysTick handler did not run: before=%d after=%d", before, got)
	}
	if c2.Cycles <= c.Cycles {
		t.Fatalf("restored Cycles did not advance: %d -> %d", c.Cycles, c2.Cycles)
	}
}
