package devices

import (
	"encoding/binary"
	"errors"
	"os"

	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

// AudioKind is the wire format an AudioDecoder follows.
type AudioKind int

const (
	AudioI2S AudioKind = iota
	AudioPDM
	AudioPWM
)

// AudioConfig describes the pins and the WAV output format.
type AudioConfig struct {
	Kind AudioKind
	// I2S pins.
	BCLK, LRCLK, Data int
	// PDM: Data and Clock; PWM/GPIO: Pin.
	Clock, Pin int
	// I2S slot width in bits (16, 20, 24 or 32). Zero selects automatic
	// detection from the BCLK/LRCK ratio, as the PCM5102A does. PDM and PWM
	// ignore it.
	Bits int
	// I2S data delay in BCLK edges after the LRCK edge (1 for Philips I2S,
	// 0 for left-justified).
	Delay int
	// LeftHigh selects the LRCK level that marks the left channel: false for
	// Philips I2S (left is low), true for left-justified (left is high), as
	// selected by the PCM5102A FMT pin.
	LeftHigh bool
	// PDM decimation (ones per sample).
	Decimation int
	// Output sample rate for the WAV file. Defaults to 48000.
	Rate int
	// Channels defaults to 2 for I2S and 1 otherwise.
	Channels int
}

// AudioDecoder samples audio pins from edge listeners and a periodic sample
// window; nothing runs on a quiet cycle. The chip calls the clock listener
// when BCLK/PDMCLK changes and the periodic hook once per output sample.
type AudioDecoder struct {
	chip *rp2350.Chip
	cfg  AudioConfig

	samples []int16
	limit   int

	started bool
	lastWS  bool
	skip    int
	shift   uint32
	bits    int
	left    int16
	right   int16
	haveL   bool
	haveR   bool

	// I2S format/clock tracking. autoBits follows the PCM5102A: the slot
	// width is the BCLK count of the previous half-frame minus the format's
	// delay bit. armed gates output until the first left slot after the
	// width is known, so a discarded frame cannot mispair the channels.
	autoBits      bool
	curBits       int
	bitsKnown     bool
	armed         bool
	halfEdges     int
	slotDone      bool
	lastLeftCycle uint64
	detectedRate  int

	pdmBits int
	pdmOnes int

	pwmHigh      uint64
	pwmHighSince uint64
	pwmHighLevel bool
	pwmWindow    uint64
}

// NewAudio creates a decoder. Channels and Decimation are filled in with
// defaults when zero. For I2S, Bits=0 and Rate=0 select automatic slot-width
// and LRCK-rate detection; PDM/PWM use 16 bits and 48 kHz when zero.
func NewAudio(chip *rp2350.Chip, cfg AudioConfig) *AudioDecoder {
	if cfg.Kind == AudioI2S {
		if cfg.Bits < 0 || cfg.Bits > 32 {
			cfg.Bits = 0
		}
		if cfg.Rate < 0 {
			cfg.Rate = 0
		}
	} else {
		if cfg.Rate <= 0 {
			cfg.Rate = 48000
		}
		if cfg.Bits <= 0 || cfg.Bits > 32 {
			cfg.Bits = 16
		}
	}
	if cfg.Decimation <= 0 {
		cfg.Decimation = 64
	}
	if cfg.Channels <= 0 {
		if cfg.Kind == AudioI2S {
			cfg.Channels = 2
		} else {
			cfg.Channels = 1
		}
	}
	d := &AudioDecoder{chip: chip, cfg: cfg}
	d.autoBits = cfg.Kind == AudioI2S && cfg.Bits == 0
	d.curBits = cfg.Bits
	if d.curBits <= 0 {
		d.curBits = 16
	}
	d.bitsKnown = !d.autoBits
	d.armed = !d.autoBits
	// Ten minutes is plenty for a test capture and bounds memory. An
	// automatic rate uses the 48 kHz default until LRCK is measured.
	limitRate := cfg.Rate
	if limitRate <= 0 {
		limitRate = 48000
	}
	d.limit = limitRate * cfg.Channels * 60 * 10
	d.pwmWindow = uint64(rp2350.SysClkHz) / uint64(limitRate)
	if d.pwmWindow == 0 {
		d.pwmWindow = 1
	}
	switch cfg.Kind {
	case AudioI2S:
		chip.Pins.AddMaskChangeListener(1<<uint(cfg.BCLK), d.onPin)
	case AudioPDM:
		chip.Pins.AddMaskChangeListener(1<<uint(cfg.Clock), d.onPin)
	case AudioPWM:
		chip.Pins.AddMaskChangeListener(1<<uint(cfg.Pin), d.onPin)
		d.pwmHighSince = chip.Cycles
		d.pwmHighLevel = chip.Pins.Level(cfg.Pin)
		chip.AddPeriodicHook(d.pwmWindow, d.samplePWMWindow)
	}
	return d
}

// Config returns the effective configuration. Bits and Rate are zero for
// automatic I2S detection.
func (d *AudioDecoder) Config() AudioConfig { return d.cfg }

// Rate returns the WAV sample rate: the configured rate, or the rate measured
// from LRCK when automatic.
func (d *AudioDecoder) Rate() int {
	if d.cfg.Rate > 0 {
		return d.cfg.Rate
	}
	if d.detectedRate > 0 {
		return d.detectedRate
	}
	return 48000
}

// DetectedBits returns the I2S slot width currently in use (configured or
// measured).
func (d *AudioDecoder) DetectedBits() int { return d.curBits }

// DetectedRate returns the LRCK rate measured from the wire, or zero before a
// full frame has been seen.
func (d *AudioDecoder) DetectedRate() int { return d.detectedRate }

// onPin consumes one edge. I2S samples the data line on BCLK rises, PDM on
// clock rises, and PWM/GPIO integrates the high time instead of polling.
func (d *AudioDecoder) onPin(pin int, level bool) {
	switch d.cfg.Kind {
	case AudioI2S:
		if pin == d.cfg.BCLK {
			if level {
				d.sampleI2S()
			}
		}
	case AudioPDM:
		if pin == d.cfg.Clock {
			if level {
				d.samplePDM()
			}
		}
	case AudioPWM:
		if pin == d.cfg.Pin {
			d.pwmEdge(level)
		}
	}
}

func (d *AudioDecoder) sampleI2S() {
	now := d.chip.Cycles
	ws := d.chip.Pins.Level(d.cfg.LRCLK)
	if !d.started {
		// The first observed half-frame is a boundary even when LRCK is
		// already at either level, so apply the format's delay for it too.
		d.started = true
		d.lastWS = ws
		if ws == d.cfg.LeftHigh {
			d.lastLeftCycle = now
		}
		d.beginSlot()
	} else if ws != d.lastWS {
		// The half-frame just completed measured the BCLK/LRCK ratio. For
		// Philips I2S one of those edges is the delay bit; left-justified
		// starts at the data MSB.
		if d.autoBits {
			if n := d.halfEdges - d.cfg.Delay; n >= 8 && n <= 32 {
				d.curBits = n
				d.bitsKnown = true
			}
		}
		// Measure full frames between left-channel starts, not half-frames:
		// the LRCK change is observed on the first BCK rise after it, and
		// the two half-frames can carry a different number of low cycles.
		if ws == d.cfg.LeftHigh {
			if d.lastLeftCycle != 0 && now > d.lastLeftCycle {
				period := now - d.lastLeftCycle
				rate := int((uint64(rp2350.SysClkHz) + period/2) / period)
				if rate >= 1000 && rate <= 384000 {
					d.detectedRate = rate
				}
			}
			d.lastLeftCycle = now
		}
		d.lastWS = ws
		d.beginSlot()
	}
	d.halfEdges++
	if d.skip > 0 {
		d.skip--
		return
	}
	if d.slotDone {
		return
	}
	bit := uint32(0)
	if d.chip.Pins.Level(d.cfg.Data) {
		bit = 1
	}
	d.shift = d.shift<<1 | bit
	d.bits++
	if d.bits < d.curBits {
		return
	}
	sample := sampleFromBits(d.shift, d.curBits)
	d.bits = 0
	d.shift = 0
	d.slotDone = true
	if !d.bitsKnown {
		return
	}
	if d.cfg.Channels == 1 {
		d.append(sample)
		return
	}
	if d.autoBits && !d.armed {
		if ws != d.cfg.LeftHigh {
			return
		}
		d.armed = true
	}
	if ws == d.cfg.LeftHigh {
		d.left = sample
		d.haveL = true
	} else {
		d.right = sample
		d.haveR = true
	}
	if d.haveL && d.haveR {
		d.append(d.left)
		d.append(d.right)
		d.haveL, d.haveR = false, false
	}
}

// beginSlot resets the per-half-frame decode state.
func (d *AudioDecoder) beginSlot() {
	d.bits = 0
	d.shift = 0
	d.skip = d.cfg.Delay
	d.halfEdges = 0
	d.slotDone = false
}

func (d *AudioDecoder) samplePDM() {
	if d.chip.Pins.Level(d.cfg.Data) {
		d.pdmOnes++
	}
	d.pdmBits++
	if d.pdmBits < d.cfg.Decimation {
		return
	}
	// Average density over the decimation window, then map 0..1 to -1..1.
	density := float32(d.pdmOnes) / float32(d.pdmBits)
	d.append(int16((density*2 - 1) * 32767))
	d.pdmBits = 0
	d.pdmOnes = 0
}

func (d *AudioDecoder) pwmEdge(level bool) {
	if d.chip.PinIsPWM(d.cfg.Pin) {
		// The PWM slice owns the pin: the window sampler reads its duty
		// directly, so edge integration would be redundant.
		return
	}
	now := d.chip.Cycles
	if level {
		d.pwmHighSince = now
		d.pwmHighLevel = true
		return
	}
	if d.pwmHighLevel {
		if now >= d.pwmHighSince {
			d.pwmHigh += now - d.pwmHighSince
		}
		d.pwmHighLevel = false
	}
}

// samplePWMWindow runs on the output-sample grid. A PWM-routed pin reports its
// hardware duty; a plain GPIO is integrated from the edge timeline.
func (d *AudioDecoder) samplePWMWindow() {
	now := d.chip.Cycles
	var duty float32
	if d.chip.PinIsPWM(d.cfg.Pin) {
		duty = d.chip.PinBrightness(d.cfg.Pin)
		d.pwmHigh = 0
		d.pwmHighLevel = false
	} else {
		if d.pwmHighLevel {
			if now >= d.pwmHighSince {
				d.pwmHigh += now - d.pwmHighSince
			}
			d.pwmHighSince = now
		}
		duty = float32(d.pwmHigh) / float32(d.pwmWindow)
		d.pwmHigh = 0
	}
	d.append(int16((duty*2 - 1) * 32767))
}

func (d *AudioDecoder) append(v int16) {
	if len(d.samples) < d.limit {
		d.samples = append(d.samples, v)
	}
}

func sampleFromBits(v uint32, bits int) int16 {
	if bits <= 0 || bits > 32 {
		return 0
	}
	// Sign-extend the slot, then left-justify it in 16 bits.
	signed := int32(v<<uint(32-bits)) >> uint(32-bits)
	if bits >= 16 {
		return int16(signed >> uint(bits-16))
	}
	return int16(signed << uint(16-bits))
}

// Samples returns a copy of the PCM buffer.
func (d *AudioDecoder) Samples() []int16 {
	out := make([]int16, len(d.samples))
	copy(out, d.samples)
	return out
}

// Len reports the number of samples captured.
func (d *AudioDecoder) Len() int { return len(d.samples) }

// WAV packs the samples as a mono/stereo 16-bit PCM WAV file.
func (d *AudioDecoder) WAV() []byte {
	const header = 44
	dataLen := len(d.samples) * 2
	out := make([]byte, header+dataLen)
	copy(out[0:], "RIFF")
	binary.LittleEndian.PutUint32(out[4:], uint32(36+dataLen))
	copy(out[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(out[16:], 16)
	binary.LittleEndian.PutUint16(out[20:], 1) // PCM
	binary.LittleEndian.PutUint16(out[22:], uint16(d.cfg.Channels))
	rate := d.Rate()
	binary.LittleEndian.PutUint32(out[24:], uint32(rate))
	binary.LittleEndian.PutUint32(out[28:], uint32(rate*d.cfg.Channels*2))
	binary.LittleEndian.PutUint16(out[32:], uint16(d.cfg.Channels*2)) // block align
	binary.LittleEndian.PutUint16(out[34:], 16)
	copy(out[36:], "data")
	binary.LittleEndian.PutUint32(out[40:], uint32(dataLen))
	for i, v := range d.samples {
		binary.LittleEndian.PutUint16(out[header+i*2:], uint16(v))
	}
	return out
}

// WriteWAV writes the capture to path.
func (d *AudioDecoder) WriteWAV(path string) error {
	if path == "" {
		return errors.New("empty WAV path")
	}
	return os.WriteFile(path, d.WAV(), 0o644)
}
