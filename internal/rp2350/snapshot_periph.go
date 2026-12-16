package rp2350

// Snapshot types for the peripheral engines. Register blocks are serialized
// separately; these carry the counters, queues and state machines that the
// registers alone cannot rebuild.

// DMAChannelState mirrors dmaChannel with exported fields for gob.
type DMAChannelState struct {
	Active    bool
	Read      uint32
	Write     uint32
	Count     uint32
	Reload    uint32
	Ctrl      uint32
	ReadBase  uint32
	WriteBase uint32
}

// DMAState is the DMA controller's live state.
type DMAState struct {
	Channels     [16]DMAChannelState
	Active       uint16
	Enabled      uint16
	Next         uint8
	Intr         uint32
	Intf         uint32
	ChainPending uint16
	Abort        uint16
	DreqCount    [16]uint8
}

func (d *dmaBlock) snapshot() DMAState {
	s := DMAState{
		Active:       d.active,
		Enabled:      d.enabled,
		Next:         d.next,
		Intr:         d.intr,
		Intf:         d.intf,
		ChainPending: d.chainPending,
		Abort:        d.abort,
		DreqCount:    d.dreqCount,
	}
	for i := range d.ch {
		c := d.ch[i]
		s.Channels[i] = DMAChannelState{
			Active:    c.active,
			Read:      c.read,
			Write:     c.write,
			Count:     c.count,
			Reload:    c.reload,
			Ctrl:      c.ctrl,
			ReadBase:  c.readBase,
			WriteBase: c.writeBase,
		}
	}
	return s
}

func (d *dmaBlock) restore(s DMAState) {
	d.active = s.Active
	d.enabled = s.Enabled
	d.next = s.Next
	d.intr = s.Intr
	d.intf = s.Intf
	d.chainPending = s.ChainPending
	d.abort = s.Abort
	d.dreqCount = s.DreqCount
	// The runnable gate is rebuilt, not serialized: every channel starts
	// runnable and re-parks on its first deasserted PIO DREQ.
	d.runnable = ^uint16(0)
	d.pioTXWait = [3][4]uint16{}
	d.pioRXWait = [3][4]uint16{}
	d.stepping = 0
	for i := range d.ch {
		c := s.Channels[i]
		d.ch[i] = dmaChannel{
			active:    c.Active,
			read:      c.Read,
			write:     c.Write,
			count:     c.Count,
			reload:    c.Reload,
			ctrl:      c.Ctrl,
			readBase:  c.ReadBase,
			writeBase: c.WriteBase,
		}
	}
}

// TimerState is one 64-bit timer's live state.
type TimerState struct {
	Count      uint64
	LastCycles uint64
	TimeLow    uint32
	Alarm      [4]uint32
	Armed      uint32
	LatchHigh  uint32
	LatchValid bool
	IntR       uint32
	IntE       uint32
	IntF       uint32
	Pause      uint32
	DbgPause   uint32
	Locked     uint32
	Source     uint32
}

func (t *timerBlock) snapshot() TimerState {
	return TimerState{
		Count:      t.count,
		LastCycles: t.lastCycles,
		TimeLow:    t.timeLow,
		Alarm:      t.alarm,
		Armed:      t.armed,
		LatchHigh:  t.latchHigh,
		LatchValid: t.latchValid,
		IntR:       t.intR,
		IntE:       t.intE,
		IntF:       t.intF,
		Pause:      t.pause,
		DbgPause:   t.dbgPause,
		Locked:     t.locked,
		Source:     t.source,
	}
}

func (t *timerBlock) restore(s TimerState) {
	t.count = s.Count
	t.lastCycles = s.LastCycles
	t.timeLow = s.TimeLow
	t.alarm = s.Alarm
	t.armed = s.Armed
	t.latchHigh = s.LatchHigh
	t.latchValid = s.LatchValid
	t.intR = s.IntR
	t.intE = s.IntE
	t.intF = s.IntF
	t.pause = s.Pause
	t.dbgPause = s.DbgPause
	t.locked = s.Locked
	t.source = s.Source
}

// UARTState is one PL011 console's receive queues and interrupt state.
type UARTState struct {
	Rx        []byte
	HostRx    []byte
	RxDepth   int32
	RSR       uint32
	DrOE      bool
	OEPending bool
	OEIRQ     bool
	IMSC      uint32
	Raw       uint32
}

func (u *uartBlock) snapshot() UARTState {
	u.rxMu.Lock()
	s := UARTState{
		Rx:        append([]byte(nil), u.rx...),
		HostRx:    append([]byte(nil), u.hostRx...),
		RxDepth:   u.rxDepth.Load(),
		RSR:       u.rsr,
		DrOE:      u.drOE,
		OEPending: u.oePending,
		OEIRQ:     u.oeIRQ,
		IMSC:      u.imsc,
		Raw:       u.raw,
	}
	u.rxMu.Unlock()
	return s
}

func (u *uartBlock) restore(s UARTState) {
	u.rxMu.Lock()
	u.rx = append(u.rx[:0], s.Rx...)
	u.hostRx = append(u.hostRx[:0], s.HostRx...)
	u.rxMu.Unlock()
	u.rxDepth.Store(s.RxDepth)
	u.rsr = s.RSR
	u.drOE = s.DrOE
	u.oePending = s.OEPending
	u.oeIRQ = s.OEIRQ
	u.imsc = s.IMSC
	u.raw = s.Raw
	u.irqPending.Store(false)
}

// SPIState is a PL022 receive FIFO and error state.
type SPIState struct {
	Rx        []uint32
	Transfers uint64
	ROR       bool
	BadDSS    bool
}

func (s *spiBlock) snapshot() SPIState {
	return SPIState{
		Rx:        append([]uint32(nil), s.rx...),
		Transfers: s.transfers,
		ROR:       s.ror,
		BadDSS:    s.badDSS,
	}
}

func (s *spiBlock) restore(st SPIState) {
	s.rx = append(s.rx[:0], st.Rx...)
	s.transfers = st.Transfers
	s.ror = st.ROR
	s.badDSS = st.BadDSS
}

// I2CState is one DW_apb_i2c controller's FIFOs and transaction state.
type I2CState struct {
	Raw             uint32
	Enable          bool
	Con             uint32
	Addr            uint8
	AddrPhase       bool
	Idle            bool
	Tx              []uint32
	Rx              []byte
	TxAbrtBlocked   bool
	TransactionOpen bool
}

func (i *i2cBlock) snapshot() I2CState {
	return I2CState{
		Raw:             i.raw,
		Enable:          i.enable,
		Con:             i.con,
		Addr:            i.addr,
		AddrPhase:       i.addrPhase,
		Idle:            i.idle,
		Tx:              append([]uint32(nil), i.tx...),
		Rx:              append([]byte(nil), i.rx...),
		TxAbrtBlocked:   i.txAbrtBlocked,
		TransactionOpen: i.transactionOpen,
	}
}

func (i *i2cBlock) restore(s I2CState) {
	i.raw = s.Raw
	i.enable = s.Enable
	i.con = s.Con
	i.addr = s.Addr
	i.addrPhase = s.AddrPhase
	i.idle = s.Idle
	i.tx = append(i.tx[:0], s.Tx...)
	i.rx = append(i.rx[:0], s.Rx...)
	i.txAbrtBlocked = s.TxAbrtBlocked
	i.transactionOpen = s.TransactionOpen
}

// ADCState is the ADC's mux values, result FIFO and conversion progress.
type ADCState struct {
	Values     [9]uint16
	Result     uint16
	FIFO       [8]uint16
	Head       int
	Count      int
	InProgress bool
	Active     bool
	DoneAt     uint64
	IRQ        bool
}

func (a *adcBlock) snapshot() ADCState {
	return ADCState{
		Values:     a.values,
		Result:     a.result,
		FIFO:       a.fifo,
		Head:       a.head,
		Count:      a.count,
		InProgress: a.inProgress,
		Active:     a.active,
		DoneAt:     a.doneAt,
		IRQ:        a.irq,
	}
}

func (a *adcBlock) restore(s ADCState) {
	a.values = s.Values
	a.result = s.Result
	a.fifo = s.FIFO
	a.head = s.Head
	a.count = s.Count
	a.inProgress = s.InProgress
	a.active = s.Active
	a.doneAt = s.DoneAt
	a.irq = s.IRQ
}

// PWMSliceState mirrors pwmSliceState with exported fields.
type PWMSliceState struct {
	Ctr         uint16
	CC          uint32
	Top         uint16
	DivCounter  uint16
	FracPhase   uint8
	PhaseDown   bool
	PhaseHold   bool
	PhaseRetard bool
	PreviousB   bool
}

// PWMState is the twelve slices' counters and the wrap flags.
type PWMState struct {
	Slices  [pwmSlices]PWMSliceState
	Enabled uint16
	Intr    uint32
}

func (p *pwmBlock) snapshot() PWMState {
	s := PWMState{Enabled: p.enabled, Intr: p.intr}
	for i := range p.slices {
		sl := &p.slices[i]
		dc := sl.divCounter
		// Mode-0 slices schedule by absolute nextPulse; sync the
		// countdown form so restore can re-derive it from Cycles.
		if p.enabled&(1<<uint(i)) != 0 && (p.block.regs[i*pwmStride/4]>>4)&3 == 0 {
			if sl.nextPulse > p.chip.Cycles {
				dc = uint16(min(sl.nextPulse-p.chip.Cycles-1, 0xFFFF))
			} else {
				dc = 0
			}
		}
		s.Slices[i] = PWMSliceState{
			Ctr:         sl.ctr,
			CC:          sl.cc,
			Top:         sl.top,
			DivCounter:  dc,
			FracPhase:   sl.fracPhase,
			PhaseDown:   sl.phaseDown,
			PhaseHold:   sl.phaseHold,
			PhaseRetard: sl.phaseRetard,
			PreviousB:   sl.previousB,
		}
	}
	return s
}

func (p *pwmBlock) restore(s PWMState) {
	p.gen++ // levels diverge from any cached PIO input snapshot
	p.enabled = s.Enabled
	p.intr = s.Intr
	for i, sl := range s.Slices {
		p.slices[i] = pwmSliceState{
			ctr:         sl.Ctr,
			cc:          sl.CC,
			top:         sl.Top,
			divCounter:  sl.DivCounter,
			fracPhase:   sl.FracPhase,
			phaseDown:   sl.PhaseDown,
			phaseHold:   sl.PhaseHold,
			phaseRetard: sl.PhaseRetard,
			previousB:   sl.PreviousB,
			// Re-derive the absolute pulse schedule from the countdown
			// (chip.Cycles is already restored when this runs).
			nextPulse: p.chip.Cycles + uint64(sl.DivCounter) + 1,
		}
	}
}

// WatchdogState is the watchdog countdown and scratch registers.
type WatchdogState struct {
	Running        bool
	Deadline       uint64
	Remaining      uint32
	RemainingValid bool
	Load           uint32
	Reason         uint32
	Scratch        [8]uint32
}

func (w *watchdogBlock) snapshot() WatchdogState {
	return WatchdogState{
		Running:        w.running,
		Deadline:       w.deadline,
		Remaining:      w.remaining,
		RemainingValid: w.remainingValid,
		Load:           w.load,
		Reason:         w.reason,
		Scratch:        w.scratch,
	}
}

func (w *watchdogBlock) restore(s WatchdogState) {
	w.running = s.Running
	w.deadline = s.Deadline
	w.remaining = s.Remaining
	w.remainingValid = s.RemainingValid
	w.load = s.Load
	w.reason = s.Reason
	w.scratch = s.Scratch
}

// OTPLockState mirrors otpPageLock.
type OTPLockState struct {
	Secure    uint8
	NonSecure uint8
}

// OTPState is the antifuse array and its page locks.
type OTPState struct {
	Rows       [OTPRows]uint32
	Locks      [OTPPages]OTPLockState
	SwAdvanced [OTPPages]bool
	Writes     uint64
	LastWrite  int
	Version    uint64
}

func (o *otpBlock) snapshot() OTPState {
	s := OTPState{
		Rows:       o.rows,
		SwAdvanced: o.swAdvanced,
		Writes:     o.writes,
		LastWrite:  o.lastWrite,
		Version:    o.version,
	}
	for i, l := range o.locks {
		s.Locks[i] = OTPLockState{Secure: l.sec, NonSecure: l.nsec}
	}
	return s
}

func (o *otpBlock) restore(s OTPState) {
	o.rows = s.Rows
	o.swAdvanced = s.SwAdvanced
	o.writes = s.Writes
	o.lastWrite = s.LastWrite
	o.version = s.Version
	for i, l := range s.Locks {
		o.locks[i] = otpPageLock{sec: l.Secure, nsec: l.NonSecure}
	}
}

// TRNGState is the RNG state and entropy register.
type TRNGState struct {
	State     uint64
	EHR       [trngEHRWords]uint32
	ISR       uint32
	Valid     bool
	IMR       uint32
	Config    uint32
	Sample    uint32
	Debug     uint32
	DebugEn   uint32
	Enabled   bool
	IRQActive bool
}

func (t *trngBlock) snapshot() TRNGState {
	return TRNGState{
		State:     t.state,
		EHR:       t.ehr,
		ISR:       t.isr,
		Valid:     t.valid,
		IMR:       t.imr,
		Config:    t.config,
		Sample:    t.sample,
		Debug:     t.debug,
		DebugEn:   t.debugEn,
		Enabled:   t.enabled,
		IRQActive: t.irqActive,
	}
}

func (t *trngBlock) restore(s TRNGState) {
	t.state = s.State
	t.ehr = s.EHR
	t.isr = s.ISR
	t.valid = s.Valid
	t.imr = s.IMR
	t.config = s.Config
	t.sample = s.Sample
	t.debug = s.Debug
	t.debugEn = s.DebugEn
	t.enabled = s.Enabled
	t.irqActive = s.IRQActive
}

// SHAState is the SHA-256 engine's block accumulator and digest state.
type SHAState struct {
	Input    [64]byte
	Used     int
	Word     uint32
	WordUsed int
	H        [8]uint32
	Valid    bool
	Ready    bool
	Pending  bool
	ReadyAt  uint64
	Err      bool
	Bswap    bool
	DmaSize  uint32
}

func (s *shaBlock) snapshot() SHAState {
	return SHAState{
		Input:    s.input,
		Used:     s.used,
		Word:     s.word,
		WordUsed: s.wordUsed,
		H:        s.h,
		Valid:    s.valid,
		Ready:    s.ready,
		Pending:  s.pending,
		ReadyAt:  s.readyAt,
		Err:      s.err,
		Bswap:    s.bswap,
		DmaSize:  s.dmaSize,
	}
}

func (s *shaBlock) restore(st SHAState) {
	s.input = st.Input
	s.used = st.Used
	s.word = st.Word
	s.wordUsed = st.WordUsed
	s.h = st.H
	s.valid = st.Valid
	s.ready = st.Ready
	s.pending = st.Pending
	s.readyAt = st.ReadyAt
	s.err = st.Err
	s.bswap = st.Bswap
	s.dmaSize = st.DmaSize
}

// SIOState is the inter-core FIFOs, doorbells and launch handshake.
type SIOState struct {
	SIOOut      uint64
	SIOOE       uint64
	FIFO0       []uint32
	FIFO1       []uint32
	FifoWOF     [2]bool
	FifoROE     [2]bool
	DoorbellIn  [2]uint32
	Spinlock    uint32
	LaunchState int
	LaunchVTOR  uint32
	LaunchSP    uint32
	LaunchEntry uint32
	Core1Parked bool
	Pushes      uint64
	Launches    uint64
	Interp      [2][2]InterpState
}

func (s *sioBlock) snapshot() SIOState {
	st := SIOState{
		SIOOut:      s.out,
		SIOOE:       s.oe,
		FIFO0:       append([]uint32(nil), s.fifo[0]...),
		FIFO1:       append([]uint32(nil), s.fifo[1]...),
		FifoWOF:     s.fifoWOF,
		FifoROE:     s.fifoROE,
		DoorbellIn:  s.doorbellIn,
		Spinlock:    s.spinlock,
		LaunchState: s.launchState,
		LaunchVTOR:  s.launchVTOR,
		LaunchSP:    s.launchSP,
		LaunchEntry: s.launchEntry,
		Core1Parked: s.core1Parked,
		Pushes:      s.Pushes,
		Launches:    s.Launches,
	}
	for core := range 2 {
		for idx := range 2 {
			st.Interp[core][idx] = s.interp[core][idx].snapshot()
		}
	}
	return st
}

func (s *sioBlock) restore(st SIOState) {
	s.out, s.oe = st.SIOOut, st.SIOOE
	s.fifo[0] = append(s.fifo[0][:0], st.FIFO0...)
	s.fifo[1] = append(s.fifo[1][:0], st.FIFO1...)
	s.fifoWOF = st.FifoWOF
	s.fifoROE = st.FifoROE
	s.doorbellIn = st.DoorbellIn
	s.spinlock = st.Spinlock
	s.launchState = st.LaunchState
	s.launchVTOR = st.LaunchVTOR
	s.launchSP = st.LaunchSP
	s.launchEntry = st.LaunchEntry
	s.core1Parked = st.Core1Parked
	s.Pushes = st.Pushes
	s.Launches = st.Launches
	for core := range 2 {
		for idx := range 2 {
			s.interp[core][idx].restore(st.Interp[core][idx])
		}
	}
}

// QMIState is the direct-mode QSPI engine.
type QMIState struct {
	Enabled bool
	IDMode  bool
	IDIndex int
	CSBits  uint32
	RX      []byte
}

func (q *qmiBlock) snapshot() QMIState {
	return QMIState{
		Enabled: q.enabled,
		IDMode:  q.idMode,
		IDIndex: q.idIndex,
		CSBits:  q.csBits,
		RX:      append([]byte(nil), q.rx...),
	}
}

func (q *qmiBlock) restore(s QMIState) {
	q.enabled = s.Enabled
	q.idMode = s.IDMode
	q.idIndex = s.IDIndex
	q.csBits = s.CSBits
	q.rx = append(q.rx[:0], s.RX...)
}

// POWMANState is the AON 1 kHz timer and alarm state.
type POWMANState struct {
	SetTime     uint64
	Alarm       uint64
	TimeBase    uint64
	BaseCyc     uint64
	Running     bool
	UseXOSC     bool
	SourceSet   bool
	AlarmOn     bool
	PwrUp       bool
	Fired       bool
	StateCur    uint32
	StateReq    uint32
	WakeupState uint32
	SleepState  uint32
	StateWait   bool
	StateChange bool
	SwcoreDown  bool
	PwrUpRaw    [4]bool
	PwrUpValid  [4]bool
	Intr        uint32
	Inte        uint32
	Force       uint32
}

func (p *powmanBlock) snapshot() POWMANState {
	return POWMANState{
		SetTime:     p.setTime,
		Alarm:       p.alarm,
		TimeBase:    p.timeBase,
		BaseCyc:     p.baseCyc,
		Running:     p.running,
		UseXOSC:     p.useXOSC,
		SourceSet:   p.sourceSet,
		AlarmOn:     p.alarmOn,
		PwrUp:       p.pwrUp,
		Fired:       p.fired,
		StateCur:    p.stateCur,
		StateReq:    p.stateReq,
		WakeupState: p.wakeupState,
		SleepState:  p.sleepState,
		StateWait:   p.stateWait,
		StateChange: p.stateChange,
		SwcoreDown:  p.swcoreDown,
		PwrUpRaw:    p.pwrUpRaw,
		PwrUpValid:  p.pwrUpValid,
		Intr:        p.intr,
		Inte:        p.inte,
		Force:       p.force,
	}
}

func (p *powmanBlock) restore(s POWMANState) {
	p.setTime = s.SetTime
	p.alarm = s.Alarm
	p.timeBase = s.TimeBase
	p.baseCyc = s.BaseCyc
	p.running = s.Running
	p.useXOSC = s.UseXOSC
	p.sourceSet = s.SourceSet
	p.alarmOn = s.AlarmOn
	p.pwrUp = s.PwrUp
	p.fired = s.Fired
	p.stateCur = s.StateCur
	p.stateReq = s.StateReq
	p.wakeupState = s.WakeupState
	p.sleepState = s.SleepState
	p.stateWait = s.StateWait
	p.stateChange = s.StateChange
	p.swcoreDown = s.SwcoreDown
	p.pwrUpRaw = s.PwrUpRaw
	p.pwrUpValid = s.PwrUpValid
	p.intr = s.Intr
	p.inte = s.Inte
	p.force = s.Force
}

// HSTXState is the DVI encoder's FIFO and framebuffer assembly state.
type HSTXState struct {
	CSR          uint32
	Shift        uint32
	ExpandTMDS   uint32
	FIFOData     [hstxFIFODepth]uint32
	FIFOHead     int
	FIFOLevel    int
	WOF          bool
	Mode         int
	Remaining    int
	Repeat       bool
	RepeatLoaded bool
	RepeatWord   uint32
	Line         []byte
	Lines        [][]byte
	Frame        []byte
	FrameW       int
	FrameH       int
	Height       int
	ActiveW      int
	Serial       uint64
}

func (h *hstxBlock) snapshot() HSTXState {
	s := HSTXState{
		CSR:          h.csr,
		Shift:        h.shift,
		ExpandTMDS:   h.expandTMD,
		FIFOData:     h.fifoData,
		FIFOHead:     h.fifoHead,
		FIFOLevel:    h.fifoLevel,
		WOF:          h.wof,
		Mode:         h.mode,
		Remaining:    h.remaining,
		Repeat:       h.repeat,
		RepeatLoaded: h.repeatLoaded,
		RepeatWord:   h.repeatWord,
		FrameW:       h.frameW,
		FrameH:       h.frameH,
		Height:       h.height,
		ActiveW:      h.activeW,
		Serial:       h.serial,
		Line:         append([]byte(nil), h.line...),
		Frame:        append([]byte(nil), h.frame...),
	}
	for _, l := range h.lines {
		s.Lines = append(s.Lines, append([]byte(nil), l...))
	}
	return s
}

func (h *hstxBlock) restore(s HSTXState) {
	h.csr = s.CSR
	h.shift = s.Shift
	h.expandTMD = s.ExpandTMDS
	h.fifoData = s.FIFOData
	h.fifoHead = s.FIFOHead
	h.fifoLevel = s.FIFOLevel
	h.wof = s.WOF
	h.mode = s.Mode
	h.remaining = s.Remaining
	h.repeat = s.Repeat
	h.repeatLoaded = s.RepeatLoaded
	h.repeatWord = s.RepeatWord
	h.frameW = s.FrameW
	h.frameH = s.FrameH
	h.height = s.Height
	h.activeW = s.ActiveW
	h.serial = s.Serial
	h.line = append(h.line[:0], s.Line...)
	h.frame = append(h.frame[:0], s.Frame...)
	h.lines = h.lines[:0]
	for _, l := range s.Lines {
		h.lines = append(h.lines, append([]byte(nil), l...))
	}
}
