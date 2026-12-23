package rp2350

import "github.com/akhenakh/rp2350sim/internal/m33"

// A common firmware idle pattern is a three-instruction MMIO status poll:
//
//	ldr rt, [rn, #imm]   ; read a PIO FSTAT register
//	tst rt, rm           ; test the FIFO-full/empty mask
//	bne ldr              ; spin while asserted
//
// The loop has no side effects beyond the read, and its architectural state
// after any instruction is fully determined by the read value and the loop
// position. Fusing it removes the interpreter dispatch cost while still
// ticking peripherals on every cycle and falling back to normal stepping on
// any interrupt, other-core wake, debugger, trap, profile or fault condition.

// PollFusedCycles reports how many cycles executed through the fused MMIO
// poll-loop path (diagnostics and tests).
func (c *Chip) PollFusedCycles() uint64 { return c.pollFused }

func (c *Chip) pollFstatAddr(addr uint32) int {
	switch addr {
	case pioBase0 + 0x004:
		return 0
	case pioBase1 + 0x004:
		return 1
	case pioBase2 + 0x004:
		return 2
	}
	return -1
}

// matchPollPattern decodes a poll loop starting at ldrPC from predecoded
// instructions. It returns the register fields when the exact pattern holds.
func (c *Chip) matchPollPattern(cpu *m33.CPU, ldrPC uint32) bool {
	h0, ok0 := cpu.CachedHalfword(ldrPC)
	h1, ok1 := cpu.CachedHalfword(ldrPC + 2)
	h2, ok2 := cpu.CachedHalfword(ldrPC + 4)
	if !ok0 || !ok1 || !ok2 || h0 >= 0xE800 || h1 >= 0xE800 || h2 >= 0xE800 {
		return false
	}
	// ldr word immediate (0x6800..0x6FFF), tst reg (0x4200..0x42FF),
	// bne with target equal to the ldr address.
	if h0&0xF800 != 0x6800 || h1&0xFFC0 != 0x4200 || h2&0xFF00 != 0xD100 {
		return false
	}
	rt := uint32(h0) & 7
	rd := uint32(h1) & 7
	if rd != rt { // TST must test the value loaded by the LDR
		return false
	}
	bnePC := ldrPC + 4
	off := int32(int8(h2&0xFF)) << 1
	target := uint32(int32(bnePC) + 4 + off)
	if target != ldrPC {
		return false
	}
	c.pollPC = ldrPC
	c.pollLdr, c.pollTst, c.pollBne = h0, h1, h2
	c.pollRt = rt
	c.pollRn = uint32(h0>>3) & 7
	c.pollImm = uint32(h0>>6) & 0x1F
	c.pollRd = rd
	c.pollRm = uint32(h1>>3) & 7
	c.pollValid = true
	return true
}

// tryDetectPollLoop probes the current PC (and the two preceding halfwords)
// for the poll pattern. It is called only every few dozen cycles, so the scan
// costs nothing on ordinary straight-line code.
func (c *Chip) tryDetectPollLoop() {
	cpu := c.CPU0
	if cpu == nil || cpu.Halted || cpu.Sleeping || cpu.Parked {
		return
	}
	pc := cpu.R[15]
	if pc&1 != 0 {
		return
	}
	for i := range uint32(3) {
		if pc < i*2 {
			continue
		}
		if c.matchPollPattern(cpu, pc-i*2) {
			return
		}
	}
}

// runPollFusion advances a detected poll loop up to remaining cycles. It
// returns the number of cycles consumed (0 means normal Step should run).
func (c *Chip) runPollFusion(remaining uint64) uint64 {
	if remaining == 0 || c.Paused || c.Halted || c.pendingReset || c.fused != nil {
		return 0
	}
	if c.Debug != nil || c.traps != nil || len(c.symbolHooks) != 0 || c.profActive {
		return 0
	}
	cpu, other := c.CPU0, c.CPU1
	if cpu == nil || other == nil || !cpu.PollLoopEligible() || !coreIdle(other) {
		return 0
	}
	pc := c.pollPC
	if cpu.R[15] != pc {
		return 0
	}
	h0, ok0 := cpu.CachedHalfword(pc)
	h1, ok1 := cpu.CachedHalfword(pc + 2)
	h2, ok2 := cpu.CachedHalfword(pc + 4)
	if !ok0 || !ok1 || !ok2 || h0 != c.pollLdr || h1 != c.pollTst || h2 != c.pollBne {
		c.pollValid = false
		return 0
	}
	c.core = 0
	var consumed uint64
	for consumed < remaining {
		if cpu.R[15] != pc {
			break
		}
		addr := cpu.R[c.pollRn] + c.pollImm*4
		pioIdx := c.pollFstatAddr(addr)
		if pioIdx < 0 {
			break
		}
		// LDR
		c.execPC = pc
		c.Cycles++
		consumed++
		c.tickPeripherals()
		if !c.pollCycleOK(cpu, other) {
			c.stepCores()
			c.afterPollCores()
			return consumed
		}
		v := c.pio[pioIdx].fstat()
		if c.HangCycles != 0 {
			c.noteMMIO(addr, v)
		}
		cpu.R[c.pollRt] = v
		cpu.R[15] = pc + 2
		cpu.Cycles++
		c.afterPollInstruction(cpu)
		if c.Hang != nil || c.Paused {
			break
		}
		if consumed >= remaining {
			// The TST instruction is left for normal stepping.
			break
		}
		// TST
		c.execPC = pc + 2
		c.Cycles++
		consumed++
		c.tickPeripherals()
		if !c.pollCycleOK(cpu, other) {
			c.stepCores()
			c.afterPollCores()
			return consumed
		}
		cpu.SetNZForced(cpu.R[c.pollRd] & cpu.R[c.pollRm])
		cpu.R[15] = pc + 4
		cpu.Cycles++
		c.afterPollInstruction(cpu)
		if c.Hang != nil || c.Paused {
			break
		}
		if consumed >= remaining {
			// The BNE instruction is left for normal stepping.
			break
		}
		// BNE
		c.execPC = pc + 4
		c.Cycles++
		consumed++
		c.tickPeripherals()
		if !c.pollCycleOK(cpu, other) {
			c.stepCores()
			c.afterPollCores()
			return consumed
		}
		if !cpu.ZeroFlag() {
			cpu.R[15] = pc
		} else {
			cpu.R[15] = pc + 6
		}
		cpu.Cycles++
		c.afterPollInstruction(cpu)
		if c.Hang != nil || c.Paused || cpu.R[15] != pc {
			break
		}
	}
	if consumed > 0 {
		c.afterPollCores()
		c.pollFused += consumed
	}
	return consumed
}

func (c *Chip) pollCycleOK(cpu, other *m33.CPU) bool {
	if c.Paused || c.Halted || c.Debug != nil || c.traps != nil || c.profActive ||
		len(c.symbolHooks) != 0 || !cpu.PollLoopEligible() || !coreIdle(other) {
		return false
	}
	return true
}

func (c *Chip) afterPollInstruction(cpu *m33.CPU) {
	if c.HangCycles != 0 && c.Cycles&(hangSampleCycles-1) == 0 {
		c.hangSample(0, cpu.R[15])
	}
}

func (c *Chip) afterPollCores() {
	if c.powman != nil && c.powman.swcoreDown && !c.pstateSleep &&
		coreIdle(c.CPU0) && coreIdle(c.CPU1) {
		c.pstateSleep = true
		c.pstateWakeAt = 0
	}
}
