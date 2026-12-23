package rp2350

import (
	"log/slog"
	"math/bits"
	"os"
)

// pioTrace gates the per-instruction PIO debug records. RP2350SIM_USB_LOG
// enables the debug logger for USB diagnostics; without this separate gate it
// also floods the log with every PIO FIFO operation.
var pioTrace = os.Getenv("RP2350SIM_PIO_LOG") != ""

// pioBlock models one RP2350 PIO block: 32 shared instruction words, four state
// machines with their own config, scratch registers and FIFOs, and eight shared
// IRQ flags. Nothing runs as a goroutine; the chip's per-cycle tick advances
// each enabled state machine according to its free-running clock divider.
type pioBlock struct {
	chip  *Chip
	block *regBlock
	id    int

	mem [32]uint16
	sm  [4]pioSM
	irq uint32

	// Pin latch and direction mask maintained by OUT/SET/SIDESET/MOV PINS.
	outVal uint64
	outOE  uint64

	fdebug uint32

	// active is a mask of enabled state machines, kept in step with CTRL.
	active   uint8
	clocking uint8 // SMs whose divider is not 1 must tick while disabled
	// forced marks disabled SMs with a stalled SMx_INSTR instruction; those
	// execute at sys_clk, so they tick even with the default divider.
	forced uint8

	// Input synchronizers are relative to the block's 32-pin GPIO window.
	// INPUT_SYNC_BYPASS selects the raw input for individual pins.
	inputBypass uint32
	inputSync1  uint64
	inputSync2  uint64
	inputLast   uint64

	// gpioBaseVal caches GPIOBASE (0 or 16); gpioBase() is called on every
	// pin access and every synchronizer shift, so it must not re-read the
	// register file. Updated by GPIOBASE writes, reset and snapshot restore.
	gpioBaseVal int

	// irqLines caches the last driven INTE/INTF-masked levels so updateIRQ
	// only pends/clears on an actual transition (FIFO push/pop call it per
	// word).
	irqLines   uint8
	irqLinesOK bool

	// irqStamp identifies the current PIO cycle; irqSetCycle/irqSetMask
	// record which IRQ flags were set in it so a same-cycle clear cannot
	// override a set (datasheet 11.2.8 / 11.4.11.3). irqBefore snapshots the
	// flags visible at the start of the current block tick: SMs execute in
	// parallel on a real PIO, so a WAIT or STATUS read in the same cycle
	// must not observe another SM's set (or its clear may be swallowed).
	irqStamp     uint64
	irqSetCycle  uint64
	irqSetMask   uint8
	irqBefore    uint32
	irqGenBefore uint64
	irqTick      bool

	// Generation counters bump on every change to state a stalled SM's
	// resume condition reads: the raw IRQ flag word (irqGen), the
	// synchronized input levels (inputGen), and the TX/RX FIFO occupancy
	// (txGen/rxGen). Parked SMs snapshot the relevant generation and
	// skip tick evaluation until it changes (or their wake cycle struct).
	irqGen   uint64
	inputGen uint64
	txGen    uint64
	rxGen    uint64
	// tickCount counts tickWithInputs visits plus bulk-advance cycles:
	// the block-local virtual cycle every visit-based caller agrees on,
	// including bursts that tick at a frozen chip.Cycles. Parking
	// elapsed is measured in ticks, never chip cycles.
	tickCount uint64
	// fuseGen bumps on any config/instruction write that could change
	// a fused template match (EXECCTRL/SHIFTCTRL/PINCTRL/INSTR_MEM),
	// reset and snapshot restore. Fused state caches key on it.
	fuseGen uint64
	// wakeGen bumps at every generation-counter site above (including
	// neighbours' IRQ generations, for cross-block waits), so one
	// compare detects any state a parked SM waits on changing.
	// parkedMask mirrors parked SMs; parkStampGen/parkNextWake/
	// parkNextTick cache the all-parked fast-path stamp (set at loop
	// end when every visited SM is parked, invalidated on any unpark).
	wakeGen        uint64
	parkedMask     uint8
	parkStampGen   uint64
	parkNextWake   uint64
	parkNextTick   uint64
	parkStampValid bool

	// stats, when non-nil (Chip.EnablePIOStats), collects tickWithInputs
	// visit classification for scheduler telemetry. Nil in normal runs:
	// one predictable branch per visit. Host-side only, not serialized
	// in snapshots (like PinState listeners).
	stats *PIOVisitStats
}

// PIOVisitStats classifies tickWithInputs visits per SM: unpulsed
// (divider not yet due), blocked by stall kind, consuming instruction
// delay, or ticked (executed/resumed an instruction).
type PIOVisitStats struct {
	Calls    uint64
	Unpulsed [4]uint64
	Blocked  [4][8]uint64 // indexed [sm][pioStallKind]
	Delay    [4]uint64
	Ticked   [4]uint64
	// ParkedSkips counts visits skipped by the wake park (divider not
	// due and the waited-on generation unchanged).
	ParkedSkips [4]uint64
}

// Wake-park generation kinds: which block counter a parked SM waits on.
const (
	wakeNone = iota
	wakeIRQ
	wakeInput
	wakeTX
	wakeRX
)

// EnablePIOStats starts visit telemetry for one PIO block (see
// PIOVisitStats). It is off by default and costs one branch per visit
// while enabled.
func (c *Chip) EnablePIOStats(block int) {
	if block >= 0 && block < len(c.pio) && c.pio[block] != nil {
		c.pio[block].stats = &PIOVisitStats{}
	}
}

// PIOStats returns a copy of the block's visit counters, or nil if
// telemetry was never enabled for it.
func (c *Chip) PIOStats(block int) *PIOVisitStats {
	if block < 0 || block >= len(c.pio) || c.pio[block] == nil || c.pio[block].stats == nil {
		return nil
	}
	s := *c.pio[block].stats
	return &s
}

type pioSM struct {
	p   *pioBlock
	idx int

	enabled  bool
	pc       uint8
	x, y     uint32
	isr      uint32
	osr      uint32
	inCount  int
	outCount int
	delay    int
	acc      uint32

	clkdiv    uint32
	divThr    uint32
	execctrl  uint32
	shiftctrl uint32
	pinctrl   uint32

	// FIFO capacities cached from SHIFTCTRL; FSTAT recomputes them for all
	// four SMs on every poll otherwise.
	txCapVal int
	rxCapVal int

	tx  [8]uint32
	txN int
	rx  [8]uint32
	rxN int

	pcSet bool

	// OUT/MOV EXEC queues an instruction for the next enabled SM cycle.
	execPending bool
	execInstr   uint16

	// A stalled instruction remains at the current PC. Side-set and the main
	// instruction's first-cycle effects are not repeated while it waits.
	stalled     bool
	stallKind   uint8
	stallInstr  uint16
	stallDelay  int
	stallSource uint8
	execStalled bool

	// Decoded stall condition for the fast blocked check in tickWithInputs,
	// filled by beginStall and invalidated by any config write that could
	// change the decode (EXECCTRL/SHIFTCTRL/PINCTRL/GPIOBASE/
	// INPUT_SYNC_BYPASS). While stalled, sticky masks and outCount cannot
	// change (only execution changes them), so stallFastNoSide stays exact.
	stallFastValid    bool
	stallFastNoSide   bool
	stallFastNoSticky bool

	// Parked SMs skip tick evaluation until their wake condition fires:
	// wakeCycle (next divider pulse, or ^0 for event-only wakes) or the
	// generation snapshot wakeGen changing. The divider accumulator is
	// frozen while parked and lazily advanced at wake (advanceClock), so
	// skipping cycles is exact. Cleared by every config write that could
	// change the decode (see the write handlers), restart, reset and
	// snapshot restore; forced-instruction stalls never park.
	parked     bool
	parkTick   uint64 // block tick count at park (see pioBlock.tickCount)
	wakeCycle  uint64
	wakeKind   uint8
	wakeBlock  *pioBlock
	wakeGen    uint64
	wakeGenPtr *uint64 // &counter for wakeKind (nil = time-only wake)
	// parkBudget is the visit count at which the time wake fires
	// (wakeCycle minus the park cycle), mirroring the cycle wake for
	// callers that tick at a frozen chip.Cycles.
	parkBudget    uint64
	waitPol       bool
	waitPin       int
	waitInRange   bool
	waitBypassBit uint32
	waitIRQBlock  *pioBlock
	waitIRQBit    uint32

	// The source of the instruction currently being attempted.
	instructionSource uint8

	// OUT_STICKY latches the most recent main pin writes per SM. Side-set is
	// deliberately not sticky and is applied after these and the main writes.
	stickyLevelMask uint32
	stickyLevelVal  uint32
	stickyDirMask   uint32
	stickyDirVal    uint32

	// Last side-set drive. A PIO program often holds the same side-set value
	// for many instructions; re-driving an unchanged pin is pure overhead.
	sideLastValid bool
	sideLastBase  int
	sideLastCount int
	sideLastV     uint32
	sideLastDirs  bool

	// Decoded side-set/delay configuration, refreshed by PINCTRL/EXECCTRL
	// writes, reset and snapshot restore. sideSet and instructionDelay ran
	// these shifts on every instruction.
	sideBase   int
	sideCount  int // data pins; 0 means no side-set
	sideSC     int // raw SIDESET_COUNT field (includes the opt enable bit)
	sideOpt    bool
	sideDirs   bool
	sideValMsk uint32
	delayMask  int

	// hsSched caches the extracted hsync line schedule (fused scanline
	// spike; nil until built, rebuilt on fuseGen/Y change).
	hsSched *hsyncSched
}

const (
	pioBase0 = 0x50200000
	pioBase1 = 0x50300000
	pioBase2 = 0x50400000

	pioSMBase   = 0xC8
	pioSMStride = 0x18

	// Block-level interrupt routing registers.
	pioIRQ0INTE = 0x170
	pioIRQ0INTF = 0x174
	pioIRQ0INTS = 0x178
	pioIRQ1INTE = 0x17C
	pioIRQ1INTF = 0x180
	pioIRQ1INTS = 0x184
)

// PIO reset values for the per-SM configuration registers.
const (
	pioClkdivReset    = 0x00010000
	pioExecctrlReset  = 0x0001F000
	pioShiftctrlReset = 0x000C0000
	pioPinctrlReset   = 0x14000000
)

const (
	pioSourceMemory uint8 = iota
	pioSourceExec
	pioSourceForced
)

const (
	pioStallNone uint8 = iota
	pioStallWait
	pioStallPush
	pioStallPull
	pioStallOutRefill
	pioStallInPush
	pioStallIRQ
)

func pioFuncSel(id int) uint8 { return uint8(6 + id) }

func newPIO(c *Chip, base uint32, id int) *pioBlock {
	p := &pioBlock{chip: c, block: newRegBlock(base, 0x1000), id: id, fuseGen: 1}
	p.block.resetFn = func(c *Chip) { p.reset() }
	p.block.clearFn = func(c *Chip, off, v uint32) {
		switch off {
		case 0x30: // IRQ is write-1-to-clear
			p.clearIRQFlags(v, p.nextIRQStamp())
			p.bumpIRQGen()
			p.block.regs[0x30/4] = p.irq
			p.updateIRQ()
		case 0x08: // FDEBUG is write-1-to-clear
			p.fdebug &^= v
			p.block.regs[0x08/4] = p.fdebug
		default:
			p.block.write(c, off, p.block.read(c, off)&^v)
		}
	}
	for i := range p.sm {
		s := &p.sm[i]
		s.p = p
		s.idx = i
		s.clkdiv = pioClkdivReset
		s.divThr = 256
		s.execctrl = pioExecctrlReset
		s.shiftctrl = pioShiftctrlReset
		s.pinctrl = pioPinctrlReset
		s.refreshCaps()
		s.refreshSideCache()
		s.outCount = 32 // OSR starts empty; PULL ifempty then loads it
		base := uint32(pioSMBase + i*pioSMStride)
		p.block.regs[base/4] = s.clkdiv
		p.block.regs[(base+4)/4] = s.execctrl
		p.block.regs[(base+8)/4] = s.shiftctrl
		p.block.regs[(base+0x14)/4] = s.pinctrl
	}
	p.block.readFn = p.read
	p.block.writeFn = p.write
	return p
}

func (p *pioBlock) reset() {
	p.mem = [32]uint16{}
	p.irq = 0
	p.irqStamp = 0
	p.irqSetCycle = ^uint64(0)
	p.irqSetMask = 0
	p.irqBefore = 0
	p.irqGenBefore = 0
	p.irqTick = false
	p.outVal = 0
	p.outOE = 0
	p.fdebug = 0
	p.active = 0
	p.clocking = 0
	p.forced = 0
	p.inputBypass = 0
	p.inputSync1 = 0
	p.inputSync2 = 0
	p.inputLast = 0
	p.gpioBaseVal = 0
	p.irqLines, p.irqLinesOK = 0, false
	p.irqGen, p.inputGen, p.txGen, p.rxGen = 0, 0, 0, 0
	p.wakeGen = 0
	p.tickCount = 0
	p.fuseGen++
	p.parkedMask = 0
	p.parkStampValid = false
	p.parkNextWake = 0
	for i := range p.sm {
		s := &p.sm[i]
		s.enabled = false
		s.pc = 0
		s.x, s.y = 0, 0
		s.isr, s.osr = 0, 0
		s.inCount, s.outCount = 0, 32
		s.delay = 0
		s.acc = 0
		s.tx = [8]uint32{}
		s.txN = 0
		s.rx = [8]uint32{}
		s.rxN = 0
		s.pcSet = false
		s.execPending = false
		s.execInstr = 0
		s.stalled = false
		s.stallKind = pioStallNone
		s.stallInstr = 0
		s.stallDelay = 0
		s.stallSource = pioSourceMemory
		s.execStalled = false
		s.stallFastValid = false
		s.parked = false
		s.instructionSource = pioSourceMemory
		s.stickyLevelMask = 0
		s.stickyLevelVal = 0
		s.stickyDirMask = 0
		s.stickyDirVal = 0
		s.sideLastValid = false
		s.clkdiv = pioClkdivReset
		s.divThr = 256
		s.execctrl = pioExecctrlReset
		s.shiftctrl = pioShiftctrlReset
		s.pinctrl = pioPinctrlReset
		s.refreshCaps()
		s.refreshSideCache()
		base := uint32(pioSMBase + i*pioSMStride)
		p.block.regs[base/4] = s.clkdiv
		p.block.regs[(base+4)/4] = s.execctrl
		p.block.regs[(base+8)/4] = s.shiftctrl
		p.block.regs[(base+0x14)/4] = s.pinctrl
	}
	p.updateIRQ()
}

// ---- block registers ----

func (p *pioBlock) read(c *Chip, off uint32) (uint32, bool) {
	switch off {
	case 0x004: // FSTAT
		return p.fstat(), true
	case 0x008: // FDEBUG
		return p.fdebug, true
	case 0x00C: // FLEVEL
		return p.flevel(), true
	case 0x030: // IRQ
		return p.irq, true
	case 0x038: // INPUT_SYNC_BYPASS
		return p.inputBypass, true
	case 0x03C: // DBG_PADOUT, in the block's 32-pin window
		return uint32(p.outVal >> uint(p.gpioBase())), true
	case 0x040: // DBG_PADOE, in the block's 32-pin window
		return uint32(p.outOE >> uint(p.gpioBase())), true
	case 0x044: // DBG_CFGINFO
		return 1<<28 | 32<<16 | 4<<8 | 4, true
	case 0x16C: // INTR
		return p.intr(), true
	case pioIRQ0INTE, pioIRQ0INTF, pioIRQ1INTE, pioIRQ1INTF:
		return p.block.regs[off/4], true
	case pioIRQ0INTS:
		return (p.intr() | p.block.regs[pioIRQ0INTF/4]) & p.block.regs[pioIRQ0INTE/4], true
	case pioIRQ1INTS:
		return (p.intr() | p.block.regs[pioIRQ1INTF/4]) & p.block.regs[pioIRQ1INTE/4], true
	}
	if off >= 0x010 && off < 0x020 { // TXF0..3 (write-only)
		return 0, true
	}
	if off >= 0x020 && off < 0x030 { // RXF0..3
		return p.sm[(off-0x020)/4].popRx(), true
	}
	if off >= 0x048 && off < 0x048+32*4 { // INSTR_MEM is write-only
		return 0, true
	}
	if off >= 0x128 && off < 0x168 { // RXF0..3_PUTGET0..3
		i := (off - 0x128) / 0x10
		entry := (off - 0x128) % 0x10 / 4
		s := &p.sm[i]
		if s.rxPut() && !s.rxGet() {
			return s.rx[entry], true
		}
		return 0, true
	}
	if off >= pioSMBase && off < pioSMBase+4*pioSMStride {
		i := (off - pioSMBase) / pioSMStride
		s := &p.sm[i]
		switch (off - pioSMBase) % pioSMStride {
		case 0x00: // CLKDIV
			return s.clkdiv, true
		case 0x04: // EXECCTRL
			v := s.execctrl &^ (uint32(1) << 31)
			if s.execStalled {
				v |= 1 << 31
			}
			return v, true
		case 0x08: // SHIFTCTRL
			return s.shiftctrl, true
		case 0x0C: // ADDR
			return uint32(s.pc), true
		case 0x10: // INSTR reflects the current program-memory address
			return uint32(p.mem[s.pc]), true
		case 0x14: // PINCTRL
			return s.pinctrl, true
		}
	}
	return 0, false
}

func (p *pioBlock) write(c *Chip, off, v uint32) {
	switch {
	case off == 0x000: // CTRL
		p.writeCtrl(v)
		return
	case off == 0x008: // FDEBUG, write 1 to clear
		p.fdebug &^= v
		p.block.regs[off/4] = p.fdebug
		return
	case off >= 0x010 && off < 0x020: // TXF0..3
		p.sm[(off-0x010)/4].pushTx(v)
		return
	case off >= 0x020 && off < 0x030: // RXF writes are ignored
		return
	case off == 0x030: // IRQ, write 1 to clear
		p.clearIRQFlags(v, p.nextIRQStamp())
		p.bumpIRQGen()
		p.block.regs[0x30/4] = p.irq
		p.updateIRQ()
		return
	case off == 0x034: // IRQ_FORCE
		p.setIRQFlags(v, p.nextIRQStamp())
		p.bumpIRQGen()
		p.block.regs[0x30/4] = p.irq
		p.updateIRQ()
		return
	case off == 0x038: // INPUT_SYNC_BYPASS
		p.inputBypass = v
		for i := range p.sm {
			p.sm[i].stallFastValid = false
			p.sm[i].clearPark()
		}
		return
	case off == 0x03C || off == 0x040: // debug pad registers are read-only
		return
	case off >= 0x048 && off < 0x048+32*4:
		p.mem[(off-0x048)/4] = uint16(v)
		p.fuseGen++
		// A stalled SM may resume on the rewritten instruction.
		for i := range p.sm {
			p.sm[i].clearPark()
		}
		return
	case off >= 0x128 && off < 0x168:
		i := (off - 0x128) / 0x10
		entry := (off - 0x128) % 0x10 / 4
		s := &p.sm[i]
		if s.rxGet() && !s.rxPut() {
			s.rx[entry] = v
		}
		return
	case off == 0x168: // GPIOBASE, only bit 4 is writable
		p.block.regs[off/4] = v & 0x10
		p.gpioBaseVal = int(v & 0x10)
		// The side-set cache holds only the PIO-relative value. A base change
		// moves every window pin, so force the next side-set to re-drive.
		for i := range p.sm {
			p.sm[i].sideLastValid = false
			p.sm[i].stallFastValid = false
			p.sm[i].clearPark()
		}
		return
	case off == pioIRQ0INTE, off == pioIRQ0INTF, off == pioIRQ1INTE, off == pioIRQ1INTF:
		p.updateIRQ()
		return
	case off == pioIRQ0INTS, off == pioIRQ1INTS: // read-only status
		return
	}
	if off >= pioSMBase && off < pioSMBase+4*pioSMStride {
		i := (off - pioSMBase) / pioSMStride
		s := &p.sm[i]
		switch (off - pioSMBase) % pioSMStride {
		case 0x00: // CLKDIV does not restart the free-running divider
			s.clearPark() // sync acc under the old period before it changes
			s.clkdiv = v & 0xFFFFFF00
			s.divThr = s.clockDivider()
			if s.clkdiv == pioClkdivReset {
				s.acc = 0
				p.clocking &^= 1 << uint(i)
			} else {
				p.clocking |= 1 << uint(i)
			}
		case 0x04: // EXECCTRL
			oldSticky := s.execctrl&(1<<17) != 0
			s.execctrl = v &^ (uint32(1) << 31)
			s.stallFastValid = false
			s.clearPark()
			p.fuseGen++
			s.refreshSideCache()
			if oldSticky && s.execctrl&(1<<17) == 0 {
				s.clearSticky()
			}
		case 0x08: // SHIFTCTRL
			old := s.shiftctrl
			s.shiftctrl = normalizePIOFIFOJoin(v)
			s.refreshCaps()
			s.stallFastValid = false
			s.clearPark()
			p.fuseGen++
			if pioTrace {
				p.chip.Logger.Debug("pio shiftctrl",
					slog.Uint64("cycle", p.chip.Cycles),
					slog.Int("block", p.id), slog.Int("sm", int(i)),
					slog.String("from", fmtHex(old)), slog.String("to", fmtHex(s.shiftctrl)))
			}
			if (old^s.shiftctrl)&pioFIFOJoinMask != 0 {
				s.txN, s.rxN = 0, 0
				if pioTrace {
					p.chip.Logger.Debug("pio fifo flush",
						slog.Uint64("cycle", p.chip.Cycles),
						slog.Int("block", p.id), slog.Int("sm", int(i)))
				}
				p.updateIRQ()
				// Capacities just changed (and the FIFOs flushed): a
				// channel parked on this SM may now have space.
				if dma := p.chip.dma; dma != nil {
					dma.wakePIOSM(p.id, int(i))
				}
			}
		case 0x0C: // ADDR is read-only
			return
		case 0x10: // INSTR executes immediately, including while disabled
			p.nextIRQStamp()
			s.forceInstruction(uint16(v))
		case 0x14: // PINCTRL
			s.pinctrl = v
			s.stallFastValid = false
			s.clearPark()
			p.fuseGen++
			s.refreshSideCache()
		}
	}
}

const pioFIFOJoinMask = 1<<14 | 1<<15 | 1<<30 | 1<<31

func normalizePIOFIFOJoin(v uint32) uint32 {
	v &^= 0x3FE0 // reserved bits 13:5
	if v&(1<<14|1<<15) != 0 {
		v &^= 1<<30 | 1<<31
	} else if v&(1<<30|1<<31) != 0 {
		v &^= 1<<14 | 1<<15
	}
	return v
}

// irqVisible returns the IRQ flags visible to an instruction executed during
// the current block tick. A tick's SMs run concurrently on hardware, so reads
// see the flags as they were at the start of the cycle; writes still act on
// p.irq and resolve set-over-clear at the end of the tick.
func (p *pioBlock) irqVisible() uint32 {
	if p.irqTick {
		return p.irqBefore
	}
	return p.irq
}

// setIRQFlags raises flags for cycle, recording the set for same-cycle
// precedence. clearIRQFlags lowers flags except those set this cycle: the
// datasheet specifies that a simultaneous set and clear leaves the flag set.
func (p *pioBlock) nextIRQStamp() uint64 {
	p.irqStamp++
	return p.irqStamp
}

func (p *pioBlock) setIRQFlags(mask uint32, cycle uint64) {
	mask &= 0xFF
	if mask == 0 {
		return
	}
	if p.irqSetCycle != cycle {
		p.irqSetCycle = cycle
		p.irqSetMask = 0
	}
	p.irqSetMask |= uint8(mask)
	p.irq |= mask
}

func (p *pioBlock) clearIRQFlags(mask uint32, cycle uint64) {
	mask &= 0xFF
	if mask == 0 {
		return
	}
	if p.irqSetCycle == cycle {
		mask &^= uint32(p.irqSetMask)
	}
	p.irq &^= mask
}

// updateIRQ drives the two PIO interrupt lines from shared flags, FIFO status,
// force registers and enables.
func (p *pioBlock) updateIRQ() {
	// intr() scans all four SMs; with both INTE words zero (the common
	// case) no line can assert, so skip it entirely.
	var raw uint32
	rawDone := false
	var lines uint8
	for i := range 2 {
		inte := p.block.regs[(pioIRQ0INTE+uint32(i)*0xC)/4]
		if inte == 0 {
			continue
		}
		if !rawDone {
			raw = p.intr()
			rawDone = true
		}
		intf := p.block.regs[(pioIRQ0INTF+uint32(i)*0xC)/4]
		if (raw|intf)&inte != 0 {
			lines |= 1 << uint(i)
		}
	}
	// FIFO push/pop call this per word; only a level transition needs to
	// reach the NVICs.
	if p.irqLinesOK && lines == p.irqLines {
		return
	}
	p.irqLines, p.irqLinesOK = lines, true
	for i := range 2 {
		irq := 15 + 2*p.id + i
		if lines&(1<<uint(i)) != 0 {
			p.chip.PendIRQ(irq)
		} else {
			p.chip.ClearPendingIRQ(irq)
		}
	}
}

func (p *pioBlock) intr() uint32 {
	var v uint32
	for i := range p.sm {
		s := &p.sm[i]
		if s.rxCap() > 0 && s.rxN > 0 {
			v |= 1 << uint(i) // RXNEMPTY
		}
		if s.txCap() > 0 && s.txN < s.txCap() {
			v |= 1 << uint(4+i) // TXNFULL
		}
	}
	return v | p.irq<<8
}

func (p *pioBlock) writeCtrl(v uint32) {
	var active uint8
	for i := range p.sm {
		s := &p.sm[i]
		s.clearPark() // enable/restart/acc changes invalidate any park
		s.enabled = v&(1<<uint(i)) != 0
		if s.enabled {
			active |= 1 << uint(i)
		}
		if v&(1<<uint(4+i)) != 0 {
			s.restart()
		}
		if v&(1<<uint(8+i)) != 0 {
			s.acc = 0
		}
	}

	next := p.chip.pio[(p.id+1)%3]
	prev := p.chip.pio[(p.id+2)%3]
	nextMask := (v >> 20) & 0xF
	prevMask := (v >> 16) & 0xF
	enable := v&(1<<24) != 0
	disable := v&(1<<25) != 0
	restartDiv := v&(1<<26) != 0
	applyNeighbour := func(q *pioBlock, mask uint32) {
		if q == nil {
			return
		}
		for i := range q.sm {
			if mask&(1<<uint(i)) == 0 {
				continue
			}
			s := &q.sm[i]
			s.clearPark()
			if disable {
				s.enabled = false
			} else if enable {
				s.enabled = true
			}
			if restartDiv {
				s.acc = 0
			}
		}
		q.refreshActive()
	}
	applyNeighbour(next, nextMask)
	applyNeighbour(prev, prevMask)

	// All restart and NEXTPREV fields are self-clearing strobes. Leaving them
	// set makes a later read-modify-write repeat the operation.
	v &^= 0x07FFFFF0
	p.block.regs[0] = v
	p.active = active
	p.refreshActive()
}

func (p *pioBlock) refreshActive() {
	var active uint8
	for i := range p.sm {
		if p.sm[i].enabled {
			active |= 1 << uint(i)
		}
	}
	p.active = active
}

// idleStalled reports that every enabled state machine is blocked on a FIFO
// that cannot change while the cores are idle (no CPU writer and no DMA). A
// WAIT/IRQ stall is not included: a peripheral or pin edge can still wake it.
func (p *pioBlock) idleStalled() bool {
	for i := range p.sm {
		s := &p.sm[i]
		if !s.enabled {
			continue
		}
		if !s.stalled {
			return false
		}
		switch s.stallKind {
		case pioStallPull:
			if s.txN != 0 {
				return false
			}
		case pioStallOutRefill:
			// Two-phase: execOut pops a word into OSR and stalls again
			// even on success ("cannot fill an empty OSR and OUT it in
			// the same cycle"). With outCount below the pull threshold
			// the SM already holds its word and shifts on the next
			// pulsed cycle, so it is runnable, not idle — even when that
			// pop emptied the TX FIFO.
			if s.txN != 0 {
				return false
			}
			if !s.autopull() || s.outCount < s.pullThresh() {
				return false
			}
		case pioStallPush, pioStallInPush:
			if !s.rxFull() {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (p *pioBlock) fstat() uint32 {
	var v uint32
	for i := range p.sm {
		s := &p.sm[i]
		if s.rxFull() {
			v |= 1 << uint(i)
		}
		if s.rxN == 0 || s.rxCap() == 0 {
			v |= 1 << uint(8+i)
		}
		if s.txN >= s.txCap() {
			v |= 1 << uint(16+i)
		}
		if s.txN == 0 || s.txCap() == 0 {
			v |= 1 << uint(24+i)
		}
	}
	return v
}

func (p *pioBlock) flevel() uint32 {
	var v uint32
	for i := range p.sm {
		s := &p.sm[i]
		v |= uint32(s.txN&0xF) << uint(i*8)
		v |= uint32(s.rxN&0xF) << uint(i*8+4)
	}
	return v
}

// ---- state machine ----

func (s *pioSM) restart() {
	s.clearPark()
	s.sideLastValid = false
	s.clearSticky()
	s.p.forced &^= 1 << uint(s.idx)
	s.pc = uint8((s.execctrl >> 7) & 0x1F) // wrap bottom
	s.isr = 0
	s.inCount, s.outCount = 0, 32
	s.delay = 0
	s.pcSet = false
	s.execPending = false
	s.execInstr = 0
	s.stalled = false
	s.stallKind = pioStallNone
	s.stallInstr = 0
	s.stallDelay = 0
	s.execStalled = false
	s.stallFastValid = false
	// OSR, X/Y and the free-running clock divider are deliberately preserved.
}

func (s *pioSM) refreshCaps() {
	if s.rxPut() || s.rxGet() {
		s.txCapVal, s.rxCapVal = 0, 0
		return
	}
	tx := s.shiftctrl&(1<<30) != 0 // FJOIN_TX: TX steals RX storage
	rx := s.shiftctrl&(1<<31) != 0 // FJOIN_RX: TX storage is taken
	switch {
	case tx && rx:
		s.txCapVal, s.rxCapVal = 0, 0
	case rx:
		s.txCapVal, s.rxCapVal = 0, 8
	case tx:
		s.txCapVal, s.rxCapVal = 8, 0
	default:
		s.txCapVal, s.rxCapVal = 4, 4
	}
}

func (s *pioSM) txCap() int { return s.txCapVal }
func (s *pioSM) rxCap() int { return s.rxCapVal }

func (s *pioSM) rxPut() bool { return s.shiftctrl&(1<<15) != 0 }
func (s *pioSM) rxGet() bool { return s.shiftctrl&(1<<14) != 0 }

func (s *pioSM) txFull() bool { return s.txN >= s.txCap() }
func (s *pioSM) rxFull() bool { return s.rxN >= s.rxCap() }

func (s *pioSM) pushTx(v uint32) {
	if pioTrace {
		s.p.chip.Logger.Debug("pio tx push",
			slog.Uint64("cycle", s.p.chip.Cycles),
			slog.Int("block", s.p.id), slog.Int("sm", s.idx),
			slog.String("value", fmtHex(v)))
	}
	if s.txFull() {
		s.p.fdebug |= 1 << uint(16+s.idx) // TXOVER
		return
	}
	s.tx[s.txN] = v
	s.txN++
	s.p.txGen++
	s.p.wakeGen++
	s.p.updateIRQ()
}

func (s *pioSM) popTx() (uint32, bool) {
	if pioTrace {
		s.p.chip.Logger.Debug("pio tx pop",
			slog.Uint64("cycle", s.p.chip.Cycles),
			slog.Int("block", s.p.id), slog.Int("sm", s.idx),
			slog.Int("depth", s.txN))
	}
	if s.txN == 0 {
		return 0, false
	}
	v := s.tx[0]
	for i := 1; i < s.txN; i++ {
		s.tx[i-1] = s.tx[i]
	}
	s.txN--
	s.p.txGen++
	s.p.wakeGen++
	s.p.updateIRQ()
	if dma := s.p.chip.dma; dma != nil {
		dma.wakePIOTX(s.p.id, s.idx)
	}
	return v, true
}

func (s *pioSM) pushRx(v uint32) {
	if s.rxFull() {
		s.p.fdebug |= 1 << uint(s.idx) // RXSTALL
		return
	}
	s.rx[s.rxN] = v
	s.rxN++
	s.p.rxGen++
	s.p.wakeGen++
	s.p.updateIRQ()
	if dma := s.p.chip.dma; dma != nil {
		dma.wakePIORX(s.p.id, s.idx)
	}
}

func (s *pioSM) popRx() uint32 {
	if s.rxN == 0 {
		s.p.fdebug |= 1 << uint(8+s.idx) // RXUNDER
		return 0
	}
	v := s.rx[0]
	for i := 1; i < s.rxN; i++ {
		s.rx[i-1] = s.rx[i]
	}
	s.rxN--
	s.p.rxGen++
	s.p.wakeGen++
	s.p.updateIRQ()
	return v
}

func (s *pioSM) pushThresh() int {
	if t := int(s.shiftctrl>>20) & 0x1F; t != 0 {
		return t
	}
	return 32
}

func (s *pioSM) pullThresh() int {
	if t := int(s.shiftctrl>>25) & 0x1F; t != 0 {
		return t
	}
	return 32
}

func (s *pioSM) autopush() bool      { return s.shiftctrl&(1<<16) != 0 }
func (s *pioSM) autopull() bool      { return s.shiftctrl&(1<<17) != 0 }
func (s *pioSM) inShiftRight() bool  { return s.shiftctrl&(1<<18) != 0 }
func (s *pioSM) outShiftRight() bool { return s.shiftctrl&(1<<19) != 0 }
func (s *pioSM) sticky() bool        { return s.execctrl&(1<<17) != 0 }

func (s *pioSM) clockDivider() uint32 {
	n := (s.clkdiv >> 16) & 0xFFFF
	if n == 0 {
		n = 65536
	}
	return n<<8 | (s.clkdiv>>8)&0xFF
}

// clockTick advances the divider on every system clock, even while disabled.
func (s *pioSM) clockTick() bool {
	thr := s.divThr
	if thr == 256 {
		s.acc = 0
		return true
	}
	s.acc += 256
	if s.acc < thr {
		return false
	}
	s.acc -= thr
	return true
}

func (s *pioSM) advanceClock(cycles uint64) {
	if cycles == 0 {
		return
	}
	thr := uint64(s.divThr)
	if thr == 256 {
		s.acc = 0
		return
	}
	s.acc = uint32((uint64(s.acc) + cycles*256) % thr)
}

// tickPulsed advances the SM by one cycle with the divider already ticked
// by the caller (clockTick), so the per-cycle loop can skip the call
// entirely on non-pulsed cycles. The divider is free-running, even while
// the SM is disabled. An instruction written to SMx_INSTR executes at
// sys_clk and ignores it, so a stalled forced instruction completes on any
// cycle, before another SMx_INSTR write can replace it (piolib's SetX
// followed by SetY).
func (s *pioSM) tickPulsed(pulsed bool) {
	if s.stalled && s.stallSource == pioSourceForced {
		s.resumeStalled()
		return
	}
	if !s.enabled {
		return
	}
	if !pulsed {
		return
	}
	s.applySticky()
	if s.delay > 0 {
		s.autoPullBetween()
		s.delay--
		return
	}
	if s.stalled {
		s.resumeStalled()
		return
	}

	instr := s.p.mem[s.pc]
	source := pioSourceMemory
	if s.execPending {
		instr = s.execInstr
		source = pioSourceExec
		s.execPending = false
	}
	s.attemptInstruction(instr, source)
}

// resumeStalled retries the instruction that stalled on the previous cycle and
// completes it once the resource it waits for is available.
func (s *pioSM) resumeStalled() {
	if !isPIOOut(s.stallInstr) && !isPIOPull(s.stallInstr) {
		s.autoPullBetween()
	}
	if !s.resumeStall() {
		return
	}
	source, instr := s.stallSource, s.stallInstr
	s.stalled = false
	s.stallKind = pioStallNone
	s.execStalled = false
	s.p.forced &^= 1 << uint(s.idx)
	// Side-set only takes place on the first cycle of an instruction, even
	// when the instruction stalls; do not re-apply it on completion.
	s.finishInstruction(instr, source)
}

func (s *pioSM) attemptInstruction(instr uint16, source uint8) {
	s.instructionSource = source
	s.pcSet = false
	ok := s.execute(instr)
	// Main pin writes happen in execute; side-set has priority and also
	// applies immediately when the instruction stalls.
	s.applySide(instr)
	if !ok {
		if !s.stalled {
			s.beginStall(pioStallWait, instr, source)
		}
		if source == pioSourceForced {
			s.execStalled = true
			s.execPending = false // a stalled forced instruction overwrites the EXEC latch
		}
		if !isPIOOut(instr) && !isPIOPull(instr) {
			s.autoPullBetween()
		}
		return
	}
	s.finishInstruction(instr, source)
}

func (s *pioSM) finishInstruction(instr uint16, source uint8) {
	delay := s.instructionDelay(instr)
	if source == pioSourceForced || isPIOExec(instr) {
		delay = 0
	}
	s.delay = delay
	if source == pioSourceMemory && !s.pcSet {
		s.advance()
	}
	if !isPIOOut(instr) {
		s.autoPullBetween()
	}
}

func isPIOOut(instr uint16) bool { return instr>>13 == 3 }

func isPIOPull(instr uint16) bool {
	return instr>>13 == 4 && instr&0x80 != 0 && instr&0x10 == 0
}

func isPIOExec(instr uint16) bool {
	if instr>>13 == 3 {
		return (instr>>5)&7 == 7
	}
	return instr>>13 == 5 && (instr>>5)&7 == 4
}

func (s *pioSM) beginStall(kind uint8, instr uint16, source uint8) {
	if s.stalled {
		return
	}
	s.stalled = true
	s.stallKind = kind
	s.stallInstr = instr
	s.stallDelay = s.instructionDelay(instr)
	s.stallSource = source
	s.decodeStallFast(kind, instr)
}

// decodeStallFast pre-decodes the stall condition so the per-cycle blocked
// check is a couple of loads instead of a fresh instruction decode.
func (s *pioSM) decodeStallFast(kind uint8, instr uint16) {
	s.stallFastValid = false
	s.waitIRQBlock = nil
	s.waitIRQBit = 0
	s.stallFastNoSticky = !s.sticky() || (s.stickyLevelMask == 0 && s.stickyDirMask == 0)
	s.stallFastNoSide = s.stallFastNoSticky &&
		(!s.autopull() || s.outCount < s.pullThresh())
	switch kind {
	case pioStallWait:
		s.waitPol = instr&(1<<7) != 0
		index := int(instr & 0x1F)
		switch int(instr>>5) & 3 {
		case 0:
			s.waitInRange = true
			s.waitPinOffset(index)
		case 1:
			s.waitInRange = index < s.inCountPins()
			s.waitPinOffset(int((s.pinctrl>>15)&0x1F) + index)
		case 2:
			flag := index & 7
			p := s.p
			switch (index >> 3) & 3 {
			case 2:
				flag = (flag &^ 3) | ((flag + s.idx) & 3)
			case 1:
				p = s.p.chip.pio[(s.p.id+2)%3]
			case 3:
				p = s.p.chip.pio[(s.p.id+1)%3]
			}
			if p == nil {
				return
			}
			s.waitIRQBlock, s.waitIRQBit = p, 1<<uint(flag)
		default:
			s.waitInRange = true
			s.waitPinOffset(int((s.execctrl>>24)&0x1F) + index)
		}
		s.stallFastValid = true
	case pioStallIRQ:
		if int(instr>>5)&7 != 1 {
			return
		}
		index := int(instr & 0x1F)
		flag := index & 7
		p := s.p
		switch (index >> 3) & 3 {
		case 1:
			p = s.p.chip.pio[(s.p.id+2)%3]
		case 2:
			flag = (flag &^ 3) | ((flag + s.idx) & 3)
		case 3:
			p = s.p.chip.pio[(s.p.id+1)%3]
		}
		if p == nil {
			return
		}
		s.waitIRQBlock, s.waitIRQBit = p, 1<<uint(flag)
		s.stallFastValid = true
	case pioStallPush, pioStallInPush:
		s.stallFastValid = true
	case pioStallPull, pioStallOutRefill:
		// stallBlocked re-reads txN/outCount live for these kinds: the
		// refill pop in execOut happens while already stalled (beginStall
		// is a no-op then), so a decode-time snapshot would go stale.
		s.stallFastValid = true
	}
}

func (s *pioSM) waitPinOffset(offset int) {
	offset &= 31
	s.waitPin = s.p.gpioBaseVal + offset
	s.waitBypassBit = 1 << uint(offset)
}

func (s *pioSM) resumeStall() bool {
	switch s.stallKind {
	case pioStallWait:
		return s.execWait(s.stallInstr)
	case pioStallIRQ:
		return s.execIrq(s.stallInstr)
	case pioStallPush:
		if s.rxFull() {
			return false
		}
		s.pushRx(s.isr)
		s.isr = 0
		s.inCount = 0
		return true
	case pioStallPull:
		if s.txN == 0 {
			s.p.fdebug |= 1 << uint(24+s.idx) // TXSTALL
			return false
		}
		s.osr, _ = s.popTx()
		s.outCount = 0
		return true
	case pioStallOutRefill:
		// The refill happens on the first resume and the shift completes on
		// the next one, when the TX FIFO is already empty again. Let execOut
		// decide between shifting and stalling.
		return s.execOut(s.stallInstr)
	case pioStallInPush:
		if s.rxFull() {
			return false
		}
		s.pushRx(s.isr)
		s.isr = 0
		s.inCount = 0
		return true
	default:
		return true
	}
}

// autoPullBetween performs the asynchronous refill allowed on non-OUT cycles.
func (s *pioSM) autoPullBetween() {
	if !s.autopull() || s.outCount < s.pullThresh() {
		return
	}
	if v, ok := s.popTx(); ok {
		s.osr = v
		s.outCount = 0
	}
}

func (s *pioSM) forceInstruction(instr uint16) {
	s.clearPark()
	s.applySticky()
	bit := uint8(1) << uint(s.idx)
	s.p.forced &^= bit
	if instr == 0xA042 && s.execStalled { // NOP clears a stalled forced instruction
		s.stalled = false
		s.stallKind = pioStallNone
		s.execStalled = false
		return
	}
	if s.stalled {
		s.stalled = false
		s.stallKind = pioStallNone
		s.execStalled = false
	}
	s.attemptInstruction(instr, pioSourceForced)
	if s.stalled && s.stallSource == pioSourceForced {
		// Tick this SM at sys_clk until the stalled instruction completes.
		// This also covers an enabled SM that firmware disables while the
		// forced instruction is still waiting for its resource.
		s.p.forced |= bit
	}
}

func (s *pioSM) advance() {
	if s.pc == uint8((s.execctrl>>12)&0x1F) {
		s.pc = uint8((s.execctrl >> 7) & 0x1F)
	} else {
		s.pc = (s.pc + 1) & 0x1F
	}
}

// refreshSideCache decodes the side-set and delay shapes from PINCTRL/
// EXECCTRL. PINCTRL.SIDESET_COUNT counts field MSBs including the optional
// enable bit (EXECCTRL.SIDE_EN), so opt leaves count-1 data bits below the
// enable bit at instruction bit 12.
func (s *pioSM) refreshSideCache() {
	sc := int((s.pinctrl >> 29) & 7)
	s.sideSC = sc
	s.sideOpt = s.execctrl&(1<<30) != 0
	s.sideBase = int((s.pinctrl >> 10) & 0x1F)
	s.sideDirs = s.execctrl&(1<<29) != 0
	s.sideCount = sc
	if s.sideOpt {
		s.sideCount = max(0, sc-1)
	}
	if s.sideCount > 0 {
		s.sideValMsk = 1<<uint(s.sideCount) - 1
	} else {
		s.sideValMsk = 0
	}
	if sc >= 5 {
		s.delayMask = 0
	} else {
		s.delayMask = 1<<uint(5-sc) - 1
	}
}

func (s *pioSM) sideSet(instr uint16) (base, count int, v uint32, dirs, enabled bool) {
	if s.sideCount == 0 {
		return 0, 0, 0, false, false
	}
	if s.sideOpt {
		enabled = instr>>12&1 != 0
		if enabled {
			v = uint32(instr>>uint(13-s.sideSC)) & s.sideValMsk
		}
	} else {
		enabled = true
		v = uint32(instr>>uint(13-s.sideSC)) & s.sideValMsk
	}
	return s.sideBase, s.sideCount, v, s.sideDirs, enabled
}

func (s *pioSM) applySide(instr uint16) {
	base, count, v, dirs, enabled := s.sideSet(instr)
	if !enabled {
		s.sideLastValid = false
		return
	}
	if s.sideLastValid && s.sideLastBase == base && s.sideLastCount == count &&
		s.sideLastV == v && s.sideLastDirs == dirs {
		return
	}
	s.writePinRange(base, count, v, dirs)
	s.sideLastValid = true
	s.sideLastBase, s.sideLastCount = base, count
	s.sideLastV, s.sideLastDirs = v, dirs
}

func (s *pioSM) instructionDelay(instr uint16) int {
	// The delayMask is precomputed in refreshSideCache: the count is
	// inclusive of the opt enable bit, so the delay is the low 5-count
	// field bits in both modes, and zero when the count reaches 5.
	return int(instr>>8) & s.delayMask
}

// fusedPulse is one pulse of a fused line schedule: the side-set value
// driven at that pulse, an IRQ flag to set (or -1), and the
// architectural pc/x snapshot just before the pulse executes (for
// exact bail sync: pcBefore/xBefore are the state at pulse start).
type fusedPulse struct {
	sideV    uint32
	irqFlag  int
	pcBefore uint8
	xBefore  uint32
}

// hsyncSched is one full wrap iteration of a side-set metronome SM
// (the hsync shape): counted NOP/JMP segments with constant side
// values, optional IRQ-set instructions between segments. Built by
// hsyncSchedule and cached per SM keyed by (fuseGen, y, wrap bounds).
type hsyncSched struct {
	pulses []fusedPulse
	gen    uint64
	y      uint32
	initX  uint32 // s.x at build time (cache key: bail snapshots assume it)
	endX   uint32 // x after the last pulse (wrap back to bottom)
	bottom int
	top    int
}

// isPIOAllNOP reports the NOP encoding (MOV Y,Y with op 0).
func isPIOAllNOP(instr uint16) bool {
	return instr>>13 == 5 && (instr>>5)&7 == 2 && (instr>>3)&3 == 0 && instr&7 == 2
}

// hsyncSchedule extracts the line schedule if this SM's wrap loop has
// the metronome shape: segments of [SET X,n | MOV X,Y] setup followed
// by (NOP, JMP X--)*count pulse pairs, IRQ-set instructions, and
// straight-line NOPs — every instruction zero-delay with a constant
// side-set value (value mode, dirs off). Returns nil for any other
// shape. The schedule is cached on the SM and rebuilt only when the
// fuse generation or Y changes.
func (s *pioSM) hsyncSchedule() *hsyncSched {
	p := s.p
	bottom := int((s.execctrl >> 7) & 0x1F)
	top := int((s.execctrl >> 12) & 0x1F)
	if bottom > top || top >= 32 || s.sideCount == 0 {
		return nil
	}
	if c := s.hsSched; c != nil && c.gen == p.fuseGen && c.y == s.y && c.initX == s.x && c.bottom == bottom && c.top == top {
		return c
	}
	sideOf := func(instr uint16) (uint32, bool) {
		base, count, v, dirs, enabled := s.sideSet(instr)
		if !enabled || dirs || base != s.sideBase || count != s.sideCount {
			return 0, false
		}
		if s.instructionDelay(instr) != 0 {
			return 0, false
		}
		return v, true
	}
	var pulses []fusedPulse
	simX := s.x
	for pc := bottom; pc <= top; {
		w := p.mem[pc]
		kind := w >> 13
		switch {
		case kind == 7 && (w>>5)&7 == 1 || kind == 5 && (w>>5)&7 == 1 && (w>>3)&3 == 0 && w&7 == 2:
			// SET X,n or MOV X,Y setup, then (NOP, JMP X--)* pairs.
			setupSide, ok := sideOf(w)
			if !ok || pc+2 > top {
				return nil
			}
			nopW, jmpW := p.mem[pc+1], p.mem[pc+2]
			if !isPIOAllNOP(nopW) || jmpW>>13 != 0 || (jmpW>>5)&7 != 2 || int(jmpW&0x1F) != pc+1 {
				return nil
			}
			nopSide, ok1 := sideOf(nopW)
			jmpSide, ok2 := sideOf(jmpW)
			if !ok1 || !ok2 {
				return nil
			}
			count := int(w & 0x1F)
			if kind == 5 {
				count = int(s.y)
			}
			pulses = append(pulses, fusedPulse{sideV: setupSide, irqFlag: -1, pcBefore: uint8(pc), xBefore: simX})
			if kind == 5 {
				simX = s.y
			} else {
				simX = uint32(w & 0x1F)
			}
			for i := 0; i < count+1; i++ {
				pulses = append(pulses, fusedPulse{sideV: nopSide, irqFlag: -1, pcBefore: uint8(pc + 1), xBefore: simX})
				pulses = append(pulses, fusedPulse{sideV: jmpSide, irqFlag: -1, pcBefore: uint8(pc + 2), xBefore: simX})
				simX--
			}
			pc += 3
		case kind == 6 && (w>>5)&7 == 0:
			// IRQ set (nowait): self-block flag only in this template.
			sideV, ok := sideOf(w)
			if !ok {
				return nil
			}
			idx := int(w & 0x1F)
			if mode := (idx >> 3) & 3; mode != 0 {
				return nil
			}
			pulses = append(pulses, fusedPulse{sideV: sideV, irqFlag: idx & 7, pcBefore: uint8(pc), xBefore: simX})
			pc++
		case isPIOAllNOP(w):
			sideV, ok := sideOf(w)
			if !ok {
				return nil
			}
			pulses = append(pulses, fusedPulse{sideV: sideV, irqFlag: -1, pcBefore: uint8(pc), xBefore: simX})
			pc++
		default:
			return nil
		}
	}
	sched := &hsyncSched{pulses: pulses, gen: p.fuseGen, y: s.y, initX: s.x, endX: simX, bottom: bottom, top: top}
	s.hsSched = sched
	return sched
}

// pulseCycle returns the absolute cycle of pulse k (0-indexed) of a
// line starting just after cycle from with divider accumulator acc0
// (the state after from's clockTick): the first cycle whose +256
// increment reaches (k+1)*divThr.
func pulseCycle(from, acc0, divThr uint64, k int) uint64 {
	need := uint64(k+1)*divThr - acc0
	return from + (need+255)/256
}

// ---- pin access ----

// gpioBase is the block-wide PIO GPIO base (PIO_GPIOBASE, values 0 or 16).
// On RP2350B it shifts PIO's 32-pin window to GPIO 16..47. The value is
// cached in gpioBaseVal (kept in step by the GPIOBASE write path, reset and
// snapshot restore) because pin access reads it per pin.
func (p *pioBlock) gpioBase() int { return p.gpioBaseVal }

// pinAt maps a PIO pin offset to a system GPIO using GPIOBASE.
func (p *pioBlock) pinAt(offset int) int { return p.gpioBase() + (offset & 31) }

func (s *pioSM) writePinRange(base, count int, v uint32, dirs bool) {
	if count <= 0 {
		return
	}
	if count >= 32 {
		s.writePinMask(base, ^uint32(0), v, dirs)
		return
	}
	s.writePinMask(base, 1<<uint(count)-1, v, dirs)
}

// writePinMaskBulk is the level-write fast path for writePinMask: when
// every pin in the mask is routed to this PIO block (the streaming case:
// a 16-bit pixel word per PCLK), update the output latch in bulk and fire
// change notifications only for pins whose resolved level actually flipped.
// It reports false when any pin needs the per-pin path (routed elsewhere, or
// owned by a peripheral level override), leaving the latches untouched.
func (s *pioSM) writePinMaskBulk(base int, mask, v uint32) bool {
	p := s.p
	pins64 := uint64(bits.RotateLeft32(mask, base&31)) << uint(p.gpioBaseVal)
	if pins64&^p.chip.Pins.pioPinsMask[p.id] != 0 {
		return false
	}
	pins := p.chip.Pins
	if pins.LevelOverride != nil && (!pins.LevelOverridePWM || pins.pwmPins&pins64 != 0) {
		return false
	}
	val64 := uint64(bits.RotateLeft32(v, base&31)) << uint(p.gpioBaseVal)
	p.outVal = p.outVal&^pins64 | val64&pins64
	oldOut := pins.Out
	pins.Out = oldOut&^pins64 | val64&pins64
	if pins.Out != oldOut {
		pins.pinsGen++
	}
	if pins.OnChange != nil || pins.irqChange != nil || len(pins.changeListeners) != 0 {
		// Only a pin the pad actually drives (OE set, not isolated, not
		// output-disabled) changes on the wire when its latch flips; the
		// override-owned pins were excluded above.
		changed := (oldOut ^ pins.Out) & pins.OE &^ pins.padISO &^ pins.padOD & pins64 & pins.watchedMask64()
		for changed != 0 {
			pin := bits.TrailingZeros64(changed)
			changed &^= 1 << uint(pin)
			pins.fireChange(pin, pins.Out&(1<<uint(pin)) != 0)
		}
	}
	return true
}

func (s *pioSM) writePinMask(base int, mask, v uint32, dirs bool) {
	if !dirs {
		if s.writePinMaskBulk(base, mask, v) {
			return
		}
	}
	pioBase := s.p.gpioBaseVal
	for mask != 0 {
		i := bits.TrailingZeros32(mask)
		mask &= mask - 1
		pin := pioBase + ((base + i) & 31)
		bit := uint64(1) << uint(pin)
		val := v&(1<<uint(i)) != 0
		if dirs {
			if val {
				s.p.outOE |= bit
			} else {
				s.p.outOE &^= bit
			}
		} else {
			if val {
				s.p.outVal |= bit
			} else {
				s.p.outVal &^= bit
			}
		}
		if int(s.p.chip.Pins.Func[pin]) != int(pioFuncSel(s.p.id)) {
			continue
		}
		if dirs {
			s.p.chip.Pins.setOE(pin, val)
		} else {
			s.p.chip.Pins.setOutput(pin, val)
		}
	}
}

func (s *pioSM) pinMask(base, count int) uint32 {
	if count <= 0 {
		return 0
	}
	if count >= 32 {
		return ^uint32(0)
	}
	// The pin range wraps through the 32-pin window like pinAt does; a plain
	// shift would truncate a range crossing bit 31.
	return bits.RotateLeft32(1<<uint(count)-1, base&31)
}

// sideMask is the configured side-set pin window in PIO pin space. It does
// not depend on the instruction, only on PINCTRL.
func (s *pioSM) sideMask() uint32 {
	if s.sideCount == 0 {
		return 0
	}
	return s.pinMask(s.sideBase, s.sideCount)
}

// noteMainMask drops the side-set cache when a main or sticky pin write can
// overwrite one of its pins. Side-set has priority over the main instruction
// effects, so applySide must re-drive on the next instruction.
func (s *pioSM) noteMainMask(mask uint32) {
	if mask&s.sideMask() != 0 {
		s.sideLastValid = false
	}
}

func (s *pioSM) writeMainRange(base, count int, v uint32, dirs bool) {
	mask := s.pinMask(base, count)
	s.noteMainMask(mask)
	s.writePinRange(base, count, v, dirs)
	if !s.sticky() {
		return
	}
	// v is aligned to bit 0 of the range while the sticky latch is applied at
	// offset 0 with the pre-shifted mask, so rotate it into pin positions.
	v = bits.RotateLeft32(v, base&31)
	if dirs {
		s.stickyDirMask = mask
		s.stickyDirVal = v & mask
	} else {
		s.stickyLevelMask = mask
		s.stickyLevelVal = v & mask
	}
}

func (s *pioSM) applySticky() {
	if !s.sticky() {
		return
	}
	s.noteMainMask(s.stickyLevelMask | s.stickyDirMask)
	if s.stickyLevelMask != 0 {
		s.writePinMask(0, s.stickyLevelMask, s.stickyLevelVal, false)
	}
	if s.stickyDirMask != 0 {
		s.writePinMask(0, s.stickyDirMask, s.stickyDirVal, true)
	}
}

func (s *pioSM) clearSticky() {
	s.noteMainMask(s.stickyLevelMask | s.stickyDirMask)
	if s.stickyLevelMask != 0 {
		s.writePinMask(0, s.stickyLevelMask, 0, false)
	}
	if s.stickyDirMask != 0 {
		s.writePinMask(0, s.stickyDirMask, 0, true)
	}
	s.stickyLevelMask, s.stickyLevelVal = 0, 0
	s.stickyDirMask, s.stickyDirVal = 0, 0
}

func (s *pioSM) deassertSticky(dirs bool) {
	if dirs {
		s.noteMainMask(s.stickyDirMask)
		if s.stickyDirMask != 0 {
			s.writePinMask(0, s.stickyDirMask, 0, true)
		}
		s.stickyDirMask, s.stickyDirVal = 0, 0
		return
	}
	s.noteMainMask(s.stickyLevelMask)
	if s.stickyLevelMask != 0 {
		s.writePinMask(0, s.stickyLevelMask, 0, false)
	}
	s.stickyLevelMask, s.stickyLevelVal = 0, 0
}

func (s *pioSM) writeOutRange(base, count int, v uint32, dirs bool) {
	if s.execctrl&(1<<18) != 0 && v&(1<<uint((s.execctrl>>19)&0x1F)) == 0 {
		if s.sticky() {
			s.deassertSticky(dirs)
		}
		return
	}
	s.writeMainRange(base, count, v, dirs)
}

func (s *pioSM) readPin(offset int) bool {
	offset &= 31
	pin := s.p.pinAt(offset)
	if s.p.inputBypass&(1<<uint(offset)) != 0 {
		return s.p.chip.Pins.PadInput(pin)
	}
	return s.p.inputSync2&(1<<uint(pin)) != 0
}

func (s *pioSM) readPins(base int) uint32 { return s.readPinsN(base, 32) }

func (s *pioSM) readPinsN(base, count int) uint32 {
	if count <= 0 {
		return 0
	}
	if count > 32 {
		count = 32
	}
	pioBase := s.p.gpioBase()
	bypass := s.p.inputBypass
	sync2 := s.p.inputSync2
	var v uint32
	for i := range count {
		offset := (base + i) & 31
		pin := pioBase + offset
		level := sync2&(1<<uint(pin)) != 0
		if bypass&(1<<uint(offset)) != 0 {
			level = s.p.chip.Pins.PadInput(pin)
		}
		if level {
			v |= 1 << uint(i)
		}
	}
	return v
}

func (s *pioSM) inCountPins() int {
	n := int(s.shiftctrl & 0x1F)
	if n == 0 {
		return 32
	}
	return n
}

func (s *pioSM) outCountPins() int {
	// PINCTRL.OUT_COUNT is 0..32 inclusive; 0 means no pins.
	return int((s.pinctrl >> 20) & 0x3F)
}

// ---- execution ----

func (s *pioSM) execute(instr uint16) bool {
	switch instr >> 13 {
	case 0: // JMP
		s.execJmp(instr)
	case 1: // WAIT
		return s.execWait(instr)
	case 2: // IN
		return s.execIn(instr)
	case 3: // OUT
		return s.execOut(instr)
	case 4: // PUSH / PULL / MOV RX FIFO
		if instr&0x10 != 0 { // MOV RX FIFO (PUT and GET)
			s.execMovFIFO(instr)
			return true
		}
		return s.execPushPull(instr)
	case 5: // MOV
		s.execMov(instr)
	case 6: // IRQ
		return s.execIrq(instr)
	case 7: // SET
		s.execSet(instr)
	}
	return true
}

func (s *pioSM) execJmp(instr uint16) {
	cond := int(instr>>5) & 7
	addr := uint8(instr & 0x1F)
	jump := false
	switch cond {
	case 0:
		jump = true
	case 1:
		jump = s.x == 0
	case 2:
		jump = s.x != 0
		s.x--
	case 3:
		jump = s.y == 0
	case 4:
		jump = s.y != 0
		s.y--
	case 5:
		jump = s.x != s.y
	case 6:
		jump = s.readPin(int((s.execctrl >> 24) & 0x1F))
	case 7:
		jump = s.outCount < s.pullThresh()
	}
	if jump {
		s.pc = addr
		s.pcSet = true
	}
}

func (s *pioSM) execWait(instr uint16) bool {
	pol := instr&(1<<7) != 0
	src := int(instr>>5) & 3
	index := int(instr & 0x1F)
	var level bool
	switch src {
	case 0: // GPIO is the 5-bit index into the block's GPIOBASE window
		level = s.readPin(index)
	case 1: // PIN is relative to IN_BASE and masked by IN_COUNT
		if index < s.inCountPins() {
			level = s.readPin(int((s.pinctrl>>15)&0x1F) + index)
		}
	case 2: // IRQ
		mode := (index >> 3) & 3
		flag := index & 7
		p := s.p
		switch mode {
		case 2: // relative to this state machine
			flag = (flag &^ 3) | ((flag + s.idx) & 3)
		case 1: // previous PIO block
			p = s.p.chip.pio[(s.p.id+2)%3]
		case 3: // next PIO block
			p = s.p.chip.pio[(s.p.id+1)%3]
		}
		if p == nil {
			return false
		}
		if (p.irqVisible()&(1<<uint(flag)) != 0) != pol {
			return false
		}
		if pol {
			p.clearIRQFlags(1<<uint(flag), s.p.irqStamp)
			p.bumpIRQGen()
			p.block.regs[0x30/4] = p.irq
			p.updateIRQ()
		}
		return true
	case 3: // JMPPIN plus an offset of 0..3, modulo 32
		level = s.readPin(int((s.execctrl>>24)&0x1F) + index)
	}
	return level == pol
}

func (s *pioSM) inSource(src int) uint32 {
	switch src {
	case 0:
		return s.readPinsN(int((s.pinctrl>>15)&0x1F), s.inCountPins())
	case 1:
		return s.x
	case 2:
		return s.y
	case 3:
		return 0
	case 6:
		return s.isr
	case 7:
		return s.osr
	}
	return 0
}

func (s *pioSM) execIn(instr uint16) bool {
	count := int(instr & 0x1F)
	if count == 0 {
		count = 32
	}
	v := s.inSource(int(instr>>5) & 7)
	s.isr = shiftIn(s.isr, v, count, s.inShiftRight())
	s.inCount = min(s.inCount+count, 32)
	if s.autopush() && s.inCount >= s.pushThresh() {
		if s.rxFull() {
			s.p.fdebug |= 1 << uint(s.idx) // RXSTALL
			s.beginStall(pioStallInPush, instr, s.instructionSource)
			return false
		}
		s.pushRx(s.isr)
		s.isr = 0
		s.inCount = 0
	}
	return true
}

func shiftIn(cur, data uint32, n int, right bool) uint32 {
	if n >= 32 {
		return data
	}
	data &= 1<<uint(n) - 1
	if right {
		return cur>>uint(n) | data<<uint(32-n)
	}
	return cur<<uint(n) | data
}

// shiftOutValue shifts count bits out of OSR (non-sticky path) and
// advances outCount, returning the shifted-out value.
func (s *pioSM) shiftOutValue(count int, right bool) uint32 {
	var v uint32
	if right {
		if count >= 32 {
			v, s.osr = s.osr, 0
		} else {
			v = s.osr & (1<<uint(count) - 1)
			s.osr >>= uint(count)
		}
	} else {
		if count >= 32 {
			v, s.osr = s.osr, 0
		} else {
			v = s.osr >> uint(32-count)
			s.osr <<= uint(count)
		}
	}
	s.outCount = min(s.outCount+count, 32)
	return v
}

func (s *pioSM) execOut(instr uint16) bool {
	count := int(instr & 0x1F)
	if count == 0 {
		count = 32
	}
	dest := int(instr>>5) & 7
	right := s.outShiftRight()
	sticky := s.sticky()

	if s.autopull() && s.outCount >= s.pullThresh() {
		if v, ok := s.popTx(); ok {
			s.osr = v
			s.outCount = 0
		} else {
			s.p.fdebug |= 1 << uint(24+s.idx) // TXSTALL
		}
		// Hardware cannot fill an empty OSR and OUT it in the same cycle.
		s.beginStall(pioStallOutRefill, instr, s.instructionSource)
		return false
	}
	if !s.autopull() && s.outCount >= 32 {
		// Intentional TinyGo compatibility: SetX/SetY push a word and execute
		// OUT X/Y,32 with autopull disabled. Retain only this permissive refill.
		if v, ok := s.popTx(); ok {
			s.osr = v
			s.outCount = 0
		}
	}

	var v uint32
	if sticky && count < 32 {
		if right {
			v = s.osr & (1<<uint(count) - 1)
		} else {
			v = s.osr >> uint(32-count)
		}
		s.outCount = min(s.outCount+count, 32)
	} else {
		v = s.shiftOutValue(count, right)
	}

	switch dest {
	case 0: // PINS
		s.writeOutRange(int(s.pinctrl&0x1F), s.outCountPins(), v, false)
	case 1:
		s.x = v
	case 2:
		s.y = v
	case 3:
	case 4: // PINDIRS
		s.writeOutRange(int(s.pinctrl&0x1F), s.outCountPins(), v, true)
	case 5: // PC
		s.pc = uint8(v & 0x1F)
		s.pcSet = true
	case 6: // ISR also sets the input shift counter
		s.isr = v
		s.inCount = count
	case 7: // EXEC executes on the next enabled SM cycle
		s.execPending = true
		s.execInstr = uint16(v)
	}

	if s.autopull() && s.outCount >= s.pullThresh() {
		if next, ok := s.popTx(); ok {
			s.osr = next
			s.outCount = 0
		}
	}
	return true
}

func (s *pioSM) execMovFIFO(instr uint16) {
	index := uint32(instr & 7)
	if instr&(1<<3) == 0 {
		index = s.y & 7
	}
	index &= 3
	if instr&(1<<7) == 0 { // mov rxfifo[index], isr
		if !s.rxPut() {
			s.p.chip.CPU0.Halt("PIO PUT without FJOIN_RX_PUT")
			return
		}
		s.rx[index] = s.isr
		return
	}
	if !s.rxGet() {
		s.p.chip.CPU0.Halt("PIO GET without FJOIN_RX_GET")
		return
	}
	s.osr = s.rx[index]
	s.outCount = 0
}

func (s *pioSM) execPushPull(instr uint16) bool {
	if instr&0x80 == 0 { // PUSH
		ifFull := instr&0x40 != 0
		block := instr&0x20 != 0
		if ifFull && s.inCount < s.pushThresh() {
			return true
		}
		if s.rxFull() {
			s.p.fdebug |= 1 << uint(s.idx) // RXSTALL
			if block {
				s.beginStall(pioStallPush, instr, s.instructionSource)
				return false
			}
			// Nonblocking PUSH drops the data but still clears the ISR.
			s.isr = 0
			s.inCount = 0
			return true
		}
		s.pushRx(s.isr)
		s.isr = 0
		s.inCount = 0
		return true
	}

	// PULL
	ifEmpty := instr&0x40 != 0
	block := instr&0x20 != 0
	if s.autopull() && s.outCount == 0 {
		return true // barrier: the OSR is already full
	}
	if ifEmpty && s.outCount < s.pullThresh() {
		return true
	}
	if s.txN == 0 {
		if block {
			s.p.fdebug |= 1 << uint(24+s.idx) // TXSTALL
			s.beginStall(pioStallPull, instr, s.instructionSource)
			return false
		}
		s.osr = s.x
		s.outCount = 0
		return true
	}
	s.osr, _ = s.popTx()
	s.outCount = 0
	return true
}

func (s *pioSM) execMov(instr uint16) {
	dst := int(instr>>5) & 7
	op := int(instr>>3) & 3
	src := int(instr) & 7
	var v uint32
	switch src {
	case 0:
		v = s.readPinsN(int((s.pinctrl>>15)&0x1F), s.inCountPins())
	case 1:
		v = s.x
	case 2:
		v = s.y
	case 3:
		v = 0
	case 5: // STATUS
		v = s.movStatus()
	case 6:
		v = s.isr
	case 7:
		v = s.osr
	}
	switch op {
	case 1:
		v = ^v
	case 2:
		v = bits.Reverse32(v)
	case 3:
		s.p.chip.CPU0.Halt("unsupported PIO MOV operation")
		return
	}
	switch dst {
	case 0: // PINS
		s.writeMainRange(int(s.pinctrl&0x1F), s.outCountPins(), v, false)
	case 1:
		s.x = v
	case 2:
		s.y = v
	case 3: // PINDIRS (RP2350)
		s.writeMainRange(int(s.pinctrl&0x1F), s.outCountPins(), v, true)
	case 4: // EXEC
		s.execPending = true
		s.execInstr = uint16(v)
	case 5: // PC
		s.pc = uint8(v & 0x1F)
		s.pcSet = true
	case 6:
		s.isr = v
		s.inCount = 0
	case 7:
		s.osr = v
		s.outCount = 0
	}
}

func (s *pioSM) movStatus() uint32 {
	sel := (s.execctrl >> 5) & 3
	n := (s.execctrl >> 0) & 0x1F
	switch sel {
	case 0: // TX FIFO level < N
		if uint32(s.txN) < n {
			return ^uint32(0)
		}
	case 1: // RX FIFO level < N
		if uint32(s.rxN) < n {
			return ^uint32(0)
		}
	case 2: // IRQ, optionally from the previous/next PIO block
		p := s.p
		flag := n & 7
		if n >= 8 && n < 16 {
			p = s.p.chip.pio[(s.p.id+2)%3]
		} else if n >= 16 && n < 24 {
			p = s.p.chip.pio[(s.p.id+1)%3]
		}
		if p != nil && p.irqVisible()&(1<<uint(flag)) != 0 {
			return ^uint32(0)
		}
	}
	return 0
}

func (s *pioSM) execIrq(instr uint16) bool {
	action := int(instr>>5) & 7
	index := int(instr & 0x1F)
	mode := (index >> 3) & 3
	flag := index & 7
	p := s.p
	switch mode {
	case 1:
		p = s.p.chip.pio[(s.p.id+2)%3]
	case 2:
		flag = (flag &^ 3) | ((flag + s.idx) & 3)
	case 3:
		p = s.p.chip.pio[(s.p.id+1)%3]
	}
	if p == nil {
		return false
	}
	switch action {
	case 0: // set
		p.setIRQFlags(1<<uint(flag), s.p.irqStamp)
		p.bumpIRQGen()
		p.block.regs[0x30/4] = p.irq
		p.updateIRQ()
	case 1: // set and wait for software to clear
		if s.stalled && s.stallKind == pioStallIRQ {
			return p.irqVisible()&(1<<uint(flag)) == 0
		}
		p.setIRQFlags(1<<uint(flag), s.p.irqStamp)
		p.bumpIRQGen()
		p.block.regs[0x30/4] = p.irq
		p.updateIRQ()
		s.beginStall(pioStallIRQ, instr, s.instructionSource)
		return false
	case 2, 3: // clear (Clear overrides Wait)
		p.clearIRQFlags(1<<uint(flag), s.p.irqStamp)
		p.bumpIRQGen()
		p.block.regs[0x30/4] = p.irq
		p.updateIRQ()
	}
	return true
}

func (s *pioSM) execSet(instr uint16) {
	dest := int(instr>>5) & 7
	v := uint32(instr & 0x1F)
	base := int((s.pinctrl >> 5) & 0x1F) // SET_BASE
	count := int((s.pinctrl >> 26) & 7)
	switch dest {
	case 0: // PINS
		s.writeMainRange(base, count, v, false)
	case 1:
		s.x = v
	case 2:
		s.y = v
	case 4: // PINDIRS
		s.writeMainRange(base, count, v, true)
	}
}

// ---- input synchronizers and block tick ----

// pioInputStable reports whether the cached input levels are still current.
// It is small enough to inline, so the per-cycle caller can skip both the
// padView computation and the pioInputLevels call when nothing changed.
func (c *Chip) pioInputStable() bool {
	p := c.Pins
	// A FUNCSEL=PWM pin only needs the cycle-resolution override while the
	// override can change. Override levels change only at counter pulses
	// (every divider period), so while a slice runs the cache stays valid
	// until the next pulse (pioPWMValidUntil, computed at recompute
	// time); any PWM register write bumps pwm.gen and any enable change
	// flips the enabled mask, both of which invalidate here. Pin-state
	// changes bump Pins.pinsGen (see io.go), collapsing the ten field
	// compares into one generation compare.
	pwmStatic := p.pwmPins == 0 ||
		(p.LevelOverridePWM && c.pwm != nil && (!c.pwm.busy() ||
			(c.pwm.gen == c.pioInputPWMGen && c.pwm.enabled == c.pioInputPWMEnabled &&
				c.Cycles < c.pioPWMValidUntil)))
	return c.pioInputValid && pwmStatic && c.pioInputPinsGen == p.pinsGen
}

// rawObs is one distinct observed input-level word and the virtual
// cycle whose pioInputLevels call first returned it.
type rawObs struct {
	cycle  uint64
	levels uint64
}

func (c *Chip) pioInputLevels() uint64 { return c.pioInputLevelsAt(c.Cycles) }

// pioInputLevelsAt is pioInputLevels with an explicit observation cycle
// for callers ticking at a frozen chip.Cycles (advancePIO/advanceBurst
// loops): the stamp is the virtual cycle being processed.
func (c *Chip) pioInputLevelsAt(obsCycle uint64) uint64 {
	p := c.Pins
	if c.pioInputStable() {
		return c.pioInputCacheLevels
	}
	out, oe, pulls := p.Out, p.OE, p.pullUpMask
	pwmPins := p.pwmPins
	if !c.pioInputValid {
		// Tests and board models may initialise pin arrays directly before
		// the first PIO tick. Normal firmware writes maintain the summaries.
		pulls, pwmPins = 0, 0
		for pin := range 48 {
			bit := uint64(1) << uint(pin)
			if p.PullUp[pin] {
				pulls |= bit
			}
			if p.Func[pin] == pwmFuncSel {
				pwmPins |= bit
			}
		}
	}
	out, oe, pulls = p.padView(out, oe, pulls|p.ExtPullUp)

	ext := p.ExtValid
	levels := (out & oe) | (p.ExtLevel &^ oe & ext) | (pulls &^ oe &^ ext)
	// A pad with input enable clear presents 0 to every peripheral input.
	levels &= p.padIE
	// PWM can change a driven level between microsecond ticks. Only those
	// pins need the cycle-resolution override; ordinary pins stay bit-parallel.
	if p.LevelOverride != nil {
		for pwmPins != 0 {
			pin := bits.TrailingZeros64(pwmPins)
			pwmPins &^= 1 << uint(pin)
			bit := uint64(1) << uint(pin)
			if p.isolated(pin) || p.padIE&bit == 0 || oe&bit == 0 {
				continue
			}
			if level, ok := p.LevelOverride(pin); ok {
				if level {
					levels |= bit
				} else {
					levels &^= bit
				}
			}
		}
	}
	c.pioInputValid = true
	c.pioInputPinsGen = p.pinsGen
	c.pioInputCacheLevels = levels
	c.logRawLevels(obsCycle, levels)
	// Bound the PWM-override validity: levels cannot change before the
	// next counter pulse of any enabled slice. divCounter counts down
	// to the pulse (a pulse fires on the tick after it reaches 0), so
	// the levels hold for cycles < Cycles+divCounter+1 per slice.
	c.pioInputPWMGen, c.pioInputPWMEnabled, c.pioPWMValidUntil = 0, 0, 0
	if c.pwm != nil && c.pwm.busy() {
		until := ^uint64(0)
		for m := c.pwm.enabled; m != 0; m &= m - 1 {
			i := bits.TrailingZeros16(m)
			if v := uint64(c.pwm.slices[i].divCounter) + 1; v < until {
				until = v
			}
		}
		c.pioInputPWMGen = c.pwm.gen
		c.pioInputPWMEnabled = c.pwm.enabled
		c.pioPWMValidUntil = c.Cycles + until
	}
	return levels
}

// logRawLevels appends a newly observed input-level word to the ring.
// A non-monotonic stamp (frozen-Cycles direct ticking) breaks the log:
// reconstruction is then unavailable and callers fall back to shifting.
func (c *Chip) logRawLevels(cycle, levels uint64) {
	if c.DisableSMFusion || c.rawLogBroken {
		return
	}
	if c.rawLogValid && levels == c.rawLastLevels {
		return
	}
	if c.rawLogValid && cycle == c.rawLastCycle {
		// Multiple writers in one cycle (a fused pulse plus a
		// companion tick): the final levels are the observation.
		c.rawLog[(c.rawHead-1+len(c.rawLog))%len(c.rawLog)].levels = levels
		c.rawLastLevels = levels
		return
	}
	if c.rawLogValid && cycle < c.rawLastCycle {
		c.rawLogBroken = true
		return
	}
	c.rawLog[c.rawHead] = rawObs{cycle: cycle, levels: levels}
	c.rawHead = (c.rawHead + 1) % len(c.rawLog)
	if c.rawCount < len(c.rawLog) {
		c.rawCount++
	}
	c.rawLastLevels = levels
	c.rawLastCycle = cycle
	c.rawLogValid = true
}

// levelsAtObs returns the observed levels in effect at cycle t: the
// last logged change at or before t (the oldest retained entry when t
// predates the ring).
func (c *Chip) levelsAtObs(t uint64) uint64 {
	for k := 1; k <= c.rawCount; k++ {
		e := c.rawLog[(c.rawHead-k+len(c.rawLog))%len(c.rawLog)]
		if e.cycle <= t {
			return e.levels
		}
	}
	return c.rawLog[(c.rawHead-c.rawCount+2*len(c.rawLog))%len(c.rawLog)].levels
}

// clearRawLog empties the observation ring (reset, snapshot restore).
func (c *Chip) clearRawLog() {
	c.rawHead = 0
	c.rawCount = 0
	c.rawLastLevels = 0
	c.rawLastCycle = 0
	c.rawLogValid = false
	c.rawLogBroken = false
}

// reconstructSync lazily rebuilds this block's synchronizer state for
// cycle now from the observation log, exactly as per-cycle syncInputs
// shifts would have produced it: sync1 = obs[now], sync2 = obs[now-1]
// on non-bypass pins and obs[now] on bypass pins. Returns false when
// the log is unavailable (broken or never started), leaving state alone.
func (p *pioBlock) reconstructSync(now uint64) bool {
	c := p.chip
	if c.rawLogBroken || !c.rawLogValid || now == 0 {
		return false
	}
	obsNow := c.levelsAtObs(now)
	obsPrev := c.levelsAtObs(now - 1)
	bypass := uint64(p.inputBypass) << uint(p.gpioBaseVal)
	sync2 := (obsPrev &^ bypass) | (obsNow & bypass)
	if p.inputSync2 != sync2 {
		p.inputGen++
		p.wakeGen++
	}
	p.inputSync1 = obsNow
	p.inputSync2 = sync2
	p.inputLast = obsNow
	return true
}

// syncInputs clocks the two-stage input synchronizer. Every PIO cycle shifts
// the sampled pin levels through the pipeline, so a pin that toggles on every
// cycle still reaches inputSync2 exactly one cycle after inputSync1. Pins
// marked in INPUT_SYNC_BYPASS take the raw level in both stages.
func (p *pioBlock) syncInputs(raw uint64) {
	bypass := uint64(p.inputBypass) << uint(p.gpioBaseVal)
	old1 := p.inputSync1
	old2 := p.inputSync2
	p.inputSync1 = raw
	p.inputSync2 = (old1 &^ bypass) | (raw & bypass)
	p.inputLast = raw
	if p.inputSync2 != old2 {
		p.inputGen++
		p.wakeGen++
	}
}

// stallBlocked reports this cycle whether a stalled SM provably cannot
// progress and the full tick() would have no side effect beyond advancing
// its clock divider. The condition is the one decoded at stall entry: a
// tick may be skipped only when that decode is still valid, when no sticky
// drive or autopull refill would have happened before the re-test, and
// when the decoded condition itself is still false. The wait is therefore
// re-evaluated every cycle and passes on the same cycle the full tick
// would have resumed it.
func (s *pioSM) stallBlocked() bool {
	if !s.stalled || s.delay != 0 || s.stallSource != pioSourceMemory ||
		!s.stallFastValid {
		return false
	}
	// PULL and OUT_REFILL are decided from live FIFO/OSR state (see
	// decodeStallFast), so they are exempt from the decode-time autopull
	// clause of stallFastNoSide; the sticky clause still applies because
	// skipping tickPulsed also skips its applySticky. Their only other
	// blocked-cycle side effect was the TXSTALL fdebug latch, which the
	// stall creators already set at stall entry.
	switch s.stallKind {
	case pioStallPull:
		return s.stallFastNoSticky && s.txN == 0
	case pioStallOutRefill:
		return s.stallFastNoSticky && s.autopull() &&
			s.outCount >= s.pullThresh() && s.txN == 0
	}
	if !s.stallFastNoSide {
		return false
	}
	switch s.stallKind {
	case pioStallWait:
		if s.waitIRQBlock != nil {
			return (s.waitIRQBlock.irqVisible()&s.waitIRQBit != 0) != s.waitPol
		}
		if s.p.inputBypass&s.waitBypassBit != 0 {
			return false // bypass pins read the raw pad; let tick() decide
		}
		level := s.waitInRange && s.p.inputSync2&(uint64(1)<<uint(s.waitPin)) != 0
		return level != s.waitPol
	case pioStallIRQ:
		return s.waitIRQBlock.irqVisible()&s.waitIRQBit != 0
	case pioStallPush, pioStallInPush:
		return s.rxFull()
	default:
		return false
	}
}

// parkKind reports which generation counter this SM's stall condition
// reads (see the generation counters on pioBlock), or wakeNone when the
// stall is not fast-decoded (then only a time wake applies).
func (s *pioSM) parkKind() (uint8, *pioBlock) {
	if !s.stalled || !s.stallFastValid {
		return wakeNone, nil
	}
	switch s.stallKind {
	case pioStallWait:
		if s.waitIRQBlock != nil {
			return wakeIRQ, s.waitIRQBlock
		}
		return wakeInput, nil
	case pioStallIRQ:
		if s.waitIRQBlock != nil {
			return wakeIRQ, s.waitIRQBlock
		}
	case pioStallPush, pioStallInPush:
		return wakeRX, nil
	case pioStallPull, pioStallOutRefill:
		return wakeTX, nil
	}
	return wakeNone, nil
}

// bumpIRQGen records an IRQ flag-word change on this block and wakes
// stamps on neighbouring blocks (cross-block WAIT IRQ waits).
func (p *pioBlock) bumpIRQGen() {
	p.irqGen++
	p.wakeGen++
	if p.chip != nil {
		if q := p.chip.pio[(p.id+1)%3]; q != nil {
			q.wakeGen++
		}
		if q := p.chip.pio[(p.id+2)%3]; q != nil {
			q.wakeGen++
		}
	}
}

// genPtr returns the generation counter a wake kind waits on, or nil
// for time-only wakes.
func (s *pioSM) genPtr(kind uint8, blk *pioBlock) *uint64 {
	switch kind {
	case wakeIRQ:
		if blk != nil {
			return &blk.irqGen
		}
	case wakeInput:
		return &s.p.inputGen
	case wakeTX:
		return &s.p.txGen
	case wakeRX:
		return &s.p.rxGen
	}
	return nil
}

// parkSM parks the SM until wakeCycle or until the generation it waits
// on changes, whichever comes first. The divider accumulator is frozen
// from this visit; wakeSM lazily advances it. now is the chip cycle at
// park time (for the wakeCycle delta); the tick stamp comes from the
// block's tickCount.
func (s *pioSM) parkSM(now, wakeCycle uint64) {
	s.parked = true
	s.p.parkedMask |= 1 << uint(s.idx)
	s.p.parkStampValid = false
	s.parkTick = s.p.tickCount
	s.wakeCycle = wakeCycle
	s.wakeKind, s.wakeBlock = s.parkKind()
	s.wakeGenPtr = s.genPtr(s.wakeKind, s.wakeBlock)
	if s.wakeGenPtr != nil {
		s.wakeGen = *s.wakeGenPtr
		// A same-tick IRQ set is hidden from WAIT reads by the
		// pre-cycle flag snapshot, so park against the generation
		// from before this tick: the next tick must wake and see it.
		if s.wakeKind == wakeIRQ && s.wakeBlock != nil && s.wakeBlock.irqTick {
			s.wakeGen = s.wakeBlock.irqGenBefore
		}
	}
	s.parkBudget = wakeCycle - now
}

// wakeDue reports whether a parked SM must be re-evaluated on this visit.
// The generation check comes first: event parks have wakeCycle=^0 and a
// huge visit budget, so time checks would always lose there.
func (s *pioSM) wakeDue(now uint64) bool {
	if s.wakeGenPtr != nil && *s.wakeGenPtr != s.wakeGen {
		return true
	}
	return now >= s.wakeCycle || s.p.tickCount-s.parkTick >= s.parkBudget
}

// wakeSM unparks the SM at a tick visit, advancing its divider
// accumulator to the start of the current cycle (the cycles strictly
// between park and now had no pulse, by construction of wakeCycle, or
// the wake is event-driven and clockTick below re-derives pulse state
// from the advanced acc).
func (s *pioSM) wakeSM() {
	if elapsed := s.p.tickCount - s.parkTick; elapsed > 0 {
		s.advanceClock(elapsed - 1)
	}
	s.unpark()
}

// clearPark unparks outside a tick visit (config writes, snapshot):
// the accumulator advances through the last completed cycle.
func (s *pioSM) clearPark() {
	if !s.parked {
		s.p.parkStampValid = false
		return
	}
	if elapsed := s.p.tickCount - s.parkTick; elapsed > 0 {
		s.advanceClock(elapsed)
	}
	s.unpark()
}

func (s *pioSM) unpark() {
	s.parked = false
	s.p.parkedMask &^= 1 << uint(s.idx)
	s.p.parkStampValid = false
	s.p.parkNextWake = 0 // Run pre-check conservatism: something is due
}

// cyclesToNextPulse returns the cycles from now (just after a clockTick
// that returned false, so acc itself is below divThr) until the next
// divider pulse: the first cycle whose +256 increment reaches divThr.
func (s *pioSM) cyclesToNextPulse() uint64 {
	thr := uint64(s.divThr)
	if thr <= 256 {
		return 1
	}
	rem := thr - uint64(s.acc)
	if rem == 0 {
		return 1
	}
	return (rem + 255) / 256
}

// jumpIdle reports whether every enabled SM is parked with no pending
// instruction delay, so a Run-loop jump over cycles cannot change any
// SM state except divider accumulators (advanced arithmetically).
func (p *pioBlock) jumpIdle() bool {
	for i := range p.sm {
		s := &p.sm[i]
		if s.enabled && (!s.parked || s.delay > 0) {
			return false
		}
	}
	return true
}

// jumpable is jumpIdle plus the not-yet-parked idle-stalled shape (a
// FIFO-blocked SM parks on its first tick; until then a one-cycle jump
// lands that tick). Delay-pending SMs are excluded either way because
// advanceCycles does not consume instruction delay.
func (p *pioBlock) jumpable() bool {
	if p.jumpIdle() {
		return true
	}
	if !p.idleStalled() {
		return false
	}
	for i := range p.sm {
		if p.sm[i].enabled && p.sm[i].delay > 0 {
			return false
		}
	}
	return true
}

func (p *pioBlock) tickWithInputs(raw uint64) {
	mask := p.active | p.clocking | p.forced
	settled := p.inputLast == raw && p.inputSync1 == p.inputSync2
	if mask == 0 && settled {
		// No SM to clock and the synchronizer has settled on the current
		// levels: syncing again would be the identity.
		return
	}
	if !settled {
		p.syncInputs(raw)
	}
	// With every state machine disabled only the free-running dividers of
	// non-unit clock dividers need advancing (and a forced instruction is
	// absent). Avoid the per-SM tick/park machinery: disabled SMs can never
	// drive pins, stall, or raise IRQs, and their pulse phase is exactly the
	// clockTick accumulator update below. Telemetry keeps the generic path.
	if p.active|p.forced == 0 && p.stats == nil {
		p.tickCount++
		for m := p.clocking; m != 0; m &= m - 1 {
			s := &p.sm[bits.TrailingZeros8(m)]
			if s.parked {
				continue
			}
			if s.divThr == 256 {
				s.acc = 0
			} else if s.acc += 256; s.acc >= s.divThr {
				s.acc -= s.divThr
			}
		}
		return
	}
	st := p.stats
	if st != nil {
		st.Calls++
	}
	p.tickCount++
	now := p.chip.Cycles
	// All-parked fast path: every SM this visit would touch is parked,
	// no wake is due by cycle or visit budget, and the single wake
	// generation stamp is unchanged (every state a parked SM waits on
	// bumps it). syncInputs above already ran, so pin wakes are seen.
	if p.parkStampValid && mask&^p.parkedMask == 0 && now < p.parkNextWake &&
		p.tickCount < p.parkNextTick && p.wakeGen == p.parkStampGen {
		if st != nil {
			for m := p.parkedMask & mask; m != 0; m &= m - 1 {
				st.ParkedSkips[bits.TrailingZeros8(m)]++
			}
		}
		return
	}
	p.irqStamp++
	p.irqBefore = p.irq
	p.irqGenBefore = p.irqGen
	p.irqTick = true
	pins := p.chip.Pins
	oldOut, oldOE := pins.Out, pins.OE
	pins.suppressNotify++
	fullMask := mask
	for mask != 0 {
		i := bits.TrailingZeros8(mask)
		mask &^= 1 << uint(i)
		s := &p.sm[i]
		if s.parked {
			if !s.wakeDue(now) {
				if st != nil {
					st.ParkedSkips[i]++
				}
				continue
			}
			s.wakeSM()
		}
		// Advance the divider first (as tick() does): most SMs are not
		// pulsed every cycle, and the stall decode is only worth
		// evaluating on a pulsed cycle.
		pulsed := s.clockTick()
		if !pulsed && (!s.stalled || s.stallSource != pioSourceForced) {
			if st != nil {
				st.Unpulsed[i]++
			}
			if s.stallSource != pioSourceForced {
				s.parkSM(now, now+s.cyclesToNextPulse())
			}
			continue
		}
		if s.stalled && s.stallSource != pioSourceForced && s.stallBlocked() {
			// The instruction cannot complete this cycle; park until
			// the generation it waits on changes. The condition is
			// re-evaluated on the wake cycle, the same cycle the full
			// tick would have resumed it.
			if st != nil {
				st.Blocked[i][s.stallKind]++
			}
			s.parkSM(now, ^uint64(0))
			continue
		}
		if st != nil {
			if s.enabled && s.delay > 0 {
				st.Delay[i]++
			} else {
				st.Ticked[i]++
			}
		}
		s.tickPulsed(pulsed)
	}
	p.irqTick = false
	pins.suppressNotify--
	// Report only the net per-pin transition after all SMs' writes in
	// this cycle are collated (highest-numbered SM wins per GPIO). Flush
	// even when the final latch matches the start: no net edge is emitted.
	p.chip.flushPinChanges(oldOut, oldOE)
	// Cache the all-parked stamp (and maintain parkNextWake for Run's
	// jump pre-check: 0 whenever anything visited is unparked).
	if fullMask&^p.parkedMask == 0 {
		next, nextTick := ^uint64(0), ^uint64(0)
		for m := fullMask; m != 0; m &= m - 1 {
			s := &p.sm[bits.TrailingZeros8(m)]
			if s.wakeCycle < next {
				next = s.wakeCycle
			}
			if t := s.parkTick + s.parkBudget; t < nextTick {
				nextTick = t
			}
		}
		p.parkNextWake = next
		p.parkNextTick = nextTick
		p.parkStampGen = p.wakeGen
		p.parkStampValid = true
	} else {
		p.parkNextWake = 0
	}
}

func (p *pioBlock) advanceCycles(cycles uint64, raw uint64) {
	if cycles == 0 {
		return
	}
	p.tickCount += cycles // bulk cycles count as visits for park elapsed
	for mask := p.active | p.clocking; mask != 0; {
		i := bits.TrailingZeros8(mask)
		mask &^= 1 << uint(i)
		// Parked SMs advance lazily at wake (wakeSM); advancing here too
		// would double-count.
		if !p.sm[i].parked {
			p.sm[i].advanceClock(cycles)
		}
	}
	if cycles == 1 {
		p.syncInputs(raw)
		return
	}
	// A multi-cycle jump means the sampled levels were stable for the whole
	// skipped interval, so both pipeline stages have settled on the new value.
	if p.inputSync2 != raw {
		p.inputGen++
		p.wakeGen++
	}
	p.inputSync1 = raw
	p.inputSync2 = raw
	p.inputLast = raw
}

// tick advances one PIO block by one CPU cycle.
func (p *pioBlock) tick() {
	p.tickWithInputs(p.chip.pioInputLevels())
}
