package devices

import (
	"fmt"

	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

// mcp23017 models the Microchip 16-bit I2C I/O expander: paired (BANK=0) or
// segregated (BANK=1) registers, sequential/byte mode, pull-ups, polarity
// inversion and the interrupt-on-change engine with INTF/INTCAP and INTA/INTB.
type mcp23017 struct {
	chip  *rp2350.Chip
	a, b  mcpPort
	iocon byte

	// Input levels presented by the outside world.
	inA, inB byte
	// Previous levels compared by INTCON=0.
	prevA, prevB byte

	pinA, pinB int

	ptr   byte
	first bool

	irqCount uint64
}

type mcpPort struct {
	iodir, ipol, gpinten, defval, intcon byte
	gppu, intf, intcap, olat             byte
}

func newMCP23017(chip *rp2350.Chip, opts PresetOptions) *mcp23017 {
	d := &mcp23017{chip: chip, pinA: -1, pinB: -1}
	d.a.iodir, d.b.iodir = 0xff, 0xff
	d.gppu(opts.Pullups)
	d.inA = byte(opts.Inputs)
	d.inB = byte(opts.Inputs >> 8)
	d.prevA, d.prevB = d.inA, d.inB
	if p, ok := opts.Pins["int_a"]; ok {
		d.pinA = p
	}
	if p, ok := opts.Pins["int_b"]; ok {
		d.pinB = p
	}
	if p, ok := opts.Pins["int"]; ok {
		d.pinA, d.pinB = p, p
	}
	if chip != nil && opts.ToggleMS > 0 {
		chip.AddPeriodicHook(uint64(opts.ToggleMS)*rp2350.CyclesPerMicrosecond*1000, d.toggleInput)
	}
	d.updatePins()
	return d
}

// gppu seeds the pull-up registers from the options.
func (d *mcp23017) gppu(v uint16) {
	d.a.gppu = byte(v)
	d.b.gppu = byte(v >> 8)
}

func (d *mcp23017) BeginTransaction() { d.first = true }

func (d *mcp23017) EndTransaction() {}

func (d *mcp23017) Write(b byte) { _ = d.WriteAck(b) }

func (d *mcp23017) WriteAck(b byte) bool {
	if d.first {
		d.ptr = b
		d.first = false
		return true
	}
	d.writeReg(d.ptr, b)
	d.ptr = d.nextAddr(d.ptr)
	return true
}

func (d *mcp23017) Read() byte {
	v, _ := d.ReadAck()
	return v
}

func (d *mcp23017) ReadAck() (byte, bool) {
	v := d.readReg(d.ptr)
	d.ptr = d.nextAddr(d.ptr)
	return v, true
}

func (d *mcp23017) nextAddr(addr byte) byte {
	if d.iocon&0x20 != 0 { // SEQOP: byte mode, no increment
		if d.iocon&0x80 == 0 { // BANK=0 special mode toggles A/B pairs
			return addr ^ 1
		}
		return addr
	}
	if d.iocon&0x80 != 0 { // BANK=1
		if addr >= 0x1a {
			return 0
		}
		if addr == 0x0a {
			return 0x10
		}
		if addr >= 0x10 && addr < 0x1a {
			return addr + 1
		}
		return addr + 1
	}
	addr++
	if addr > 0x15 {
		addr = 0
	}
	return addr
}

const (
	fIODIR = iota
	fIPOL
	fGPINTEN
	fDEFVAL
	fINTCON
	fIOCON
	fGPPU
	fINTF
	fINTCAP
	fGPIO
	fOLAT
)

// decode maps a register address to the port and field it names.
func (d *mcp23017) decode(addr byte) (port int, field int, ok bool) {
	bank1 := d.iocon&0x80 != 0
	if bank1 {
		port = int(addr >> 4)
		if port > 1 {
			return 0, 0, false
		}
		off := addr & 0x0f
		switch off {
		case 0:
			field = fIODIR
		case 1:
			field = fIPOL
		case 2:
			field = fGPINTEN
		case 3:
			field = fDEFVAL
		case 4:
			field = fINTCON
		case 5:
			field = fIOCON
		case 6:
			field = fGPPU
		case 7:
			field = fINTF
		case 8:
			field = fINTCAP
		case 9:
			field = fGPIO
		case 10:
			field = fOLAT
		default:
			return 0, 0, false
		}
		return port, field, true
	}
	switch addr {
	case 0x00, 0x01:
		return int(addr & 1), fIODIR, true
	case 0x02, 0x03:
		return int(addr & 1), fIPOL, true
	case 0x04, 0x05:
		return int(addr & 1), fGPINTEN, true
	case 0x06, 0x07:
		return int(addr & 1), fDEFVAL, true
	case 0x08, 0x09:
		return int(addr & 1), fINTCON, true
	case 0x0a, 0x0b:
		return 0, fIOCON, true
	case 0x0c, 0x0d:
		return int(addr & 1), fGPPU, true
	case 0x0e, 0x0f:
		return int(addr & 1), fINTF, true
	case 0x10, 0x11:
		return int(addr & 1), fINTCAP, true
	case 0x12, 0x13:
		return int(addr & 1), fGPIO, true
	case 0x14, 0x15:
		return int(addr & 1), fOLAT, true
	}
	return 0, 0, false
}

func (d *mcp23017) portState(port int) *mcpPort {
	if port == 0 {
		return &d.a
	}
	return &d.b
}

func (d *mcp23017) input(port int) byte {
	if port == 0 {
		return d.inA
	}
	return d.inB
}

// gpioValue is the register the master reads: input pins with IPOL applied,
// output pins from the output latch.
func (d *mcp23017) gpioValue(port int) byte {
	p := d.portState(port)
	in := d.input(port)
	in = (in &^ p.ipol) | (^in & p.ipol)
	return (in & p.iodir) | (p.olat &^ p.iodir)
}

func (d *mcp23017) readReg(addr byte) byte {
	port, field, ok := d.decode(addr)
	if !ok {
		return 0
	}
	p := d.portState(port)
	switch field {
	case fIODIR:
		return p.iodir
	case fIPOL:
		return p.ipol
	case fGPINTEN:
		return p.gpinten
	case fDEFVAL:
		return p.defval
	case fINTCON:
		return p.intcon
	case fIOCON:
		return d.iocon
	case fGPPU:
		return p.gppu
	case fINTF:
		return p.intf
	case fINTCAP:
		// Reading INTCAP clears the port's interrupt.
		v := p.intcap
		d.clearInterrupt(port)
		return v
	case fGPIO:
		v := d.gpioValue(port)
		d.clearInterrupt(port)
		return v
	case fOLAT:
		return p.olat
	}
	return 0
}

func (d *mcp23017) writeReg(addr byte, v byte) {
	port, field, ok := d.decode(addr)
	if !ok {
		return
	}
	p := d.portState(port)
	switch field {
	case fIODIR:
		p.iodir = v
	case fIPOL:
		p.ipol = v
	case fGPINTEN:
		p.gpinten = v
		d.evaluate()
	case fDEFVAL:
		p.defval = v
		d.evaluate()
	case fINTCON:
		p.intcon = v
		d.evaluate()
	case fIOCON:
		d.iocon = v
		d.updatePins()
	case fGPPU:
		p.gppu = v
	case fINTF, fINTCAP:
		// Read-only.
	case fGPIO:
		// Only output pins change; input bits are ignored.
		p.olat = (p.olat & p.iodir) | (v &^ p.iodir)
	case fOLAT:
		p.olat = v
	}
}

// inputChanged re-evaluates both ports after an external input moved.
func (d *mcp23017) inputChanged() {
	d.evaluate()
}

// evaluate latches interrupt flags and updates the INT pins.
func (d *mcp23017) evaluate() {
	for port := range 2 {
		p := d.portState(port)
		in := d.input(port)
		prev := d.prevA
		if port == 1 {
			prev = d.prevB
		}
		changed := in ^ prev
		for bit := range 8 {
			mask := byte(1) << bit
			if p.gpinten&mask == 0 {
				continue
			}
			var hit bool
			if p.intcon&mask != 0 {
				hit = in&mask != p.defval&mask
			} else {
				hit = changed&mask != 0
			}
			if hit && p.intf&mask == 0 {
				p.intf |= mask
				p.intcap = in // capture the port value at the interrupt
				d.irqCount++
			}
		}
	}
	d.prevA, d.prevB = d.inA, d.inB
	d.updatePins()
}

func (d *mcp23017) clearInterrupt(port int) {
	p := d.portState(port)
	if p.intf == 0 {
		return
	}
	p.intf = 0
	d.updatePins()
}

// updatePins drives INTA/INTB from the flags and IOCON polarity.
func (d *mcp23017) updatePins() {
	if d.chip == nil {
		return
	}
	active := d.iocon&0x02 != 0 // INTPOL
	odr := d.iocon&0x04 != 0
	mirror := d.iocon&0x40 != 0
	drive := func(pin int, asserted bool) {
		if pin < 0 {
			return
		}
		switch {
		case asserted:
			if odr {
				d.chip.Pins.SetExternal(pin, false) // open drain: ODR overrides INTPOL
			} else {
				d.chip.Pins.SetExternal(pin, active)
			}
		case odr:
			d.chip.Pins.ReleaseExternal(pin)
		default:
			d.chip.Pins.SetExternal(pin, !active)
		}
	}
	a := d.a.intf != 0
	b := d.b.intf != 0
	if mirror || d.pinA == d.pinB {
		drive(d.pinA, a || b)
		return
	}
	drive(d.pinA, a)
	drive(d.pinB, b)
}

// toggleInput flips GPA0 periodically so the interrupt path is testable
// without a human at the UI.
func (d *mcp23017) toggleInput() {
	d.inA ^= 1
	d.inputChanged()
}

func (d *mcp23017) ToggleInput(port, bit int) {
	if bit < 0 || bit > 7 {
		return
	}
	mask := byte(1) << bit
	if port == 0 {
		d.inA ^= mask
	} else {
		d.inB ^= mask
	}
	d.inputChanged()
}

func (d *mcp23017) Inputs() (a, b uint16) {
	return uint16(d.inA), uint16(d.inB)
}

func (d *mcp23017) PresetState() []string {
	return []string{
		fmt.Sprintf("A in %08b out %08b dir %08b", d.inA, d.a.olat, d.a.iodir),
		fmt.Sprintf("B in %08b out %08b dir %08b", d.inB, d.b.olat, d.b.iodir),
		fmt.Sprintf("INTF A %02x B %02x, IOCON %02x, irqs %d", d.a.intf, d.b.intf, d.iocon, d.irqCount),
	}
}
