package rp2350

import "github.com/akhenakh/rp2350sim/internal/m33"

// MPU enforcement. The Cortex-M33 MPU (Armv8-M) is configured through the
// PPB registers already stored in ppb.go (MPU_CTRL, MPU_RNR, MPU_RBAR,
// MPU_RLAR, MPU_MAIR). This file adds the access checks that turn those
// settings into MemManage faults.

// updateMPUActive caches whether either core has the MPU enabled and mirrors
// the per-core bit into the CPU so the fetch path can skip the execute check.
func (c *Chip) updateMPUActive() {
	on0 := c.ppb[0] != nil && c.ppb[0].mpuCtrl&1 != 0
	on1 := c.ppb[1] != nil && c.ppb[1].mpuCtrl&1 != 0
	c.mpuAny = on0 || on1
	if c.CPU0 != nil {
		c.CPU0.MPUActive = on0
	}
	if c.CPU1 != nil {
		c.CPU1.MPUActive = on1
	}
}

// mpuCheck is the inlineable fast path: the full region scan only runs while
// at least one MPU is enabled.
func (c *Chip) mpuCheck(addr uint32, size int, write, exec bool) bool {
	return !c.mpuAny || c.mpuAllowed(addr, size, write, exec)
}

// mpuPrivileged reports whether the current execution context is privileged.
func (c *Chip) mpuPrivileged() bool {
	cpu := c.CPU0
	if c.core == 1 {
		cpu = c.CPU1
	}
	if cpu == nil {
		return true
	}
	if cpu.IPSR != 0 {
		return true // handler mode is always privileged
	}
	return cpu.CONTROL&1 == 0
}

// mpuRegion returns the index of the highest-numbered enabled region
// containing addr, or -1 if none matches (or MPU disabled).
func (c *Chip) mpuRegion(addr uint32) int {
	n := c.ppbForCore()
	if n.mpuCtrl&1 == 0 {
		return -1
	}
	best := -1
	for i := range mpuRegions {
		rlar := n.mpuRlar[i]
		if rlar&1 == 0 {
			continue
		}
		rbar := n.mpuRbar[i]
		base := rbar & 0xFFFFFFE0
		limit := (rlar & 0xFFFFFFE0) | 0x1F
		if addr >= base && addr <= limit {
			if i > best {
				best = i
			}
		}
	}
	return best
}

// mpuAllowed reports whether an access of the given type is permitted.
// Only architectural CPU accesses are checked: DMA, host devices and the
// debugger reach the bus with inCPU clear (or remoteBus set) and bypass it.
func (c *Chip) mpuAllowed(addr uint32, size int, write, exec bool) bool {
	if !c.mpuAny || !c.inCPU || c.remoteBus > 0 || c.inMPUFault {
		return true
	}
	if c.pendingMPU {
		// A fault is already pending for this instruction: drop any further
		// access instead of running the rest of the sequence.
		return false
	}
	n := c.ppbForCore()
	if n.mpuCtrl&1 == 0 {
		return true
	}
	priv := c.mpuPrivileged()
	// The PPB always uses the default memory map: privileged data accesses
	// are allowed, unprivileged ones fault, and execution is blocked. The
	// NVIC/debug registers cannot be covered by an MPU region.
	if addr >= 0xE0000000 && addr < 0xE0100000 {
		return priv && !exec
	}
	// HFNMIENA=0 disables the MPU in HardFault, NMI and when FAULTMASK forces
	// the execution priority below 0, including in Thread mode.
	if n.mpuCtrl&2 == 0 {
		cpu := c.CPU0
		if c.core == 1 {
			cpu = c.CPU1
		}
		if cpu != nil && n.executionPriority(cpu) < 0 {
			return true
		}
	}
	region := c.mpuRegion(addr)
	// Region edges are 32-byte aligned, so both ends can only be in
	// different regions when the access crosses a 32-byte boundary. Both
	// halves must be permitted; the background map only covers the half
	// that has no matching region.
	if size > 1 {
		end := addr + uint32(size) - 1
		if (addr ^ end) >= 32 {
			endRegion := c.mpuRegion(end)
			if endRegion != region {
				return c.mpuRegionAllows(n, region, priv, write, exec) &&
					c.mpuRegionAllows(n, endRegion, priv, write, exec)
			}
		}
	}
	return c.mpuRegionAllows(n, region, priv, write, exec)
}

// mpuRegionAllows applies one region's permissions, or the privileged
// background map when region is -1.
func (c *Chip) mpuRegionAllows(n *NVIC, region int, priv, write, exec bool) bool {
	if region < 0 {
		return priv && n.mpuCtrl&4 != 0
	}
	rbar := n.mpuRbar[region]
	ap := (rbar >> 1) & 3
	xn := rbar & 1

	if exec && xn != 0 {
		return false
	}
	if !write {
		// read or fetch
		if !priv {
			// unprivileged read allowed only if NP bit set (AP 01 or 11)
			if ap&1 == 0 {
				return false
			}
		}
		// privileged read always allowed for a matching region
		return true
	}
	// write
	if priv {
		// privileged write allowed only if not read-only (AP 00 or 01)
		return ap&2 == 0
	}
	// unprivileged write allowed only if AP == 01 (RW all)
	return ap == 1
}

// CheckExec validates a full 32-bit instruction fetch, which may cross a
// region boundary that the first halfword check did not cover.
func (c *Chip) CheckExec(addr uint32, size int) bool {
	if c.mpuCheck(addr, size, false, true) {
		return true
	}
	c.mpuFault(addr, false, true)
	return false
}

// mpuFault records a MemManage violation for the instruction that is
// executing. The bus access that triggered it is dropped; raisePendingMPU
// enters the handler once the instruction retires.
func (c *Chip) mpuFault(addr uint32, write, exec bool) {
	if c.inMPUFault || c.pendingMPU {
		return
	}
	n := c.ppbForCore()
	if cpu := n.cpu(); cpu != nil {
		cpu.FaultIT = cpu.ITState()
		if cpu.FetchingSecondHalf {
			exec = true
		}
	}
	mmfsr := uint32(0)
	if exec {
		mmfsr |= 1 << 0 // IACCVIOL
	} else {
		n.mmfar = addr
		mmfsr |= 1 << 1 // DACCVIOL
		mmfsr |= 1 << 7 // MMARVALID
	}
	n.cfsr = (n.cfsr &^ 0xFF) | (mmfsr & 0xFF)
	c.pendingMPU = true
}

// raisePendingMPU enters the MemManage handler (or escalates to HardFault) for
// a violation recorded during the instruction that just retired. execPC is the
// instruction address, so the frame returns to the faulting instruction rather
// than the one after it.
func (c *Chip) raisePendingMPU(cpu *m33.CPU) {
	if !c.pendingMPU || cpu == nil {
		return
	}
	c.pendingMPU = false
	if cpu.Interrupts == nil {
		return
	}
	c.inMPUFault = true
	cpu.R[15] = c.execPC
	if !cpu.Interrupts.CanTakeSync(cpu, 4) {
		// A disabled or preempted MemManage escalates to HardFault and marks
		// HFSR.FORCED.
		if n := c.ppbForCore(); n != nil {
			n.hfsr |= 1 << 30
		}
		// HardFault itself cannot preempt NMI or FAULTMASK (execution
		// priority < -1); entering it anyway would violate the escalation
		// rules. That case is lockup.
		if cpu.IPSR == 3 || !cpu.Interrupts.CanTakeSync(cpu, 3) {
			cpu.Halt("MPU fault escalated to lockup")
		} else {
			cpu.Exception(3)
		}
	} else {
		cpu.Exception(4)
	}
	c.inMPUFault = false
}

// ReadVector fetches an exception vector through the default memory map. The
// PPB and vector fetches are not subject to the MPU, and exception entry is
// privileged even when the interrupted thread was not.
func (c *Chip) ReadVector(addr uint32) uint32 {
	saved := c.inCPU
	c.inCPU = false
	v := c.Read32(addr)
	c.inCPU = saved
	return v
}
