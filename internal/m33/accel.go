package m33

// CachedHalfword returns a predecoded 16-bit instruction at pc without
// touching the bus. Callers that fuse a hot loop must fall back to normal
// execution when the entry is not cached.
func (c *CPU) CachedHalfword(pc uint32) (uint16, bool) {
	p := c.predecode
	if p == nil || len(p.entries) == 0 {
		return 0, false
	}
	e := &p.entries[(pc>>1)&uint32(len(p.entries)-1)]
	if e.gen == p.gen && e.tagPlus == pc+2 {
		return e.hw1, true
	}
	return 0, false
}

// SetNZForced updates APSR.N/Z from v with the same semantics as a TST/CMP
// instruction (flags are not suppressed inside IT blocks).
func (c *CPU) SetNZForced(v uint32) { c.setNZForced(v) }

// ZeroFlag reports APSR.Z.
func (c *CPU) ZeroFlag() bool { return c.flag(flagZ) }

// PollLoopEligible reports whether the core is in the simple Thread-state
// interpreter subset that a fused MMIO poll loop may reproduce instruction by
// instruction without exceptions, faults, profiling or debug hooks.
func (c *CPU) PollLoopEligible() bool {
	return !c.Halted && !c.Sleeping && !c.Parked &&
		c.itstate == 0 && !c.itNoFlags && !c.exceptionBack &&
		!c.MPUActive && !c.stackLimitSet &&
		c.faults == nil && !c.faultCurActive &&
		c.faultBurst == nil && !c.faultSkewing &&
		!c.monitorValid && !c.IRQPending && c.TracePC == nil
}
