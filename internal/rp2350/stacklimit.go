package rp2350

import "github.com/akhenakh/rp2350sim/internal/m33"

// Stack limit enforcement: an SP update below the active MSPLIM/PSPLIM raises
// a UsageFault with UFSR.STKOF. Every instruction that updates SP checks the
// new value before committing it, so no per-instruction level scan is needed.

// stackLimitFault records STKOF and enters the UsageFault handler. It returns
// true when the stack update must be abandoned.
func (c *Chip) stackLimitFault(cpu *m33.CPU) bool {
	if cpu == nil {
		return true
	}
	n := c.ppbForCore()
	n.cfsr |= 1 << 20 // UFSR.STKOF
	if n.executionPriority(cpu) < 0 {
		if n.ccr&(1<<10) != 0 { // CCR.STKOFHFNMIGN
			return false
		}
		cpu.Halt("stack limit violation at priority < 0")
		return true
	}
	if cpu.Interrupts == nil || !cpu.Interrupts.CanTakeSync(cpu, 6) {
		// A disabled or preempted UsageFault escalates to HardFault and marks
		// HFSR.FORCED.
		n.hfsr |= 1 << 30
		if cpu.IPSR == 3 {
			cpu.Halt("stack limit fault escalated to lockup")
		} else {
			cpu.Exception(3)
		}
		return true
	}
	cpu.Exception(6) // UsageFault
	return true
}
