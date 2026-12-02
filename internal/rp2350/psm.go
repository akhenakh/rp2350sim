package rp2350

// PSM (power state machine) at 0x40018000. Only the processor 1 force-off
// control is modelled: multicore_reset_core1() asserts PROC1 through the
// +0x2000 SET alias, polls FRCE_OFF until it reads back, then clears it
// through the +0x3000 CLR alias and waits for core 1's bootrom 0 push.
const (
	psmBase         = 0x40018000
	psmFrceOff      = 0x04
	psmDone         = 0x0C
	psmFrceOffProc1 = 1 << 24
	psmDoneMask     = 0x01FFFFFF // PROC_COLD through PROC1
)

func newPSM(c *Chip) *regBlock {
	b := newRegBlock(psmBase, 0x1000)
	b.readFn = func(c *Chip, off uint32) (uint32, bool) {
		if off != psmDone {
			return 0, false
		}
		done := uint32(psmDoneMask)
		if c.psmForced {
			done &^= psmFrceOffProc1
		}
		return done, true
	}
	b.writeFn = func(c *Chip, off, v uint32) {
		if off != psmFrceOff {
			return
		}
		on := v&psmFrceOffProc1 != 0
		if on == c.psmForced {
			return
		}
		c.psmForced = on
		if on {
			c.holdCore1()
			return
		}
		c.releaseCore1()
	}
	b.resetFn = func(c *Chip) { c.psmForced = false }
	return b
}

// holdCore1 takes processor 1 through a hard reset. Its private SCS and launch
// handshake state are cleared, and any queued FIFO traffic is dropped.
func (c *Chip) holdCore1() {
	c.resetCore(1)
	c.sio.flushFIFOs(c)
}

// releaseCore1 brings processor 1 out of reset. The bootrom drains its mailbox
// and pushes a 0 to core 0 before waiting for a launch sequence.
func (c *Chip) releaseCore1() {
	c.sio.restartCore1(c)
}
