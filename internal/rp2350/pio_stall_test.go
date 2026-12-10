package rp2350

import "testing"

// An OUT_REFILL stall whose refill pop already succeeded holds its word in
// OSR and shifts on the next pulsed cycle: it is runnable, not idle, even
// when that pop emptied the TX FIFO. Only a failed pop (outCount still at
// or above the pull threshold with an empty FIFO) is blocked.
func TestIdleStalledOutRefill(t *testing.T) {
	c := New()
	s := &c.pio[0].sm[0]
	s.enabled = true
	c.pio[0].active = 1
	s.stalled = true
	s.stallKind = pioStallOutRefill
	s.shiftctrl = (1 << 17) | (16 << 25) // autopull, pullThresh=16

	s.txN, s.outCount = 0, 0 // pop succeeded, OSR loaded
	if c.pio[0].idleStalled() {
		t.Fatal("ready OUT_REFILL reported idle")
	}
	s.outCount = 16 // pop failed, waiting for a word
	if !c.pio[0].idleStalled() {
		t.Fatal("blocked OUT_REFILL not reported idle")
	}
	s.txN = 1 // a word is available to pop
	if c.pio[0].idleStalled() {
		t.Fatal("OUT_REFILL with a word available reported idle")
	}

	s.stallKind = pioStallPull
	s.txN, s.outCount = 0, 0
	if !c.pio[0].idleStalled() {
		t.Fatal("empty-FIFO PULL stall not reported idle")
	}
}

// PULL/OUT_REFILL stalls are fast-decoded from live state: blocked exactly
// while resumeStall would refuse to proceed, and never while a sticky
// drive would be skipped.
func TestStallBlockedPullAndOutRefill(t *testing.T) {
	c := New()
	s := &c.pio[0].sm[0]
	s.shiftctrl = (1 << 17) | (16 << 25)

	s.beginStall(pioStallPull, 0x80a0, pioSourceMemory)
	if !s.stallFastValid {
		t.Fatal("PULL stall not fast-decoded")
	}
	if !s.stallBlocked() {
		t.Fatal("PULL with empty TX FIFO not blocked")
	}
	s.txN = 1
	if s.stallBlocked() {
		t.Fatal("PULL with a word available reported blocked")
	}
	s.txN = 0
	s.execctrl |= 1 << 17 // OUT_STICKY with a live mask: ticking must re-drive
	s.stickyLevelMask = 1
	s.decodeStallFast(pioStallPull, 0x80a0)
	if s.stallBlocked() {
		t.Fatal("sticky PULL stall reported blocked (side effect would be lost)")
	}
	s.execctrl &^= 1 << 17
	s.stickyLevelMask = 0
	s.decodeStallFast(pioStallPull, 0x80a0)

	s2 := &c.pio[0].sm[1]
	s2.shiftctrl = (1 << 17) | (16 << 25)
	s2.outCount, s2.txN = 16, 0
	s2.beginStall(pioStallOutRefill, 0x6000, pioSourceMemory)
	if !s2.stallBlocked() {
		t.Fatal("OUT_REFILL awaiting a word not blocked")
	}
	s2.outCount = 0 // refill pop already happened; shift proceeds next pulse
	if s2.stallBlocked() {
		t.Fatal("OUT_REFILL with OSR loaded reported blocked")
	}
	s2.outCount, s2.txN = 16, 1
	if s2.stallBlocked() {
		t.Fatal("OUT_REFILL with a word available reported blocked")
	}
}

// advancePIO takes the divider-only path for an idle-stalled block: the SM
// neither executes nor loses its stall, and a later FIFO push resumes it
// through the normal tick.
func TestAdvancePIOIdleStalledPull(t *testing.T) {
	c := New()
	s := &c.pio[0].sm[0]
	s.enabled = true
	c.pio[0].active = 1
	s.stalled = true
	s.stallKind = pioStallPull
	s.stallSource = pioSourceMemory
	s.stallInstr = 0x80a0
	s.pc = 0

	c.advancePIO(100)
	if !s.stalled || s.pc != 0 || s.txN != 0 {
		t.Fatalf("advancePIO over stalled SM: stalled=%v pc=%d txN=%d, want stalled at pc 0",
			s.stalled, s.pc, s.txN)
	}

	s.pushTx(0x1234)
	c.pio[0].tickWithInputs(c.pioInputLevels())
	if s.stalled {
		t.Fatal("PULL stall did not resume after TX push")
	}
	if s.osr != 0x1234 {
		t.Fatalf("osr = %#x, want %#x", s.osr, 0x1234)
	}
}
