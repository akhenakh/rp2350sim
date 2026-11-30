package rp2350

// sysTickBlock models the Armv8-M SysTick timer lazily: instead of ticking a
// counter every cycle it stores the reload value and the cycle at which the
// next wrap happens, so a WFI idle skip can land exactly on the wrap.
type sysTickBlock struct {
	ctrl uint32
	load uint32
	// base is the counter value at baseCycle: the reload value after a wrap,
	// or the value written to CVR.
	base      uint32
	baseCycle uint64
	// reloadAt is set after a CVR write: the next clock edge reloads RVR
	// instead of wrapping.
	reloadAt uint64
	// stopped is set when RVR is zero: the timer raises COUNTFLAG once and
	// then stops, as the architecture specifies (and QEMU implements).
	stopped bool
	// nextAt is the first cycle at which sync has work to do: the pending CVR
	// reload, or the next wrap. MaxUint64 while disabled or stopped.
	nextAt uint64
}

const (
	sysTickEnable    uint32 = 1 << 0
	sysTickTickInt   uint32 = 1 << 1
	sysTickClkSource uint32 = 1 << 2
	sysTickCountFlag uint32 = 1 << 16
)

func (s *sysTickBlock) reset() { *s = sysTickBlock{nextAt: ^uint64(0)} }

func (s *sysTickBlock) enabled() bool { return s.ctrl&sysTickEnable != 0 }

// divisor is the number of 150 MHz cycles per SysTick clock: the CPU clock, or
// the 1 MHz reference clock.
func (s *sysTickBlock) divisor() uint64 {
	if s.ctrl&sysTickClkSource != 0 {
		return 1
	}
	return cyclesPerMicrosecond
}

// period is the number of cycles between wraps at the current counter value.
func (s *sysTickBlock) period() uint64 {
	return (uint64(s.base) + 1) * s.divisor()
}

// value returns the current counter value.
func (s *sysTickBlock) value(now uint64) uint32 {
	if !s.enabled() {
		return s.base
	}
	if s.reloadAt != 0 && now < s.reloadAt {
		return 0
	}
	elapsed := (now - s.baseCycle) / s.divisor()
	if elapsed > uint64(s.base) {
		return 0
	}
	return s.base - uint32(elapsed)
}

// reschedule recomputes nextAt from the current reload wrap state.
func (s *sysTickBlock) reschedule() {
	if !s.enabled() || s.stopped {
		s.nextAt = ^uint64(0)
		return
	}
	if s.reloadAt != 0 {
		s.nextAt = s.reloadAt
		return
	}
	s.nextAt = s.baseCycle + (uint64(s.base)+1)*s.divisor()
}

// sync advances the timer to now: it sets COUNTFLAG and pends the exception for
// every wrap crossed. The fast path is a single comparison against nextAt.
func (s *sysTickBlock) sync(now uint64, n *NVIC) {
	if !s.enabled() || s.stopped {
		return
	}
	if now < s.nextAt {
		return
	}
	if s.reloadAt != 0 {
		if now < s.reloadAt {
			s.nextAt = s.reloadAt
			return
		}
		s.base = s.load
		s.baseCycle = s.reloadAt
		s.reloadAt = 0
		if s.base == 0 {
			s.markWrap(n)
			s.stopped = true
			s.nextAt = ^uint64(0)
			return
		}
	}
	for {
		next := s.baseCycle + (uint64(s.base)+1)*s.divisor()
		if now < next {
			s.nextAt = next
			return
		}
		s.baseCycle = next
		s.base = s.load
		s.markWrap(n)
		if s.base == 0 {
			s.stopped = true
			s.nextAt = ^uint64(0)
			return
		}
	}
}

func (s *sysTickBlock) markWrap(n *NVIC) {
	s.ctrl |= sysTickCountFlag
	if s.ctrl&sysTickTickInt != 0 {
		n.pendSystem(excSysTick)
	}
}

// cyclesUntil returns the number of cycles to the next wrap, or MaxUint64 when
// the timer is disabled. Idle skips end on this cycle so a sleeping core wakes
// without overshooting.
func (s *sysTickBlock) cyclesUntil(now uint64, n *NVIC) uint64 {
	if !s.enabled() || s.stopped {
		return ^uint64(0)
	}
	s.sync(now, n)
	if s.stopped || !s.enabled() {
		return ^uint64(0)
	}
	if s.nextAt <= now {
		return 1
	}
	return s.nextAt - now
}

func (s *sysTickBlock) writeCSR(v uint32, now uint64, n *NVIC) {
	// Catch a wrap crossed while the instruction stalled (PSRAM latency) before
	// rebasing the counter.
	s.sync(now, n)
	oldEnable := s.enabled()
	cur := uint32(0)
	if oldEnable {
		cur = s.value(now)
	}
	s.ctrl = (s.ctrl & sysTickCountFlag) | (v & 7)
	switch {
	case !s.enabled():
		s.base = cur
		s.baseCycle = now
		s.reloadAt = 0
		s.stopped = false
	case !oldEnable:
		// CVR stays at zero until the first selected clock edge loads RVR.
		s.base = 0
		s.baseCycle = now
		s.reloadAt = now + s.divisor()
		s.stopped = false
	case !s.stopped:
		s.base = cur
		s.baseCycle = now
		s.reloadAt = 0
	}
	s.reschedule()
}

func (s *sysTickBlock) writeRVR(v uint32) {
	s.load = v & 0xFFFFFF
	s.reschedule()
}

func (s *sysTickBlock) writeCVR(now uint64, n *NVIC) {
	s.sync(now, n)
	s.ctrl &^= sysTickCountFlag
	s.base = 0
	s.baseCycle = now
	s.stopped = false
	if !s.enabled() {
		s.reloadAt = 0
		s.reschedule()
		return
	}
	// CVR reads as zero until the next clock edge reloads RVR. With RVR=0
	// that edge is the single 1-to-0 count that raises COUNTFLAG.
	s.reloadAt = now + s.divisor()
	s.reschedule()
}

// tickSysTick is called once per cycle from the chip scheduler.
func (n *NVIC) tickSysTick(now uint64) { n.tick.sync(now, n) }

// cyclesUntilSysTick is used to clamp an idle fast-forward jump.
func (n *NVIC) cyclesUntilSysTick(now uint64) uint64 {
	return n.tick.cyclesUntil(now, n)
}
