package rp2350

import "math/bits"

// Fused scanline execution (spike branch, killable via
// Chip.DisableSMFusion / RP2350SIM_NO_FUSE / -no-sm-fusion).
//
// When the chip matches the lcd4 streaming template — a counted-loop
// side-set hsync SM, a pull/wait/out/wait/jmp pixel SM fed (optionally)
// by one DMA channel, and WAIT-loop companions (rgb_de, vsync) — Run
// advances whole hsync pulses analytically instead of ticking every SM
// on every system cycle:
//
//   - hsync side-set edges are written at their Bresenham pulse cycles
//     (pulseCycle over the captured divider accumulator) and its IRQ
//     flag is set at the scheduled pulse, exactly as the interpreter
//     would at those cycles.
//   - Companion WAIT SMs are ticked by the interpreter itself, but
//     only at the cycles their condition can change: pin waits at
//     pulse+2 (the synchronizer latency), IRQ waits at the flag pulse,
//     and one tick at completion+1 for the following instruction.
//     Their synchronizers are rebuilt from the raw-level observation
//     log (reconstructSync) at that cycle.
//   - The pixel SM executes its semantic step (popTx, shift-out, pin
//     write) at fall+3 — the cycle its OUT would execute after the
//     PCLK-fall WAIT completes at fall+2 — with analytic DMA refill
//     batched at the pull.
//   - Between events only the clock moves: microsecond boundaries,
//     SysTick, PWM pulses, deadlines and periodic hooks are serviced
//     at the first event at or after their cycle.
//
// SM architectural fields (pc/x/osr/outCount/sticky-free state) are
// synced at every pulse/pixel boundary and on exit, so snapshots,
// the debugger and a later interpreter takeover see consistent
// state. Any config write (cfgGen), CPU wake, NVIC pend, ADC/USB/
// HSTX/SHA activity or unexpected stall disengages at the next line
// boundary; the interpreter then resumes from the synced state.

// fusedMatch is the cached template identification for one cfgGen.
type fusedMatch struct {
	hsBlock int
	hsIdx   int
	sched   *hsyncSched // template schedule (for the PCLK bit and y key)
	schedY  uint32
	pclkBit int // side-set bit that toggles on every hsync pulse

	rgbBlock   int
	rgbIdx     int
	rgbOutBase int
	rgbBottom  uint8
	rgbWait0DE uint8
	rgbWait1DE uint8
	rgbPullPC  uint8
	rgbWait0PC uint8
	rgbWait1PC uint8
	rgbJmpPC   uint8
	rgbIRQPC   uint8
	rgbIRQFlag int
	deGpio     int
	pclkGpio   int

	waiters  []*pioSM // companion WAIT SMs, in (block, idx) order
	deWaiter *pioSM

	dmaCh int // bound DMA channel, or -1

	pulseIndex map[uint64]int // (pcBefore,xBefore) -> schedule idx+1; -1 = ambiguous

	hsPinsMask uint64 // absolute GPIO masks
	dataMask   uint64
	fusedMask  uint64 // every pin fused writes may change
	waitedMask uint64 // pins WAITs read (padIE must be set)
	cfgGen     uint64
}

// fusedState is one engaged fused run. Crossing Run chunks keeps it.
type fusedState struct {
	m *fusedMatch

	hs  *pioSM
	rgb *pioSM

	sched       *hsyncSched
	schedIdx    int    // next pulse to execute
	pulseN      uint64 // pulses executed since engage
	engageCycle uint64
	engageAcc   uint64
	divThr      uint64
	nextPulse   uint64
	prevSideV   uint32

	raw uint64 // fused mirror of pioInputLevels

	waiterAt []uint64 // next tick cycle per match.waiters entry

	// rgb mirror
	rowActive   bool
	freshRow    bool // no pixel output yet this row (pull latency applies)
	pixelsLeft  int  // pixels not yet output in the current row
	prevDE      uint32
	deRiseCycle uint64
	lastFall    uint64
	lastRise    uint64
	lastOut     uint64
	pixelAt     uint64 // scheduled OUT cycle, ^0 = none
	pullAt      uint64 // scheduled PULL cycle, ^0 = none
	pulled      bool   // PULL executed for the next pixel (OSR loaded)
	rowIRQAt    uint64 // scheduled trailing pixel-loop IRQ cycle
	lastRowIRQ  uint64 // cycle the trailing IRQ executed
	rowIRQDone  bool   // trailing IRQ emitted for the current row

	cfgGen      uint64
	pwmNext     uint64 // cached absolute next PWM pulse cycle
	bail        bool   // finish the line, then disengage
	bailWhy     int    // reason for bail (see bail* consts), -1 unset
	txEmpty     bool   // a pixel pull found the TX FIFO empty
	justWrapped bool

	// Host-facing polling on the interpreter's 8-cycle usbPoll grid.
	pollFirst   uint64 // cycle of the first poll slot after engagement
	usbTracked  bool   // USB was active/running at engagement
	usbTick0    int    // usb.pollTick at engagement
	usbNextPoll uint64 // next cycle usb.pollEndpoints is due

	dmaAt uint64 // next cycle the bound DMA channel should be ticked
}

const fusedNever = ^uint64(0)

// Bail reasons, indexed into Chip.fusedBailWhy.
const (
	bailCfg = iota
	bailCPUWake
	bailTXEmpty
	bailWake // unsupported waiter wake (foreign pin, delay, stall kind)
	bailReset
	bailSync // raw-level log unavailable at a waiter tick
	bailGate // ADC/SHA/USB/HSTX/paused gate
	bailDMA
	bailStep // disengaged via Step/StepDebug/snapshot (host action)
	bailN
)

// noteCfgWrite bumps the config generation for writes that could
// change a fused template match or that must force a bail. PIO FIFO
// register writes (TXF/RXF) are excluded: DMA refill and firmware
// FIFO pushes are part of normal streaming.
func (c *Chip) trackingFusedCfg() bool {
	return c.fused != nil || (c.fusedMatchCache != nil && c.fusedMatchCache.m != nil)
}

func (c *Chip) noteCfgWrite(addr uint32) {
	if isFusedCfgAddr(addr) {
		c.cfgGen++
	}
}

// fusedBlockOffset maps a 4 KB register block and its +0x1000/+0x2000/
// +0x3000 atomic aliases back to the primary register offset.
func fusedBlockOffset(addr, base uint32) (uint32, bool) {
	if addr < base || addr >= base+0x4000 {
		return 0, false
	}
	return (addr - base) & 0xFFF, true
}

func isFusedCfgAddr(addr uint32) bool {
	if _, ok := fusedBlockOffset(addr, 0x50000000); ok { // DMA
		return true
	}
	if _, ok := fusedBlockOffset(addr, pwmBase); ok { // PWM
		return true
	}
	if _, ok := fusedBlockOffset(addr, 0x40028000); ok { // IO_BANK0
		return true
	}
	if _, ok := fusedBlockOffset(addr, padsBase); ok { // PADS_BANK0
		return true
	}
	if _, ok := fusedBlockOffset(addr, 0x400B0000); ok { // TIMER0
		return true
	}
	if _, ok := fusedBlockOffset(addr, 0x400B8000); ok { // TIMER1
		return true
	}
	if addr >= SIOBase && addr < SIOBase+0x8000 { // SIO
		return true
	}
	for _, base := range pioBases {
		if off, ok := fusedBlockOffset(addr, uint32(base)); ok {
			if off >= 0x10 && off < 0x30 {
				return false // TXF/RXF, including atomic alias flushes
			}
			return true
		}
	}
	return false
}

// FusedStats reports whole-run fused counters (lines completed, hsync
// pulses executed, pixels output, engagements, disengagements).
func (c *Chip) FusedStats() (lines, pulses, pixels, engagements, bails uint64) {
	return c.fusedLines, c.fusedPulses, c.fusedPixels, c.fusedEngage, c.fusedBails
}

// FusedActive reports whether fused scanline execution is engaged.
func (c *Chip) FusedActive() bool { return c.fused != nil }

// disengageFused drops fused execution. Architectural fields were
// synced when the last fused line segment returned.
func (c *Chip) disengageFused() {
	if c.fused != nil {
		why := c.fused.bailWhy
		if why < 0 && c.fused.txEmpty {
			why = bailTXEmpty
		}
		if why < 0 {
			why = bailStep
		}
		c.fusedBailWhy[why]++
		c.fused = nil
		c.fusedBails++
	}
}

// FusedBailWhy returns the per-reason disengage counts (index by the
// bail* constants, unexported order documented in fused.go).
func (c *Chip) FusedBailWhy() [bailN]uint64 { return c.fusedBailWhy }

// FusedBlockWhy returns tryEngageFused gate-failure counts by gate:
// 0 cheap gates, 1 no match, 2 hs.y, 3 hs state, 4 rgb alignment,
// 5 hs pulse match, 6 waiter delay, 7 foreign pin.
func (c *Chip) FusedBlockWhy() [8]uint64 { return c.fusedBlockWhy }

type fusedMatchCache struct {
	m      *fusedMatch
	cfgGen uint64
	nilAt  uint64 // cycle a nil match was cached (retry window)
}

func (c *Chip) fusedMatchFor() *fusedMatch {
	if c.fusedMatchCache != nil && c.fusedMatchCache.cfgGen == c.cfgGen {
		if c.fusedMatchCache.m != nil || c.Cycles < c.fusedMatchCache.nilAt+4096 {
			return c.fusedMatchCache.m
		}
	}
	m := c.detectFusedMatch()
	// A nil result can predate firmware init (e.g. hsync Y not yet
	// loaded); retry it on a coarse cycle window instead of pinning
	// it to cfgGen. Non-nil matches are exact per cfgGen.
	c.fusedMatchCache = &fusedMatchCache{m: m, cfgGen: c.cfgGen, nilAt: c.Cycles}
	return m
}

// pulseCycleAt returns the absolute cycle of the n-th pulse (0-based)
// since engagement, from the divider accumulator captured then.
func (f *fusedState) pulseCycleAt(n uint64) uint64 {
	need := (n+1)*f.divThr - f.engageAcc
	return f.engageCycle + (need+255)/256
}

func wrapBottomTop(s *pioSM) (int, int) {
	return int((s.execctrl >> 7) & 0x1F), int((s.execctrl >> 12) & 0x1F)
}

// isFusedWaiter reports the companion-SM template: a divider-1,
// side-set WAIT/JMP/SET/MOV loop with zero instruction delay, no
// sticky/autopull — ticking it sparsely at wake cycles is exact.
func isFusedWaiter(s *pioSM) bool {
	bottom, top := wrapBottomTop(s)
	if bottom > top || top >= 32 || s.sideCount == 0 || s.divThr != 256 ||
		s.sticky() || s.autopull() {
		return false
	}
	for pc := bottom; pc <= top; pc++ {
		w := s.p.mem[pc]
		if s.instructionDelay(w) != 0 {
			return false
		}
		switch w >> 13 {
		case 0: // JMP (not pin/pull-threshold conditions)
			if cond := int(w>>5) & 7; cond > 5 {
				return false
			}
		case 1: // WAIT (GPIO/PIN/IRQ; not JMPPIN)
			if src := int(w>>5) & 3; src == 3 {
				return false
			}
		case 5: // MOV
		case 6: // IRQ nowait self-set only (e.g. vsync frame marker)
			idx := int(w & 0x1F)
			if int(w>>5)&7 != 0 || (idx>>3)&3 != 0 {
				return false
			}
		case 7: // SET X/Y only
			if dest := int(w>>5) & 7; dest != 1 && dest != 2 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// matchPixelSM reports the rgb template at the SM's wrap bottom and
// records the loop positions. It returns the DE and PCLK window pin
// offsets. The loop must be exactly: mov x,y; wait0 DE; wait1 DE;
// pull block; wait0 PCLK; out pins,16; wait1 PCLK; jmp x-- pull;
// irq set nowait — with the irq at wrap top.
func (m *fusedMatch) matchPixelSM(s *pioSM) bool {
	bottom, top := wrapBottomTop(s)
	if bottom > top || top >= 32 || s.sideCount != 0 || s.divThr != 256 ||
		s.sticky() || s.autopull() {
		return false
	}
	if top-bottom != 8 {
		return false
	}
	at := func(i int) uint16 { return s.p.mem[bottom+i] }
	// The fused pixel schedule hard-codes each instruction's cycle latency;
	// a nonzero delay field would shift the whole loop relative to the
	// interpreter.
	for i := range 9 {
		if s.instructionDelay(at(i)) != 0 {
			return false
		}
	}
	mov := at(0)
	if mov>>13 != 5 || int(mov>>5)&7 != 1 || int(mov>>3)&3 != 0 || int(mov&7) != 2 {
		return false
	}
	waitPin := func(i int, pol bool) (int, bool) {
		w := at(i)
		// pioasm "wait pin" is source 1 (PIN, IN_BASE-relative).
		if w>>13 != 1 || int(w>>5)&3 != 1 || (w&(1<<7) != 0) != pol {
			return 0, false
		}
		idx := int(w & 0x1F)
		if idx >= s.inCountPins() {
			return 0, false
		}
		// PIN waits wrap modulo 32 through the block's GPIO window.
		return s.p.pinAt(int((s.pinctrl>>15)&0x1F) + idx), true
	}
	de0, ok1 := waitPin(1, false)
	de1, ok2 := waitPin(2, true)
	if !ok1 || !ok2 || de0 != de1 {
		return false
	}
	pull := at(3)
	if pull>>13 != 4 || pull&(1<<7) == 0 || pull&(1<<5) == 0 || pull&(1<<6) != 0 {
		return false
	}
	pc0, ok3 := waitPin(4, false)
	pc1, ok4 := waitPin(6, true)
	if !ok3 || !ok4 || pc0 != pc1 {
		return false
	}
	out := at(5)
	if out>>13 != 3 || int(out>>5)&7 != 0 || int(out&0x1F) != 16 {
		return false
	}
	jmp := at(7)
	if jmp>>13 != 0 || int(jmp>>5)&7 != 2 || int(jmp&0x1F) != bottom+3 {
		return false
	}
	irq := at(8)
	if irq>>13 != 6 || int(irq>>5)&7 != 0 || int(irq>>3)&3 != 0 {
		return false
	}
	m.rgbIRQFlag = int(irq & 7)
	if s.outCountPins() != 16 {
		return false
	}
	m.rgbWait0DE = uint8(bottom + 1)
	m.rgbWait1DE = uint8(bottom + 2)
	m.rgbPullPC = uint8(bottom + 3)
	m.rgbBottom = uint8(bottom)
	m.rgbWait0PC = uint8(bottom + 4)
	m.rgbWait1PC = uint8(bottom + 6)
	m.rgbJmpPC = uint8(bottom + 7)
	m.rgbIRQPC = uint8(bottom + 8)
	m.rgbOutBase = int(s.pinctrl & 0x1F)
	m.deGpio = de0
	m.pclkGpio = pc0
	return true
}

// detectFusedMatch identifies the streaming template, or nil. It runs
// only behind the cheap engagement gates and is cached per cfgGen.
func (c *Chip) detectFusedMatch() *fusedMatch {
	m := &fusedMatch{dmaCh: -1}
	var hs *pioSM
	for bi, p := range c.pio {
		if p == nil {
			continue
		}
		for i := range p.sm {
			s := &p.sm[i]
			if !s.enabled || s.divThr == 0 {
				continue
			}
			sched := s.hsyncSchedule()
			if sched == nil || s.y == 0 {
				continue
			}
			if hs != nil {
				return nil
			}
			hs = s
			m.hsBlock, m.hsIdx, m.sched, m.schedY = bi, i, sched, s.y
		}
	}
	if hs == nil {
		return nil
	}
	m.pulseIndex = make(map[uint64]int, len(m.sched.pulses))
	for i, pu := range m.sched.pulses {
		key := uint64(pu.pcBefore)<<32 | uint64(pu.xBefore)
		if _, dup := m.pulseIndex[key]; dup {
			m.pulseIndex[key] = -1
		} else {
			m.pulseIndex[key] = i + 1
		}
	}
	// Pixel SM. (The PCLK side bit is derived from its wait pin
	// below; it does not toggle on segment-boundary pulses.)
	var rgb *pioSM
	for bi, p := range c.pio {
		if p == nil || p.inputBypass != 0 {
			continue
		}
		for i := range p.sm {
			s := &p.sm[i]
			if !s.enabled || s == hs {
				continue
			}
			if m.matchPixelSM(s) {
				if rgb != nil {
					return nil
				}
				rgb = s
				m.rgbBlock, m.rgbIdx = bi, i
			}
		}
	}
	if rgb == nil {
		return nil
	}
	// The rgb PCLK wait pin must be one of the hsync side pins; that
	// pin's side bit is the PCLK bit. PIO pin mappings wrap modulo 32.
	m.pclkBit = -1
	for b := range hs.sideCount {
		if hs.p.pinAt(hs.sideBase+b) == m.pclkGpio {
			m.pclkBit = b
			break
		}
	}
	if m.pclkBit < 0 {
		return nil
	}
	// Every other enabled SM must be a waiter; find the DE driver.
	for _, p := range c.pio {
		if p == nil {
			continue
		}
		for i := range p.sm {
			s := &p.sm[i]
			if !s.enabled || s == hs || s == rgb {
				continue
			}
			if p.inputBypass != 0 || !isFusedWaiter(s) {
				return nil
			}
			m.waiters = append(m.waiters, s)
			base := s.p.gpioBaseVal + s.sideBase
			for b := range s.sideCount {
				if base+b == m.deGpio {
					if m.deWaiter != nil {
						return nil
					}
					m.deWaiter = s
				}
			}
		}
	}
	if m.deWaiter == nil || len(m.waiters) == 0 {
		return nil
	}
	// Fused events are processed in a fixed order: hsync pulse, companion
	// waiters, then the pixel SM. The interpreter ticks PIO blocks and state
	// machines in ascending (block, SM) order, so only a template whose SMs
	// sit in the same order can share pins or IRQ flags cycle-exactly.
	hsOrd := hs.p.id*4 + hs.idx
	rgbOrd := rgb.p.id*4 + rgb.idx
	if rgbOrd <= hsOrd {
		return nil
	}
	for _, w := range m.waiters {
		wo := w.p.id*4 + w.idx
		if wo <= hsOrd || wo >= rgbOrd {
			return nil
		}
	}
	// No forced instructions anywhere.
	for _, p := range c.pio {
		if p != nil && p.forced != 0 {
			return nil
		}
	}
	// Static gates: sys-clock timers, ADC, HSTX, SHA, USB.
	for _, t := range c.tmr {
		if t.source&1 != 0 {
			return nil
		}
	}
	if c.adc != nil && (c.adc.inProgress || c.adc.block.regs[0]&adcCSStartMany != 0) {
		return nil
	}
	if c.hstx != nil && c.hstx.active() {
		return nil
	}
	if c.sha != nil && c.sha.pending {
		return nil
	}
	if c.usb != nil && !c.usb.idleForSkip() {
		return nil
	}
	// PWM: enabled slices must be mode 0 (event-steppable).
	if c.pwm != nil {
		for msk := c.pwm.enabled; msk != 0; msk &^= msk & -msk {
			slice := bits.TrailingZeros16(msk)
			if csr := c.pwm.block.regs[slice*pwmStride/4]; (csr>>4)&3 != 0 {
				return nil
			}
		}
	}
	// Pin masks and pad conditions. Every range maps modulo 32 through
	// the block's GPIO window, and writers must be disjoint so fused's
	// fixed SM order cannot change the hardware's highest-SM priority.
	pins := c.Pins
	for b := range hs.sideCount {
		bit := uint64(1) << uint(hs.p.pinAt(hs.sideBase+b))
		m.hsPinsMask |= bit
		m.waitedMask |= bit
		m.fusedMask |= bit
	}
	dataWriter := uint64(0)
	for b := range 16 {
		bit := uint64(1) << uint(rgb.p.pinAt(m.rgbOutBase+b))
		m.dataMask |= bit
		dataWriter |= bit
		m.fusedMask |= bit
	}
	if dataWriter&m.hsPinsMask != 0 {
		return nil
	}
	for _, w := range m.waiters {
		wm := uint64(0)
		for b := range w.sideCount {
			bit := uint64(1) << uint(w.p.pinAt(w.sideBase+b))
			wm |= bit
			m.waitedMask |= bit
		}
		if wm&(m.fusedMask|dataWriter) != 0 {
			return nil
		}
		m.fusedMask |= wm
	}
	m.waitedMask |= 1 << uint(m.deGpio)
	if pins.padISO&m.fusedMask != 0 || pins.padOD&m.fusedMask != 0 ||
		pins.OE&m.fusedMask != m.fusedMask || pins.padIE&m.waitedMask != m.waitedMask ||
		pins.pwmPins&m.fusedMask != 0 {
		return nil
	}
	// DMA: at most one active channel, bound to the rgb TX FIFO with a
	// fixed write address (the streaming shape). None is allowed
	// (hook-fed synthetic setups); a mismatched one is not.
	if c.dma != nil {
		txfAddr := uint32(pioBases[rgb.p.id]) + 0x10 + uint32(rgb.idx)*4
		treq := rgb.p.id*8 + rgb.idx
		for ch := range c.dma.ch {
			dch := &c.dma.ch[ch]
			if !dch.active {
				continue
			}
			if int((dch.ctrl>>17)&0x3F) != treq || dch.write != txfAddr ||
				dch.ctrl&dmaCtrlINCRWrit != 0 || c.dma.active != 1<<uint(ch) {
				return nil
			}
			m.dmaCh = ch
		}
	}
	m.cfgGen = c.cfgGen
	return m
}

var pioBases = [3]int{pioBase0, pioBase1, pioBase2}

// fusedCanContinue re-checks the dynamic engagement gates. It
// returns false (with the bail reason) to disengage at the next line
// boundary.
func (f *fusedState) fusedCanContinue() (bool, int) {
	c := f.hs.p.chip
	if c.cfgGen != f.cfgGen {
		return false, bailCfg
	}
	if c.pendingReset {
		return false, bailReset
	}
	if c.Paused {
		return false, bailGate
	}
	if !coreIdle(c.CPU0) || !coreIdle(c.CPU1) {
		return false, bailCPUWake
	}
	if c.ppb[0].hasPending() || c.ppb[1].hasPending() {
		return false, bailCPUWake
	}
	if c.adc != nil && (c.adc.inProgress || c.adc.block.regs[0]&adcCSStartMany != 0) {
		return false, bailGate
	}
	if c.hstx != nil && c.hstx.active() {
		return false, bailGate
	}
	if c.sha != nil && c.sha.pending {
		return false, bailGate
	}
	if c.usb != nil && !c.usb.idleForSkip() {
		return false, bailGate
	}
	return true, 0
}

// tryEngageFused starts fused execution when the template matches and
// the SMs sit at a line-phase alignment the mirror can start from:
// rgb stalled on a DE wait with x==y (its row-start position), hsync
// at a unique schedule pulse boundary.
func (c *Chip) tryEngageFused() bool {
	if c.DisableSMFusion || c.fused != nil || c.Paused {
		return false
	}
	if c.Debug != nil && c.Debug.Stopped {
		return false
	}
	if c.pendingReset {
		c.fusedBlockWhy[0]++
		return false
	}
	for _, t := range c.tmr {
		if t.source&1 != 0 {
			c.fusedBlockWhy[0]++
			return false
		}
	}
	if !coreIdle(c.CPU0) || !coreIdle(c.CPU1) ||
		c.ppb[0].hasPending() || c.ppb[1].hasPending() ||
		(c.adc != nil && (c.adc.inProgress || c.adc.block.regs[0]&adcCSStartMany != 0)) ||
		(c.hstx != nil && c.hstx.active()) ||
		(c.sha != nil && c.sha.pending) ||
		(c.usb != nil && !c.usb.idleForSkip()) ||
		(c.dma != nil && c.dma.abort != 0) {
		c.fusedBlockWhy[0]++
		return false
	}
	for _, u := range c.uart {
		if u != nil && u.irqPending.Load() {
			c.fusedBlockWhy[0]++
			return false
		}
	}
	m := c.fusedMatchFor()
	if m == nil {
		c.fusedBlockWhy[1]++
		return false
	}
	if m.dmaCh >= 0 && c.dma != nil {
		ch := &c.dma.ch[m.dmaCh]
		if ch.active && !fusedDMAReadFast(ch.read, dmaTransferSize(ch.ctrl)) {
			c.fusedBlockWhy[0]++
			return false
		}
	}
	hs := &c.pio[m.hsBlock].sm[m.hsIdx]
	rgb := &c.pio[m.rgbBlock].sm[m.rgbIdx]
	if hs.y != m.schedY {
		c.fusedMatchCache = nil // y moved since detect; rematch next try
		c.fusedBlockWhy[2]++
		return false
	}
	if hs.stalled || hs.delay > 0 || hs.execPending {
		c.fusedBlockWhy[3]++
		return false
	}
	if !rgb.stalled || rgb.stallKind != pioStallWait ||
		(rgb.pc != m.rgbWait0DE && rgb.pc != m.rgbWait1DE) || rgb.x != rgb.y {
		c.fusedBlockWhy[4]++
		return false
	}
	for _, w := range m.waiters {
		if w.delay > 0 {
			c.fusedBlockWhy[6]++
			return false
		}
		// A waiter stalled on a pin neither the hsync schedule nor
		// a companion waiter drives cannot be woken; wait until
		// it reaches its steady loop. (rgb_de's init VSYNC waits
		// are driven by the vsync waiter and are allowed.)
		if w.stalled && w.stallKind == pioStallWait && w.stallFastValid &&
			w.waitIRQBlock == nil && w.waitInRange && !m.pinWakeable(w.waitPin) {
			c.fusedBlockWhy[7]++
			return false
		}
	}
	// Unique schedule pulse matching the hsync architectural state.
	v, ok := m.pulseIndex[uint64(hs.pc)<<32|uint64(hs.x)]
	if !ok || v < 0 {
		c.fusedBlockWhy[5]++
		return false
	}
	startIdx := v - 1
	hs.clearPark()
	rgb.clearPark()
	for _, w := range m.waiters {
		w.clearPark()
	}
	c.clearRawLog()
	raw := c.pioInputLevelsAt(c.Cycles)
	if !c.rawLogValid {
		// The stable-cache fast path returns without logging;
		// reconstruction needs a seed entry regardless.
		c.logRawLevels(c.Cycles, raw)
	}
	usbPoll := c.usbPoll
	if usbPoll < 0 || usbPoll >= 8 {
		usbPoll = 0
	}
	pollFirst := c.Cycles + uint64(8-usbPoll)
	f := &fusedState{
		m: m, hs: hs, rgb: rgb, sched: m.sched, schedIdx: startIdx,
		engageCycle: c.Cycles, engageAcc: uint64(hs.acc), divThr: uint64(hs.divThr),
		raw: raw, cfgGen: c.cfgGen, pixelAt: fusedNever, pullAt: fusedNever,
		lastFall: fusedNever, lastRise: fusedNever, lastOut: fusedNever,
		rowIRQAt: fusedNever, lastRowIRQ: fusedNever,
		bailWhy: -1, pollFirst: pollFirst, usbNextPoll: fusedNever,
		dmaAt: fusedNever,
	}
	if c.usb != nil && c.usb.attached && c.usb.enabled() && c.usb.state == usbHostRunning {
		f.usbTracked = true
		f.usbTick0 = c.usb.pollTick & 63
		ticksToPoll := 64 - f.usbTick0
		f.usbNextPoll = pollFirst + uint64(ticksToPoll-1)*8
	}
	f.scheduleDMA(f.engageCycle)
	f.nextPulse = f.pulseCycleAt(0)
	// Current side-set value from the raw levels.
	for b := range hs.sideCount {
		if raw&(1<<uint(hs.p.pinAt(hs.sideBase+b))) != 0 {
			f.prevSideV |= 1 << uint(b)
		}
	}
	f.prevDE = uint32((raw >> uint(m.deGpio)) & 1)
	f.waiterAt = make([]uint64, len(m.waiters))
	for i, w := range m.waiters {
		f.waiterAt[i] = f.waiterWake(w)
	}
	c.fused = f
	c.fusedEngage++
	return true
}

// pinWakeable reports whether a WAIT pin's level schedule is known
// to the fused executor: an hsync side pin, or a companion waiter's
// side pin (wakes then key off the owner's next tick).
func (m *fusedMatch) pinWakeable(pin int) bool {
	if m.hsPinsMask&(1<<uint(pin)) != 0 {
		return true
	}
	for _, w := range m.waiters {
		for b := range w.sideCount {
			if w.p.pinAt(w.sideBase+b) == pin {
				return true
			}
		}
	}
	return false
}

// pinOwnerWaiter returns the waiter index driving pin via side-set.
func (m *fusedMatch) pinOwnerWaiter(pin int) (int, bool) {
	for i, w := range m.waiters {
		for b := range w.sideCount {
			if w.p.pinAt(w.sideBase+b) == pin {
				return i, true
			}
		}
	}
	return 0, false
}

// pinToSideBit maps an absolute GPIO to its hsync side-set bit.
func (f *fusedState) pinToSideBit(pin int) (int, bool) {
	for b := range f.hs.sideCount {
		if f.hs.p.pinAt(f.hs.sideBase+b) == pin {
			return b, true
		}
	}
	return 0, false
}

// waiterWake computes the next cycle a waiter SM must be ticked: the
// first cycle its stalled condition can succeed (or, when not
// stalled, the next cycle, to execute the following instruction).
func (f *fusedState) waiterWake(s *pioSM) uint64 {
	c := s.p.chip
	if !s.stalled {
		return c.Cycles + 1
	}
	if s.delay > 0 || s.stallKind != pioStallWait || !s.stallFastValid {
		f.bail = true
		f.bailWhy = bailWake
		return c.Cycles + 1
	}
	if s.waitIRQBlock != nil {
		if s.waitIRQBlock != f.hs.p || !s.waitPol {
			f.bail = true
			f.bailWhy = bailWake
			return fusedNever
		}
		if f.hs.p.irq&s.waitIRQBit != 0 {
			return c.Cycles + 1
		}
		bit := bits.TrailingZeros32(s.waitIRQBit)
		for k := range len(f.sched.pulses) {
			idx := (f.schedIdx + k) % len(f.sched.pulses)
			if f.sched.pulses[idx].irqFlag == bit {
				return f.pulseCycleAt(f.pulseN + uint64(k))
			}
		}
		f.bail = true
		f.bailWhy = bailWake
		return fusedNever
	}
	if !s.waitInRange || s.p.inputBypass != 0 {
		f.bail = true
		f.bailWhy = bailWake
		return fusedNever
	}
	pinBit := uint64(1) << uint(s.waitPin)
	if (s.p.inputSync2&pinBit != 0) == s.waitPol {
		return c.Cycles + 1
	}
	// A pulse at Cycles-1 is already in the raw levels but not yet
	// in sync2: it becomes visible next cycle. (Searching future
	// pulses here would skip a whole line.)
	if (c.levelsAtObs(c.Cycles)&pinBit != 0) == s.waitPol {
		return c.Cycles + 1
	}
	bit, ok := f.pinToSideBit(s.waitPin)
	if !ok {
		// Pin driven by a companion waiter (e.g. rgb_de waiting
		// VSYNC): wake two cycles after the owner's next tick
		// (the synchronizer latency), then re-evaluate.
		if oi, owned := f.m.pinOwnerWaiter(s.waitPin); owned && f.waiterAt[oi] != fusedNever {
			if wake := f.waiterAt[oi] + 2; wake > c.Cycles {
				return wake
			}
			return c.Cycles + 1
		}
		f.bail = true
		f.bailWhy = bailWake
		return fusedNever
	}
	// Candidate pulses: the last executed one (its sync2 visibility
	// may still be in the future when a waiter ticks in the same
	// cycle as the pulse) and all future pulses.
	for k := -1; k < len(f.sched.pulses); k++ {
		if k < 0 && f.pulseN == 0 {
			continue
		}
		idx := (f.schedIdx + k) % len(f.sched.pulses)
		if idx < 0 {
			idx += len(f.sched.pulses)
		}
		if lvl := (f.sched.pulses[idx].sideV>>uint(bit))&1 == 1; lvl == s.waitPol {
			if wake := f.pulseCycleAt(uint64(int64(f.pulseN)+int64(k))) + 2; wake > c.Cycles {
				return wake
			}
		}
	}
	f.bail = true
	f.bailWhy = bailWake
	return fusedNever
}

// updateRawAfterWrite folds a fused pin write into the raw-level
// mirror and logs it at its first observation cycle (write+1).
func (f *fusedState) updateRawAfterWrite(mask uint64) {
	c := f.hs.p.chip
	pins := c.Pins
	bitsv := pins.Out & pins.OE & pins.padIE &^ pins.padISO &^ pins.padOD & mask
	f.raw = f.raw&^mask | bitsv
	c.logRawLevels(c.Cycles+1, f.raw)
}

// refreshRaw recomputes the mirror after non-fused writers (hooks,
// devices) ran: one bit-parallel recompute per microsecond boundary.
func (f *fusedState) refreshRaw() {
	c := f.hs.p.chip
	// DE is owned by the rgb_de waiter tick; re-sync prevDE so a
	// hook-side recompute cannot miss a transition.
	f.raw = c.pioInputLevelsAt(c.Cycles)
	f.prevDE = uint32((f.raw >> uint(f.m.deGpio)) & 1)
}

// pollCallsThrough counts the interpreter's 8-cycle usbPoll tick calls
// completed at or before now since engagement.
func (f *fusedState) pollCallsThrough(now uint64) uint64 {
	if now < f.pollFirst {
		return 0
	}
	return (now-f.pollFirst)/8 + 1
}

// pollHost services the host input paths that tickPeripherals reaches on its
// 8-cycle usbPoll grid. Fused jumps over most of those cycles; UART bytes are
// queued from host goroutines and USB endpoint polling must keep draining
// firmware IN packets.
func (f *fusedState) pollHost() {
	c := f.hs.p.chip
	for _, u := range c.uart {
		if u != nil && u.irqPending.Load() {
			u.tick()
		}
	}
	if c.usb != nil {
		c.usb.syncIRQ(c)
	}
}

// pollUSBPollEndpoints runs the endpoint poll due at this cycle and schedules
// the next one 64 usbPoll slots later.
func (f *fusedState) pollUSBEndpoints() {
	c := f.hs.p.chip
	u := c.usb
	u.pollTick = 0
	u.syncIRQ(c)
	u.pollEndpoints(c)
	u.syncIRQ(c)
	f.usbNextPoll = c.Cycles + 512
}

// bailCheck reports an immediate bail reason, or -1 when fused execution can
// continue. Checked before every event jump and again at line boundaries so a
// CPU wake, reset, config change or peripheral gate is honoured on the cycle
// it occurs instead of at the next hsync wrap.
func (f *fusedState) bailCheck() int {
	c := f.hs.p.chip
	switch {
	case c.cfgGen != f.cfgGen:
		return bailCfg
	case c.pendingReset:
		return bailReset
	case c.Paused:
		return bailGate
	case !coreIdle(c.CPU0) || !coreIdle(c.CPU1):
		return bailCPUWake
	case c.ppb[0].hasPending() || c.ppb[1].hasPending():
		return bailCPUWake
	case c.adc != nil && (c.adc.inProgress || c.adc.block.regs[0]&adcCSStartMany != 0):
		return bailGate
	case c.hstx != nil && c.hstx.active():
		return bailGate
	case c.sha != nil && c.sha.pending:
		return bailGate
	case c.usb != nil && !c.usb.idleForSkip():
		return bailGate
	case c.dma != nil && (c.dma.abort != 0 || !f.dmaShapeOK()):
		return bailDMA
	}
	return -1
}

// dmaShapeOK verifies that no DMA channel outside the matched template has
// become active (for example a chain target started by a completion).
func (f *fusedState) dmaShapeOK() bool {
	d := f.hs.p.chip.dma
	if d == nil {
		return true
	}
	if f.m.dmaCh < 0 {
		return d.active == 0
	}
	return d.active&^uint16(1<<uint(f.m.dmaCh)) == 0
}

func dmaTransferSize(ctrl uint32) int {
	// size bits: 0=8-bit, 1=16-bit, 2/3=32-bit
	switch (ctrl >> 2) & 3 {
	case 0:
		return 1
	case 1:
		return 2
	default:
		return 4
	}
}

// fusedDMAReadFast reports whether a DMA source read is direct SRAM/ROM and
// will not charge bus latency through advanceEngines (which ticks PIO inside
// fused execution).
func fusedDMAReadFast(addr uint32, size int) bool {
	end := addr + uint32(size)
	if end < addr {
		return false
	}
	if addr < ROMSize && end <= ROMSize {
		return true
	}
	return addr >= SRAMBase && end <= SRAMBase+SRAMSize
}

// dmaTransferDue reports whether the bound channel would issue a transfer on
// the current dma tick, and whether that read is safe inside fused execution.
func (f *fusedState) dmaExternalTransfer() bool {
	c := f.hs.p.chip
	d := c.dma
	if d == nil || f.m.dmaCh < 0 {
		return false
	}
	ch := &d.ch[f.m.dmaCh]
	bit := uint16(1) << uint(f.m.dmaCh)
	if d.active&bit == 0 || d.enabled&bit == 0 || d.runnable&bit == 0 || d.stepping&bit != 0 {
		return false
	}
	if !d.dreq(f.m.dmaCh) {
		return false
	}
	return !fusedDMAReadFast(ch.read, dmaTransferSize(ch.ctrl))
}

// scheduleDMA arms the next DMA tick cycle when the bound channel can run.
func (f *fusedState) scheduleDMA(now uint64) {
	c := f.hs.p.chip
	d := c.dma
	if d == nil || f.m.dmaCh < 0 {
		return
	}
	if d.active&d.enabled&d.runnable&^d.stepping == 0 {
		return
	}
	at := now + 1
	if f.dmaAt == fusedNever || at < f.dmaAt {
		f.dmaAt = at
	}
}

// execPulse executes one scheduled hsync pulse at the current cycle.
func (f *fusedState) execPulse() {
	c := f.hs.p.chip
	pu := f.sched.pulses[f.schedIdx]
	f.hs.writePinRange(f.hs.sideBase, f.hs.sideCount, pu.sideV, false)
	if pu.irqFlag >= 0 {
		p := f.hs.p
		p.setIRQFlags(1<<uint(pu.irqFlag), p.irqStamp)
		p.bumpIRQGen()
		p.block.regs[0x30/4] = p.irq
		p.updateIRQ()
	}
	f.updateRawAfterWrite(f.m.hsPinsMask)
	cur := (pu.sideV >> uint(f.m.pclkBit)) & 1
	prev := (f.prevSideV >> uint(f.m.pclkBit)) & 1
	if prev == 1 && cur == 0 {
		f.lastFall = c.Cycles
		if f.rowActive && f.pixelsLeft > 0 && f.pixelAt == fusedNever {
			at := c.Cycles + 3
			if f.freshRow && f.deRiseCycle+5 > at {
				at = f.deRiseCycle + 5
			}
			f.pixelAt = at
		}
		if f.rowActive && f.pixelsLeft > 0 && !f.pulled && f.pullAt == fusedNever {
			f.pullAt = c.Cycles + 2 // TX-starved retry just before OUT
		}
	}
	if prev == 0 && cur == 1 {
		f.lastRise = c.Cycles
		// The rise after an OUT: the next PULL executes at +4
		// (wait1 completes +2, jmp +3, pull +4). After the last pixel the
		// same wait1/jmp path reaches the trailing IRQ at +4.
		if f.rowActive && !f.freshRow && f.pixelsLeft > 0 && f.lastOut != fusedNever && f.pullAt == fusedNever {
			f.pullAt = c.Cycles + 4
		} else if f.lastOut != fusedNever && f.pixelsLeft == 0 {
			f.scheduleRowIRQ(c.Cycles)
		}
	}
	f.prevSideV = pu.sideV
	f.pulseN++
	f.schedIdx++
	if f.schedIdx == len(f.sched.pulses) {
		f.schedIdx = 0
		f.justWrapped = true
	}
	f.nextPulse = f.pulseCycleAt(f.pulseN)
	c.fusedPulses++
}

// tickWaiter ticks one companion SM at the current cycle with a
// reconstructed synchronizer, then schedules its next wake.
func (f *fusedState) tickWaiter(i int) {
	c := f.hs.p.chip
	s := f.m.waiters[i]
	if !s.p.reconstructSync(c.Cycles) {
		f.bail = true
		f.bailWhy = bailSync
	}
	if s.parked {
		s.wakeSM()
	}
	if !s.clockTick() {
		f.waiterAt[i] = f.waiterWake(s)
		return
	}
	wasDE := f.prevDE
	s.tickPulsed(true)
	f.updateRawAfterWrite(f.m.fusedMask)
	if s == f.m.deWaiter {
		de := uint32((f.raw >> uint(f.m.deGpio)) & 1)
		if de == 1 && wasDE == 0 && !f.rowActive {
			f.rowActive = true
			f.freshRow = true
			f.pixelsLeft = int(f.rgb.y) + 1
			f.rgb.x = f.rgb.y
			f.deRiseCycle = c.Cycles
			f.lastOut = fusedNever
			f.lastRise = fusedNever
			f.rowIRQAt = fusedNever
			f.rowIRQDone = false
			f.lastRowIRQ = fusedNever
			f.pulled = false
			// A fall pulse in this same cycle already ran
			// (execPulse precedes waiter ticks): schedule the
			// first pixel from it, pull latency included.
			f.pullAt = c.Cycles + 3 // wait1DE completes +2, pull +3
			if f.pixelsLeft > 0 && f.pixelAt == fusedNever && f.lastFall != fusedNever &&
				(f.raw>>uint(f.m.pclkGpio))&1 == 0 {
				f.pixelAt = max(f.lastFall+3, c.Cycles+5)
			}
		}
		if de == 0 && wasDE == 1 {
			f.rowActive = false
			f.pixelsLeft = 0
		}
		f.prevDE = de
	}
	f.waiterAt[i] = f.waiterWake(s)
}

// scheduleRowIRQ arms the pixel loop's trailing IRQ instruction for the
// current row. After the last OUT the machine clocks wait1 PCLK, jmp (not
// taken, x wraps), then irq at wait1Done+2.
func (f *fusedState) scheduleRowIRQ(now uint64) {
	if f.rowIRQDone || f.rowIRQAt != fusedNever {
		return
	}
	if f.pixelsLeft > 0 || f.lastOut == fusedNever {
		return
	}
	if (f.raw>>uint(f.m.pclkGpio))&1 == 0 {
		return // wait for the rising PCLK edge that releases wait1
	}
	wait1Done := f.lastOut + 1
	if f.lastRise != fusedNever && f.lastRise+2 > wait1Done {
		wait1Done = f.lastRise + 2
	}
	if now > wait1Done {
		wait1Done = now
	}
	f.rowIRQAt = wait1Done + 2
}

func (f *fusedState) doRowIRQ() {
	c := f.hs.p.chip
	f.rowIRQAt = fusedNever
	f.lastRowIRQ = c.Cycles
	f.rowIRQDone = true
	if f.m.rgbIRQFlag < 0 {
		return
	}
	p := f.rgb.p
	p.setIRQFlags(1<<uint(f.m.rgbIRQFlag), p.irqStamp)
	p.bumpIRQGen()
	p.block.regs[0x30/4] = p.irq
	p.updateIRQ()
}

// doPull executes the pixel loop's PULL at its real cycle (after the
// previous pixel's jmp, or deRise+3 for the first pixel): popTx into OSR.
// Keeping the pull explicit keeps osr/outCount exact at every sync point.
func (f *fusedState) doPull() {
	s := f.rgb
	f.pullAt = fusedNever
	if f.pulled {
		return
	}
	w, ok := s.popTx()
	f.scheduleDMA(f.hs.p.chip.Cycles)
	if !ok {
		f.txEmpty = true
		return
	}
	f.txEmpty = false
	s.osr = w
	s.outCount = 0
	f.pulled = true
}

// doPixel executes one atomic pixel step: DMA refill, popTx,
// shift-out, pin write, refill. Runs at the cycle the interpreter's
// OUT would execute (PCLK fall + 3).
func (f *fusedState) doPixel() {
	c := f.hs.p.chip
	s := f.rgb
	f.pixelAt = fusedNever
	if !f.pulled {
		w, ok := s.popTx()
		f.scheduleDMA(c.Cycles)
		if !ok {
			f.txEmpty = true
			return
		}
		s.osr = w
		s.outCount = 0
	}
	f.txEmpty = false
	v := s.shiftOutValue(16, s.outShiftRight())
	s.writePinRange(f.m.rgbOutBase, 16, v, false)
	f.updateRawAfterWrite(f.m.dataMask)
	f.lastOut = c.Cycles
	f.pixelsLeft--
	f.freshRow = false
	f.pulled = false
	if f.pixelsLeft == 0 && f.rowActive {
		f.scheduleRowIRQ(c.Cycles)
	}
	c.fusedPixels++
}

func (f *fusedState) setRGBStall(pc uint8) {
	s := f.rgb
	s.pc = pc
	s.stalled = true
	s.stallKind = pioStallWait
	s.stallInstr = s.p.mem[pc]
	s.stallSource = pioSourceMemory
	s.stallDelay = 0
	s.execStalled = false
	s.delay = 0
	s.decodeStallFast(pioStallWait, s.stallInstr)
}

func (f *fusedState) setRGBPullStall() {
	s := f.rgb
	s.pc = f.m.rgbPullPC
	s.stalled = true
	s.stallKind = pioStallPull
	s.stallInstr = s.p.mem[s.pc]
	s.stallSource = pioSourceMemory
	s.stallDelay = 0
	s.execStalled = false
	s.delay = 0
	s.decodeStallFast(pioStallPull, s.stallInstr)
}

// syncFields writes the fused mirrors back into the hsync and rgb SM
// architectural fields at the current cycle.
func (f *fusedState) syncFields() {
	c := f.hs.p.chip
	hs := f.hs
	nxt := f.sched.pulses[f.schedIdx]
	hs.pc = nxt.pcBefore
	hs.x = nxt.xBefore
	hs.delay = 0
	hs.sideLastValid = false
	if f.divThr > 256 {
		hs.acc = uint32((f.engageAcc + (c.Cycles-f.engageCycle)*256) % f.divThr)
	} else {
		hs.acc = 0
	}
	hs.unpark()
	f.syncRGB(c.Cycles)
	// Companion blocks have not been shifted every cycle; rebuild every
	// block's two-stage synchronizer to the state the interpreter would hold
	// at this cycle before returning to it (or taking a snapshot).
	if c.rawLogValid && !c.rawLogBroken {
		for _, p := range c.pio {
			if p != nil {
				p.reconstructSync(c.Cycles)
			}
		}
	}
	if f.pollFirst != 0 {
		calls := f.pollCallsThrough(c.Cycles)
		next := f.pollFirst + calls*8
		delta := next - c.Cycles
		if delta < 1 {
			delta = 1
		} else if delta > 8 {
			delta = 8
		}
		c.usbPoll = int(8 - delta)
		if f.usbTracked && c.usb != nil {
			c.usb.pollTick = int((uint64(f.usbTick0) + calls) % 64)
		}
	}
}

func (f *fusedState) syncRGB(now uint64) {
	s := f.rgb
	m := f.m
	deHi := f.raw>>uint(m.deGpio)&1 == 1
	notStalled := func(pc uint8) {
		s.pc = pc
		s.stalled = false
		s.stallKind = pioStallNone
		s.delay = 0
	}
	switch {
	case f.pixelsLeft == 0 && f.lastOut != fusedNever:
		// After the last OUT: wait1PCLK, jmp (x=0 falls through and
		// wraps to -1), trailing IRQ, then mov x,y and the DE waits.
		if f.rowIRQAt == fusedNever && !f.rowIRQDone {
			s.x = 0
			f.setRGBStall(m.rgbWait1PC)
			break
		}
		if !f.rowIRQDone {
			wait1Done := f.rowIRQAt - 2
			switch {
			case now < wait1Done:
				s.x = 0
				f.setRGBStall(m.rgbWait1PC)
			case now == wait1Done:
				s.x = 0
				notStalled(m.rgbJmpPC)
			case now == wait1Done+1:
				s.x = 0xFFFFFFFF
				notStalled(m.rgbIRQPC)
			default:
				s.x = 0xFFFFFFFF
				notStalled(m.rgbBottom)
			}
			break
		}
		// IRQ has executed; mov and the DE wait follow.
		s.x = s.y
		switch {
		case f.lastRowIRQ != fusedNever && now == f.lastRowIRQ:
			s.x = 0xFFFFFFFF
			notStalled(m.rgbBottom)
		case f.lastRowIRQ != fusedNever && now == f.lastRowIRQ+1:
			notStalled(m.rgbWait0DE)
		case deHi:
			f.setRGBStall(m.rgbWait0DE)
		case f.lastRowIRQ != fusedNever && now == f.lastRowIRQ+2:
			notStalled(m.rgbWait1DE)
		default:
			f.setRGBStall(m.rgbWait1DE)
		}
	case !f.rowActive:
		s.x = s.y
		if deHi {
			f.setRGBStall(m.rgbWait0DE)
		} else {
			f.setRGBStall(m.rgbWait1DE)
		}
	default:
		// Mid-row. Phases after an OUT at lastOut (PCLK fall F,
		// rise R): wait1 stalls until R+2, jmp at R+3, pull at
		// R+4, wait0 stalls until F'+2, out at F'+3. Before the
		// first OUT of the row: wait1DE until deRise+2, pull,
		// wait0.
		s.x = uint32(f.pixelsLeft)
		// x counts the current pixel from the previous jmp
		// decrement: in pull/wait0/out phases x == pixelsLeft-1,
		// in wait1/jmp phases x == pixelsLeft. An empty TX FIFO
		// with no pull yet means the real SM is stalled at PULL.
		pullStalled := s.txN == 0 && !f.pulled
		switch {
		case f.lastOut == fusedNever:
			s.x = s.y
			switch {
			case now < f.deRiseCycle+2:
				f.setRGBStall(m.rgbWait1DE)
			case pullStalled && now >= f.deRiseCycle+3:
				f.setRGBPullStall()
			case now == f.deRiseCycle+2:
				notStalled(m.rgbPullPC)
			case now == f.deRiseCycle+3:
				notStalled(m.rgbWait0PC)
			case f.lastFall != fusedNever && now == f.lastFall+2:
				notStalled(m.rgbWait0PC + 1) // OUT, about to execute
			default:
				f.setRGBStall(m.rgbWait0PC)
			}
		case now >= f.lastOut && now < f.lastRise+2:
			f.setRGBStall(m.rgbWait1PC)
		case now == f.lastRise+2:
			notStalled(m.rgbJmpPC)
		case now == f.lastRise+3:
			notStalled(m.rgbPullPC)
			s.x--
		case pullStalled && now >= f.lastRise+4:
			f.setRGBPullStall()
			s.x--
		case now == f.lastRise+4:
			notStalled(m.rgbWait0PC)
			s.x--
		case f.lastFall != fusedNever && now == f.lastFall+2 && now > f.lastOut:
			notStalled(m.rgbWait0PC + 1)
			s.x--
		default:
			f.setRGBStall(m.rgbWait0PC)
			s.x--
		}
	}
	s.unpark()
}

// runFusedLine advances fused events up to budget cycles. It returns
// the cycles consumed and whether fused execution remains engaged
// (false means it disengaged; the caller falls back to the
// interpreter). Returning (0, true) means the budget ran out before
// the next event.
func (c *Chip) runFusedLine(budget uint64) (uint64, bool) {
	f := c.fused
	if f == nil {
		return 0, false
	}
	if c.Paused {
		f.syncFields()
		c.disengageFused()
		return 0, false
	}
	start := c.Cycles
	limit := start + budget
	disengage := false
	for {
		if why := f.bailCheck(); why >= 0 {
			if f.bailWhy < 0 {
				f.bailWhy = why
			}
			disengage = true
			break
		}
		next := f.nextPulse
		next = min(next, f.pixelAt, f.pullAt, f.rowIRQAt, c.nextMicros, c.nextEventCycle())
		next = min(next, f.dmaAt)
		if f.usbTracked {
			next = min(next, f.usbNextPoll)
		}
		if f.dmaAt != fusedNever && f.dmaAt == next && f.dmaAt > c.Cycles && f.dmaExternalTransfer() {
			// The transfer would charge external-memory latency, whose
			// advanceEngines ticks would re-enter the interpreter's PIO
			// path. Leave this event to the per-cycle interpreter.
			if f.bailWhy < 0 {
				f.bailWhy = bailDMA
			}
			disengage = true
			break
		}
		for _, w := range f.waiterAt {
			next = min(next, w)
		}
		for i := range c.ppb {
			if s := &c.ppb[i].tick; s.enabled() {
				next = min(next, s.nextAt)
			}
		}
		if c.pwm != nil && c.pwm.busy() {
			if f.pwmNext <= c.Cycles {
				f.pwmNext = c.Cycles + c.pwm.nextPulseIn()
			}
			next = min(next, f.pwmNext)
		}
		if next == fusedNever || next > limit {
			// Nothing observable happens strictly inside
			// (Cycles, limit]: every µs boundary, SysTick wrap,
			// PWM pulse, deadline and hook is an event above.
			// Jump to the limit so Run always consumes its
			// budget (callers loop on the returned count).
			if limit > c.Cycles {
				d := limit - c.Cycles
				for _, p := range c.pio {
					if p != nil {
						p.tickCount += d
					}
				}
				c.Cycles = limit
			}
			break
		}
		if next > c.Cycles {
			d := next - c.Cycles
			for _, p := range c.pio {
				if p != nil {
					p.tickCount += d
					p.irqStamp++
				}
			}
			c.Cycles = next
		}
		// SysTick, then microsecond peripherals, then PWM — the
		// tickPeripherals order, serviced at this event cycle. Snapshot
		// the PIO IRQ flags before any event action, like one block tick
		// in the interpreter: SMs execute concurrently, so a WAIT in this
		// cycle sees the pre-cycle flags even if another SM sets one.
		for _, p := range c.pio {
			if p != nil {
				p.irqBefore = p.irq
				p.irqGenBefore = p.irqGen
				p.irqTick = true
			}
		}
		progress := false
		for i := range c.ppb {
			if s := &c.ppb[i].tick; s.enabled() && c.Cycles >= s.nextAt {
				c.ppb[i].tickSysTick(c.Cycles)
				progress = true
			}
		}
		if c.Cycles >= c.nextMicros {
			c.tickMicros()
			f.refreshRaw()
			f.pollHost()
			progress = true
		}
		if c.pwm != nil && c.pwm.busy() {
			c.pwm.tick()
		}
		if f.usbTracked && f.usbNextPoll == c.Cycles {
			f.pollUSBEndpoints()
			progress = true
		}
		if f.dmaAt == c.Cycles {
			f.dmaAt = fusedNever
			if c.dma != nil {
				c.dma.tick()
				f.scheduleDMA(c.Cycles)
			}
			progress = true
		}
		if f.nextPulse == c.Cycles {
			f.execPulse()
			progress = true
		}
		for i := range f.m.waiters {
			if f.waiterAt[i] == c.Cycles {
				f.tickWaiter(i)
				progress = true
			}
		}
		if f.pullAt == c.Cycles {
			f.doPull()
			progress = true
		}
		if f.pixelAt == c.Cycles {
			f.doPixel()
			progress = true
		}
		if f.rowIRQAt == c.Cycles {
			f.doRowIRQ()
			progress = true
		}
		for _, p := range c.pio {
			if p != nil {
				p.irqTick = false
			}
		}
		if c.Cycles >= c.deadlineNext {
			c.runDeadlines()
			progress = true
		}
		if c.Cycles >= c.periodicNext {
			c.runPeriodicHooks()
			progress = true
		}
		if f.justWrapped {
			f.justWrapped = false
			c.fusedLines++
			ok, why := f.fusedCanContinue()
			if f.bail || f.txEmpty || !ok {
				if f.bailWhy < 0 {
					if f.txEmpty {
						f.bailWhy = bailTXEmpty
					} else {
						f.bailWhy = why
					}
				}
				disengage = true
				break
			}
		}
		if !progress {
			break
		}
	}
	f.syncFields()
	consumed := c.Cycles - start
	if disengage {
		c.disengageFused()
		// The interpreter executes the core instruction for this cycle
		// after tickPeripherals; do the same before resuming per-cycle.
		c.stepCores()
		return consumed, false
	}
	return consumed, true
}
