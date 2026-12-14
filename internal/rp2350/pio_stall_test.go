package rp2350

import (
	"encoding/binary"
	"testing"
)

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

// lcd4Like builds the four lcd4 SMs at their firmware offsets
// (PIO1: hsync@0, vsync@18; PIO2: rgb_de@0, rgb@17; GPIOBASE 16) with
// the rgb TX FIFO fed by a per-cycle hook. Events records every pin
// change on GP20..39 with its cycle.
func lcd4Like(t *testing.T) (c *Chip, events *[][3]uint64) {
	return lcd4LikeN(t, -1)
}

// lcd4LikeN is lcd4Like with the pixel feed capped at feedLimit words
// (-1 = unlimited) for TX-empty fault injection.
func lcd4LikeN(t *testing.T, feedLimit int) (c *Chip, events *[][3]uint64) {
	t.Helper()
	return lcd4WithFeed(t, false, false, feedLimit)
}

// lcd4DMALike feeds the pixel SM from a real SRAM-backed DMA channel instead
// of a host hook, the streaming shape used by the lcd4 firmware.
func lcd4DMALike(t *testing.T, sramSource bool) (c *Chip, events *[][3]uint64) {
	t.Helper()
	return lcd4WithFeed(t, true, sramSource, -1)
}

func lcd4WithFeed(t *testing.T, useDMA, sramSource bool, feedLimit int) (c *Chip, events *[][3]uint64) {
	t.Helper()
	c = New()
	c.CPU0.Sleeping = true
	c.CPU1.Parked = true
	hsyncProg := []uint16{
		0x80a0, 0xa047, 0xfc3f, 0xb442, 0x1c43, 0xfc3f, 0xb442, 0x1c46,
		0xd402, 0xf827, 0xb042, 0x184a, 0xf429, 0xbc42, 0x144d, 0xbc22, 0xb442, 0x1c50,
	}
	vsyncProg := []uint16{
		0x98a0, 0xb827, 0xf847, 0x38c2, 0x1883, 0xf042, 0x30c2, 0x1086,
		0xf851, 0x38c2, 0x1889, 0xb841, 0x38c2, 0x188c,
	}
	deProg := []uint16{
		0x90a0, 0xb047, 0x3025, 0x30a5, 0xf031, 0x3026, 0x30a6, 0x1045,
		0x3026, 0x30a6, 0xf029, 0x3027, 0x30a7, 0x104b, 0x38a7, 0x3826, 0x1088,
	}
	rgbProg := []uint16{
		0x80a0, 0xa047, 0xa022, 0x2024, 0x20a4, 0x80a0, 0x2027, 0x6010,
		0x20a7, 0x0045, 0xc000,
	}
	relocate := func(dst []uint16, at int, src []uint16) {
		for i, w := range src {
			if w>>13 == 0 {
				w += uint16(at)
			}
			dst[at+i] = w
		}
	}
	relocate(c.pio[1].mem[:], 0, hsyncProg)
	relocate(c.pio[1].mem[:], 18, vsyncProg)
	relocate(c.pio[2].mem[:], 0, deProg)
	relocate(c.pio[2].mem[:], 17, rgbProg)
	for _, base := range []uint32{pioBase1, pioBase2} {
		c.Write32(base+0x168, 0x10) // GPIOBASE 16
	}
	smReg := func(base uint32, idx int, off, v uint32) {
		c.Write32(base+pioSMBase+uint32(idx*pioSMStride)+off, v)
	}
	// EXECCTRL: wrap bounds + SIDE_EN.
	smReg(pioBase1, 0, 0x04, 1<<30|17<<12|2<<7)
	smReg(pioBase1, 1, 0x04, 1<<30|31<<12|20<<7)
	smReg(pioBase2, 0, 0x04, 1<<30|16<<12|1<<7)
	smReg(pioBase2, 1, 0x04, 27<<12|19<<7)
	// PINCTRL.
	smReg(pioBase1, 0, 0x14, 3<<29|6<<10)
	smReg(pioBase1, 1, 0x14, 2<<29|5<<10)
	smReg(pioBase2, 0, 0x14, 2<<29|4<<10)
	smReg(pioBase2, 1, 0x14, 16<<20|8)
	// SHIFTCTRL: FJOIN_TX on the timing SMs.
	for i := range 2 {
		smReg(pioBase1, i, 0x08, pioShiftctrlReset|1<<30)
	}
	smReg(pioBase2, 0, 0x08, pioShiftctrlReset|1<<30)
	// CLKDIV: hsync at 150MHz/(16MHz*2) = 4.6875, others div 1.
	smReg(pioBase1, 0, 0x00, 4<<16|11<<8)
	// Pin routing, input enables, output enables.
	for pin := 20; pin < 40; pin++ {
		fn := pioFuncSel(2)
		if pin >= 21 && pin <= 23 {
			fn = pioFuncSel(1)
		}
		c.Write32(0x40028000+4+uint32(pin*8), uint32(fn))
		c.Write32(padsBase+4+uint32(pin*4), 1<<6)
		c.Pins.OE |= 1 << uint(pin)
	}
	ev := [][3]uint64{}
	mask := uint64(0xFFFFF) << 20
	c.Pins.AddMaskChangeListener(mask, func(pin int, level bool) {
		lv := uint64(0)
		if level {
			lv = 1
		}
		ev = append(ev, [3]uint64{c.Cycles, uint64(pin), lv})
	})
	// Initial PCs, as pio_sm_init does via SMx_INSTR jumps.
	smReg(pioBase1, 1, 0x10, 18)
	smReg(pioBase2, 1, 0x10, 17)
	c.pio[1].sm[0].pushTx(479)
	c.pio[1].sm[1].pushTx(479)
	c.pio[2].sm[0].pushTx(479)
	rgb := &c.pio[2].sm[1]
	rgb.pushTx(479)
	if useDMA {
		// Keep Run on the per-cycle/fused path so listener timestamps match
		// the reference Step loop (a bare DMA-busy chip may use advanceBurst,
		// which freezes chip.Cycles during its cycles).
		c.AddPeriodicHook(1, func() {})
		const dmaWords = 8000
		base := uint32(FlashBase + 0x1000)
		if sramSource {
			base = SRAMBase + 0x1000
		}
		for i := range dmaWords {
			v := uint16(i)
			if base >= SRAMBase {
				off := int(base-SRAMBase) + i*2
				c.SRAM[off] = byte(v)
				c.SRAM[off+1] = byte(v >> 8)
			} else {
				off := int(base-FlashBase) + i*2
				c.Flash[off] = byte(v)
				c.Flash[off+1] = byte(v >> 8)
			}
		}
		const dmaBase = 0x50000000
		c.Write32(dmaBase+0x00, base)
		c.Write32(dmaBase+0x04, uint32(pioBase2)+0x10+1*4)
		c.Write32(dmaBase+0x08, dmaWords)
		c.Write32(dmaBase+0x0C, dmaCtrlEN|17<<17|1<<2|dmaCtrlINCRRead)
	} else {
		next := uint32(0)
		c.AddPeriodicHook(1, func() {
			for rgb.txN < rgb.txCap() && (feedLimit < 0 || int(next) < feedLimit) {
				rgb.pushTx(next)
				next++
			}
		})
	}
	c.Write32(pioBase1, 0b11)
	c.Write32(pioBase2, 0b11)
	return c, &ev
}

// TestFusedScanlineEquivalence drives the synthetic lcd4 four-SM
// setup per-cycle (Step) and through fused Run and compares every
// pin event on GP20..39 (cycle, pin, level) plus final SM state.
func TestFusedScanlineEquivalence(t *testing.T) {
	got, evGot := lcd4Like(t)
	got.Run(200000)
	lines, pulses, pixels, eng, bails := got.FusedStats()
	t.Logf("fused: lines=%d pulses=%d pixels=%d engagements=%d bails=%d cycles=%d",
		lines, pulses, pixels, eng, bails, got.Cycles)
	if eng == 0 || pixels == 0 {
		t.Fatalf("fusion never engaged: lines=%d pulses=%d pixels=%d", lines, pulses, pixels)
	}
	ref, evRef := lcd4Like(t)
	for range got.Cycles {
		ref.Step()
	}
	for i := range min(len(*evRef), len(*evGot)) {
		if (*evRef)[i] != (*evGot)[i] {
			r, g := (*evRef)[i], (*evGot)[i]
			t.Fatalf("event %d diverged: ref (cycle %d pin %d level %d) got (cycle %d pin %d level %d)",
				i, r[0], r[1], r[2], g[0], g[1], g[2])
		}
	}
	if len(*evRef) != len(*evGot) {
		t.Fatalf("event counts ref=%d got=%d (ref cycles=%d got cycles=%d) first extra: %v",
			len(*evRef), len(*evGot), ref.Cycles, got.Cycles,
			(*evRef)[min(len(*evRef), len(*evGot))])
	}
	// Final SM state (clearPark syncs parked accumulators).
	pairs := [][2]*pioSM{
		{&ref.pio[1].sm[0], &got.pio[1].sm[0]},
		{&ref.pio[1].sm[1], &got.pio[1].sm[1]},
		{&ref.pio[2].sm[0], &got.pio[2].sm[0]},
		{&ref.pio[2].sm[1], &got.pio[2].sm[1]},
	}
	for _, pr := range pairs {
		a, b := pr[0], pr[1]
		a.clearPark()
		b.clearPark()
		if a.pc != b.pc || a.x != b.x || a.y != b.y || a.acc != b.acc ||
			a.osr != b.osr || a.outCount != b.outCount || a.stalled != b.stalled {
			t.Fatalf("SM diverged: ref pc=%d x=%d y=%d acc=%d osr=%#x out=%d stalled=%v | got pc=%d x=%d y=%d acc=%d osr=%#x out=%d stalled=%v",
				a.pc, a.x, a.y, a.acc, a.osr, a.outCount, a.stalled,
				b.pc, b.x, b.y, b.acc, b.osr, b.outCount, b.stalled)
		}
	}
}

func assertFusedEventsEqual(t *testing.T, ref, got *[][3]uint64) {
	t.Helper()
	for i := range min(len(*ref), len(*got)) {
		if (*ref)[i] != (*got)[i] {
			r, g := (*ref)[i], (*got)[i]
			t.Fatalf("event %d diverged: ref (cycle %d pin %d level %d) got (cycle %d pin %d level %d)",
				i, r[0], r[1], r[2], g[0], g[1], g[2])
		}
	}
	if len(*ref) != len(*got) {
		t.Fatalf("event counts ref=%d got=%d", len(*ref), len(*got))
	}
}

func assertFusedSMsEqual(t *testing.T, ref, got *Chip) {
	t.Helper()
	pairs := [][2]*pioSM{
		{&ref.pio[1].sm[0], &got.pio[1].sm[0]},
		{&ref.pio[1].sm[1], &got.pio[1].sm[1]},
		{&ref.pio[2].sm[0], &got.pio[2].sm[0]},
		{&ref.pio[2].sm[1], &got.pio[2].sm[1]},
	}
	for _, pr := range pairs {
		a, b := pr[0], pr[1]
		a.clearPark()
		b.clearPark()
		if a.pc != b.pc || a.x != b.x || a.y != b.y || a.acc != b.acc ||
			a.osr != b.osr || a.outCount != b.outCount || a.stalled != b.stalled ||
			a.stallKind != b.stallKind {
			t.Fatalf("SM diverged: ref pc=%d x=%d y=%d acc=%d osr=%#x out=%d stalled=%v kind=%d | got pc=%d x=%d y=%d acc=%d osr=%#x out=%d stalled=%v kind=%d",
				a.pc, a.x, a.y, a.acc, a.osr, a.outCount, a.stalled, a.stallKind,
				b.pc, b.x, b.y, b.acc, b.osr, b.outCount, b.stalled, b.stallKind)
		}
	}
	for i := range ref.pio {
		rp, gp := ref.pio[i], got.pio[i]
		if rp.inputSync1 != gp.inputSync1 || rp.inputSync2 != gp.inputSync2 || rp.inputLast != gp.inputLast {
			t.Fatalf("PIO%d sync diverged: ref %#x/%#x/%#x got %#x/%#x/%#x",
				i, rp.inputSync1, rp.inputSync2, rp.inputLast,
				gp.inputSync1, gp.inputSync2, gp.inputLast)
		}
		if rp.irq != gp.irq || rp.block.regs[0x30/4] != gp.block.regs[0x30/4] {
			t.Fatalf("PIO%d IRQ flags diverged: ref=%#x got=%#x", i, rp.irq, gp.irq)
		}
	}
}

// TestFusedBailOnConfigWrite: a config-register write on both chips
// mid-stream must bail fused execution at the next line boundary and
// leave the pin trace identical to the interpreter.
func TestFusedBailOnConfigWrite(t *testing.T) {
	got, evGot := lcd4Like(t)
	ref, evRef := lcd4Like(t)
	got.Run(60000)
	for ref.Cycles < got.Cycles {
		ref.Step()
	}
	for _, c := range []*Chip{got, ref} {
		c.Write32(pioBase1+pioSMBase+0x14, 3<<29|6<<10) // hsync PINCTRL rewrite
	}
	got.Run(120000)
	for ref.Cycles < got.Cycles {
		ref.Step()
	}
	if _, _, _, _, bails := got.FusedStats(); bails == 0 {
		t.Fatal("config write did not bail fused execution")
	}
	assertFusedEventsEqual(t, evRef, evGot)
	assertFusedSMsEqual(t, ref, got)
}

// TestFusedStepDisengage: a bare Step() after fused Run chunks must
// disengage cleanly and continue identically to the interpreter.
func TestFusedStepDisengage(t *testing.T) {
	got, evGot := lcd4Like(t)
	ref, evRef := lcd4Like(t)
	got.Run(160000)
	if _, _, pixels, _, _ := got.FusedStats(); pixels == 0 {
		t.Fatal("fusion never engaged")
	}
	for range 30000 {
		got.Step()
	}
	if got.FusedActive() {
		t.Fatal("Step did not disengage fused execution")
	}
	for ref.Cycles < got.Cycles {
		ref.Step()
	}
	assertFusedEventsEqual(t, evRef, evGot)
	assertFusedSMsEqual(t, ref, got)
}

// TestFusedSnapshotRestore: a snapshot taken while fused is engaged
// restores cleanly (fusion cleared) and replays identical events.
func TestFusedSnapshotRestore(t *testing.T) {
	got, ev := lcd4Like(t)
	got.Run(80000)
	snap := got.Snapshot()
	mark := len(*ev)
	cyc := got.Cycles
	got.Run(60000)
	// Compare timing pins only (GP20..23): the feed hook's word
	// counter is host state and is not rewound by Restore, so data
	// values legitimately differ between the original segment and
	// the replay. (On the real board the feed is DMA, in-chip.)
	var segA [][3]uint64
	for _, e := range (*ev)[mark:] {
		if e[1] <= 23 {
			segA = append(segA, e)
		}
	}
	endCyc := got.Cycles
	got.Restore(snap)
	if got.FusedActive() {
		t.Fatal("restore left fused execution engaged")
	}
	mark2 := len(*ev)
	for got.Cycles < endCyc {
		got.Run(endCyc - got.Cycles)
	}
	var segB [][3]uint64
	for _, e := range (*ev)[mark2:] {
		if e[1] <= 23 {
			segB = append(segB, e)
		}
	}
	if len(segA) != len(segB) {
		t.Fatalf("replay events %d vs %d (cycles %d..%d)", len(segA), len(segB), cyc, endCyc)
	}
	for i := range segA {
		if segA[i] != segB[i] {
			t.Fatalf("replay event %d diverged: %v vs %v", i, segA[i], segB[i])
		}
	}
}

// TestFusedTXEmptyEquivalence: with a finite pixel feed the TX FIFO
// empties mid-row; fused execution must bail with the rgb SM synced
// to its PULL stall and the trace must match the interpreter.
func TestFusedTXEmptyEquivalence(t *testing.T) {
	got, evGot := lcd4LikeN(t, 3000)
	ref, evRef := lcd4LikeN(t, 3000)
	got.Run(200000)
	if _, _, pixels, eng, _ := got.FusedStats(); eng == 0 || pixels == 0 || pixels > 3000 {
		t.Fatalf("unexpected fused stats pixels=%d eng=%d", pixels, eng)
	}
	for ref.Cycles < got.Cycles {
		ref.Step()
	}
	assertFusedEventsEqual(t, evRef, evGot)
	assertFusedSMsEqual(t, ref, got)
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

// A companion waiter that stays pin-stalled across an hsync wrap must not
// index the pulse schedule with a negative modulo.
func TestFusedWaiterWakeAtWrap(t *testing.T) {
	c := New()
	c.Cycles = 100
	hs := &c.pio[0].sm[0]
	hs.p = c.pio[0]
	hs.sideBase = 0
	hs.sideCount = 1
	w := &c.pio[1].sm[0]
	w.p = c.pio[1]
	w.stalled = true
	w.stallKind = pioStallWait
	w.stallFastValid = true
	w.waitInRange = true
	w.waitPol = true
	w.waitPin = 0
	f := &fusedState{
		hs: hs,
		m:  &fusedMatch{},
		sched: &hsyncSched{pulses: []fusedPulse{
			{sideV: 0}, {sideV: 1}, {sideV: 0},
		}},
		schedIdx:    0,
		pulseN:      3,
		engageCycle: 100,
		engageAcc:   0,
		divThr:      256,
	}
	// The next matching pin level is pulse 1 of the next line.
	if got := f.waiterWake(w); got != 107 {
		t.Fatalf("waiter wake = %d, want 107", got)
	}
}

// A pixel loop carrying instruction delay cycles cannot use the fixed-latency
// fused schedule; fusion must decline the template and match the interpreter.
func TestFusedRejectsPixelDelay(t *testing.T) {
	got, evGot := lcd4Like(t)
	// OUT PINS, 16 with delay 2.
	got.pio[2].mem[24] |= 2 << 8
	got.Run(50000)
	if lines, _, pixels, eng, _ := got.FusedStats(); eng != 0 || lines != 0 || pixels != 0 {
		t.Fatalf("fused engaged on delayed pixel loop: lines=%d pixels=%d eng=%d", lines, pixels, eng)
	}
	ref, evRef := lcd4Like(t)
	ref.pio[2].mem[24] |= 2 << 8
	for ref.Cycles < got.Cycles {
		ref.Step()
	}
	assertFusedEventsEqual(t, evRef, evGot)
	assertFusedSMsEqual(t, ref, got)
}

func TestFusedConfigAddressCoverage(t *testing.T) {
	cases := []struct {
		name string
		addr uint32
		want bool
	}{
		{"dma primary", 0x5000000C, true},
		{"dma set alias", 0x5000200C, true},
		{"dma clear alias", 0x5000300C, true},
		{"pio0 txf", pioBase0 + 0x10, false},
		{"pio2 alias ctrl", pioBase2 + 0x2000, true},
		{"pio2 alias txf", pioBase2 + 0x1000 + 0x10, false},
		{"pwm alias ctrl", pwmBase + 0x2000, true},
		{"io alias ctrl", 0x40028000 + 0x1000 + 4, true},
		{"pads alias", padsBase + 0x3000 + 4, true},
		{"timer0 source", 0x400B0038, true},
		{"timer1 alias source", 0x400B8000 + 0x2000 + 0x38, true},
		{"sio doorbell", SIOBase + 0x180, true},
		{"sram untouched", SRAMBase + 0x100, false},
	}
	for _, tc := range cases {
		if got := isFusedCfgAddr(tc.addr); got != tc.want {
			t.Errorf("%s (%#x): isFusedCfgAddr=%v, want %v", tc.name, tc.addr, got, tc.want)
		}
	}
}

// A delayed reset scheduled during fused streaming must be noticed on the
// event cycle, not left until a hsync line boundary or the run budget ends.
func TestFusedHonoursPendingReset(t *testing.T) {
	got, _ := lcd4Like(t)
	binary.LittleEndian.PutUint32(got.Flash[0:], SRAMBase+0x1000)
	binary.LittleEndian.PutUint32(got.Flash[4:], FlashBase+0x101)
	d := got.AddDeadline(func() { got.requestReset("review", 0) })
	d.Schedule(got.Cycles + 5000)
	got.Run(6000)
	if got.BootCount() != 1 || got.LastResetReason() != "review" {
		t.Fatalf("reset not applied: boots=%d reason=%q", got.BootCount(), got.LastResetReason())
	}
	why := got.FusedBailWhy()
	if why[bailReset] == 0 {
		t.Fatalf("fused did not bail on pending reset: %v", why)
	}
}

// Host UART input delivered during fused streaming is polled onto the UART
// state instead of staying stuck in irqPending until fusion disengages.
func TestFusedPollHostUART(t *testing.T) {
	got, _ := lcd4Like(t)
	u := got.uart[0]
	d := got.AddDeadline(func() { got.SendUART(0, []byte{'x'}) })
	d.Schedule(got.Cycles + 1000)
	got.Run(20000)
	if u.irqPending.Load() {
		t.Fatal("UART host input stayed unserviced during fused streaming")
	}
	u.rxMu.Lock()
	n := len(u.rx) + len(u.hostRx)
	u.rxMu.Unlock()
	if n != 1 {
		t.Fatalf("UART queued bytes = %d, want 1", n)
	}
	if !got.FusedActive() {
		t.Fatal("fused unexpectedly disengaged")
	}
}

// A real SRAM-backed DMA stream feeding the pixel FIFO must match the
// interpreter's pin events, SM state, and DMA address/count timing cycle for
// cycle.
func TestFusedScanlineDMAEquivalence(t *testing.T) {
	got, evGot := lcd4DMALike(t, true)
	ref, evRef := lcd4DMALike(t, true)
	got.Run(300000)
	for ref.Cycles < got.Cycles {
		ref.Step()
	}
	if _, _, pixels, eng, _ := got.FusedStats(); eng == 0 || pixels == 0 {
		t.Fatalf("fusion did not engage over DMA feed: eng=%d pixels=%d", eng, pixels)
	}
	assertFusedEventsEqual(t, evRef, evGot)
	assertFusedSMsEqual(t, ref, got)
	for ch := range ref.dma.ch {
		a, b := ref.dma.ch[ch], got.dma.ch[ch]
		if a.active != b.active || a.read != b.read || a.write != b.write || a.count != b.count {
			t.Fatalf("DMA channel %d diverged: ref active=%v read=%#x write=%#x count=%d | got active=%v read=%#x write=%#x count=%d",
				ch, a.active, a.read, a.write, a.count, b.active, b.read, b.write, b.count)
		}
	}
	if ref.dma.intr != got.dma.intr {
		t.Fatalf("DMA INTR diverged: ref=%#x got=%#x", ref.dma.intr, got.dma.intr)
	}
}

// A DMA read whose source is XIP flash must hand the cycle back to the
// interpreter instead of charging bus latency through fused state.
func TestFusedRejectsExternalDMASource(t *testing.T) {
	got, evGot := lcd4DMALike(t, false)
	ref, evRef := lcd4DMALike(t, false)
	got.Run(30000)
	for ref.Cycles < got.Cycles {
		ref.Step()
	}
	if _, _, _, eng, _ := got.FusedStats(); eng != 0 {
		t.Fatalf("fused engaged with XIP-backed DMA source: engagements=%d", eng)
	}
	assertFusedEventsEqual(t, evRef, evGot)
	assertFusedSMsEqual(t, ref, got)
}
