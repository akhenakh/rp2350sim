package rp2350

// IO_BANK0 GPIO interrupts. Each pin has four raw events in INTR (one bit per
// event, eight pins per 32-bit word): level low/high are read-only reflections
// of the pin, edge low/high are latched and write-1-to-clear. Three interrupt
// destinations (PROC0, PROC1, DORMANT_WAKE) each have INTE/INTF/INTS arrays;
// INTSn = (INTRn & INTEn) | INTFn. The two processor destinations drive the
// same IO_IRQ_BANK0 number in each core's NVIC.

const (
	gpioIntr0     = 0x230
	gpioProc0Inte = 0x248
	gpioProc0Intf = 0x260
	gpioProc0Ints = 0x278
	gpioProc1Inte = 0x290
	gpioProc1Intf = 0x2a8
	gpioProc1Ints = 0x2c0
	gpioWakeInte  = 0x2d8
	gpioWakeIntf  = 0x2f0
	gpioWakeInts  = 0x308
	gpioIRQWords  = 6
)

// gpioDestBases indexes the three interrupt destinations.
var gpioDestBases = [3][3]uint32{
	{gpioProc0Inte, gpioProc0Intf, gpioProc0Ints},
	{gpioProc1Inte, gpioProc1Intf, gpioProc1Ints},
	{gpioWakeInte, gpioWakeIntf, gpioWakeInts},
}

func (io *ioBank) read(c *Chip, off uint32) (uint32, bool) {
	if io.readsIRQ(off) {
		io.watch(c)
	}
	switch {
	case off < 48*8 && off%8 == 0: // GPIOx_STATUS
		return io.status(c, int(off/8)), true
	case off >= gpioIntr0 && off < gpioIntr0+gpioIRQWords*4:
		return io.intrWord(int((off - gpioIntr0) / 4)), true
	case off >= gpioProc0Ints && off < gpioProc0Ints+gpioIRQWords*4:
		return io.ints(c, 0, int((off-gpioProc0Ints)/4)), true
	case off >= gpioProc1Ints && off < gpioProc1Ints+gpioIRQWords*4:
		return io.ints(c, 1, int((off-gpioProc1Ints)/4)), true
	case off >= gpioWakeInts && off < gpioWakeInts+gpioIRQWords*4:
		return io.ints(c, 2, int((off-gpioWakeInts)/4)), true
	case off >= 0x200 && off < 0x230: // IRQSUMMARY_* (secure and non-secure)
		idx := (off - 0x200) / 4
		dest := int(idx / 4)
		half := int(idx % 2)
		if dest > 2 {
			return 0, true
		}
		return io.summary(c, dest, half), true
	}
	return 0, false
}

// logicalInput applies CTRL.INOVER to the pad input used for levels and edges.
func (io *ioBank) logicalInput(c *Chip, pin int) bool {
	in := c.Pins.PadInput(pin)
	ctrl := io.bank0.regs[(0x04+pin*8)/4]
	switch (ctrl >> 16) & 3 {
	case 1:
		return !in
	case 2:
		return false
	case 3:
		return true
	}
	return in
}

// syncPin updates the edge latches for one pin after an INOVER or pad IE
// change. The first observation only seeds the previous level.
func (io *ioBank) syncPin(c *Chip, pin int) {
	if pin < 0 || pin > 47 {
		return
	}
	io.syncPinValue(pin, io.logicalInput(c, pin))
}

func (io *ioBank) syncPinValue(pin int, in bool) {
	base := uint(pin%8) * 4
	if in {
		io.levelBits[pin/8] |= 1 << (base + 1) // LEVEL_HIGH
		io.levelBits[pin/8] &^= 1 << base      // LEVEL_LOW
	} else {
		io.levelBits[pin/8] |= 1 << base
		io.levelBits[pin/8] &^= 1 << (base + 1)
	}
	if io.prevValid[pin] && in != io.prev[pin] {
		if in {
			io.intr[pin/8] |= 1 << (base + 3) // EDGE_HIGH
		} else {
			io.intr[pin/8] |= 1 << (base + 2) // EDGE_LOW
		}
	}
	io.prev[pin] = in
	io.prevValid[pin] = true
}

// pinChanged is the hot path for an ordinary pin transition: the level is
// already known, so only INOVER and pad input enable need checking.
func (io *ioBank) pinChanged(c *Chip, pin int, level bool) {
	if !io.intrWatched || pin < 0 || pin > 47 {
		return
	}
	in := level
	bit := uint64(1) << uint(pin)
	if c.Pins.pwmPins&bit != 0 {
		in = c.Pins.Level(pin)
	}
	if c.Pins.padIE&bit == 0 {
		in = false
	}
	switch (io.bank0.regs[(0x04+pin*8)/4] >> 16) & 3 {
	case 1:
		in = !in
	case 2:
		in = false
	case 3:
		in = true
	}
	io.syncPinValue(pin, in)
	if io.irqDirty || (io.irqEnabled && io.irqPinMask&bit != 0) {
		io.updateIRQ(c)
	}
}

// readsIRQ reports whether a read observes GPIO interrupt state and should
// start edge tracking.
func (io *ioBank) readsIRQ(off uint32) bool {
	switch {
	case off >= gpioIntr0 && off < gpioIntr0+gpioIRQWords*4:
		return true // INTR0..5
	case off >= gpioProc0Ints && off < gpioProc0Ints+gpioIRQWords*4,
		off >= gpioProc1Ints && off < gpioProc1Ints+gpioIRQWords*4,
		off >= gpioWakeInts && off < gpioWakeInts+gpioIRQWords*4:
		return true // INTS and summaries
	case off >= 0x200 && off < 0x230:
		return true // IRQSUMMARY_*
	}
	return false
}

// watch starts edge tracking at the current pin levels. Edges that happened
// before the first read or enable are folded into one transition per pin.
func (io *ioBank) watch(c *Chip) {
	if io.intrWatched {
		return
	}
	io.intrWatched = true
	c.Pins.irqChange = func(pin int, level bool) { io.pinChanged(c, pin, level) }
	for pin := range 48 {
		io.syncPin(c, pin)
	}
	io.updateIRQ(c)
}

func (io *ioBank) intrWord(w int) uint32 {
	if w < 0 || w >= gpioIRQWords {
		return 0
	}
	return io.intr[w] | io.levelBits[w]
}

func (io *ioBank) ints(c *Chip, dest, w int) uint32 {
	if dest < 0 || dest > 2 || w < 0 || w >= gpioIRQWords {
		return 0
	}
	base := gpioDestBases[dest]
	inte := io.bank0.regs[base[0]/4+uint32(w)]
	intf := io.bank0.regs[base[1]/4+uint32(w)]
	return io.intrWord(w)&inte | intf
}

func (io *ioBank) summary(c *Chip, dest, half int) uint32 {
	var v uint32
	for w := range gpioIRQWords {
		bits := io.ints(c, dest, w)
		for i := range 8 {
			pin := w*8 + i
			if pin >= 48 {
				break
			}
			if bits&(0xF<<(uint(i)*4)) == 0 {
				continue
			}
			if half == 0 && pin < 32 {
				v |= 1 << uint(pin)
			} else if half == 1 && pin >= 32 {
				v |= 1 << uint(pin-32)
			}
		}
	}
	return v
}

// wakeIRQPending reports whether any DORMANT_WAKE interrupt is asserted.
func (io *ioBank) wakeIRQPending(c *Chip) bool {
	for w := range gpioIRQWords {
		if io.ints(c, 2, w) != 0 {
			return true
		}
	}
	return false
}

// updateIRQ drives each processor's GPIO interrupt line from its INTS array.
func (io *ioBank) updateIRQ(c *Chip) {
	if io.irqDirty {
		enabled := io.scanEnabled()
		if io.irqEnabled && !enabled {
			c.clearCorePendingIRQ(0, gpioIRQ)
			c.clearCorePendingIRQ(1, gpioIRQ)
		}
		io.irqEnabled = enabled
		io.irqDirty = false
	}
	if !io.irqEnabled {
		return
	}
	for dest := range 2 {
		asserted := false
		for w := range gpioIRQWords {
			if io.ints(c, dest, w) != 0 {
				asserted = true
				break
			}
		}
		if asserted {
			c.pendCoreIRQ(dest, gpioIRQ)
		} else {
			c.clearCorePendingIRQ(dest, gpioIRQ)
		}
	}
}

// scanEnabled reports whether either processor has an enable or force bit,
// and rebuilds irqPinMask (the pins those bits belong to) for pinChanged's
// hot-path gate. Rebuilt on reset/restore via updateIRQ's irqDirty path.
func (io *ioBank) scanEnabled() bool {
	io.irqPinMask = 0
	for dest := range 2 {
		base := gpioDestBases[dest]
		for w := range gpioIRQWords {
			v := io.bank0.regs[base[0]/4+uint32(w)] | io.bank0.regs[base[1]/4+uint32(w)]
			for i := range 8 {
				if v&(0xF<<(uint(i)*4)) != 0 {
					io.irqPinMask |= 1 << uint(w*8+i)
				}
			}
		}
	}
	return io.irqPinMask != 0
}

// afterReset seeds the edge detector from the post-reset pin levels.
func (io *ioBank) afterReset(c *Chip) {
	io.intr = [6]uint32{}
	io.levelBits = [6]uint32{}
	io.irqEnabled = false
	io.irqDirty = true
	io.intrWatched = false
	c.Pins.irqChange = nil
	io.prevValid = [48]bool{}
	for pin := range 48 {
		io.syncPin(c, pin)
	}
	io.updateIRQ(c)
}

// restore re-seeds the edge detector after a snapshot restore; the latched
// edge bits themselves come from GPIOIntr in the snapshot.
func (io *ioBank) restore(c *Chip) {
	io.irqEnabled = false
	io.irqDirty = true
	io.intrWatched = true
	c.Pins.irqChange = func(pin int, level bool) { io.pinChanged(c, pin, level) }
	io.levelBits = [6]uint32{}
	io.prevValid = [48]bool{}
	for pin := range 48 {
		io.syncPin(c, pin)
	}
	// Recompute from the restored INTE/INTF/INTR; drop a stale peripheral
	// pending bit before the recompute (software pends are untouched).
	c.clearCorePendingIRQ(0, gpioIRQ)
	c.clearCorePendingIRQ(1, gpioIRQ)
	io.updateIRQ(c)
}

func (io *ioBank) status(c *Chip, pin int) uint32 {
	bit := uint64(1) << uint(pin)
	var v uint32
	if c.Pins.PadInput(pin) {
		v |= 1 << 17 // INFROMPAD
	}
	if c.Pins.outputEnabled(pin) {
		v |= 1 << 13 // OETOPAD
	}
	out := c.Pins.Out
	if c.Pins.padISO&bit != 0 {
		out = c.Pins.latchedOut
	}
	if out&bit != 0 {
		v |= 1 << 9 // OUTTOPAD
	}
	w := pin / 8
	rawMask := uint32(0xF) << (uint(pin%8) * 4)
	raw := io.intr[w] & rawMask
	base := uint32(pin%8) * 4
	if io.logicalInput(c, pin) {
		raw |= 1 << (base + 1)
	} else {
		raw |= 1 << base
	}
	irq := false
	for dest := range 2 {
		b := gpioDestBases[dest]
		st := (raw & io.bank0.regs[b[0]/4+uint32(w)]) | io.bank0.regs[b[1]/4+uint32(w)]
		if st&rawMask != 0 {
			irq = true
			break
		}
	}
	switch (io.bank0.regs[(0x04+pin*8)/4] >> 28) & 3 {
	case 1:
		irq = !irq
	case 2:
		irq = false
	case 3:
		irq = true
	}
	if irq {
		v |= 1 << 26 // IRQTOPROC
	}
	return v
}
