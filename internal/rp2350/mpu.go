package rp2350

// MPU enforcement. The Cortex-M33 MPU (Armv8-M) is configured through the
// PPB registers already stored in ppb.go (MPU_CTRL, MPU_RNR, MPU_RBAR,
// MPU_RLAR, MPU_MAIR). This file adds the access checks that turn those
// settings into MemManage faults.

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

// mpuEnabled reports whether the MPU is active for the current security state.
func (c *Chip) mpuEnabled() bool {
	n := c.ppbForCore()
	return n.mpuCtrl&1 != 0
}

// mpuRegion returns the index of the highest-numbered enabled region
// containing addr, or -1 if none matches (or MPU disabled).
func (c *Chip) mpuRegion(addr uint32) int {
	n := c.ppbForCore()
	if n.mpuCtrl&1 == 0 {
		return -1
	}
	best := -1
	for i := 0; i < mpuRegions; i++ {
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
func (c *Chip) mpuAllowed(addr uint32, size int, write, exec bool) bool {
	if c.inMPUFault {
		return true
	}
	n := c.ppbForCore()
	if n.mpuCtrl&1 == 0 {
		return true
	}
	priv := c.mpuPrivileged()
	region := c.mpuRegion(addr)
	// Check that the whole access fits in one region; a straddling access is
	// a fault if either byte is uncovered or in a different region.
	if size > 1 {
		end := addr + uint32(size) - 1
		if c.mpuRegion(end) != region {
			region = -2 // force fault
		}
	}
	if region == -2 {
		// straddling/uncovered → fault for unprivileged, allow for privileged
		if !priv {
			return false
		}
		// privileged: background map if PRIVDEFENA
		if n.mpuCtrl&4 != 0 {
			return true
		}
		return true // permissive for privileged
	}
	if region < 0 {
		// no matching region
		if !priv {
			return false
		}
		if n.mpuCtrl&4 != 0 {
			return true
		}
		return true
	}
	rbar := n.mpuRbar[region]
	ap := (rbar >> 1) & 3
	xn := rbar & 1

	if exec && xn != 0 {
		return false
	}
	if !write {
		// read
		if !priv {
			// unprivileged read allowed only if NP bit set (AP 01 or 11)
			if ap&1 == 0 {
				return false
			}
		}
		// privileged read always allowed for a matching region
	} else {
		// write
		if priv {
			// privileged write allowed only if not read-only (AP 00 or 01)
			if ap&2 != 0 {
				return false
			}
		} else {
			// unprivileged write allowed only if AP == 01 (RW all)
			if ap != 1 {
				return false
			}
		}
	}
	return true
}

// mpuFault raises a MemManage fault (or escalates to HardFault) for the
// given access.
func (c *Chip) mpuFault(addr uint32, write, exec bool) {
	if c.inMPUFault {
		return
	}
	c.inMPUFault = true
	n := c.ppbForCore()
	if !exec {
		n.mmfar = addr
	}
	mmfsr := uint32(0)
	if exec {
		mmfsr |= 1 << 0 // IACCVIOL
	} else {
		mmfsr |= 1 << 1 // DACCVIOL
		mmfsr |= 1 << 7 // MMARVALID
	}
	n.cfsr = (n.cfsr &^ 0xFF) | (mmfsr & 0xFF)

	cpu := c.CPU0
	if c.core == 1 {
		cpu = c.CPU1
	}
	if cpu != nil && cpu.Interrupts != nil {
		if !cpu.Interrupts.CanTakeSync(cpu, 4) {
			if cpu.FAULTMASK&1 != 0 || cpu.IPSR == 3 {
				cpu.Halt("MPU fault escalated to lockup")
			} else {
				cpu.Exception(3)
			}
		} else {
			cpu.Exception(4)
		}
	}
	c.inMPUFault = false
}
