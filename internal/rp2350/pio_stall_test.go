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

// A WAIT IRQ stall parks until the target block's IRQ flag word changes;
// a config write in between invalidates the park (and the stall decode),
// falling back to per-cycle resume attempts.
func TestParkWaitIRQWake(t *testing.T) {
	c := New()
	p := c.pio[0]
	s := &p.sm[0]
	s.enabled = true
	p.active = 1
	s.pc = 0
	p.mem[0] = 0x20C2 // wait 1 irq 2
	s.stalled = true
	s.stallKind = pioStallWait
	s.stallSource = pioSourceMemory
	s.stallInstr = 0x20C2
	s.instructionSource = pioSourceMemory
	s.decodeStallFast(pioStallWait, 0x20C2)
	if !s.stallFastValid || s.waitIRQBit != 1<<2 || !s.waitPol {
		t.Fatalf("decode: valid=%v bit=%#x pol=%v", s.stallFastValid, s.waitIRQBit, s.waitPol)
	}
	c.EnablePIOStats(0)
	for range 10 {
		p.tick()
	}
	if !s.parked || s.pc != 0 {
		t.Fatalf("SM not parked on WAIT IRQ: parked=%v pc=%d", s.parked, s.pc)
	}
	st := c.PIOStats(0)
	if st.Blocked[0][pioStallWait] != 1 || st.ParkedSkips[0] != 9 {
		t.Fatalf("stats blocked=%d parkedskips=%d, want 1/9", st.Blocked[0][pioStallWait], st.ParkedSkips[0])
	}

	// PINCTRL write invalidates decode + park; the SM falls back to
	// per-cycle resume attempts and stays stalled (flag still clear).
	c.Write32(pioBase0+pioSMBase+0x14, 0)
	if s.parked {
		t.Fatal("PINCTRL write did not clear the park")
	}
	p.tick()
	if s.pc != 0 || s.parked {
		t.Fatalf("after invalidation: pc=%d parked=%v, want stalled at 0 via fallback", s.pc, s.parked)
	}

	c.Write32(pioBase0+0x34, 1<<2) // IRQ_FORCE flag 2
	p.tick()
	if s.pc != 1 {
		t.Fatalf("WAIT IRQ did not resume after flag set: pc=%d", s.pc)
	}
}

// A WAIT PIN stall parks until the synchronized input word changes.
func TestParkWaitPinWake(t *testing.T) {
	c := New()
	p := c.pio[0]
	s := &p.sm[1]
	s.enabled = true
	p.active |= 1 << 1
	s.pc = 1
	p.mem[1] = 0x2083 // wait 1 pin 3
	s.stalled = true
	s.stallKind = pioStallWait
	s.stallSource = pioSourceMemory
	s.stallInstr = 0x2083
	s.instructionSource = pioSourceMemory
	s.decodeStallFast(pioStallWait, 0x2083)
	c.Write32(0x40038000+4+4*3, 1<<6) // GP3: IE on, ISO off

	for range 3 {
		p.tick()
	}
	if !s.parked {
		t.Fatal("SM not parked on WAIT PIN with pin low")
	}
	c.Pins.SetExternal(3, true)
	for range 3 {
		p.tick()
		if s.pc == 2 {
			break
		}
	}
	if s.pc != 2 {
		t.Fatalf("WAIT PIN did not resume after pin rose: pc=%d, want 2", s.pc)
	}
}

// A divider-bound SM parks between pulses; the accumulator advances
// lazily at wake so executions land on the same cycles.
func TestParkUnpulsedDivider(t *testing.T) {
	c := New()
	p := c.pio[0]
	s := &p.sm[0]
	p.mem[0] = 0x0040 // jmp x--, 0
	s.x = 31
	c.Write32(pioBase0+pioSMBase, 8<<16) // CLKDIV integer 8
	c.Write32(pioBase0, 1)
	c.EnablePIOStats(0)
	for range 100 {
		p.tick()
	}
	// Pulses at ticks 8,16,...,96: 12 executions.
	if s.x != 19 {
		t.Fatalf("x = %d, want 19 (12 divider pulses in 100 ticks)", s.x)
	}
	st := c.PIOStats(0)
	if st.Ticked[0] != 12 {
		t.Fatalf("ticked = %d, want 12", st.Ticked[0])
	}
	if st.ParkedSkips[0] != 75 {
		t.Fatalf("parked skips = %d, want 75 of 100 visits (6 per 8-tick group)", st.ParkedSkips[0])
	}
}

// TestPixelLoopRunEquivalence is the differential harness for the
// streaming pixel loop: a side-set PCLK generator SM plus a
// pull/wait/out/wait/jmp pixel SM, driven per-cycle (Step) vs batched
// (Run with jumps/bursts). Per-cycle data-pin traces and final SM state
// must match exactly. This is the gate any fused/event-driven
// reimplementation of this loop must keep green.
func TestPixelLoopRunEquivalence(t *testing.T) {
	setup := func() (*Chip, *pioSM, *pioSM, *[]uint16) {
		c := New()
		c.CPU0.Sleeping = true
		c.CPU1.Parked = true
		p := c.pio[0]
		c.Write32(padsBase+4+5*4, 1<<6) // GP5 IE on
		c.Write32(0x40028000+4+5*8, uint32(pioFuncSel(0)))
		for pin := range 16 {
			c.Write32(0x40028000+4+uint32(pin*8), uint32(pioFuncSel(0)))
		}
		c.Pins.OE |= 1 << 5 // generator side-set drives values; OE on
		gen := &p.sm[0]
		p.mem[0] = 0xB042                                   // nop side 1
		p.mem[1] = 0xA042                                   // nop side 0
		c.Write32(pioBase0+pioSMBase+0x04, 1<<12)           // EXECCTRL wrap_top=1
		c.Write32(pioBase0+pioSMBase+0x14, (1<<29)|(5<<10)) // PINCTRL sideset count1 base5
		c.Write32(pioBase0+pioSMBase, 4<<16)                // CLKDIV 4
		rgb := &p.sm[1]
		p.mem[2] = 0x80A0 // pull block
		p.mem[3] = 0x2005 // wait 0 pin 5
		p.mem[4] = 0x6010 // out pins, 16
		p.mem[5] = 0x2085 // wait 1 pin 5
		p.mem[6] = 0x0042 // jmp x--, 2
		p.mem[7] = 0x0007 // spin after last pixel
		rgb.x = 40
		c.Write32(pioBase0+pioSMBase+pioSMStride+0x14, 16<<20) // PINCTRL out_count=16
		c.Write32(pioBase0, 0b11)
		trace := []uint16{}
		next := uint32(0)
		c.AddPeriodicHook(1, func() {
			trace = append(trace, uint16(c.Pins.Out&0xFFFF))
			for rgb.txN < 4 {
				rgb.pushTx(next<<8 | next)
				next++
			}
		})
		return c, gen, rgb, &trace
	}

	ref, genA, rgbA, traceA := setup()
	for range 4000 {
		ref.Step()
	}
	got, genB, rgbB, traceB := setup()
	got.Run(4000)

	if len(*traceA) != len(*traceB) {
		t.Fatalf("trace lengths %d vs %d", len(*traceA), len(*traceB))
	}
	for i := range *traceA {
		if (*traceA)[i] != (*traceB)[i] {
			t.Fatalf("trace diverged at cycle %d: ref %#06x run %#06x", i, (*traceA)[i], (*traceB)[i])
		}
	}
	genA.clearPark()
	genB.clearPark()
	rgbA.clearPark()
	rgbB.clearPark()
	if rgbA.x != rgbB.x || rgbA.pc != rgbB.pc || rgbA.osr != rgbB.osr ||
		rgbA.outCount != rgbB.outCount || rgbA.txN != rgbB.txN {
		t.Fatalf("rgb SM diverged: ref x=%d pc=%d osr=%#x out=%d txN=%d, run x=%d pc=%d osr=%#x out=%d txN=%d",
			rgbA.x, rgbA.pc, rgbA.osr, rgbA.outCount, rgbA.txN, rgbB.x, rgbB.pc, rgbB.osr, rgbB.outCount, rgbB.txN)
	}
	if genA.acc != genB.acc || genA.pc != genB.pc {
		t.Fatalf("generator diverged: ref acc=%d pc=%d, run acc=%d pc=%d", genA.acc, genA.pc, genB.acc, genB.pc)
	}
	if rgbA.x != 0xFFFFFFFF {
		t.Fatalf("pixel loop did not run to completion: x=%#x, want wrapped -1 after 41 pixels", rgbA.x)
	}
}

// TestHsyncScheduleMatchesInterpreter extracts the lcd4 hsync line
// schedule and compares its predicted per-cycle side-pin levels (and
// IRQ-set cycle) against the interpreter's actual trace over two lines.
func TestHsyncScheduleMatchesInterpreter(t *testing.T) {
	c := New()
	c.CPU0.Sleeping = true
	c.CPU1.Parked = true
	p := c.pio[0]
	s := &p.sm[0]
	prog := []uint16{
		0x80a0, 0xa047, 0xfc3f, 0xb442, 0x1c43, 0xfc3f, 0xb442, 0x1c46,
		0xd402, 0xf827, 0xb042, 0x184a, 0xf429, 0xbc42, 0x144d, 0xbc22,
		0xb442, 0x1c50,
	}
	copy(p.mem[:], prog)
	for pin := 6; pin < 9; pin++ {
		c.Write32(0x40028000+4+uint32(pin*8), uint32(pioFuncSel(0)))
	}
	// PINCTRL: sideset count 3, base 6. EXECCTRL: wrap 2..17, value mode.
	c.Write32(pioBase0+pioSMBase+0x14, (3<<29)|(6<<10))
	c.Write32(pioBase0+pioSMBase+0x04, (17<<12)|(2<<7))
	c.Write32(pioBase0+pioSMBase, 7<<16|128<<8) // CLKDIV 7.5
	s.pushTx(479)
	c.Write32(pioBase0, 1)
	// Step until the mov y,osr at pc1 has executed (pc now wrap_bottom=2).
	for s.pc != 2 {
		c.Step()
		if c.Cycles > 100000 {
			t.Fatal("hsync SM never reached wrap bottom")
		}
	}
	t0, acc0 := c.Cycles, uint64(s.acc)
	sched := s.hsyncSchedule()
	if sched == nil {
		t.Fatal("hsync program did not match the schedule template")
	}
	// Expected pulses: 65 + 65 + irq + 17 + 21 + (mov setup + 480*2).
	if len(sched.pulses) != 65+65+1+17+21+961 {
		t.Fatalf("schedule pulses = %d, want %d", len(sched.pulses), 65+65+1+17+21+961)
	}
	// Predicted level per cycle for two full lines.
	endCycle := pulseCycle(t0, acc0, uint64(s.divThr), 2*len(sched.pulses)-1)
	predicted := make([]uint32, 0, endCycle-t0+1)
	level := uint32(c.Pins.Out>>6) & 7
	predicted = append(predicted, level)
	nextPulse := 0
	irqAt := uint64(0)
	for cyc := t0 + 1; cyc <= endCycle; cyc++ {
		if nextPulse < 2*len(sched.pulses) && pulseCycle(t0, acc0, uint64(s.divThr), nextPulse) == cyc {
			level = sched.pulses[nextPulse%len(sched.pulses)].sideV
			if sched.pulses[nextPulse%len(sched.pulses)].irqFlag >= 0 && irqAt == 0 {
				irqAt = cyc
			}
			nextPulse++
		}
		predicted = append(predicted, level)
	}
	// Observe two lines from the interpreter.
	observed := []uint32{uint32(c.Pins.Out>>6) & 7}
	obsIrqAt := uint64(0)
	for c.Cycles < endCycle {
		c.Step()
		observed = append(observed, uint32(c.Pins.Out>>6)&7)
		if obsIrqAt == 0 && p.irq&(1<<2) != 0 {
			obsIrqAt = c.Cycles
		}
	}
	if len(observed) != len(predicted) {
		t.Fatalf("trace lengths %d vs %d", len(observed), len(predicted))
	}
	for i := range predicted {
		if predicted[i] != observed[i] {
			t.Fatalf("cycle %d (t+%d): predicted side %d, observed %d", t0+uint64(i), i, predicted[i], observed[i])
		}
	}
	if irqAt != obsIrqAt {
		t.Fatalf("irq set cycle: predicted %d, observed %d", irqAt, obsIrqAt)
	}
}

// TestSyncReconstructionEquivalence: block 1's synchronizers are never
// shifted per-cycle; reconstructSync(now) must reproduce exactly the
// state block 0 (shifted normally) reaches at the same cycle, including
// bypass-pin handling on block 1.
func TestSyncReconstructionEquivalence(t *testing.T) {
	c := New()
	c.CPU0.Sleeping = true
	c.CPU1.Parked = true
	// GP3 pad input enable so external drives reach pioInputLevels.
	c.Write32(padsBase+4+3*4, 1<<6)
	// Block 1: pin 3 (window offset 3, gpioBase 0) is sync-bypassed.
	c.Write32(pioBase1+0x38, 1<<3)
	a, b := c.pio[0], c.pio[1]
	bypassMask := uint64(1) << 3
	level := false
	for cyc := range 600 {
		c.Step()
		if cyc%17 == 0 {
			level = !level
			c.Pins.SetExternal(3, level)
		}
		if cyc%13 == 0 && c.Cycles > 2 {
			if !b.reconstructSync(c.Cycles) {
				t.Fatalf("cycle %d: reconstruction unavailable (broken=%v)", c.Cycles, c.rawLogBroken)
			}
			if a.inputSync1 != b.inputSync1 || a.inputLast != b.inputLast {
				t.Fatalf("cycle %d: sync1/last mismatch a=(%x,%x) b=(%x,%x)",
					c.Cycles, a.inputSync1, a.inputLast, b.inputSync1, b.inputLast)
			}
			if a.inputSync2&^bypassMask != b.inputSync2&^bypassMask {
				t.Fatalf("cycle %d: sync2 (non-bypass) mismatch a=%x b=%x", c.Cycles, a.inputSync2, b.inputSync2)
			}
			if b.inputSync2&bypassMask != b.inputSync1&bypassMask {
				t.Fatalf("cycle %d: bypass sync2 bit = %x, want sync1 bit %x", c.Cycles, b.inputSync2&bypassMask, b.inputSync1&bypassMask)
			}
		}
	}
}

// A divider-bound SM driven by Run (which jumps between wake cycles)
// must land on exactly the per-cycle Step state: same executions, same
// final accumulator.
func TestRunJumpEquivalenceDivider(t *testing.T) {
	setup := func() (*Chip, *pioSM) {
		c := New()
		c.CPU0.Sleeping = true
		c.CPU1.Parked = true
		p := c.pio[0]
		p.mem[0] = 0x0040 // jmp x--, 0
		s := &p.sm[0]
		s.x = 200
		c.Write32(pioBase0+pioSMBase, 8<<16) // CLKDIV integer 8
		c.Write32(pioBase0, 1)
		return c, s
	}
	a, sa := setup()
	for range 500 {
		a.Step()
	}
	b, sb := setup()
	b.Run(500)
	if a.Cycles != b.Cycles {
		t.Fatalf("cycles: stepped %d, run %d", a.Cycles, b.Cycles)
	}
	// Parked accumulators are lazy; sync them before comparing.
	sa.clearPark()
	sb.clearPark()
	if sa.x != sb.x || sa.pc != sb.pc || sa.acc != sb.acc {
		t.Fatalf("state diverged: stepped x=%d pc=%d acc=%d, run x=%d pc=%d acc=%d",
			sa.x, sa.pc, sa.acc, sb.x, sb.pc, sb.acc)
	}
	// 500 cycles at divider 8: pulses at 8,16,...,496 = 62 executions.
	if sa.x != 200-62 {
		t.Fatalf("x = %d, want %d", sa.x, 200-62)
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
