package rp2350

import "math/bits"

// PinState holds the externally visible state of the 48 GPIO pins.
type PinState struct {
	Out, OE  uint64 // output latch and output enable, per pin
	Func     [48]uint8
	PullUp   [48]bool
	PullDown [48]bool
	// ExtPullUp models a pull-up resistor on a sensor module. It survives
	// PADS_BANK0 writes, unlike the pad's internal PUE bit.
	ExtPullUp uint64

	// PADS_BANK0 controls. padIE gates the pad's digital input back to the
	// peripherals; padISO isolates the pad and holds the output enable,
	// output level and pull-up state captured when isolation was asserted;
	// padOD forces the output buffer off with priority over every peripheral.
	padIE  uint64
	padOD  uint64
	padISO uint64

	// latched controls presented to pads whose ISO bit is set.
	latchedOut    uint64
	latchedOE     uint64
	latchedPullUp uint64

	// Bit-parallel summaries used by PIO's always-on input synchronizers.
	pullUpMask uint64
	pwmPins    uint64
	// pinsGen bumps on every change to Out/OE/ExtLevel/ExtValid/
	// ExtPullUp/pullUpMask/pwmPins/padIE/padISO/padOD. The PIO input
	// cache compares this one counter instead of all ten fields:
	// every writer of those fields must bump it (setOutput/setOE,
	// SetExternal/ReleaseExternal, pinsChanged for bulk SIO/libcoproc
	// writes, writePinMaskBulk, PADS/FUNCSEL write handlers, reset,
	// snapshot restore, EnableExtPullUp). Direct field pokes from
	// tests are safe only before the first pioInputLevels call (the
	// valid flag gates the first computation).
	pinsGen uint64

	// ExtLevel is a level driven by an external device (or the UI); ExtValid
	// marks which pins are actually driven externally.
	ExtLevel uint64
	ExtValid uint64

	// Analog holds externally applied voltages (0..3.3 V) per pin;
	// AnalogValid marks them. A valid analog source overrides the digital
	// level when the chip is not driving the pin.
	Analog      [48]float32
	AnalogValid [48]bool

	// OnChange is called when a pin's resolved level changes.
	OnChange func(pin int, level bool)
	// changeListeners are additional edge observers (decoders, bus models).
	// They are kept separate so an application can use OnChange for its own
	// chaining without dropping device listeners. Each carries a pin mask
	// so hot paths (PIO bulk writes) can skip listeners that do not care
	// about the pins being driven; watchedMask is their union (all pins
	// when OnChange/irqChange is installed).
	changeListeners []pinListener
	watchedMask     uint64
	// pioPinsMask[b] is the set of pins currently routed to PIO block b,
	// maintained on FUNCSEL writes for the bulk level-write fast path.
	pioPinsMask [3]uint64
	// sioPinsMask is the set of pins with FUNCSEL=SIO; only those pads see
	// the SIO output latches.
	sioPinsMask uint64
	// irqChange is the GPIO interrupt bank's optional hot-path observer. It is
	// installed only after firmware first reads or enables GPIO interrupts.
	irqChange func(pin int, level bool)

	// suppressNotify defers edge notifications while a PIO block collates
	// all SMs' writes for one cycle; touched pins are flushed once in
	// first-touch order with their net final level.
	suppressNotify int
	notifyQueue    [48]int
	notifyN        int

	// LevelOverride, when it returns ok, supplies a pin's level from a
	// peripheral that drives it between microsecond ticks (the PWM slices).
	LevelOverride func(pin int) (level bool, ok bool)
	// LevelOverridePWM marks the built-in PWM override, whose levels can be
	// cached while no PWM slice is enabled. A custom override must leave this
	// false so every PWM pin is re-evaluated.
	LevelOverridePWM bool
}

func NewPinState() *PinState {
	p := &PinState{}
	p.reset()
	return p
}

func (p *PinState) reset() {
	p.Out = 0
	p.OE = 0
	p.ExtLevel = 0
	p.ExtValid = 0
	p.AnalogValid = [48]bool{}
	p.PullUp = [48]bool{}
	p.PullDown = [48]bool{}
	p.pullUpMask = 0
	p.pwmPins = 0
	p.pioPinsMask = [3]uint64{}
	p.sioPinsMask = 0
	p.padIE = 0
	p.padOD = 0
	p.padISO = 1<<48 - 1
	p.latchedOut = 0
	p.latchedOE = 0
	p.latchedPullUp = 0
	for i := range p.PullDown {
		p.PullDown[i] = true
	}
	for i := range p.Func {
		p.Func[i] = 0x1F // FUNCSEL_NULL
	}
	p.suppressNotify = 0
	p.notifyN = 0
	p.pinsGen++
}

// Level returns the resolved level of a pin on the wire. Pad isolation holds
// the latched output and pull state, and output disable releases the pad.
func (p *PinState) Level(pin int) bool {
	if pin < 0 || pin > 47 {
		return false
	}
	if p.LevelOverride != nil && !p.isolated(pin) && p.outputEnabled(pin) {
		if level, ok := p.LevelOverride(pin); ok {
			return level
		}
	}
	return p.rawLevel(pin)
}

// Levels returns the resolved digital level of every pin as a bit mask. It is
// the bit-parallel equivalent of Level(pin) for pins 0..47, used by the logic
// analyzer to sample a whole window without 48 branches per sample.
func (p *PinState) Levels() uint64 {
	out, oe, _ := p.padView(p.Out, p.OE, 0)
	pulls := p.pullUpMask
	if p.padISO != 0 {
		pulls = (pulls &^ p.padISO) | (p.latchedPullUp & p.padISO)
	}
	pulls |= p.ExtPullUp
	ext := p.ExtValid
	levels := (out & oe) | (p.ExtLevel &^ oe & ext) | (pulls &^ oe &^ ext)
	if p.LevelOverride != nil {
		for m := p.pwmPins; m != 0; m &= m - 1 {
			pin := bits.TrailingZeros64(m)
			bit := uint64(1) << uint(pin)
			if oe&bit == 0 || p.padISO&bit != 0 {
				// An isolated pad keeps its latched level; the peripheral
				// override must not show through.
				continue
			}
			if level, ok := p.LevelOverride(pin); ok {
				if level {
					levels |= bit
				} else {
					levels &^= bit
				}
			}
		}
	}
	return levels
}

// PadInput reports the digital value the pad presents to the peripheral input
// mux. A pad with input enable clear reads low, as on hardware.
func (p *PinState) PadInput(pin int) bool {
	if pin < 0 || pin > 47 || p.padIE&(uint64(1)<<uint(pin)) == 0 {
		return false
	}
	return p.Level(pin)
}

func (p *PinState) isolated(pin int) bool {
	return p.padISO&(uint64(1)<<uint(pin)) != 0
}

// outputEnabled reports whether the pad's output buffer drives the wire,
// honoring the isolation latch and PADS_BANK0.OD.
func (p *PinState) outputEnabled(pin int) bool {
	bit := uint64(1) << uint(pin)
	if p.padOD&bit != 0 {
		return false
	}
	if p.padISO&bit != 0 {
		return p.latchedOE&bit != 0
	}
	return p.OE&bit != 0
}

func (p *PinState) outputLevel(pin int) bool {
	bit := uint64(1) << uint(pin)
	if p.padISO&bit != 0 {
		return p.latchedOut&bit != 0
	}
	return p.Out&bit != 0
}

func (p *PinState) pullUpEnabled(pin int) bool {
	if p.isolated(pin) {
		return p.latchedPullUp&(uint64(1)<<uint(pin)) != 0
	}
	return p.PullUp[pin]
}

// padView applies the isolation latches and output disable to a set of pad
// control signals.
func (p *PinState) padView(out, oe, pullUp uint64) (uint64, uint64, uint64) {
	if p.padISO != 0 {
		out = (out &^ p.padISO) | (p.latchedOut & p.padISO)
		oe = (oe &^ p.padISO) | (p.latchedOE & p.padISO)
		pullUp = (pullUp &^ p.padISO) | (p.latchedPullUp & p.padISO)
	}
	return out, oe &^ p.padOD, pullUp
}

// latchPad captures the controls presented to a pad when isolation is
// asserted.
func (p *PinState) latchPad(pin int) {
	bit := uint64(1) << uint(pin)
	p.latchedOut = (p.latchedOut &^ bit) | (p.Out & bit)
	p.latchedOE = (p.latchedOE &^ bit) | (p.OE & bit)
	if p.PullUp[pin] {
		p.latchedPullUp |= bit
	} else {
		p.latchedPullUp &^= bit
	}
}

func (p *PinState) rawLevel(pin int) bool {
	if p.outputEnabled(pin) {
		return p.outputLevel(pin)
	}
	bit := uint64(1) << uint(pin)
	if p.ExtValid&bit != 0 {
		return p.ExtLevel&bit != 0
	}
	return p.pullUpEnabled(pin) || p.ExtPullUp&bit != 0
}

// Voltage returns the pin voltage for the scope: the chip's driven level when
// it owns the pin, otherwise the external analog value, otherwise the resolved
// digital level as 0 or 3.3 V.
func (p *PinState) Voltage(pin int) float32 {
	if pin < 0 || pin > 47 {
		return 0
	}
	if p.LevelOverride != nil && !p.isolated(pin) && p.outputEnabled(pin) {
		if level, ok := p.LevelOverride(pin); ok {
			if level {
				return 3.3
			}
			return 0
		}
	}
	if p.outputEnabled(pin) {
		if p.outputLevel(pin) {
			return 3.3
		}
		return 0
	}
	if p.AnalogValid[pin] {
		return p.Analog[pin]
	}
	if p.Level(pin) {
		return 3.3
	}
	return 0
}

// SetAnalog applies an external voltage to a pin (0..3.3 V).
func (p *PinState) SetAnalog(pin int, volts float32) {
	if pin < 0 || pin > 47 {
		return
	}
	if volts < 0 {
		volts = 0
	}
	if volts > 3.3 {
		volts = 3.3
	}
	p.Analog[pin] = volts
	p.AnalogValid[pin] = true
}

// ClearAnalog removes an external analog source.
func (p *PinState) ClearAnalog(pin int) {
	if pin >= 0 && pin < 48 {
		p.AnalogValid[pin] = false
	}
}

// SetExternal drives a pin from the board model.
func (p *PinState) SetExternal(pin int, level bool) {
	if pin < 0 || pin > 47 {
		return
	}
	before := p.Level(pin)
	bit := uint64(1) << uint(pin)
	if p.ExtValid&bit == 0 || (p.ExtLevel&bit != 0) != level {
		p.pinsGen++
	}
	p.ExtValid |= bit
	if level {
		p.ExtLevel |= bit
	} else {
		p.ExtLevel &^= bit
	}
	p.notifyChange(pin, before)
}

// EnableExtPullUp adds a module pull-up on a pin (see ExtPullUp).
func (p *PinState) EnableExtPullUp(pin int) {
	if pin < 0 || pin > 47 {
		return
	}
	bit := uint64(1) << uint(pin)
	if p.ExtPullUp&bit == 0 {
		p.ExtPullUp |= bit
		p.pinsGen++
	}
}

// ReleaseExternal stops driving a pin from the board model.
func (p *PinState) ReleaseExternal(pin int) {
	if pin < 0 || pin > 47 {
		return
	}
	before := p.Level(pin)
	bit := uint64(1) << uint(pin)
	if p.ExtValid&bit != 0 {
		p.ExtValid &^= bit
		p.pinsGen++
	}
	p.notifyChange(pin, before)
}

func (p *PinState) notifyChange(pin int, before bool) {
	if after := p.Level(pin); after != before {
		p.fireChange(pin, after)
	}
}

// AddChangeListener registers an edge observer. Unlike OnChange it can be
// added by any number of devices independently.
func (p *PinState) AddChangeListener(fn func(pin int, level bool)) {
	if fn != nil {
		p.changeListeners = append(p.changeListeners, pinListener{mask: ^uint64(0), fn: fn})
		p.watchedMask = ^uint64(0)
	}
}

// AddMaskChangeListener registers an edge observer for only the pins in
// mask; other pins' transitions do not invoke it.
func (p *PinState) AddMaskChangeListener(mask uint64, fn func(pin int, level bool)) {
	if fn != nil && mask != 0 {
		p.changeListeners = append(p.changeListeners, pinListener{mask: mask, fn: fn})
		p.watchedMask |= mask
	}
}

type pinListener struct {
	mask uint64
	fn   func(pin int, level bool)
}

// watchedMask64 is the union of pins any edge observer can fire for:
// all pins while OnChange/irqChange (unmasked observers) are installed.
func (p *PinState) watchedMask64() uint64 {
	if p.OnChange != nil || p.irqChange != nil {
		return ^uint64(0)
	}
	return p.watchedMask
}

// DataWordFast returns the 16 bits on pins [data0, data0+16) directly from
// the output latch when the pad view for those pins is the identity (all
// driven outputs, no isolation/output-disable/input-gate bits, and no
// peripheral level override on them). ok=false means the caller must fall
// back to Levels().
func (p *PinState) DataWordFast(data0 int) (uint16, bool) {
	mask := uint64(0xFFFF) << uint(data0)
	if p.OE&mask != mask || (p.padISO|p.padOD|p.pwmPins)&mask != 0 || p.padIE&mask != mask {
		return 0, false
	}
	if p.LevelOverride != nil && (!p.LevelOverridePWM || p.pwmPins&mask != 0) {
		return 0, false
	}
	return uint16(p.Out >> uint(data0)), true
}

// fireChange reports one resolved-level transition to every observer.
func (p *PinState) fireChange(pin int, level bool) {
	if p.suppressNotify > 0 {
		for i := range p.notifyN {
			if p.notifyQueue[i] == pin {
				return
			}
		}
		if p.notifyN < len(p.notifyQueue) {
			p.notifyQueue[p.notifyN] = pin
			p.notifyN++
		}
		return
	}
	if p.OnChange != nil {
		p.OnChange(pin, level)
	}
	if p.irqChange != nil {
		p.irqChange(pin, level)
	}
	bit := uint64(1) << uint(pin)
	for _, l := range p.changeListeners {
		if l.mask&bit != 0 {
			l.fn(pin, level)
		}
	}
}

func (p *PinState) setOutput(pin int, level bool) {
	bit := uint64(1) << uint(pin)
	// The latch already holds the level: the resolved level cannot change,
	// and PIO side-set/sticky paths re-drive unchanged pins constantly.
	if p.Out&bit != 0 == level {
		return
	}
	before := p.rawLevel(pin)
	if level {
		p.Out |= bit
	} else {
		p.Out &^= bit
	}
	p.pinsGen++
	if p.OnChange != nil || p.irqChange != nil || len(p.changeListeners) != 0 {
		if after := p.rawLevel(pin); after != before {
			p.fireChange(pin, after)
		}
	}
}

func (p *PinState) setOE(pin int, oe bool) {
	bit := uint64(1) << uint(pin)
	if p.OE&bit != 0 == oe {
		return
	}
	before := p.rawLevel(pin)
	if oe {
		p.OE |= bit
	} else {
		p.OE &^= bit
	}
	p.pinsGen++
	if p.OnChange != nil || p.irqChange != nil || len(p.changeListeners) != 0 {
		if after := p.rawLevel(pin); after != before {
			p.fireChange(pin, after)
		}
	}
}

// ioBank models IO_BANK0 and PADS_BANK0.
type ioBank struct {
	bank0 *regBlock
	pads  *regBlock
	// intr holds the latched edge bits for INTR0..5; levelBits mirrors the
	// current LEVEL_LOW/LEVEL_HIGH fields for each word.
	intr      [6]uint32
	levelBits [6]uint32
	// prev is the last logical input (after INOVER) used for edge detection.
	prev      [48]bool
	prevValid [48]bool
	// irqEnabled caches whether any processor INTE/INTF can assert; irqDirty
	// marks a register write that must re-evaluate it. intrWatched starts edge
	// tracking when firmware first reads or enables the GPIO IRQ registers.
	irqEnabled bool
	irqDirty   bool
	// irqPinMask is the set of pins with any INTE/INTF bit on either
	// processor, rebuilt by scanEnabled when irqDirty. pinChanged only
	// re-evaluates the IRQ line for flips on these pins: a flip elsewhere
	// still updates the INTR latches but cannot change INTS.
	irqPinMask  uint64
	intrWatched bool
}

const (
	padsBase   = 0x40038000
	sioFuncSel = 5
	// gpioIRQ is IO_IRQ_BANK0. PROC0 and PROC1 have separate enables but the
	// same interrupt number in each core's NVIC.
	gpioIRQ = 21
)

func (io *ioBank) init(c *Chip) {
	io.bank0 = newRegBlock(0x40028000, 0x1000)
	io.pads = newRegBlock(padsBase, 0x1000)

	io.bank0.readFn = io.read
	io.bank0.writeFn = func(c *Chip, off, v uint32) {
		switch {
		case off >= 0x04 && off < 0x04+8*48 && (off-0x04)%8 == 0:
			pin := int((off - 0x04) / 8)
			old := c.Pins.Func[pin]
			c.Pins.Func[pin] = uint8(v & 0x1F)
			bit := uint64(1) << uint(pin)
			// A PIO pindir/output is latched in the block even while the pad
			// is routed elsewhere. The pico-sdk's cyw43 driver sets the
			// pindirs before it switches FUNCSEL to PIO, so re-apply the
			// latched state when the pad becomes a PIO pin.
			if id := int(c.Pins.Func[pin]) - 6; id >= 0 && id < len(c.pio) && c.pio[id] != nil {
				pio := c.pio[id]
				c.Pins.setOutput(pin, pio.outVal&bit != 0)
				c.Pins.setOE(pin, pio.outOE&bit != 0)
			}
			// Leaving PIO must release the pad: Out/OE are one shared latch, so
			// the last PIO level would otherwise keep driving a NULL or SIO pin.
			if oldID := int(old) - 6; oldID >= 0 && oldID < len(c.pio) && c.pio[oldID] != nil {
				newID := int(c.Pins.Func[pin]) - 6
				if newID < 0 || newID >= len(c.pio) || c.pio[newID] == nil {
					c.Pins.setOutput(pin, false)
					c.Pins.setOE(pin, false)
				}
			}
			// Entering SIO selects the SIO latches for this pad.
			if c.Pins.Func[pin] == sioFuncSel {
				c.Pins.setOutput(pin, c.sio.out&bit != 0)
				c.Pins.setOE(pin, c.sio.oe&bit != 0)
			}
			// Leaving SIO for a non-PIO, non-SIO function releases the pad;
			// PWM re-drives it through updatePinDrive below.
			if old == sioFuncSel && c.Pins.Func[pin] != sioFuncSel {
				newID := int(c.Pins.Func[pin]) - 6
				if newID < 0 || newID >= len(c.pio) || c.pio[newID] == nil {
					c.Pins.setOutput(pin, false)
					c.Pins.setOE(pin, false)
				}
			}
			if c.Pins.Func[pin] == sioFuncSel {
				c.Pins.sioPinsMask |= bit
			} else {
				c.Pins.sioPinsMask &^= bit
			}
			if c.Pins.Func[pin] == pwmFuncSel {
				c.Pins.pwmPins |= bit
			} else {
				c.Pins.pwmPins &^= bit
			}
			for id := range c.Pins.pioPinsMask {
				if int(c.Pins.Func[pin]) == 6+id {
					c.Pins.pioPinsMask[id] |= bit
				} else {
					c.Pins.pioPinsMask[id] &^= bit
				}
			}
			if c.pwm != nil {
				if old == pwmFuncSel && c.Pins.Func[pin] != pwmFuncSel {
					c.Pins.setOutput(pin, false)
					c.Pins.setOE(pin, false)
				}
				if c.Pins.Func[pin] == pwmFuncSel {
					c.pwm.updatePinDrive(pinSlice(pin))
				}
			}
			c.Pins.pinsGen++ // pwmPins/Func changed (setOutput/setOE bump too)
			io.syncPin(c, pin)
		case off >= 0x230 && off < 0x248: // INTR0..5: edge bits are W1C
			io.intr[(off-0x230)/4] &^= v
		case off >= 0x248 && off < 0x308: // INTE/INTF writes change the cache
			io.irqDirty = true
			io.watch(c)
		}
		io.updateIRQ(c)
	}
	// Atomic aliases cannot be derived from a read-back for the synthesized
	// INTR latch: the alias modifies the peripheral state in place, so CLR
	// clears exactly the written bits instead of feeding the result through
	// the W1C write path.
	io.bank0.xorFn = func(c *Chip, off, v uint32) {
		if off >= gpioIntr0 && off < gpioIntr0+gpioIRQWords*4 {
			io.watch(c)
			io.intr[(off-gpioIntr0)/4] ^= v
			io.updateIRQ(c)
			return
		}
		io.bank0.write(c, off, io.bank0.peek(off)^v)
	}
	io.bank0.setFn = func(c *Chip, off, v uint32) {
		if off >= gpioIntr0 && off < gpioIntr0+gpioIRQWords*4 {
			io.watch(c)
			io.intr[(off-gpioIntr0)/4] |= v
			io.updateIRQ(c)
			return
		}
		io.bank0.write(c, off, io.bank0.peek(off)|v)
	}
	io.bank0.clearFn = func(c *Chip, off, v uint32) {
		if off >= gpioIntr0 && off < gpioIntr0+gpioIRQWords*4 {
			io.watch(c)
			io.intr[(off-gpioIntr0)/4] &^= v
			io.updateIRQ(c)
			return
		}
		io.bank0.write(c, off, io.bank0.peek(off)&^v)
	}
	io.pads.writeFn = func(c *Chip, off, v uint32) {
		if off >= 0x04 && off < 0x04+4*48 && (off-0x04)%4 == 0 {
			pin := int((off - 0x04) / 4)
			bit := uint64(1) << uint(pin)
			p := c.Pins
			before := p.Level(pin)
			// Asserting isolation latches the controls currently presented
			// to the pad before this write's new values take effect.
			if p.padISO&bit == 0 && v&(1<<8) != 0 {
				p.latchPad(pin)
			}
			if v&(1<<6) != 0 {
				p.padIE |= bit
			} else {
				p.padIE &^= bit
			}
			if v&(1<<7) != 0 {
				p.padOD |= bit
			} else {
				p.padOD &^= bit
			}
			if v&(1<<8) != 0 {
				p.padISO |= bit
			} else {
				p.padISO &^= bit
			}
			p.PullUp[pin] = v&(1<<3) != 0
			p.PullDown[pin] = v&(1<<2) != 0
			if p.PullUp[pin] {
				p.pullUpMask |= bit
			} else {
				p.pullUpMask &^= bit
			}
			c.pioInputValid = false
			p.pinsGen++
			p.notifyChange(pin, before)
			io.syncPin(c, pin)
		}
		io.updateIRQ(c)
	}
	// IO_BANK0 CTRL resets to FUNCSEL=NULL (0x1F), matching PinState.Func.
	io.bank0.resetFn = func(c *Chip) {
		for pin := range 48 {
			io.bank0.regs[(0x04+pin*8)/4] = 0x1F
		}
		io.intr = [6]uint32{}
		io.prevValid = [48]bool{}
	}
	io.pads.resetFn = func(c *Chip) {
		c.Pins.pullUpMask = 0
		c.Pins.padIE = 0
		c.Pins.padOD = 0
		c.Pins.padISO = 1<<48 - 1
		c.Pins.latchedOut = 0
		c.Pins.latchedOE = 0
		c.Pins.latchedPullUp = 0
		for pin := range 48 {
			io.pads.regs[(0x04+pin*4)/4] = 0x116
			c.Pins.PullUp[pin] = false
			c.Pins.PullDown[pin] = true
		}
		c.pioInputValid = false
		c.Pins.pinsGen++
	}
}

func (io *ioBank) reset() {}

// SIO.

// SIO interrupt numbers on the RP2350.
const (
	sioIRQFIFO   = 25
	sioIRQBell   = 26
	sioFIFODepth = 4
)

type sioBlock struct {
	// Output latches for the pads whose FUNCSEL is SIO (function 5).
	out, oe uint64

	fifo [2][]uint32 // fifo[i] is core i's receive queue
	// fifoStWOF is set when a write finds the peer queue full; ROE on
	// overflow of the local queue. Both are write-1-to-clear.
	fifoWOF [2]bool
	fifoROE [2]bool

	// doorbellIn holds the doorbell bits set for each core. A nonzero value
	// raises SIO_IRQ_BELL on that core.
	doorbellIn [2]uint32

	spinlock uint32

	// Per-core interpolator state (INTERP0/1).
	interp [2][2]interpState

	// Core 1 bootrom launch handshake state. The bootrom waits for a first
	// word of 0 or 1, then accepts VTOR, SP and entry; a 0 anywhere restarts
	// the sequence and other junk before the 1 is discarded.
	launchState int
	launchVTOR  uint32
	launchSP    uint32
	launchEntry uint32
	core1Parked bool
	Pushes      uint64
	Launches    uint64
}

// Bootrom handshake states. Any 0 restarts the sequence, matching the
// receive_and_check_zero loop in the RP2350 bootrom.
const (
	launchWaitPrefix = iota
	launchWaitVTOR
	launchWaitSP
	launchWaitEntry
)

func (s *sioBlock) init(c *Chip) {
	s.resetLaunch()
}

func (s *sioBlock) reset() {
	s.out, s.oe = 0, 0
	s.fifo[0] = s.fifo[0][:0]
	s.fifo[1] = s.fifo[1][:0]
	s.spinlock = 0
	s.resetLaunch()
	s.fifoWOF = [2]bool{}
	s.fifoROE = [2]bool{}
	s.doorbellIn = [2]uint32{}
	s.interp = [2][2]interpState{}
}

// resetLaunch parks core 1 in the bootrom handshake and drops a partial
// launch sequence, so a core reset cannot resume mid-sequence.
func (s *sioBlock) resetLaunch() {
	s.launchState = launchWaitPrefix
	s.launchVTOR = 0
	s.launchSP = 0
	s.launchEntry = 0
	s.core1Parked = true
}

// peek returns SIO state without FIFO-pop or spinlock-acquire side effects.
// Narrow writes use it for their lane merge so a write cannot consume data.
func (s *sioBlock) peek(c *Chip, off uint32) uint32 {
	if off >= interp0Base && off <= interp1Base+interpBase1and0 {
		return s.peekInterp(c, off)
	}
	switch off {
	case 0x00: // CPUID
		return uint32(c.core)
	case 0x04: // GPIO_IN
		return uint32(c.Pins.inputWord(0))
	case 0x08: // GPIO_HI_IN: GPIO32-47 plus QSPI/USB status
		v := uint32(c.Pins.inputWord(32))
		// QSPI_CSN is pulled low by the BOOTSEL button; idle is high.
		if !c.bootselHeld {
			v |= 1 << 27
		}
		return v
	case 0x10:
		return uint32(s.out)
	case 0x14:
		return uint32(s.out >> 32)
	case 0x30:
		return uint32(s.oe)
	case 0x34:
		return uint32(s.oe >> 32)
	case 0x50: // FIFO_ST
		src := c.core
		v := uint32(0)
		if len(s.fifo[src]) > 0 {
			v |= 1 // VLD
		}
		if len(s.fifo[1-src]) < sioFIFODepth {
			v |= 1 << 1 // RDY
		}
		if s.fifoWOF[src] {
			v |= 1 << 2
		}
		if s.fifoROE[src] {
			v |= 1 << 3
		}
		return v
	case 0x54: // FIFO_WR
		return 0
	case 0x58: // FIFO_RD
		if len(s.fifo[c.core]) == 0 {
			return 0
		}
		return s.fifo[c.core][0]
	case 0x5C: // SPINLOCK_ST
		return s.spinlock
	case 0x180, 0x184: // DOORBELL_OUT_*: status on the opposite core
		return s.doorbellIn[1-c.core]
	case 0x188, 0x18C: // DOORBELL_IN_*: status on this core
		return s.doorbellIn[c.core]
	}
	if off >= 0x100 && off < 0x180 { // SPINLOCK0..31
		n := (off - 0x100) / 4
		bit := uint32(1) << n
		if s.spinlock&bit == 0 {
			return bit
		}
	}
	return 0
}

func (s *sioBlock) read(c *Chip, off uint32) uint32 {
	if off >= interp0Base && off <= interp1Base+interpBase1and0 {
		return s.readInterp(c, off)
	}
	v := s.peek(c, off)
	if off == 0x58 { // FIFO_RD
		src := c.core
		if len(s.fifo[src]) == 0 {
			s.fifoROE[src] = true
			s.syncFIFOIRQ(c, src)
			return 0
		}
		v = s.fifo[src][0]
		s.fifo[src] = s.fifo[src][1:]
		s.syncFIFOIRQ(c, src)
		return v
	}
	if off >= 0x100 && off < 0x180 && v != 0 { // SPINLOCK0..31
		s.spinlock |= v
	}
	return v
}

func (s *sioBlock) write(c *Chip, off, v uint32) {
	if off >= interp0Base && off <= interp1Base+interpBase1and0 {
		s.writeInterp(c, off, v)
		return
	}
	// RP2350-E2: the SIO decoder also treats writes to 0x180..0x1fc as
	// writes to the corresponding spinlock 0x80 bytes below.
	if off >= 0x180 && off < 0x200 {
		n := (off - 0x180) / 4
		s.spinlock &^= uint32(1) << n
	}
	oldOut, oldOE := c.Pins.Out, c.Pins.OE
	sioOut, sioOE := s.out, s.oe
	switch off {
	case 0x10:
		sioOut = sioOut&^0xFFFFFFFF | uint64(v)
	case 0x14:
		sioOut = sioOut&0xFFFFFFFF | uint64(v)<<32
	case 0x18: // GPIO_OUT_SET
		sioOut |= uint64(v)
	case 0x1C:
		sioOut |= uint64(v) << 32
	case 0x20: // GPIO_OUT_CLR
		sioOut &^= uint64(v)
	case 0x24:
		sioOut &^= uint64(v) << 32
	case 0x28: // GPIO_OUT_XOR
		sioOut ^= uint64(v)
	case 0x2C:
		sioOut ^= uint64(v) << 32
	case 0x30:
		sioOE = sioOE&^0xFFFFFFFF | uint64(v)
	case 0x34:
		sioOE = sioOE&0xFFFFFFFF | uint64(v)<<32
	case 0x38:
		sioOE |= uint64(v)
	case 0x3C:
		sioOE |= uint64(v) << 32
	case 0x40:
		sioOE &^= uint64(v)
	case 0x44:
		sioOE &^= uint64(v) << 32
	case 0x48:
		sioOE ^= uint64(v)
	case 0x4C:
		sioOE ^= uint64(v) << 32
	case 0x50: // FIFO_ST: write-1-to-clear
		if v&(1<<2) != 0 {
			s.fifoWOF[c.core] = false
		}
		if v&(1<<3) != 0 {
			s.fifoROE[c.core] = false
		}
		s.syncFIFOIRQ(c, c.core)
	case 0x54: // FIFO_WR
		s.push(c, c.core, v)
	case 0x180: // DOORBELL_OUT_SET: set the peer's input bits
		if v &= 0xFF; v == 0 {
			break
		}
		peer := 1 - c.core
		s.doorbellIn[peer] |= v
		c.pendCoreIRQ(peer, sioIRQBell)
	case 0x184: // DOORBELL_OUT_CLR
		v &= 0xFF
		peer := 1 - c.core
		s.doorbellIn[peer] &^= v
		if s.doorbellIn[peer] == 0 {
			c.clearCorePendingIRQ(peer, sioIRQBell)
		}
	case 0x188: // DOORBELL_IN_SET: set this core's input bits
		if v &= 0xFF; v == 0 {
			break
		}
		s.doorbellIn[c.core] |= v
		c.pendCoreIRQ(c.core, sioIRQBell)
	case 0x18C: // DOORBELL_IN_CLR
		v &= 0xFF
		s.doorbellIn[c.core] &^= v
		if s.doorbellIn[c.core] == 0 {
			c.clearCorePendingIRQ(c.core, sioIRQBell)
		}
	}
	if off >= 0x100 && off < 0x180 {
		n := (off - 0x100) / 4
		s.spinlock &^= uint32(1) << n
	}
	if sioOut != s.out || sioOE != s.oe {
		s.out, s.oe = sioOut, sioOE
		mask := c.Pins.sioPinsMask
		c.Pins.Out = c.Pins.Out&^mask | sioOut&mask
		c.Pins.OE = c.Pins.OE&^mask | sioOE&mask
		if c.Pins.Out != oldOut || c.Pins.OE != oldOE {
			c.Pins.pinsGen++
		}
	}
	if c.Pins.Out != oldOut || c.Pins.OE != oldOE {
		c.pinsChanged(oldOut, oldOE)
	}
}

func (s *sioBlock) push(c *Chip, from int, v uint32) {
	s.Pushes++
	if s.core1Parked && from == 0 {
		// Core 1 is parked in the bootrom FIFO wait loop: echo the word and
		// watch for the multicore launch sequence.
		if len(s.fifo[0]) < sioFIFODepth {
			s.fifo[0] = append(s.fifo[0], v)
		} else {
			s.fifoWOF[0] = true
		}
		s.syncFIFOIRQ(c, 0)
		s.launchStep(c, v)
		return
	}
	dst := 1 - from
	if len(s.fifo[dst]) >= sioFIFODepth {
		s.fifoWOF[from] = true
		s.syncFIFOIRQ(c, from)
		return
	}
	s.fifo[dst] = append(s.fifo[dst], v)
	s.syncFIFOIRQ(c, dst)
}

// launchStep advances the core 1 bootrom handshake. The bootrom drains its
// mailbox and echoes 0 while waiting for the first word; a 1 then selects the
// launch sequence (VTOR, SP, entry). A 0 at any later point restarts the
// handshake, so a truncated or misaligned sequence never launches core 1.
func (s *sioBlock) launchStep(c *Chip, v uint32) {
	switch s.launchState {
	case launchWaitPrefix:
		if v == 1 {
			s.launchState = launchWaitVTOR
		}
	case launchWaitVTOR:
		if v == 0 {
			s.launchState = launchWaitPrefix
			return
		}
		s.launchVTOR = v
		s.launchState = launchWaitSP
	case launchWaitSP:
		if v == 0 {
			s.launchState = launchWaitPrefix
			return
		}
		s.launchSP = v
		s.launchState = launchWaitEntry
	case launchWaitEntry:
		if v == 0 {
			s.launchState = launchWaitPrefix
			return
		}
		s.launchEntry = v
		s.launchState = launchWaitPrefix
		s.core1Parked = false
		s.Launches++
		c.CPU1.Parked = false
		c.CPU1.VTOR = s.launchVTOR &^ 0x7F
		c.CPU1.MSP = s.launchSP
		c.CPU1.R[13] = s.launchSP
		c.CPU1.R[15] = s.launchEntry &^ 1
		c.CPU1.R[14] = bootromParkLoop | 1
	}
}

// flushFIFOs drops both mailboxes and their sticky errors, then republishes
// the FIFO IRQ state. Core 1 consumes no data when it is reset.
func (s *sioBlock) flushFIFOs(c *Chip) {
	s.fifo[0] = s.fifo[0][:0]
	s.fifo[1] = s.fifo[1][:0]
	s.fifoWOF = [2]bool{}
	s.fifoROE = [2]bool{}
	s.syncFIFOIRQ(c, 0)
	s.syncFIFOIRQ(c, 1)
}

// restartCore1 models the bootrom on a core released from reset: it drains its
// own mailbox, parks in the launch handshake and pushes a single 0 to core 0.
func (s *sioBlock) restartCore1(c *Chip) {
	s.flushFIFOs(c)
	s.resetLaunch()
	s.fifo[0] = append(s.fifo[0], 0)
	s.syncFIFOIRQ(c, 0)
}

func (s *sioBlock) syncFIFOIRQ(c *Chip, core int) {
	if len(s.fifo[core]) != 0 || s.fifoWOF[core] || s.fifoROE[core] {
		c.pendCoreIRQ(core, sioIRQFIFO)
		return
	}
	c.clearCorePendingIRQ(core, sioIRQFIFO)
}

// repend re-evaluates the per-core FIFO and doorbell lines after an exception
// return.
func (s *sioBlock) repend(c *Chip) {
	// Only the core that just returned from its handler re-evaluates its own
	// FIFO and doorbell lines; touching the other core's state here can drop a
	// pending bit it has not yet serviced.
	core := c.core
	if core < 0 || core > 1 {
		return
	}
	s.syncFIFOIRQ(c, core)
	if s.doorbellIn[core] != 0 {
		c.pendCoreIRQ(core, sioIRQBell)
	} else {
		c.clearCorePendingIRQ(core, sioIRQBell)
	}
}

// inputWord builds a 32-bit GPIO input value for the given base pin.
func (p *PinState) inputWord(base int) uint32 {
	var v uint32
	for i := range 32 {
		if p.PadInput(base + i) {
			v |= 1 << uint(i)
		}
	}
	return v
}

// levelWith resolves a pin level as if Out/OE had the given values.
func (p *PinState) levelWith(out, oe uint64, pin int) bool {
	bit := uint64(1) << uint(pin)
	if oe&bit != 0 {
		return out&bit != 0
	}
	if p.ExtValid&bit != 0 {
		return p.ExtLevel&bit != 0
	}
	// Match rawLevel: an external module pull-up is part of the resolved
	// level, or enabling OE on a pin it already holds high looks like a rise.
	return p.pullUpEnabled(pin) || p.ExtPullUp&bit != 0
}

// flushPinChanges reports the net per-pin transitions queued during a PIO
// block tick in first-touch order.
func (c *Chip) flushPinChanges(oldOut, oldOE uint64) {
	pins := c.Pins
	n := pins.notifyN
	pins.notifyN = 0
	if pins.OnChange == nil && pins.irqChange == nil && len(pins.changeListeners) == 0 {
		return
	}
	for i := range n {
		pin := pins.notifyQueue[i]
		if c.Pins.padISO&(1<<uint(pin)) != 0 || c.Pins.padOD&(1<<uint(pin)) != 0 {
			continue
		}
		if c.Pins.LevelOverridePWM && c.pwm != nil {
			if c.pwm.drivesPin(pin) {
				continue
			}
		} else if c.Pins.LevelOverride != nil {
			if _, ok := c.Pins.LevelOverride(pin); ok {
				continue
			}
		}
		old := c.Pins.levelWith(oldOut, oldOE, pin)
		now := c.Pins.Level(pin)
		if old != now {
			c.Pins.fireChange(pin, now)
		}
	}
}

// pinsChanged notifies the board model about levels that changed because the
// output latch or output enable changed. A pad whose isolation latch holds the
// controls or whose output is disabled cannot change on the wire.
func (c *Chip) pinsChanged(oldOut, oldOE uint64) {
	if c.Pins.Out != oldOut || c.Pins.OE != oldOE {
		c.Pins.pinsGen++
	}
	if c.Pins.OnChange == nil && c.Pins.irqChange == nil && len(c.Pins.changeListeners) == 0 {
		return
	}
	changed := ((c.Pins.Out ^ oldOut) | (c.Pins.OE ^ oldOE)) &^ c.Pins.padISO &^ c.Pins.padOD
	for changed != 0 {
		pin := bits.TrailingZeros64(changed)
		changed &^= 1 << uint(pin)
		// An enabled PWM slice owns this pin's level in both drive
		// models (latch at pulses, override in modes 1-3); an SIO write
		// does not change what is on the wire.
		if c.Pins.LevelOverridePWM && c.pwm != nil {
			if c.pwm.drivesPin(pin) {
				continue
			}
		} else if c.Pins.LevelOverride != nil {
			if _, ok := c.Pins.LevelOverride(pin); ok {
				continue
			}
		}
		old := c.Pins.levelWith(oldOut, oldOE, pin)
		now := c.Pins.Level(pin)
		if old != now {
			c.Pins.fireChange(pin, now)
		}
	}
}
