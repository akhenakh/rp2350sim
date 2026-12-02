package rp2350

// Serialization of the per-core System Control Space and of the peripheral
// engine state that lives outside the register blocks. Register values are
// captured separately through Chip.regs; these structures carry the counters,
// queues, state machines and scheduler anchors that the registers alone cannot
// reconstruct.

// NVICState is a serializable snapshot of one core's SCS (NVIC/SCB/SysTick).
type NVICState struct {
	Enabled   [2]uint32
	Pending   [2]uint32
	SwPending [2]uint32
	ActiveIRQ [2]uint32
	Prio      [64]byte

	Actlr uint32
	Aircr uint32
	Scr   uint32
	Ccr   uint32
	Shpr  [12]byte
	Shcsr uint32
	Cfsr  uint32
	Hfsr  uint32
	Mmfar uint32
	Bfar  uint32

	Cpacr  uint32
	Fpdscr uint32

	MpuCtrl uint32
	MpuRnr  uint32
	MpuRbar [mpuRegions]uint32
	MpuRlar [mpuRegions]uint32
	MpuMair [2]uint32

	SauCtrl uint32
	SauRnr  uint32
	SauRbar [mpuRegions]uint32
	SauRlar [mpuRegions]uint32

	PendSV  bool
	PendST  bool
	PendNMI bool

	ActiveSys   uint16
	ActiveCount int

	Tick SysTickState
}

// SysTickState is the lazy SysTick counter's anchor and control state.
type SysTickState struct {
	Ctrl      uint32
	Load      uint32
	Base      uint32
	BaseCycle uint64
	ReloadAt  uint64
	NextAt    uint64
	Stopped   bool
}

func (n *NVIC) snapshot() NVICState {
	return NVICState{
		Enabled:     n.enabled,
		Pending:     n.pending,
		SwPending:   n.swPending,
		ActiveIRQ:   n.activeIRQ,
		Prio:        n.prio,
		Actlr:       n.actlr,
		Aircr:       n.aircr,
		Scr:         n.scr,
		Ccr:         n.ccr,
		Shpr:        n.shpr,
		Shcsr:       n.shcsr,
		Cfsr:        n.cfsr,
		Hfsr:        n.hfsr,
		Mmfar:       n.mmfar,
		Bfar:        n.bfar,
		Cpacr:       n.cpacr,
		Fpdscr:      n.fpdscr,
		MpuCtrl:     n.mpuCtrl,
		MpuRnr:      n.mpuRnr,
		MpuRbar:     n.mpuRbar,
		MpuRlar:     n.mpuRlar,
		MpuMair:     n.mpuMair,
		SauCtrl:     n.sauCtrl,
		SauRnr:      n.sauRnr,
		SauRbar:     n.sauRbar,
		SauRlar:     n.sauRlar,
		PendSV:      n.pendSV,
		PendST:      n.pendST,
		PendNMI:     n.pendNMI,
		ActiveSys:   n.activeSys,
		ActiveCount: n.activeCount,
		Tick: SysTickState{
			Ctrl:      n.tick.ctrl,
			Load:      n.tick.load,
			Base:      n.tick.base,
			BaseCycle: n.tick.baseCycle,
			ReloadAt:  n.tick.reloadAt,
			NextAt:    n.tick.nextAt,
			Stopped:   n.tick.stopped,
		},
	}
}

func (n *NVIC) restore(s NVICState) {
	n.enabled = s.Enabled
	n.pending = s.Pending
	n.swPending = s.SwPending
	n.activeIRQ = s.ActiveIRQ
	n.prio = s.Prio
	n.actlr = s.Actlr
	n.aircr = s.Aircr
	n.scr = s.Scr
	n.ccr = s.Ccr
	n.shpr = s.Shpr
	n.shcsr = s.Shcsr
	n.cfsr = s.Cfsr
	n.hfsr = s.Hfsr
	n.mmfar = s.Mmfar
	n.bfar = s.Bfar
	n.cpacr = s.Cpacr
	n.fpdscr = s.Fpdscr
	n.mpuCtrl = s.MpuCtrl
	n.mpuRnr = s.MpuRnr
	n.mpuRbar = s.MpuRbar
	n.mpuRlar = s.MpuRlar
	n.mpuMair = s.MpuMair
	n.sauCtrl = s.SauCtrl
	n.sauRnr = s.SauRnr
	n.sauRbar = s.SauRbar
	n.sauRlar = s.SauRlar
	n.pendSV = s.PendSV
	n.pendST = s.PendST
	n.pendNMI = s.PendNMI
	n.activeSys = s.ActiveSys
	n.activeCount = s.ActiveCount
	n.tick = sysTickBlock{
		ctrl:      s.Tick.Ctrl,
		load:      s.Tick.Load,
		base:      s.Tick.Base,
		baseCycle: s.Tick.BaseCycle,
		reloadAt:  s.Tick.ReloadAt,
		nextAt:    s.Tick.NextAt,
		stopped:   s.Tick.Stopped,
	}
}
