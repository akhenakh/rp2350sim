package devices

import (
	"fmt"
	"math"
	"time"

	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

// sht4x models the Sensirion SHT4x humidity/temperature sensor: command-only
// writes (no register pointer), a measurement window during which reads are
// NACKed, and 16-bit values with CRC-8 on both words.
type sht4x struct {
	chip *rp2350.Chip
	now  func() uint64

	temp, rh float64
	readyAt  uint64 // virtual microseconds
	isSerial bool

	data     [6]byte
	readIdx  int
	haveData bool

	measuring    bool
	heaterOn     bool
	crcErr       bool
	measurements uint64
}

func newSHT4x(chip *rp2350.Chip, opts PresetOptions) *sht4x {
	d := &sht4x{chip: chip, temp: 25, rh: 50}
	if chip != nil {
		d.now = chip.NowMicros
	} else {
		d.now = func() uint64 { return 0 }
	}
	if v, ok := opts.Values["temperature"]; ok {
		d.temp = v
	}
	if v, ok := opts.Values["humidity"]; ok {
		d.rh = v
	}
	if v, ok := opts.Values["crc_err"]; ok && v != 0 {
		d.crcErr = true
	}
	return d
}

func (d *sht4x) BeginTransaction() {
	d.readIdx = 0
}

func (d *sht4x) EndTransaction() {}

func (d *sht4x) Write(b byte) { _ = d.WriteAck(b) }

// WriteAck handles the command byte. SHT4x commands are single-byte writes.
func (d *sht4x) WriteAck(cmd byte) bool {
	var window time.Duration
	switch cmd {
	case 0xfd: // high repeatability
		window = 8300 * time.Microsecond
	case 0xf6: // medium
		window = 4500 * time.Microsecond
	case 0xe0: // low
		window = 1600 * time.Microsecond
	case 0x39, 0x32, 0x2f, 0x24, 0x1e, 0x15:
		// Heater pulse followed by a high-precision measurement.
		if cmd == 0x39 || cmd == 0x2f || cmd == 0x1e {
			window = 1 * time.Second
		} else {
			window = 100 * time.Millisecond
		}
		window += 8300 * time.Microsecond
		d.heaterOn = true
	case 0x89: // serial number
		d.prepareSerial()
		d.isSerial = true
		d.readyAt = d.now()
		d.measuring = false
		d.readIdx = 0
		return true
	case 0x94: // soft reset
		d.isSerial = false
		d.haveData = false
		d.measuring = false
		d.heaterOn = false
		d.readyAt = d.now()
		d.readIdx = 0
		return true
	default:
		// Unknown commands are acknowledged and ignored.
		return true
	}
	d.isSerial = false
	d.prepareMeasurement()
	d.readyAt = d.now() + uint64(window/time.Microsecond)
	d.measuring = true
	d.measurements++
	d.readIdx = 0
	return true
}

func (d *sht4x) prepareMeasurement() {
	tr := clamp16(math.Round((d.temp + 45) / 175 * 65535))
	hr := clamp16(math.Round((d.rh + 6) / 125 * 65535))
	d.data[0] = byte(tr >> 8)
	d.data[1] = byte(tr)
	d.data[2] = shtCRC(d.data[0], d.data[1])
	if d.crcErr {
		d.data[2] ^= 0xff
	}
	d.data[3] = byte(hr >> 8)
	d.data[4] = byte(hr)
	d.data[5] = shtCRC(d.data[3], d.data[4])
	d.haveData = true
}

func (d *sht4x) prepareSerial() {
	a, b := uint16(0x1234), uint16(0x5678)
	d.data[0] = byte(a >> 8)
	d.data[1] = byte(a)
	d.data[2] = shtCRC(d.data[0], d.data[1])
	d.data[3] = byte(b >> 8)
	d.data[4] = byte(b)
	d.data[5] = shtCRC(d.data[3], d.data[4])
	d.haveData = true
}

func (d *sht4x) Read() byte {
	v, _ := d.ReadAck()
	return v
}

// ReadAck NACKs while the measurement window is open, matching the sensor's
// behaviour when it is not ready to answer a read header.
func (d *sht4x) ReadAck() (byte, bool) {
	if d.measuring && d.now() < d.readyAt {
		return 0xff, false
	}
	d.measuring = false
	d.heaterOn = false
	if !d.haveData || d.readIdx >= len(d.data) {
		return 0xff, false
	}
	v := d.data[d.readIdx]
	d.readIdx++
	if d.readIdx >= len(d.data) {
		d.haveData = false
	}
	return v, true
}

func clamp16(v float64) uint16 {
	switch {
	case v < 0:
		return 0
	case v > 65535:
		return 65535
	default:
		return uint16(v)
	}
}

// shtCRC is the sensor's CRC-8: polynomial 0x31, init 0xFF, no reflection.
func shtCRC(data ...byte) byte {
	crc := byte(0xff)
	for _, b := range data {
		crc ^= b
		for range 8 {
			if crc&0x80 != 0 {
				crc = crc<<1 ^ 0x31
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

func (d *sht4x) PresetState() []string {
	out := []string{
		fmt.Sprintf("T %.1f C, RH %.1f %%", d.temp, d.rh),
		fmt.Sprintf("measurements %d", d.measurements),
	}
	if d.measuring && d.now() < d.readyAt {
		out = append(out, fmt.Sprintf("measuring (%d us left)", d.readyAt-d.now()))
	}
	if d.heaterOn {
		out = append(out, "heater on")
	}
	if d.crcErr {
		out = append(out, "CRC fault injected")
	}
	return out
}
