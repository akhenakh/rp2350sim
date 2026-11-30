package devices

import (
	"fmt"
	"time"

	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

// ds3231 models the Maxim DS3231 I2C RTC: BCD timekeeping on virtual time,
// two masked alarms, control/status flags, the INT/SQW pin and a fixed
// temperature reading. The default epoch is 2024-01-01 UTC so runs are
// deterministic; firmware normally calls SetTime.
type ds3231 struct {
	chip       *rp2350.Chip
	now        func() uint64
	base       time.Time // time at baseMicros
	baseMicros uint64

	regs [0x13]byte
	pin  int // INT/SQW GPIO, -1 if unwired

	hour12    bool
	ptr       byte
	ptrSet    bool
	timeDirty bool

	sqwDeadline  *rp2350.Deadline
	sqwLevel     bool
	convDeadline *rp2350.Deadline
	alarms       uint64
}

const (
	dsOSF   = 0x80
	dsEN32k = 0x10
	dsBSY   = 0x04
	dsA2F   = 0x02
	dsA1F   = 0x01
	dsEOSC  = 0x80
	dsBBSQW = 0x40
	dsCONV  = 0x20
	dsINTCN = 0x04
	dsA2IE  = 0x02
	dsA1IE  = 0x01
)

func newDS3231(chip *rp2350.Chip, opts PresetOptions) *ds3231 {
	d := &ds3231{chip: chip, pin: -1}
	if chip != nil {
		d.now = chip.NowMicros
	} else {
		d.now = func() uint64 { return 0 }
	}
	d.base = opts.Epoch
	if d.base.IsZero() {
		d.base = time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	d.baseMicros = d.now()
	if p, ok := opts.Pins["sqw"]; ok {
		d.pin = p
	}
	d.reset()
	if chip != nil {
		chip.AddPeriodicHook(rp2350.CyclesPerMicrosecond*1_000_000, d.tick)
		d.sqwDeadline = chip.AddDeadline(d.sqwToggle)
		d.convDeadline = chip.AddDeadline(d.convDone)
	}
	return d
}

func (d *ds3231) reset() {
	clear(d.regs[:])
	d.base = time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	d.baseMicros = d.now()
	d.hour12 = false
	d.regs[0x0E] = 0x1C // EOSC=0, RS=11 (8.192 kHz), INTCN=1
	d.regs[0x0F] = dsOSF | dsEN32k
	d.regs[0x11] = 25 // temperature 25.00 C
	d.refresh()
	if d.pin >= 0 && d.chip != nil {
		d.chip.Pins.ReleaseExternal(d.pin)
	}
	if d.sqwDeadline != nil {
		d.sqwDeadline.Cancel()
	}
	if d.convDeadline != nil {
		d.convDeadline.Cancel()
	}
}

func bcd(v int) byte { return byte(v/10)<<4 | byte(v%10) }

func fromBCD(v byte) int { return int(v>>4)*10 + int(v&0x0f) }

// current returns the live wall time for the RTC.
func (d *ds3231) current() time.Time {
	elapsed := time.Duration(d.now()-d.baseMicros) * time.Microsecond
	if d.now() < d.baseMicros {
		elapsed = 0
	}
	return d.base.Add(elapsed).Truncate(time.Second)
}

// refresh writes the live time into 0x00..0x06.
func (d *ds3231) refresh() {
	now := d.current()
	d.regs[0] = bcd(now.Second())
	d.regs[1] = bcd(now.Minute())
	if d.hour12 {
		h := now.Hour() % 12
		if h == 0 {
			h = 12
		}
		v := bcd(h)
		if now.Hour() >= 12 {
			v |= 1 << 5
		}
		d.regs[2] = v | 1<<6
	} else {
		d.regs[2] = bcd(now.Hour())
	}
	// Day of week is user-defined; keep it as written, defaulting to the
	// ISO weekday once the time is rebased.
	if d.regs[3] == 0 || d.regs[3] > 7 {
		d.regs[3] = byte(now.Weekday()) + 1
	}
	d.regs[4] = bcd(now.Day())
	d.regs[5] = bcd(int(now.Month()))
	if now.Year() >= 2100 {
		d.regs[5] |= 1 << 7
	}
	d.regs[6] = bcd(now.Year() % 100)
}

// rebase parses the written time registers and makes them the new base.
func (d *ds3231) rebase() {
	h := fromBCD(d.regs[2] & 0x3f)
	if d.regs[2]&(1<<6) != 0 {
		d.hour12 = true
		h = fromBCD(d.regs[2] & 0x1f)
		if h == 12 {
			h = 0
		}
		if d.regs[2]&(1<<5) != 0 {
			h += 12
		}
	} else {
		d.hour12 = false
	}
	month := fromBCD(d.regs[5] & 0x7f)
	year := 2000 + fromBCD(d.regs[6])
	if d.regs[5]&(1<<7) != 0 {
		year += 100
	}
	if month < 1 || month > 12 {
		return
	}
	t := time.Date(year, time.Month(month), fromBCD(d.regs[4]),
		h, fromBCD(d.regs[1]), fromBCD(d.regs[0]), 0, time.UTC)
	if t.Year() < 2000 || t.Year() > 2199 {
		return
	}
	d.base = t
	d.baseMicros = d.now()
	d.refresh()
}

// writeReg applies one register write.
func (d *ds3231) writeReg(reg byte, v byte) {
	switch reg {
	case 0x0:
		d.regs[reg] = v & 0x7f
	case 0x1:
		d.regs[reg] = v & 0x7f
	case 0x2:
		d.regs[reg] = v & 0x7f
	case 0x3:
		d.regs[reg] = v & 0x07
	case 0x4:
		d.regs[reg] = v & 0x3f
	case 0x5:
		d.regs[reg] = v & 0x9f // century + month
	case 0x6:
		d.regs[reg] = v
		d.timeDirty = true
	case 0x7, 0x8, 0x9, 0xA, 0xB, 0xC, 0xD:
		d.regs[reg] = v
	case 0xE:
		d.regs[0xE] = v
		d.applySQW()
	case 0xF:
		old := d.regs[0xF]
		nv := old & 0x0C // BSY and reserved keep their state
		if old&dsOSF != 0 && v&dsOSF != 0 {
			nv |= dsOSF
		}
		if v&dsEN32k != 0 {
			nv |= dsEN32k
		}
		if old&dsA2F != 0 && v&dsA2F != 0 {
			nv |= dsA2F
		}
		if old&dsA1F != 0 && v&dsA1F != 0 {
			nv |= dsA1F
		}
		d.regs[0xF] = nv
		d.updateINT()
	case 0x10:
		d.regs[reg] = v
	case 0x11:
		d.regs[reg] = v
	case 0x12:
		d.regs[reg] = v & 0xC0
	}
	if reg == 0xE && v&dsCONV != 0 {
		d.regs[0xF] |= dsBSY
		if d.convDeadline != nil {
			d.convDeadline.Schedule(d.now() + 2000) // 2 ms TCXO conversion
		} else {
			d.convDone()
		}
	}
}

func (d *ds3231) BeginTransaction() { d.ptrSet = false }

func (d *ds3231) EndTransaction() {
	if d.timeDirty {
		d.timeDirty = false
		d.rebase()
	}
}

func (d *ds3231) Write(b byte) { _ = d.WriteAck(b) }

// WriteAck consumes the register pointer, then data bytes.
func (d *ds3231) WriteAck(b byte) bool {
	if d.ptrSet {
		if d.ptr <= 0x06 {
			d.timeDirty = true
		}
		d.writeReg(d.ptr, b)
		d.advancePtr()
		return true
	}
	d.ptr = b & 0x1f
	d.ptrSet = true
	return true
}

func (d *ds3231) Read() byte {
	v, _ := d.ReadAck()
	return v
}

func (d *ds3231) ReadAck() (byte, bool) {
	if d.ptr <= 0x06 {
		d.refresh()
	}
	v := d.regs[d.ptr]
	d.advancePtr()
	return v, true
}

func (d *ds3231) advancePtr() {
	d.ptr++
	if d.ptr > 0x12 {
		d.ptr = 0
	}
}

// tick runs once per virtual second: evaluate alarms and update the INT pin.
func (d *ds3231) tick() {
	d.refresh()
	d.checkAlarms()
}

func (d *ds3231) convDone() {
	d.regs[0x0E] &^= dsCONV
	d.regs[0x0F] &^= dsBSY
}

func (d *ds3231) checkAlarms() {
	now := d.current()
	a1 := d.matchAlarm(0x07, now)
	a2 := d.matchAlarm(0x0B, now)
	if a1 {
		d.regs[0x0F] |= dsA1F
		d.alarms++
	}
	if a2 {
		d.regs[0x0F] |= dsA2F
		d.alarms++
	}
	d.updateINT()
}

// matchAlarm compares the enabled fields of one alarm. reg is 0x07 for alarm
// 1 (seconds first) or 0x0B for alarm 2 (minutes first).
func (d *ds3231) matchAlarm(reg int, now time.Time) bool {
	if reg == 0x07 {
		if !fieldMatch(d.regs[0x07], bcd(now.Second())) {
			return false
		}
		if !fieldMatch(d.regs[0x08], bcd(now.Minute())) {
			return false
		}
		if !fieldMatch(d.regs[0x09], bcd(now.Hour())) {
			return false
		}
		return dayMatch(d.regs[0x0A], now)
	}
	if !fieldMatch(d.regs[0x0B], bcd(now.Minute())) {
		return false
	}
	if !fieldMatch(d.regs[0x0C], bcd(now.Hour())) {
		return false
	}
	return dayMatch(d.regs[0x0D], now)
}

func dayMatch(reg byte, now time.Time) bool {
	if reg&0x80 != 0 {
		return true
	}
	if reg&0x40 != 0 { // DY/DT: day of week
		return fromBCD(reg&0x3f) == int(now.Weekday())+1
	}
	return fromBCD(reg&0x3f) == now.Day()
}

// fieldMatch returns true when the alarm field is masked (bit 7 set) or
// equals the current value.
func fieldMatch(alarm, cur byte) bool {
	return alarm&0x80 != 0 || alarm&0x3f == cur&0x3f
}

// updateINT drives the INT/SQW pin from the control and status registers.
func (d *ds3231) updateINT() {
	if d.pin < 0 || d.chip == nil {
		return
	}
	ctrl := d.regs[0x0E]
	if ctrl&dsINTCN == 0 {
		d.applySQW()
		return
	}
	if d.sqwDeadline != nil {
		d.sqwDeadline.Cancel()
	}
	assert := (d.regs[0xF]&dsA1F != 0 && ctrl&dsA1IE != 0) ||
		(d.regs[0xF]&dsA2F != 0 && ctrl&dsA2IE != 0)
	if assert {
		d.chip.Pins.SetExternal(d.pin, false) // open-drain active low
	} else {
		d.chip.Pins.ReleaseExternal(d.pin)
	}
}

// applySQW arms the square-wave toggle when INTCN=0.
func (d *ds3231) applySQW() {
	if d.pin < 0 || d.chip == nil || d.sqwDeadline == nil {
		return
	}
	if d.regs[0x0E]&dsINTCN != 0 {
		d.sqwDeadline.Cancel()
		d.updateINT()
		return
	}
	half := d.sqwHalfPeriod()
	if half == 0 {
		return
	}
	d.sqwDeadline.Schedule(d.now() + half)
}

// sqwToggle flips the square-wave level and re-arms itself.
func (d *ds3231) sqwToggle() {
	if d.pin < 0 || d.chip == nil {
		return
	}
	if d.regs[0x0E]&dsINTCN != 0 {
		d.updateINT()
		return
	}
	d.sqwLevel = !d.sqwLevel
	d.chip.Pins.SetExternal(d.pin, d.sqwLevel)
	d.sqwDeadline.Schedule(d.now() + d.sqwHalfPeriod())
}

// sqwHalfPeriod is the half-period in virtual microseconds for RS2/RS1.
func (d *ds3231) sqwHalfPeriod() uint64 {
	var freq uint64
	switch d.regs[0x0E] & 0x18 {
	case 0x00:
		freq = 1
	case 0x08:
		freq = 1024
	case 0x10:
		freq = 4096
	default:
		freq = 8192
	}
	half := 500_000 / freq
	if half == 0 {
		half = 1
	}
	return half
}

func (d *ds3231) PresetState() []string {
	now := d.current()
	out := []string{
		now.UTC().Format("2006-01-02 15:04:05 UTC"),
		fmt.Sprintf("control %02x status %02x", d.regs[0x0E], d.regs[0x0F]),
	}
	if d.regs[0x0F]&dsOSF != 0 {
		out = append(out, "OSF: time invalid")
	}
	if d.regs[0x0E]&dsINTCN == 0 {
		out = append(out, fmt.Sprintf("SQW %d Hz", 1_000_000/2/d.sqwHalfPeriod()))
	} else {
		out = append(out, "INT on alarm")
	}
	out = append(out, fmt.Sprintf("alarms %d", d.alarms))
	return out
}
