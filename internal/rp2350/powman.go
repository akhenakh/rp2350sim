package rp2350

// POWMAN hosts the always-on (AON) timer at 0x40100000 and the low-power power
// sequencer. The timer model covers the millisecond counter, set/read time,
// alarm, the LPOSC/XOSC tick-source selection and the PWRUP_ON_ALARM wake path
// used by pico_low_power's dormant mode; event-driven dormant entry itself is
// tracked on the Chip and driven by the ROSC/XOSC models.
const powmanBase = 0x40100000

const (
	powmanLPOSCFreq    = 0x50
	powmanLPOSCFrac    = 0x54
	powmanXOSCInt      = 0x58
	powmanXOSCFrac     = 0x5C
	powmanSetTime0     = 0x60 // 63:48, then 47:32, 31:16, 15:0 at 0x6c
	powmanReadUpper    = 0x70
	powmanReadLower    = 0x74
	powmanAlarm0       = 0x78
	powmanTimer        = 0x88
	powmanINTR         = 0xE0
	powmanINTE         = 0xE4
	powmanINTF         = 0xE8
	powmanINTS         = 0xEC
	powmanIRQ          = 45
	powmanChipReset    = 0x2C
	powmanState        = 0x38
	powmanScratch0     = 0xB0
	powmanBoot0        = 0xD0
	powmanLposcCtrl    = 0x28
	powmanPwrUp0       = 0x8C
	powmanPWrupReq     = 0x9C
	powmanLastPwrUp    = 0xA0
	powmanDbgPwrCfg    = 0xA4
	powmanTimerLposc   = 1 << 17
	powmanTimerUseLpos = 1 << 8
)

const (
	powmanTimerRun       = 1 << 1
	powmanTimerClear     = 1 << 2
	powmanTimerAlarmEnab = 1 << 4
	powmanTimerPwrUp     = 1 << 5
	powmanTimerFired     = 1 << 6
	powmanTimerUseXOSC   = 1 << 9
	powmanTimerUsingXOSC = 1 << 16
	powmanTimerUsingLPOS = 1 << 17
	powmanIntTimer       = 1 << 1
)

type powmanBlock struct {
	block *regBlock

	setTime   uint64
	alarm     uint64
	timeBase  uint64
	baseCyc   uint64
	running   bool
	useXOSC   bool
	sourceSet bool
	alarmOn   bool
	pwrUp     bool
	fired     bool

	// Pstate power-state sequencer: stateReq is the last requested powered-down
	// domain mask, stateCur the active one; swcoreDown records the pending
	// power-down that completes when both processors sleep.
	stateCur    uint32
	stateReq    uint32
	wakeupState uint32
	sleepState  uint32
	stateWait   bool
	stateChange bool
	swcoreDown  bool

	// GPIO wakeup source state for the four PWRUPn events.
	pwrUpRaw   [4]bool
	pwrUpValid [4]bool

	intr  uint32 // raw status; the timer bit follows TIMER.ALARM
	inte  uint32
	force uint32 // INTF: software-forced interrupt bits
}

func newPOWMAN() *powmanBlock {
	p := &powmanBlock{block: newRegBlock(powmanBase, 0x1000)}
	p.block.readFn = p.read
	p.block.writeFn = p.write
	p.block.setFn = p.set
	p.block.clearFn = p.clear
	p.block.resetFn = func(c *Chip) { p.reset() }
	return p
}

func (p *powmanBlock) reset() {
	p.setTime, p.alarm, p.timeBase, p.baseCyc = 0, 0, 0, 0
	p.running, p.useXOSC, p.sourceSet = false, false, false
	p.alarmOn, p.pwrUp, p.fired = false, false, false
	p.stateCur = 0xf
	p.stateReq = 0xf
	p.wakeupState = 0xf
	p.sleepState = 0xf
	p.stateWait, p.stateChange, p.swcoreDown = false, false, false
	p.intr, p.inte, p.force = 0, 0, 0
	p.pwrUpRaw, p.pwrUpValid = [4]bool{}, [4]bool{}
	// Reset defaults for the tick-source frequency registers, so the SDK's
	// "frequency already matches" test succeeds before writing them.
	p.block.regs[powmanLPOSCFreq/4] = 0x20
	p.block.regs[powmanLPOSCFrac/4] = 0xc49c
	p.block.regs[powmanXOSCInt/4] = 0x2ee0
	p.block.regs[powmanXOSCFrac/4] = 0
}

// nowMS returns the timer's millisecond count. The AON timer ticks at 1 kHz.
func (p *powmanBlock) nowMS(c *Chip) uint64 {
	if !p.running {
		return p.timeBase
	}
	return p.timeBase + (c.Cycles-p.baseCyc)/150_000
}

func (p *powmanBlock) timerValue() uint32 {
	var v uint32
	if p.running {
		v |= powmanTimerRun
	}
	if p.alarmOn {
		v |= powmanTimerAlarmEnab
	}
	if p.pwrUp {
		v |= powmanTimerPwrUp
	}
	if p.fired {
		v |= powmanTimerFired
	}
	if p.sourceSet {
		if p.useXOSC {
			v |= powmanTimerUsingXOSC
		} else {
			v |= powmanTimerUsingLPOS
		}
	}
	return v
}

func (p *powmanBlock) read(c *Chip, off uint32) (uint32, bool) {
	switch off {
	case powmanReadUpper:
		return uint32(p.nowMS(c) >> 32), true
	case powmanReadLower:
		return uint32(p.nowMS(c)), true
	case powmanTimer:
		return p.timerValue(), true
	case powmanINTR:
		return p.intr, true
	case powmanINTE:
		return p.inte, true
	case powmanINTF:
		return p.force, true
	case powmanINTS:
		return (p.intr | p.force) & p.inte, true
	case powmanXOSCInt, powmanXOSCFrac:
		return p.block.regs[off/4], true
	case powmanLPOSCFreq, powmanLPOSCFrac:
		return p.block.regs[off/4], true
	case powmanSetTime0, powmanSetTime0 + 4, powmanSetTime0 + 8, powmanSetTime0 + 12:
		shift := (3 - (off-powmanSetTime0)/4) * 16
		return uint32(p.setTime>>shift) & 0xffff, true
	case powmanAlarm0, powmanAlarm0 + 4, powmanAlarm0 + 8, powmanAlarm0 + 12:
		shift := (3 - (off-powmanAlarm0)/4) * 16
		return uint32(p.alarm>>shift) & 0xffff, true
	case powmanState:
		return p.stateValue(), true
	case powmanChipReset:
		return p.block.regs[off/4] & 0x1fef0011, true
	case powmanPwrUp0, powmanPwrUp0 + 4, powmanPwrUp0 + 8, powmanPwrUp0 + 12:
		return p.block.regs[off/4], true
	case powmanPWrupReq:
		return p.block.regs[off/4] & 0x7f, true
	case powmanLastPwrUp:
		return p.block.regs[off/4] & 0x7f, true
	}
	if off >= powmanScratch0 && off < powmanScratch0+32 {
		return p.block.regs[off/4], true
	}
	if off >= powmanBoot0 && off < powmanBoot0+16 {
		return p.block.regs[off/4], true
	}
	return 0, false
}

func (p *powmanBlock) stateValue() uint32 {
	// STATE.CURRENT/REQ store the powered-down mask (0 = powered on), while
	// powman_power_state uses 1 = powered on.
	v := (^p.stateCur) & 0xf
	v |= ((^p.stateReq) & 0xf) << 4
	if p.stateWait {
		v |= 1 << 12
	}
	if p.stateChange {
		v |= 1 << 13
	}
	return v
}

func (p *powmanBlock) write(c *Chip, off, v uint32) {
	switch off {
	case powmanSetTime0, powmanSetTime0 + 4, powmanSetTime0 + 8, powmanSetTime0 + 12:
		shift := (3 - (off-powmanSetTime0)/4) * 16
		if !p.running {
			p.setTime = p.setTime&^(0xFFFF<<shift) | uint64(v&0xFFFF)<<shift
			p.timeBase = p.setTime
		}
		p.block.regs[off/4] = uint32(p.setTime>>shift) & 0xffff
	case powmanAlarm0, powmanAlarm0 + 4, powmanAlarm0 + 8, powmanAlarm0 + 12:
		shift := (3 - (off-powmanAlarm0)/4) * 16
		if !p.alarmOn {
			p.alarm = p.alarm&^(0xFFFF<<shift) | uint64(v&0xFFFF)<<shift
		}
		p.block.regs[off/4] = uint32(p.alarm>>shift) & 0xffff
	case powmanLPOSCFreq:
		p.block.regs[off/4] = v & 0x3f
	case powmanLPOSCFrac, powmanXOSCInt, powmanXOSCFrac:
		p.block.regs[off/4] = v & 0xffff
	case powmanLposcCtrl:
		p.block.regs[off/4] = v & 0x3f3
	case powmanTimer:
		p.applyTimer(c, v, ^v&(powmanTimerRun|powmanTimerAlarmEnab|powmanTimerPwrUp), true)
	case powmanState:
		p.writeState(c, v)
	case powmanINTR:
		// The timer and state raw bits are read-only; they clear when their
		// source clears (the timer's ALARM bit). VREG_OUTPUT_LOW is the only
		// W1C bit and that block is not modelled.
	case powmanINTE:
		p.inte = v & 0xf
	case powmanINTF:
		p.force = v & 0xf
	case powmanINTS:
		// Read-only: status after masking and forcing.
	case powmanChipReset:
		// Rescue flag is write-1-to-clear; the HAD_* bits are read-only.
		if v&0x10 != 0 {
			p.block.regs[off/4] &^= 0x10
		}
	case powmanPwrUp0, powmanPwrUp0 + 4, powmanPwrUp0 + 8, powmanPwrUp0 + 12:
		idx := (off - powmanPwrUp0) / 4
		v &= 0x7ff
		if v&0x40 == 0 {
			v &^= 0x200
			p.pwrUpValid[idx] = false
			if p.block.regs[powmanPWrupReq/4]&(1<<idx) != 0 {
				p.block.regs[powmanPWrupReq/4] &^= 1 << idx
			}
		} else if !p.pwrUpValid[idx] {
			p.pwrUpValid[idx] = true
			src := int(v & 0x3f)
			if src < 48 {
				p.pwrUpRaw[idx] = c.Pins.Level(src)
			}
			if p.pwrUpRaw[idx] {
				v |= 0x400 // RAW_STATUS
			} else {
				v &^= 0x400
			}
		}
		p.block.regs[off/4] = v
	case powmanPWrupReq, powmanLastPwrUp:
		p.block.regs[off/4] = v & 0x7f
	default:
		// Remaining registers are stored by regBlock.write.
	}
	p.syncIRQ(c)
}

// applyTimer mutates the timer control state from a direct write (direct=true)
// or from SET/CLR alias masks. setBits requests enable/select/clear controls,
// clearBits requests disabling.
func (p *powmanBlock) applyTimer(c *Chip, setBits, clearBits uint32, direct bool) {
	mask := uint32(0xffff)
	setBits &= mask
	clearBits &= mask

	// RUN starts from the last SET_TIME value; stopping samples elapsed time
	// so read_time keeps the stopped count.
	if setBits&powmanTimerRun != 0 {
		if !p.running {
			p.running = true
			p.baseCyc = c.Cycles
			p.timeBase = p.setTime
		}
	} else if clearBits&powmanTimerRun != 0 {
		if p.running {
			p.timeBase = p.nowMS(c)
			p.running = false
		}
	}
	if setBits&powmanTimerClear != 0 {
		p.timeBase = 0
		p.baseCyc = c.Cycles
	}
	if setBits&powmanTimerAlarmEnab != 0 {
		p.alarmOn = true
	} else if clearBits&powmanTimerAlarmEnab != 0 {
		p.alarmOn = false
	}
	if setBits&powmanTimerPwrUp != 0 {
		p.pwrUp = true
	} else if clearBits&powmanTimerPwrUp != 0 {
		p.pwrUp = false
	}
	if setBits&powmanTimerUseLpos != 0 {
		p.sourceSet = true
		p.useXOSC = false
	}
	if setBits&powmanTimerUseXOSC != 0 {
		p.sourceSet = true
		p.useXOSC = true
	}
	if setBits&powmanTimerFired != 0 || clearBits&powmanTimerFired != 0 {
		p.fired = false
		p.intr &^= powmanIntTimer
	}
	_ = direct
	p.block.regs[powmanTimer/4] = p.timerValue()
}

func (p *powmanBlock) writeState(c *Chip, v uint32) {
	if p.stateChange {
		return
	}
	p.block.regs[powmanState/4] = 0
	req := (v >> 4) & 0xf
	// Req is complemented on the bus: 0 means power-down per domain bit.
	// A request only affects domains selected by a value different from the
	// current state; software writes ~state << 4.
	wanted := (^req) & 0xf
	p.stateReq = wanted
	if wanted&0x8 != 0 {
		// Switched-core stays on (a wake/retain request); apply at once.
		p.stateCur = wanted
		p.stateWait = false
		p.stateChange = false
		p.swcoreDown = false
		p.block.regs[powmanState/4] = p.stateValue()
		return
	}
	// Turning the switched core off waits for the processors to sleep; the
	// wakeup state restores the domains that were on when we went down.
	p.wakeupState = p.stateCur
	p.sleepState = wanted
	p.stateCur = wanted
	p.stateWait = true
	p.swcoreDown = true
	p.block.regs[powmanState/4] = p.stateValue()
}

func (p *powmanBlock) syncIRQ(c *Chip) {
	if (p.intr|p.force)&p.inte&powmanIntTimer != 0 {
		c.PendIRQ(powmanIRQ)
	} else {
		c.ClearPendingIRQ(powmanIRQ)
	}
}

// set handles the +0x2000 SET alias.
func (p *powmanBlock) set(c *Chip, off, v uint32) {
	if off == powmanTimer {
		p.applyTimer(c, v, 0, false)
		p.syncIRQ(c)
		return
	}
	next := p.block.regs[off/4] | (v & 0xffff)
	p.block.regs[off/4] = next
	p.write(c, off, next)
}

// clear handles the +0x3000 CLR alias.
func (p *powmanBlock) clear(c *Chip, off, v uint32) {
	bits := v & 0xffff
	if off == powmanTimer {
		p.applyTimer(c, 0, bits, false)
		p.syncIRQ(c)
		return
	}
	switch off {
	case powmanINTR, powmanINTS:
		p.syncIRQ(c)
		return
	}
	next := p.block.regs[off/4] &^ bits
	p.block.regs[off/4] = next
	p.write(c, off, next)
}

// tick runs once per emulated microsecond and raises the timer interrupt when
// the alarm time has been reached. It also powers the switched core back up on
// an alarm wake when PWRUP_ON_ALARM is armed.
// checkGpioWake evaluates the four PWRUPx wake sources against the current
// pin levels. It latches STATUS and CURRENT_PWRUP_REQ and reports whether a
// wake event is pending.
func (p *powmanBlock) checkGpioWake(c *Chip) bool {
	woke := false
	for i := range 4 {
		off := uint32(powmanPwrUp0 + i*4)
		reg := p.block.regs[off/4]
		if reg&0x40 == 0 {
			continue
		}
		src := int(reg & 0x3f)
		if src >= 48 {
			continue
		}
		level := c.Pins.Level(src)
		edge := reg&0x100 != 0
		dirHigh := reg&0x80 != 0
		if !p.pwrUpValid[i] {
			p.pwrUpValid[i] = true
			p.pwrUpRaw[i] = level
		}
		trigger := false
		if edge {
			if level != p.pwrUpRaw[i] && level == dirHigh {
				trigger = true
			}
		} else if level == dirHigh {
			trigger = true
		}
		// Keep RAW_STATUS in the bit position hardware exposes.
		if level {
			reg |= 0x400
		} else {
			reg &^= 0x400
		}
		p.pwrUpRaw[i] = level
		if trigger {
			reg |= 0x200 // STATUS
			p.block.regs[powmanPWrupReq/4] |= 1 << i
			woke = true
		}
		p.block.regs[off/4] = reg
	}
	return woke
}

// wakeCycle returns the cycle at which the next armed alarm will fire, or 0
// when no timed wake is armed.
func (p *powmanBlock) wakeCycle(c *Chip) uint64 {
	if !p.running || !p.alarmOn || p.fired {
		return 0
	}
	if p.alarm <= p.timeBase {
		return 0
	}
	return p.baseCyc + (p.alarm-p.timeBase)*cyclesPerMillisecond
}

func (p *powmanBlock) alarmWakePending(c *Chip) bool {
	return p.alarmOn && !p.fired && p.nowMS(c) >= p.alarm
}

func (p *powmanBlock) completePstateWake(c *Chip) {
	if c == nil {
		return
	}
	p.block.regs[powmanChipReset/4] |= 0x02000000 // HAD_SWCORE_PD
	p.stateCur = p.wakeupState
	p.stateReq = p.wakeupState
	p.stateWait, p.stateChange, p.swcoreDown = false, false, false
	p.block.regs[powmanState/4] = p.stateValue()
}

func (p *powmanBlock) tick(c *Chip) {
	if p.alarmOn && !p.fired && p.nowMS(c) >= p.alarm {
		p.fired = true
		p.intr |= powmanIntTimer
		if p.pwrUp {
			c.wakeDormant("powman-alarm")
		}
		if p.swcoreDown {
			c.wakeFromPstate()
		}
	}
	p.syncIRQ(c)
}
