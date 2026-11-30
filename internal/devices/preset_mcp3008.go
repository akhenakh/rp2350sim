package devices

import (
	"fmt"
	"math"
)

// mcp3008 models the MCP3004/3008 SPI ADC: a start bit followed by SGL/DIFF
// and three channel bits, a null bit, then 10 data bits MSB first. Further
// clocks with CS low repeat the result LSB first, then zeros.
type mcp3008 struct {
	volts [8]float64
	vref  float64

	bit     int
	start   int
	cmd     uint8
	nCmd    int
	value   uint16
	sgl     bool
	ch      int
	samples uint64
}

func newMCP3008(opts PresetOptions) *mcp3008 {
	d := &mcp3008{vref: 3.3, start: -1}
	for i, v := range opts.Volts {
		if i >= len(d.volts) {
			break
		}
		d.volts[i] = v
	}
	return d
}

// Select starts a new frame when CS goes low.
func (d *mcp3008) Select() {
	d.bit = 0
	d.start = -1
	d.cmd = 0
	d.nCmd = 0
	d.value = 0
	d.sgl = true
	d.ch = 0
}

func (d *mcp3008) convert() {
	code := d.cmd & 7
	d.sgl = d.cmd&8 != 0
	if d.sgl {
		d.ch = int(code)
		v := d.volts[d.ch]
		if v < 0 {
			v = 0
		}
		raw := math.Round(v / d.vref * 1023)
		d.value = uint16(math.Max(0, math.Min(1023, raw)))
	} else {
		// Pseudo-differential pair selected by D2..D1; D0 swaps the polarity.
		pos := int(code>>1) * 2
		neg := pos + 1
		if code&1 != 0 {
			pos, neg = neg, pos
		}
		raw := math.Round(512 + 511*(d.volts[pos]-d.volts[neg])/d.vref)
		d.value = uint16(math.Max(0, math.Min(1023, raw)))
	}
	d.samples++
}

// outBit is the DOUT level for the clock just sampled (d.bit is 1-based).
func (d *mcp3008) outBit() byte {
	if d.start < 0 {
		return 0
	}
	pos := d.bit - 1 - d.start
	switch {
	case pos < 7:
		return 0 // command, sample and null bit
	case pos <= 16: // B9..B0, MSB first
		return byte(d.value>>uint(16-pos)) & 1
	default:
		k := pos - 17 // B0..B9, LSB first
		if k < 10 {
			return byte(d.value>>uint(k)) & 1
		}
		return 0
	}
}

// Transfer clocks one byte (MSB first) and returns the byte driven on DOUT.
func (d *mcp3008) Transfer(b byte) byte {
	var out byte
	for i := 7; i >= 0; i-- {
		in := (b >> uint(i)) & 1
		d.bit++
		if d.start < 0 {
			if in == 1 {
				d.start = d.bit - 1
			}
		} else if d.nCmd < 4 && d.bit-1 > d.start {
			d.cmd = d.cmd<<1 | in
			d.nCmd++
			if d.nCmd == 4 {
				d.convert()
			}
		}
		out = out<<1 | d.outBit()
	}
	return out
}

func (d *mcp3008) code(ch int) uint16 {
	v := d.volts[ch]
	if v < 0 {
		v = 0
	}
	raw := math.Round(v / d.vref * 1023)
	return uint16(math.Max(0, math.Min(1023, raw)))
}

func (d *mcp3008) PresetState() []string {
	out := make([]string, 0, 9)
	out = append(out, fmt.Sprintf("VREF %.2f V, samples %d", d.vref, d.samples))
	for i := range d.volts {
		out = append(out, fmt.Sprintf("CH%d %.2f V -> %d", i, d.volts[i], d.code(i)))
	}
	return out
}
