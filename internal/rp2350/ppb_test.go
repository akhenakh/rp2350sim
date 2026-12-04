package rp2350

import "testing"

// excHandler installs a vector table in SRAM and returns the handler address
// reserved for an exception. Handlers contain `bx lr` so a test can return
// with the EXC_RETURN value the core put in LR.
func excHandler(c *Chip, vtor uint32, exc int) uint32 {
	handler := vtor + 0x400 + uint32(exc)*4
	c.Write32(vtor+uint32(exc)*4, handler|1)
	c.Write16(handler, 0x4770) // bx lr
	return handler
}

// trapCore parks core 1 and puts core 0 in a `b .` loop at code.
func trapCore(c *Chip, vtor, code uint32) {
	c.CPU1.Parked = true
	c.Write32(SCSBase+0xD08, vtor) // core 0 VTOR
	c.Write16(code, 0xE7FE)
	c.CPU0.R[15] = code
	c.CPU0.R[13] = 0x20040000
	c.CPU0.MSP = 0x20040000
}

func stepN(c *Chip, n int) {
	for range n {
		c.Step()
	}
}

// TestSysTickCountsAndSetsCountFlag covers the 150 MHz CPU-clock source, the
// COUNTFLAG clear-on-read rule and the TICKINT exception.
func TestSysTickCountsAndSetsCountFlag(t *testing.T) {
	c := New()
	n := c.ppb[0]
	n.write(0x014, 1499) // 1500 cycles
	n.write(0x010, 7)    // ENABLE | TICKINT | CPU clock

	if got := n.read(0x018); got != 0 {
		t.Fatalf("CVR immediately after enable = %d, want 0", got)
	}
	c.Cycles++
	n.tickSysTick(c.Cycles)
	if got := n.read(0x018); got != 1499 {
		t.Fatalf("CVR after first clock edge = %d, want 1499", got)
	}
	c.Cycles += 1499
	n.tickSysTick(c.Cycles)
	if n.pendST {
		t.Fatal("SysTick fired one cycle early")
	}
	c.Cycles++
	n.tickSysTick(c.Cycles)
	if !n.pendST {
		t.Fatal("SysTick did not pend at the wrap")
	}
	if got := n.read(0x010); got&(1<<16) == 0 {
		t.Fatal("COUNTFLAG not set")
	}
	if got := n.read(0x010); got&(1<<16) != 0 {
		t.Fatal("COUNTFLAG was not cleared by the CSR read")
	}
	// The counter reloaded and counts down from RVR.
	c.Cycles += 500
	if got := n.read(0x018); got != 999 {
		t.Fatalf("CVR = %d, want 999", got)
	}

	// A CVR write resets the countdown and clears COUNTFLAG.
	n.write(0x018, 0)
	if got := n.read(0x010); got&(1<<16) != 0 {
		t.Fatal("CVR write did not clear COUNTFLAG")
	}
}

// TestSysTickReferenceClock checks the 1 MHz CLKSOURCE=0 path: one tick every
// 150 CPU cycles.
func TestSysTickReferenceClock(t *testing.T) {
	c := New()
	n := c.ppb[0]
	n.write(0x014, 99)  // 100 ticks of 1 us
	n.write(0x010, 0x3) // ENABLE | TICKINT, reference clock
	if got := n.read(0x018); got != 0 {
		t.Fatalf("reference CVR immediately after enable = %d, want 0", got)
	}

	c.Cycles += cyclesPerMicrosecond
	n.tickSysTick(c.Cycles)
	if got := n.read(0x018); got != 99 {
		t.Fatalf("reference CVR after first clock edge = %d, want 99", got)
	}
	c.Cycles += 99 * cyclesPerMicrosecond
	n.tickSysTick(c.Cycles)
	if n.pendST {
		t.Fatal("reference SysTick fired early")
	}
	c.Cycles += cyclesPerMicrosecond
	n.tickSysTick(c.Cycles)
	if !n.pendST {
		t.Fatal("reference SysTick did not fire at 100 us")
	}
}

func TestSysTickEnableEdgeAndCalibration(t *testing.T) {
	cases := []struct {
		name string
		csr  uint32
		div  uint64
	}{
		{"processor_clock", 1 | 1<<2, 1},
		{"reference_clock", 1, cyclesPerMicrosecond},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := New()
			n := c.ppb[0]
			n.write(0x014, 9)
			n.write(0x010, tc.csr)
			if got := n.read(0x018); got != 0 {
				t.Fatalf("CVR after enable = %d, want 0", got)
			}
			c.Cycles = tc.div - 1
			n.tickSysTick(c.Cycles)
			if got := n.read(0x018); got != 0 {
				t.Fatalf("CVR before first edge = %d, want 0", got)
			}
			c.Cycles = tc.div
			n.tickSysTick(c.Cycles)
			if got := n.read(0x018); got != 9 {
				t.Fatalf("CVR after first edge = %d, want 9", got)
			}
			c.Cycles = 11 * tc.div
			n.tickSysTick(c.Cycles)
			if got := n.read(0x010); got&sysTickCountFlag == 0 {
				t.Fatal("COUNTFLAG not set at first wrap")
			}
			if got := n.read(0x01C); got != 100000 {
				t.Fatalf("SYST_CALIB = %#x, want 100000", got)
			}
		})
	}
}

// TestSysTickWakesIdleSkipExactly checks that the WFI fast-forward lands on the
// SysTick wrap instead of the next microsecond boundary.
func TestSysTickWakesIdleSkipExactly(t *testing.T) {
	c := New()
	const vtor = 0x20000000
	const code = 0x20001000
	trapCore(c, vtor, code)
	excHandler(c, vtor, excSysTick)

	// 777 cycles is not a multiple of the 150-cycle microsecond grid, so an
	// unclamped skip would overshoot.
	c.ppb[0].write(0x014, 776)
	c.ppb[0].write(0x010, 0x7)

	c.Write16(code, 0xBF30) // wfi
	c.Step()                // execute WFI
	if !c.CPU0.Sleeping {
		t.Fatal("WFI did not sleep")
	}
	start := c.Cycles
	c.Run(776)
	if c.Cycles != start+776 || !c.CPU0.Sleeping {
		t.Fatalf("run to %d: Cycles=%d sleeping=%v", start+776, c.Cycles, c.CPU0.Sleeping)
	}
	// The wrap is one cycle later and 127 cycles before the next microsecond
	// boundary; only the SysTick clamp keeps the jump from overshooting it.
	if got := c.ppb[0].cyclesUntilSysTick(c.Cycles); got != 1 {
		t.Fatalf("cycles until SysTick = %d, want 1", got)
	}
	c.Run(1)
	if c.Cycles != start+777 {
		t.Fatalf("idle skip ended at %d, want %d", c.Cycles, start+777)
	}
	if c.CPU0.Sleeping {
		t.Fatal("SysTick did not wake the core")
	}
	if !c.ppb[0].pendST && c.CPU0.IPSR != excSysTick {
		t.Fatal("SysTick is neither pending nor active after the wake")
	}
	if c.CPU0.IPSR != excSysTick {
		c.Step()
	}
	if c.CPU0.IPSR != excSysTick {
		t.Fatalf("IPSR = %d, want %d", c.CPU0.IPSR, excSysTick)
	}
}

// TestHigherPriorityIRQPreemptsHandler covers nested exception delivery and the
// EXC_RETURN path back to the preempted handler, then a tail-chained PendSV.
func TestHigherPriorityIRQPreemptsHandler(t *testing.T) {
	c := New()
	const vtor = 0x20000000
	const code = 0x20001000
	trapCore(c, vtor, code)
	excHandler(c, vtor, 16)
	excHandler(c, vtor, 17)
	p14 := excHandler(c, vtor, excPendSV)

	// IRQ 1 (exception 17) outranks IRQ 0 (exception 16).
	c.Write8(SCSBase+0x400, 0x80)
	c.Write8(SCSBase+0x404, 0x40)
	c.Write32(SCSBase+0x100, 3) // enable IRQ 0 and 1
	c.NVIC.Pend(0)
	c.Step()
	if c.CPU0.IPSR != 16 {
		t.Fatalf("IPSR = %d, want 16", c.CPU0.IPSR)
	}
	if c.CPU0.R[15] != vtor+0x400+16*4 {
		t.Fatalf("PC = %#x", c.CPU0.R[15])
	}
	// The handler has not run yet; a higher-priority IRQ preempts it.
	c.NVIC.Pend(1)
	c.Step()
	if c.CPU0.IPSR != 17 {
		t.Fatalf("IPSR = %d, want preempting 17", c.CPU0.IPSR)
	}
	if c.CPU0.R[14] != 0xFFFFFFF1 {
		t.Fatalf("nested EXC_RETURN = %#x, want 0xfffffff1", c.CPU0.R[14])
	}
	// bx lr in the IRQ1 handler returns to the IRQ0 handler.
	c.Step()
	if c.CPU0.IPSR != 16 {
		t.Fatalf("IPSR after return = %d, want 16", c.CPU0.IPSR)
	}
	if c.CPU0.R[15] != vtor+0x400+16*4 {
		t.Fatalf("returned PC = %#x", c.CPU0.R[15])
	}

	// PendSV is lower priority than the active IRQ 0 and must tail-chain
	// after the handler returns, before the thread resumes.
	c.Write8(SCSBase+0xD22, 0xE0) // PendSV priority
	c.Write32(SCSBase+0xD04, 1<<28)
	c.Step() // bx lr -> returns to thread
	if c.CPU0.IPSR != 0 {
		t.Fatalf("IPSR after IRQ0 return = %d", c.CPU0.IPSR)
	}
	// PendSV was pended while IRQ0 was active; the next instruction boundary
	// takes it.
	c.Step()
	if c.CPU0.IPSR != excPendSV {
		t.Fatalf("IPSR = %d, want tail-chained PendSV %d", c.CPU0.IPSR, excPendSV)
	}
	if c.CPU0.R[15] != p14 {
		t.Fatalf("PendSV PC = %#x", c.CPU0.R[15])
	}
}

// TestBasepriMasksLowerPriorityIRQ checks BASEPRI critical sections: an IRQ at
// or below the threshold stays pending until BASEPRI is cleared.
func TestBasepriMasksLowerPriorityIRQ(t *testing.T) {
	c := New()
	const vtor = 0x20000000
	const code = 0x20001000
	trapCore(c, vtor, code)
	excHandler(c, vtor, 16)
	c.Write8(SCSBase+0x400, 0x40)
	c.Write32(SCSBase+0x100, 1)
	c.CPU0.BASEPRI = 0x20 // masks priorities >= 0x20
	c.NVIC.Pend(0)
	stepN(c, 4)
	if c.CPU0.IPSR != 0 {
		t.Fatalf("masked IRQ was taken (IPSR %d)", c.CPU0.IPSR)
	}
	c.CPU0.BASEPRI = 0
	c.Step()
	if c.CPU0.IPSR != 16 {
		t.Fatalf("IPSR = %d, want 16 after the mask was cleared", c.CPU0.IPSR)
	}
}

// TestNMIOverridesPrimask checks that NMI is not blocked by PRIMASK. It does
// not lock the core up: exception 2 has a real handler here.
func TestNMIOverridesPrimask(t *testing.T) {
	c := New()
	const vtor = 0x20000000
	const code = 0x20001000
	trapCore(c, vtor, code)
	excHandler(c, vtor, excNMI)
	c.CPU0.PRIMASK = 1
	c.Write32(SCSBase+0xD04, 1<<31) // NMIPENDSET
	c.Step()
	if c.CPU0.IPSR != excNMI {
		t.Fatalf("IPSR = %d, want NMI %d", c.CPU0.IPSR, excNMI)
	}
}

// TestSEVONPENDWakesWFE checks SCR.SEVONPEND: a newly pending, disabled IRQ
// still signals an event and wakes a WFE sleeper with PRIMASK set.
func TestSEVONPENDWakesWFE(t *testing.T) {
	c := New()
	c.Write32(SCSBase+0xD10, 1<<4) // SEVONPEND
	c.CPU0.PRIMASK = 1
	c.CPU0.Sleeping = true
	c.CPU0.SleepOnEvent = true
	c.NVIC.Pend(5) // not enabled
	if c.CPU0.Sleeping {
		t.Fatal("SEVONPEND did not wake the WFE sleeper")
	}
	if !c.CPU0.EventRegister {
		t.Fatal("SEVONPEND did not set the event register")
	}
}

// TestPerCoreSCSIsolation checks that VTOR and the NVIC/SysTick state are
// private per core.
func TestPerCoreSCSIsolation(t *testing.T) {
	c := New()
	c.core = 0
	c.Write32(SCSBase+0xD08, 0x10000000)
	c.Write32(SCSBase+0x100, 1<<3) // core 0 enables IRQ 3
	c.Write32(SCSBase+0x014, 99)
	c.Write32(SCSBase+0x010, 7)

	c.core = 1
	if got := c.Read32(SCSBase + 0xD08); got != 0 {
		t.Fatalf("core 1 VTOR = %#x, want 0", got)
	}
	if got := c.Read32(SCSBase + 0x100); got != 0 {
		t.Fatalf("core 1 ISER = %#x, want 0", got)
	}
	if got := c.Read32(SCSBase + 0x014); got != 0 {
		t.Fatalf("core 1 RVR = %#x, want 0", got)
	}
	// A shared peripheral IRQ reaches both PPBs, independent of enable state.
	c.PendIRQ(3)
	if c.ppb[0].pending[0]&(1<<3) == 0 || c.ppb[1].pending[0]&(1<<3) == 0 {
		t.Fatal("shared IRQ did not fan out to both cores")
	}
	c.core = 0
	if got := c.Read32(SCSBase + 0x100); got != 1<<3 {
		t.Fatalf("core 0 ISER = %#x", got)
	}
}

// TestAIRCRRequiresVectKey checks the VECTKEY gate and PRIGROUP storage.
func TestAIRCRRequiresVectKey(t *testing.T) {
	c := New()
	c.Write32(SCSBase+0xD0C, 0x0000_0500) // no key: ignored
	if c.NVIC.aircr != 0 {
		t.Fatalf("AIRCR write without key accepted (%#x)", c.NVIC.aircr)
	}
	c.Write32(SCSBase+0xD0C, 0x05FA_0300)
	if got := c.Read32(SCSBase + 0xD0C); got != 0xFA05_0300 {
		t.Fatalf("AIRCR = %#x, want 0xfa050300", got)
	}
	// SHPR keeps only the four implemented priority bits.
	c.Write8(SCSBase+0xD23, 0xFF)
	if got := c.NVIC.shpr[11]; got != 0xF0 {
		t.Fatalf("SysTick SHPR = %#x, want 0xf0", got)
	}
}

func TestPriorityGrouping(t *testing.T) {
	cases := []struct {
		name  string
		group uint32
		raw   int
		want  int
	}{
		{"group0_all_preemption", 0, 0xB0, 0xB0},
		{"group1_one_subpriority_bit", 1, 0xB0, 0xA0},
		{"group2_two_subpriority_bits", 2, 0xB0, 0x80},
		{"group3_three_subpriority_bits", 3, 0xB0, 0x80},
		{"group3_lower_priority", 3, 0x40, 0x00},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			n := &NVIC{aircr: tc.group << 8}
			if got := n.groupPriority(tc.raw); got != tc.want {
				t.Fatalf("groupPriority(%#x) with PRIGROUP=%d = %#x, want %#x", tc.raw, tc.group, got, tc.want)
			}
		})
	}

	c := New()
	for group := uint32(4); group <= 7; group++ {
		c.Write32(SCSBase+0xD0C, 0x05FA0000|group<<8)
		if got := c.NVIC.aircr >> 8; got != 3 {
			t.Fatalf("unsupported PRIGROUP %d stored as %d, want clamped to 3", group, got)
		}
	}
}

func TestEqualPriorityGroupDoesNotPreempt(t *testing.T) {
	c := New()
	cpu := c.CPU0
	cpu.IPSR = 16
	c.NVIC.prio[0] = 0xB0
	c.NVIC.prio[1] = 0xA0
	c.NVIC.write(0x100, 1<<1)
	c.NVIC.Pend(1)
	for _, group := range []uint32{1, 2, 3} {
		c.NVIC.aircr = group << 8
		if exc := c.NVIC.NextPending(cpu); exc != 0 {
			t.Fatalf("PRIGROUP=%d preempted equal-group IRQ with exception %d", group, exc)
		}
	}
}

func TestCoreLocalSYSRESETREQ(t *testing.T) {
	c := New()
	c.Cycles = 1234
	c.CPU0.R[0] = 0x12345678
	c.CPU0.R[13] = 0x20040000
	c.CPU0.MSP = 0x20040000
	c.CPU0.VTOR = 0x20000000
	c.NVIC.aircr = 0x100
	c.NVIC.Pend(3)
	c.CPU1.Parked = false
	c.CPU1.R[0] = 0xDEADBEEF
	c.CPU1.R[13] = 0x20050000
	c.CPU1.MSP = 0x20050000
	c.CPU1.VTOR = 0x20001000
	c.ppb[1].aircr = 0x200
	c.ppb[1].Pend(4)
	c.tmr[0].intR = 1
	c.uart[0].raw = uartRXIM
	c.Pins.Out = 1 << 25

	c.core = 1
	c.Write32(SCSBase+0xD0C, 0x05FA0004)

	if c.CPU1.R[0] != 0 || c.CPU1.R[13] != 0 || c.CPU1.MSP != 0 || c.CPU1.R[15] != 0 || c.CPU1.VTOR != 0 {
		t.Fatalf("core 1 architectural state survived reset: r0=%#x sp=%#x msp=%#x pc=%#x vtor=%#x",
			c.CPU1.R[0], c.CPU1.R[13], c.CPU1.MSP, c.CPU1.R[15], c.CPU1.VTOR)
	}
	if !c.CPU1.Parked || !c.sio.core1Parked {
		t.Fatal("reset core 1 is not parked for a new launch")
	}
	if c.ppb[1].aircr != 0 || c.ppb[1].pending != [2]uint32{} {
		t.Fatalf("core 1 private SCS survived reset: AIRCR=%#x pending=%#x", c.ppb[1].aircr, c.ppb[1].pending)
	}
	if c.CPU0.R[0] != 0x12345678 || c.CPU0.R[13] != 0x20040000 || c.CPU0.VTOR != 0x20000000 {
		t.Fatal("core-local reset changed core 0 architectural state")
	}
	if c.NVIC.aircr != 0x100 || c.NVIC.pending[0]&(1<<3) == 0 {
		t.Fatal("core-local reset changed core 0 private SCS")
	}
	if c.tmr[0].intR != 1 || c.uart[0].raw != uartRXIM || c.Pins.Out != 1<<25 {
		t.Fatal("core-local reset changed unrelated peripheral state")
	}
	if c.Cycles != 1234 {
		t.Fatalf("core-local reset rewound virtual time to %d", c.Cycles)
	}
}

// TestSIOFIFOAndDoorbellIRQs covers the per-core SIO interrupt lines.
func TestSIOFIFOAndDoorbellIRQs(t *testing.T) {
	c := New()
	c.CPU0.Parked = true
	c.CPU1.Parked = true
	c.sio.core1Parked = false // core 1 has left the bootrom wait loop

	c.core = 0
	c.Write32(SIOBase+0x54, 0xC0FFEE) // FIFO_WR: core 1 receives
	if c.ppb[0].pending[0]&(1<<sioIRQFIFO) != 0 {
		t.Fatal("FIFO IRQ pended on the sender")
	}
	if c.ppb[1].pending[0]&(1<<sioIRQFIFO) == 0 {
		t.Fatal("FIFO IRQ did not pend on the receiver")
	}
	c.core = 1
	if got := c.Read32(SIOBase + 0x58); got != 0xC0FFEE {
		t.Fatalf("FIFO_RD = %#x", got)
	}
	if c.ppb[1].pending[0]&(1<<sioIRQFIFO) != 0 {
		t.Fatal("FIFO IRQ stayed pending after the queue drained")
	}

	c.core = 0
	c.Write32(SIOBase+0x180, 1) // DOORBELL_OUT_SET -> core 1
	if c.ppb[1].pending[0]&(1<<sioIRQBell) == 0 {
		t.Fatal("doorbell did not pend on the peer")
	}
	c.Write32(SIOBase+0x184, 1) // DOORBELL_OUT_CLR
	if c.ppb[1].pending[0]&(1<<sioIRQBell) != 0 {
		t.Fatal("doorbell clear left the IRQ pending")
	}
}

func TestSIOFIFODepthAndErrorIRQs(t *testing.T) {
	c := New()
	c.CPU0.Parked = true
	c.CPU1.Parked = true
	c.sio.core1Parked = false
	c.core = 0

	for i := range 4 {
		c.Write32(SIOBase+0x54, 0x100+uint32(i))
	}
	if got := c.Read32(SIOBase + 0x50); got&3 != 0 {
		t.Fatalf("sender FIFO_ST = %#x, want RDY=0 and VLD=0", got)
	}
	c.core = 1
	if got := c.Read32(SIOBase + 0x50); got&3 != 3 {
		t.Fatalf("receiver FIFO_ST = %#x, want VLD=1 and RDY=1", got)
	}
	if c.ppb[1].pending[0]&(1<<sioIRQFIFO) == 0 {
		t.Fatal("receiver FIFO IRQ not pending")
	}

	c.core = 0
	c.Write32(SIOBase+0x54, 0x200)
	if !c.sio.fifoWOF[0] || len(c.sio.fifo[1]) != 4 {
		t.Fatalf("fifth write: WOF=%v depth=%d, want true and 4", c.sio.fifoWOF[0], len(c.sio.fifo[1]))
	}
	if c.ppb[0].pending[0]&(1<<sioIRQFIFO) == 0 {
		t.Fatal("WOF did not assert the sender FIFO IRQ")
	}
	c.Write32(SIOBase+0x50, 1<<2)
	if c.ppb[0].pending[0]&(1<<sioIRQFIFO) != 0 {
		t.Fatal("clearing WOF left the sender FIFO IRQ pending")
	}

	c.core = 1
	for i := range 4 {
		if got := c.Read32(SIOBase + 0x58); got != 0x100+uint32(i) {
			t.Fatalf("FIFO_RD[%d] = %#x", i, got)
		}
	}
	if c.ppb[1].pending[0]&(1<<sioIRQFIFO) != 0 {
		t.Fatal("draining VLD left the receiver FIFO IRQ pending")
	}
	if got := c.Read32(SIOBase + 0x58); got != 0 {
		t.Fatalf("empty FIFO_RD = %#x, want 0", got)
	}
	if !c.sio.fifoROE[1] || c.ppb[1].pending[0]&(1<<sioIRQFIFO) == 0 {
		t.Fatal("empty read did not set ROE and assert the receiver FIFO IRQ")
	}
	c.Write32(SIOBase+0x50, 1<<3)
	if c.ppb[1].pending[0]&(1<<sioIRQFIFO) != 0 {
		t.Fatal("clearing ROE left the receiver FIFO IRQ pending")
	}
}

// TestSIODoorbellStatusAndZeroWrite covers the register map: OUT_* reads the
// peer's input status, IN_* reads own, and SET with zero is a no-op.
func TestSIODoorbellStatusAndZeroWrite(t *testing.T) {
	c := New()
	c.CPU0.Parked = true
	c.CPU1.Parked = true
	c.core = 0
	c.Write32(SIOBase+0x180, 0) // no doorbell
	if c.ppb[1].pending[0]&(1<<sioIRQBell) != 0 {
		t.Fatal("zero OUT_SET pended a doorbell")
	}
	c.Write32(SIOBase+0x180, 0x2)
	if got := c.Read32(SIOBase + 0x180); got != 0x2 {
		t.Fatalf("OUT_SET status = %#x, want 2", got)
	}
	if got := c.Read32(SIOBase + 0x188); got != 0 {
		t.Fatalf("own IN_SET status = %#x, want 0", got)
	}
	c.core = 1
	if got := c.Read32(SIOBase + 0x188); got != 0x2 {
		t.Fatalf("peer IN_SET status = %#x, want 2", got)
	}
	if got := c.Read32(SIOBase + 0x180); got != 0 {
		t.Fatalf("peer OUT_SET status = %#x, want 0", got)
	}
	c.Write32(SIOBase+0x18C, 0x2) // acknowledge own
	if got := c.Read32(SIOBase + 0x188); got != 0 {
		t.Fatalf("IN_SET after clear = %#x", got)
	}
	if c.ppb[1].pending[0]&(1<<sioIRQBell) != 0 {
		t.Fatal("doorbell IRQ stayed pending after IN_CLR")
	}
}

// TestCore1LaunchInitialisesMSP checks the launch sequence primes MSP as well
// as R13, so an immediate MRS MSP or a pre-first-step exception sees the new
// stack.
func TestCore1LaunchInitialisesMSP(t *testing.T) {
	c := New()
	c.CPU0.Parked = true
	c.CPU1.Parked = true
	c.core = 0
	words := []uint32{0, 0, 1, 0x20000000, 0x20008000, 0x20000101}
	for _, w := range words {
		c.Write32(SIOBase+0x54, w)
	}
	if c.CPU1.Parked {
		t.Fatal("core 1 is still parked")
	}
	if c.CPU1.MSP != 0x20008000 || c.CPU1.R[13] != 0x20008000 {
		t.Fatalf("MSP=%#x R13=%#x, want 0x20008000", c.CPU1.MSP, c.CPU1.R[13])
	}
}

func TestICSRPENDNMICLR(t *testing.T) {
	c := New()
	c.Write32(SCSBase+0xD04, 1<<31)
	if got := c.Read32(SCSBase + 0xD04); got&(1<<31) == 0 {
		t.Fatal("NMIPENDSET did not set PENDNMISET")
	}
	c.Write32(SCSBase+0xD04, 1<<30)
	if got := c.Read32(SCSBase + 0xD04); got&(1<<31) != 0 {
		t.Fatal("PENDNMICLR did not clear the pending NMI")
	}
	if c.NVIC.pendNMI || c.CPU0.IRQPending {
		t.Fatal("PENDNMICLR left NMI controller state active")
	}
}

func TestMPURegisterLayout(t *testing.T) {
	c := New()
	c.Write32(SCSBase+0xD88, 0x00F0FFFF)
	if got := c.Read32(SCSBase + 0xD88); got != 0x00F0FFFF {
		t.Fatalf("CPACR = %#x, want all documented fields", got)
	}
	c.Write32(SCSBase+0xD94, 0xFFFFFFFF)
	if got := c.Read32(SCSBase + 0xD94); got != 7 {
		t.Fatalf("MPU_CTRL = %#x, want 7", got)
	}
	c.Write32(SCSBase+0xD98, 0xFF)
	if got := c.Read32(SCSBase + 0xD98); got != 7 {
		t.Fatalf("MPU_RNR = %#x, want 7", got)
	}
	c.Write32(SCSBase+0xD9C, 0x12345678)
	c.Write32(SCSBase+0xDA0, 0xFFFFFFEF)
	if got := c.Read32(SCSBase + 0xD9C); got != 0x12345678 {
		t.Fatalf("MPU_RBAR = %#x", got)
	}
	if got := c.Read32(SCSBase + 0xDA0); got != 0xFFFFFFEF {
		t.Fatalf("MPU_RLAR = %#x", got)
	}

	aliases := []struct {
		off   uint32
		value uint32
	}{
		{0xDA4, 0x20000021}, // RBAR_A1, region 0
		{0xDA8, 0x200001E1}, // RLAR_A1, region 0
		{0xDAC, 0x20000241}, // RBAR_A2, region 1
		{0xDB0, 0x20000301}, // RLAR_A2, region 1
		{0xDB4, 0x20000461}, // RBAR_A3, region 2
		{0xDB8, 0x20000581}, // RLAR_A3, region 2
	}
	for _, a := range aliases {
		c.Write32(SCSBase+a.off, a.value)
		if got := c.Read32(SCSBase + a.off); got != a.value {
			t.Fatalf("MPU alias %#x = %#x, want %#x", a.off, got, a.value)
		}
	}
	c.Write32(SCSBase+0xDC0, 0x44332211)
	c.Write32(SCSBase+0xDC4, 0x88776655)
	if got := c.Read32(SCSBase + 0xDC0); got != 0x44332211 {
		t.Fatalf("MPU_MAIR0 = %#x", got)
	}
	if got := c.Read32(SCSBase + 0xDC4); got != 0x88776655 {
		t.Fatalf("MPU_MAIR1 = %#x", got)
	}
}

func TestSAURegisterLayout(t *testing.T) {
	c := New()
	if got := c.Read32(SCSBase + 0xDD4); got != 8 {
		t.Fatalf("SAU_TYPE = %#x, want 8 regions", got)
	}
	c.Write32(SCSBase+0xDD0, 0xFFFFFFFF)
	if got := c.Read32(SCSBase + 0xDD0); got != 3 {
		t.Fatalf("SAU_CTRL = %#x, want 3", got)
	}
	c.Write32(SCSBase+0xDD8, 0x1FF)
	if got := c.Read32(SCSBase + 0xDD8); got != 0xFF {
		t.Fatalf("SAU_RNR = %#x, want 0xff", got)
	}
	c.Write32(SCSBase+0xDDC, 0x12345678)
	c.Write32(SCSBase+0xDE0, 0xFFFFFFFF)
	if got := c.Read32(SCSBase + 0xDDC); got != 0x12345660 {
		t.Fatalf("SAU_RBAR = %#x, want aligned base", got)
	}
	if got := c.Read32(SCSBase + 0xDE0); got != 0xFFFFFFE3 {
		t.Fatalf("SAU_RLAR = %#x, want documented fields", got)
	}
}

func TestSHCSRActiveStates(t *testing.T) {
	c := New()
	cases := []struct {
		exc  uint32
		bit  uint32
		name string
	}{
		{excNMI, 5, "NMIACT"},
		{excHardFault, 2, "HARDFAULTACT"},
		{excMemManage, 0, "MEMFAULTACT"},
		{excBusFault, 1, "BUSFAULTACT"},
		{excUsageFault, 3, "USGFAULTACT"},
		{excSVCall, 7, "SVCALLACT"},
		{excPendSV, 10, "PENDSVACT"},
		{excSysTick, 11, "SYSTICKACT"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c.NVIC.activeSys = 0
			c.NVIC.ExceptionEntered(tc.exc)
			if got := c.Read32(SCSBase + 0xD24); got&(1<<tc.bit) == 0 {
				t.Fatalf("SHCSR = %#x, want %s", got, tc.name)
			}
		})
	}
}

func TestSleepOnExit(t *testing.T) {
	c := New()
	const (
		vtor = 0x20000000
		code = 0x20001000
		psp  = 0x20006020
	)
	trapCore(c, vtor, code)
	excHandler(c, vtor, excSVCall)
	c.CPU0.CONTROL = 2
	c.CPU0.PSP = psp
	c.CPU0.R[13] = psp
	c.Write16(code, 0xDF00) // svc #0
	c.Write32(SCSBase+0xD10, 1<<1)

	c.Step()
	if c.CPU0.IPSR != excSVCall {
		t.Fatalf("SVC did not enter handler mode: IPSR=%d", c.CPU0.IPSR)
	}
	c.Step() // bx lr
	if c.CPU0.IPSR != 0 || !c.CPU0.Sleeping || c.CPU0.SleepOnEvent {
		t.Fatalf("return-to-thread: IPSR=%d sleeping=%v eventSleep=%v", c.CPU0.IPSR, c.CPU0.Sleeping, c.CPU0.SleepOnEvent)
	}
	c.Write32(SCSBase+0x100, 1) // enable IRQ 0
	c.NVIC.Pend(0)
	if c.CPU0.Sleeping {
		t.Fatal("SLEEPONEXIT sleeper did not wake on an interrupt")
	}
}

// TestFPCCRResetAndFPCARWindow checks the PPB view of the per-core FP context
// registers.
func TestFPCCRResetAndFPCARWindow(t *testing.T) {
	c := New()
	c.core = 0
	if got := c.Read32(SCSBase + 0xF34); got != 0xC0000000 {
		t.Fatalf("FPCCR reset = %#x, want 0xc0000000", got)
	}
	c.Write32(SCSBase+0xF38, 0x20001003) // FPCAR is 8-byte aligned
	if got := c.Read32(SCSBase + 0xF38); got != 0x20001000 {
		t.Fatalf("FPCAR = %#x, want 0x20001000", got)
	}
	if c.CPU0.FPCAR != 0x20001000 {
		t.Fatalf("CPU FPCAR = %#x", c.CPU0.FPCAR)
	}
}

// TestSysTickRVRZeroStops covers the ARMv8-M rule that RVR==0 raises
// COUNTFLAG once and stops, rather than wrapping forever.
func TestSysTickRVRZeroStops(t *testing.T) {
	c := New()
	n := c.ppb[0]
	n.write(0x014, 0)
	n.write(0x010, 7) // ENABLE | TICKINT | CPU clock
	c.Cycles = 1
	n.tickSysTick(c.Cycles)
	if got := n.read(0x010); got&sysTickCountFlag == 0 {
		t.Fatal("RVR=0 did not set COUNTFLAG")
	}
	if !n.pendST {
		t.Fatal("RVR=0 did not pend SysTick")
	}
	n.pendST = false
	c.Cycles = 10
	n.tickSysTick(c.Cycles)
	if n.pendST {
		t.Fatal("RVR=0 timer kept wrapping after it stopped")
	}
	if got := n.read(0x010); got&sysTickCountFlag != 0 {
		t.Fatal("RVR=0 timer set COUNTFLAG after it stopped")
	}

	// A CVR write with RVR=0 also stops and leaves CVR at zero.
	n.write(0x018, 0)
	if got := n.read(0x018); got != 0 {
		t.Fatalf("CVR after write with RVR=0 = %d", got)
	}
}

// TestSysTickCVRReadback checks that CVR reads zero until the next clock edge
// reloads RVR.
func TestSysTickCVRReadback(t *testing.T) {
	c := New()
	n := c.ppb[0]
	n.write(0x014, 99)
	n.write(0x010, 7)
	n.write(0x018, 0)
	if got := n.read(0x018); got != 0 {
		t.Fatalf("CVR immediately after write = %d, want 0", got)
	}
	c.Cycles++
	if got := n.read(0x018); got != 99 {
		t.Fatalf("CVR after one tick = %d, want 99", got)
	}
}

// TestSysTickCSRWriteCatchesStall checks that a CSR write after a PSRAM-style
// mid-instruction stall observes a wrap crossed before the write.
func TestSysTickCSRWriteCatchesStall(t *testing.T) {
	c := New()
	n := c.ppb[0]
	n.write(0x014, 99)
	n.write(0x010, 7)
	c.Cycles = 101 // the first wrap after the enable-edge reload
	n.write(0x010, 7)
	if got := n.read(0x010); got&sysTickCountFlag == 0 {
		t.Fatal("CSR rewrite dropped the stalled wrap")
	}
	if !n.pendST {
		t.Fatal("stalled wrap did not pend SysTick")
	}
}

// TestNVICImplements52IRQs checks that writes to the unimplemented NVIC bits
// (52..63) and priority bytes are ignored, like the RP2350.
func TestNVICImplements52IRQs(t *testing.T) {
	c := New()
	c.NVIC.write(0x104, 1<<20) // ISER word 1, IRQ 52: not implemented
	if c.NVIC.enabled[1] != 0 {
		t.Fatalf("ISER1 enabled unimplemented IRQs: %#x", c.NVIC.enabled[1])
	}
	c.NVIC.write(0x104, 1<<19) // IRQ 51: implemented
	if c.NVIC.enabled[1] != 1<<19 {
		t.Fatalf("IRQ 51 not enabled: %#x", c.NVIC.enabled[1])
	}
	c.NVIC.write(0x204, 1<<20) // ISPR IRQ52
	if c.NVIC.pending[1] != 0 {
		t.Fatalf("ISPR pending unimplemented IRQ: %#x", c.NVIC.pending[1])
	}
	c.NVIC.Pend(60)
	if c.NVIC.pending[1] != 0 {
		t.Fatalf("Pend(60) accepted: %#x", c.NVIC.pending[1])
	}
	c.NVIC.write(0x4D0, 0x80) // IPR for IRQ 52
	if c.NVIC.prio[52] != 0 {
		t.Fatalf("IPR for unimplemented IRQ = %#x", c.NVIC.prio[52])
	}
}

// TestSysTickNarrowCSRWriteKeepsCountFlag checks the byte/halfword
// read-modify-write path does not clear COUNTFLAG through a helper read.
func TestSysTickNarrowCSRWriteKeepsCountFlag(t *testing.T) {
	c := New()
	n := c.ppb[0]
	n.write(0x014, 9)
	n.write(0x010, 7)
	c.Cycles = 11 // first wrap after the enable-edge reload
	n.tickSysTick(c.Cycles)
	c.Write8(SCSBase+0x010, 7) // byte RMW of SYST_CSR
	if got := c.Read32(SCSBase + 0x010); got&sysTickCountFlag == 0 {
		t.Fatal("narrow SYST_CSR write cleared COUNTFLAG")
	}
}
