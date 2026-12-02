package rp2350

import "github.com/akhenakh/rp2350sim/internal/m33"

// Stack limit enforcement: an SP update below the active MSPLIM/PSPLIM raises
// a UsageFault with UFSR.STKOF. The push/SUB helpers check before committing
// the new SP; the per-instruction check catches any remaining SP write.
func (c *Chip) stackLimitViolated(cpu *m33.CPU) bool {
	limit := cpu.MSPLIM
	if cpu.IPSR == 0 && cpu.CONTROL&2 != 0 {
		limit = cpu.PSPLIM
	}
	return limit != 0 && cpu.R[13] < limit
}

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
