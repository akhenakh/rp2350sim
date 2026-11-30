package devices

import (
	"fmt"
	"math"
)

// pca9685 models the NXP 16-channel 12-bit PWM controller: a register pointer
// with optional auto-increment, MODE1/2, a prescaler writable only while
// asleep, and per-channel ON/OFF counts with full-on/full-off bits. The
// generated waveform is reported to the Bus tab; it is not wired to a pin.
type pca9685 struct {
	regs  [256]byte
	ptr   uint8
	first bool
}

func newPCA9685() *pca9685 {
	d := &pca9685{}
	d.reset()
	return d
}

func (d *pca9685) reset() {
	clear(d.regs[:])
	d.regs[0x00] = 0x11 // MODE1: SLEEP | ALLCALL
	d.regs[0x01] = 0x04 // MODE2: OUTDRV
	d.regs[0x02] = 0xe2 // SUBADR1
	d.regs[0x03] = 0xe4 // SUBADR2
	d.regs[0x04] = 0xe8 // SUBADR3
	d.regs[0x05] = 0xe0 // ALLCALLADR
	for ch := range 16 {
		d.regs[0x06+ch*4+3] = 0x10 // LEDn_OFF_H: full off
	}
	d.regs[0xfe] = 0x1e
}

func (d *pca9685) BeginTransaction() {
	d.first = true
}

func (d *pca9685) EndTransaction() {}

func (d *pca9685) next(reg uint8) uint8 {
	switch reg {
	case 0x45:
		return 0x00 // auto-increment wraps to MODE1
	case 0xfe:
		return 0x00
	default:
		return reg + 1
	}
}

func (d *pca9685) Write(b byte) { _ = d.WriteAck(b) }

func (d *pca9685) WriteAck(b byte) bool {
	if d.first {
		d.ptr = b
		d.first = false
		return true
	}
	d.write(d.ptr, b)
	if d.regs[0x00]&0x20 != 0 { // AI
		d.ptr = d.next(d.ptr)
	}
	return true
}

func (d *pca9685) write(reg, v byte) {
	switch reg {
	case 0x00: // MODE1
		old := d.regs[0x00]
		nv := v & 0x7f
		if old&0x40 != 0 {
			nv |= 0x40 // EXTCLK is sticky
		}
		restart := old & 0x80
		if old&0x10 == 0 && nv&0x10 != 0 && d.active() {
			restart = 0x80 // going to sleep with active channels arms RESTART
		}
		if v&0x80 != 0 {
			restart = 0 // writing 1 clears RESTART, writing 0 has no effect
		}
		d.regs[0x00] = nv | restart
	case 0x01: // MODE2
		d.regs[0x01] = v & 0x1f
	case 0xfe: // PRE_SCALE
		if d.regs[0x00]&0x10 == 0 { // only writable while asleep
			return
		}
		if v < 3 {
			v = 3
		}
		d.regs[0xfe] = v
	case 0xfa, 0xfb, 0xfc, 0xfd: // ALL_LED_ON_L..OFF_H
		off := int(reg - 0xfa)
		for ch := range 16 {
			d.regs[0x06+ch*4+off] = v
		}
	default:
		d.regs[reg] = v
	}
}

func (d *pca9685) Read() byte {
	v, _ := d.ReadAck()
	return v
}

func (d *pca9685) ReadAck() (byte, bool) {
	v := d.regs[d.ptr]
	if d.regs[0x00]&0x20 != 0 { // AI
		d.ptr = d.next(d.ptr)
	}
	return v, true
}

// active reports whether any channel is programmed to drive an output.
func (d *pca9685) active() bool {
	for ch := range 16 {
		on := d.channel(ch)
		if on.fullOn || (!on.fullOff && on.on != on.off) {
			return true
		}
	}
	return false
}

type pcaChannel struct {
	on, off         uint16
	fullOn, fullOff bool
}

func (d *pca9685) channel(ch int) pcaChannel {
	base := 0x06 + ch*4
	return pcaChannel{
		on:      uint16(d.regs[base]) | uint16(d.regs[base+1]&0x0f)<<8,
		off:     uint16(d.regs[base+2]) | uint16(d.regs[base+3]&0x0f)<<8,
		fullOn:  d.regs[base+1]&0x10 != 0,
		fullOff: d.regs[base+3]&0x10 != 0,
	}
}

// duty is the fraction of the period the channel is on, 0..1.
func (c pcaChannel) duty() float64 {
	switch {
	case c.fullOn:
		return 1
	case c.fullOff, c.on == c.off:
		return 0
	case c.on < c.off:
		return float64(c.off-c.on) / 4096
	default:
		return float64(4096-c.on+c.off) / 4096
	}
}

func (d *pca9685) frequency() float64 {
	return 25e6 / (4096 * float64(int(d.regs[0xfe])+1))
}

func (d *pca9685) PresetState() []string {
	freq := d.frequency()
	mode := "awake"
	if d.regs[0x00]&0x10 != 0 {
		mode = "sleep"
	}
	out := []string{
		fmt.Sprintf("%.1f Hz, prescale %d, %s", freq, d.regs[0xfe], mode),
	}
	for ch := range 16 {
		c := d.channel(ch)
		us := c.duty() / freq * 1e6
		out = append(out, fmt.Sprintf("ch%02d %4.0f us %5.1f%%", ch, math.Round(us), c.duty()*100))
	}
	return out
}
