package m33

// CPUState is a serializable snapshot of a CPU's full state.
type CPUState struct {
	R             [16]uint32
	APSR          uint32
	IPSR          uint32
	PRIMASK       uint32
	FAULTMASK     uint32
	BASEPRI       uint32
	ItNoFlags     bool
	S             [32]uint32
	FPSCR         uint32
	FPUActive     bool
	DcpX          float64
	DcpY          float64
	DcpResult     float64
	DcpFormat     uint32
	DcpEngaged    bool
	DcpOp         uint32
	DcpFlags      uint32
	DcpClass      uint32
	CONTROL       uint32
	MSP           uint32
	PSP           uint32
	MSPLIM        uint32
	PSPLIM        uint32
	FPCCR         uint32
	FPCAR         uint32
	Cycles        uint64
	Sleeping      bool
	SleepOnEvent  bool
	SleepOnExit   bool
	Parked        bool
	Halted        bool
	HaltReason    string
	VTOR          uint32
	CurPC         uint32
	Monitor       uint32
	MonitorValid  bool
	ItState       uint8
	ExceptionBack bool
	EventRegister bool
	IRQPending    bool
	LazyActive    bool
	LazySP        uint32
	Faults        FaultState
	FaultBurst    FaultBurstState
}

// Snapshot returns a serializable copy of the CPU state.
func (c *CPU) Snapshot() CPUState {
	return CPUState{
		R:             c.R,
		APSR:          c.APSR,
		IPSR:          c.IPSR,
		PRIMASK:       c.PRIMASK,
		FAULTMASK:     c.FAULTMASK,
		BASEPRI:       c.BASEPRI,
		ItNoFlags:     c.itNoFlags,
		S:             c.S,
		FPSCR:         c.FPSCR,
		FPUActive:     c.FPUActive,
		DcpX:          c.dcp.x,
		DcpY:          c.dcp.y,
		DcpResult:     c.dcp.result,
		DcpFormat:     uint32(c.dcp.format),
		DcpEngaged:    c.dcp.engaged,
		DcpOp:         uint32(c.dcp.op),
		DcpFlags:      c.dcp.flags,
		DcpClass:      c.dcp.class,
		CONTROL:       c.CONTROL,
		MSP:           c.MSP,
		PSP:           c.PSP,
		MSPLIM:        c.MSPLIM,
		PSPLIM:        c.PSPLIM,
		FPCCR:         c.FPCCR,
		FPCAR:         c.FPCAR,
		Cycles:        c.Cycles,
		Sleeping:      c.Sleeping,
		SleepOnEvent:  c.SleepOnEvent,
		SleepOnExit:   c.SleepOnExit,
		Parked:        c.Parked,
		Halted:        c.Halted,
		HaltReason:    c.HaltReason,
		VTOR:          c.VTOR,
		CurPC:         c.R[15],
		Monitor:       c.monitor,
		MonitorValid:  c.monitorValid,
		ItState:       c.itstate,
		ExceptionBack: c.exceptionBack,
		EventRegister: c.EventRegister,
		IRQPending:    c.IRQPending,
		LazyActive:    c.lazyActive,
		LazySP:        c.lazySP,
		Faults:        c.faultState(),
		FaultBurst:    c.burstState(),
	}
}

// Restore applies a snapshot to the CPU.
func (c *CPU) Restore(s CPUState) {
	c.R = s.R
	c.APSR = s.APSR
	c.IPSR = s.IPSR
	c.PRIMASK = s.PRIMASK
	c.FAULTMASK = s.FAULTMASK
	c.BASEPRI = s.BASEPRI
	c.itNoFlags = s.ItNoFlags
	c.S = s.S
	c.FPSCR = s.FPSCR
	c.FPUActive = s.FPUActive
	c.dcp.x = s.DcpX
	c.dcp.y = s.DcpY
	c.dcp.result = s.DcpResult
	c.dcp.format = dcpFormat(s.DcpFormat)
	c.dcp.engaged = s.DcpEngaged
	c.dcp.op = dcpOp(s.DcpOp)
	c.dcp.flags = s.DcpFlags
	c.dcp.class = s.DcpClass
	c.CONTROL = s.CONTROL
	c.MSP = s.MSP
	c.PSP = s.PSP
	c.SetStackLimits(s.MSPLIM, s.PSPLIM)
	c.FPCCR = s.FPCCR
	c.FPCAR = s.FPCAR
	c.Cycles = s.Cycles
	c.Sleeping = s.Sleeping
	c.SleepOnEvent = s.SleepOnEvent
	c.SleepOnExit = s.SleepOnExit
	c.Parked = s.Parked
	c.Halted = s.Halted
	c.HaltReason = s.HaltReason
	c.VTOR = s.VTOR
	c.curPC = s.R[15]
	c.R[15] = s.R[15]
	c.monitor = s.Monitor
	c.monitorValid = s.MonitorValid
	c.itstate = s.ItState
	c.exceptionBack = s.ExceptionBack
	c.EventRegister = s.EventRegister
	c.IRQPending = s.IRQPending
	c.lazyActive = s.LazyActive
	c.lazySP = s.LazySP
	c.faultSkewing = false
	c.faultRealPC = 0
	c.faultPCWritten = false
	c.restoreFaults(s.Faults)
	c.restoreBurst(s.FaultBurst)
	// sync R[13] with banked SP
	if c.IPSR == 0 && c.CONTROL&2 != 0 {
		c.R[13] = c.PSP
	} else {
		c.R[13] = c.MSP
	}
}
