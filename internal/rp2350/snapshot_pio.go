package rp2350

// PIOState is one PIO block: instruction memory, the four state machines and
// the block-level pin/IRQ state.
type PIOState struct {
	Mem         [32]uint16
	SM          [4]PIOSMState
	IRQ         uint32
	OutVal      uint64
	OutOE       uint64
	FDebug      uint32
	Active      uint8
	Clocking    uint8
	Forced      uint8
	InputBypass uint32
	InputSync1  uint64
	InputSync2  uint64
	InputLast   uint64
}

// PIOSMState mirrors pioSM with exported fields.
type PIOSMState struct {
	Enabled bool
	PC      uint8
	X, Y    uint32
	ISR     uint32
	OSR     uint32

	InCount  int
	OutCount int
	Delay    int
	Acc      uint32

	ClkDiv    uint32
	DivThr    uint32
	ExecCtrl  uint32
	ShiftCtrl uint32
	PinCtrl   uint32

	TX      [8]uint32
	TXCount int
	RX      [8]uint32
	RXCount int

	PCSet bool

	ExecPending bool
	ExecInstr   uint16

	Stalled     bool
	StallKind   uint8
	StallInstr  uint16
	StallDelay  int
	StallSource uint8
	ExecStalled bool

	InstructionSource uint8

	StickyLevelMask uint32
	StickyLevelVal  uint32
	StickyDirMask   uint32
	StickyDirVal    uint32

	SideLastValid bool
	SideLastBase  int
	SideLastCount int
	SideLastV     uint32
	SideLastDirs  bool
}

func (p *pioBlock) snapshot() PIOState {
	s := PIOState{
		Mem:         p.mem,
		IRQ:         p.irq,
		OutVal:      p.outVal,
		OutOE:       p.outOE,
		FDebug:      p.fdebug,
		Active:      p.active,
		Clocking:    p.clocking,
		Forced:      p.forced,
		InputBypass: p.inputBypass,
		InputSync1:  p.inputSync1,
		InputSync2:  p.inputSync2,
		InputLast:   p.inputLast,
	}
	for i := range p.sm {
		s.SM[i] = p.sm[i].snapshot()
	}
	return s
}

func (p *pioBlock) restore(s PIOState) {
	p.mem = s.Mem
	p.irq = s.IRQ
	p.irqStamp = 0
	p.irqSetCycle = ^uint64(0)
	p.irqSetMask = 0
	p.irqBefore = 0
	p.irqGenBefore = 0
	p.irqTick = false
	p.outVal = s.OutVal
	p.outOE = s.OutOE
	p.fdebug = s.FDebug
	p.active = s.Active
	p.clocking = s.Clocking
	p.forced = s.Forced
	p.inputBypass = s.InputBypass
	p.inputSync1 = s.InputSync1
	p.inputSync2 = s.InputSync2
	p.inputLast = s.InputLast
	p.irqLinesOK = false
	p.parkedMask = 0 // per-SM restore clears parked; mask follows
	p.parkStampValid = false
	p.parkNextWake = 0
	p.fuseGen++ // fused schedules are rebuilt lazily, never serialized
	for i := range p.sm {
		p.sm[i].restore(s.SM[i])
	}
}

func (m *pioSM) snapshot() PIOSMState {
	m.clearPark() // the frozen accumulator must be synced before capture
	return PIOSMState{
		Enabled:           m.enabled,
		PC:                m.pc,
		X:                 m.x,
		Y:                 m.y,
		ISR:               m.isr,
		OSR:               m.osr,
		InCount:           m.inCount,
		OutCount:          m.outCount,
		Delay:             m.delay,
		Acc:               m.acc,
		ClkDiv:            m.clkdiv,
		DivThr:            m.divThr,
		ExecCtrl:          m.execctrl,
		ShiftCtrl:         m.shiftctrl,
		PinCtrl:           m.pinctrl,
		TX:                m.tx,
		TXCount:           m.txN,
		RX:                m.rx,
		RXCount:           m.rxN,
		PCSet:             m.pcSet,
		ExecPending:       m.execPending,
		ExecInstr:         m.execInstr,
		Stalled:           m.stalled,
		StallKind:         m.stallKind,
		StallInstr:        m.stallInstr,
		StallDelay:        m.stallDelay,
		StallSource:       m.stallSource,
		ExecStalled:       m.execStalled,
		InstructionSource: m.instructionSource,
		StickyLevelMask:   m.stickyLevelMask,
		StickyLevelVal:    m.stickyLevelVal,
		StickyDirMask:     m.stickyDirMask,
		StickyDirVal:      m.stickyDirVal,
		SideLastValid:     m.sideLastValid,
		SideLastBase:      m.sideLastBase,
		SideLastCount:     m.sideLastCount,
		SideLastV:         m.sideLastV,
		SideLastDirs:      m.sideLastDirs,
	}
}

func (m *pioSM) restore(s PIOSMState) {
	m.enabled = s.Enabled
	m.pc = s.PC
	m.x = s.X
	m.y = s.Y
	m.isr = s.ISR
	m.osr = s.OSR
	m.inCount = s.InCount
	m.outCount = s.OutCount
	m.delay = s.Delay
	m.acc = s.Acc
	m.clkdiv = s.ClkDiv
	m.divThr = s.DivThr
	m.execctrl = s.ExecCtrl
	m.shiftctrl = s.ShiftCtrl
	m.pinctrl = s.PinCtrl
	m.refreshCaps()
	m.refreshSideCache()
	m.tx = s.TX
	m.txN = s.TXCount
	m.rx = s.RX
	m.rxN = s.RXCount
	m.pcSet = s.PCSet
	m.execPending = s.ExecPending
	m.execInstr = s.ExecInstr
	m.stalled = s.Stalled
	m.stallFastValid = false
	m.parked = false // parks are rebuilt by the tick loop, never serialized
	m.stallKind = s.StallKind
	m.stallInstr = s.StallInstr
	m.stallDelay = s.StallDelay
	m.stallSource = s.StallSource
	m.execStalled = s.ExecStalled
	m.instructionSource = s.InstructionSource
	m.stickyLevelMask = s.StickyLevelMask
	m.stickyLevelVal = s.StickyLevelVal
	m.stickyDirMask = s.StickyDirMask
	m.stickyDirVal = s.StickyDirVal
	m.sideLastValid = s.SideLastValid
	m.sideLastBase = s.SideLastBase
	m.sideLastCount = s.SideLastCount
	m.sideLastV = s.SideLastV
	m.sideLastDirs = s.SideLastDirs
}
