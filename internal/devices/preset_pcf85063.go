package devices

import (
	"fmt"
	"time"

	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

// pcf85063 models the NXP PCF85063 RTC/calendar: BCD timekeeping on virtual
// time, a weekday register, one packed alarm (seconds..weekday with
// per-field disable bits) and the AF/AIE interrupt scheme of Control_2.
// The default epoch is 2024-01-01 UTC, matching the DS3231 preset. At
// power-on the oscillator-stop flag is set, as on the real part, until the
// firmware writes the seconds register.
type pcf85063 struct {
	chip       *rp2350.Chip
	now        func() uint64
	base       time.Time
	baseMicros uint64

	regs [0x12]byte
	pin  int // INT GPIO (active low), -1 if unwired

	osf       bool // oscillator stopped: seconds bit 7 reads 1
	ptr       byte
	ptrSet    bool
	timeDirty bool

	alarms uint64
}

const (
	p85063Stop = 0x20 // Control_1 bit 5
	p85063AIE  = 0x80 // Control_2 bit 7
	p85063AF   = 0x40 // Control_2 bit 6 (alarm flag)
)

func newPCF85063(chip *rp2350.Chip, opts PresetOptions) *pcf85063 {
	d := &pcf85063{chip: chip, pin: -1}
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
	if p, ok := opts.Pins["int"]; ok {
		d.pin = p
	}
	d.reset()
	if chip != nil {
		chip.AddPeriodicHook(rp2350.CyclesPerMicrosecond*1_000_000, d.tick)
	}
	return d
}

func (d *pcf85063) reset() {
	clear(d.regs[:])
	d.base = time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	d.baseMicros = d.now()
	d.osf = true
	// Alarm registers power on disabled (AEN bits set).
	for r := 0x0B; r <= 0x0F; r++ {
		d.regs[r] = 0x80
	}
	d.refresh()
	if d.pin >= 0 && d.chip != nil {
		d.chip.Pins.ReleaseExternal(d.pin)
	}
}

func (d *pcf85063) stopped() bool { return d.regs[0x00]&p85063Stop != 0 }

// current returns the live RTC time.
func (d *pcf85063) current() time.Time {
	if d.stopped() || d.now() < d.baseMicros {
		return d.base
	}
	elapsed := time.Duration(d.now()-d.baseMicros) * time.Microsecond
	return d.base.Add(elapsed).Truncate(time.Second)
}

// refresh writes the live time into the BCD registers 0x04..0x0A. The
// weekday register keeps the host-written value once one is set.
func (d *pcf85063) refresh() {
	now := d.current()
	sec := bcd(now.Second())
	if d.osf {
		sec |= 0x80
	}
	d.regs[0x04] = sec
	d.regs[0x05] = bcd(now.Minute())
	d.regs[0x06] = d.hourReg(now)
	if d.regs[0x08] == 0 || d.regs[0x08] > 6 {
		// Weekday 0..6 with 0 = Sunday, as the chip numbers it.
		d.regs[0x08] = bcd(int(now.Weekday()))
	}
	d.regs[0x07] = bcd(now.Day())
	d.regs[0x09] = bcd(int(now.Month()))
	d.regs[0x0A] = bcd(now.Year() % 100)
}

// hourReg encodes the hour register: BCD 24-hour by default, or 12-hour
// with the AMPM bit when Control_1 bit 1 is set.
func (d *pcf85063) hourReg(now time.Time) byte {
	if d.regs[0x00]&0x02 != 0 {
		h := now.Hour() % 12
		if h == 0 {
			h = 12
		}
		v := bcd(h)
		if now.Hour() >= 12 {
			v |= 0x20
		}
		return v
	}
	return bcd(now.Hour())
}

// rebase parses the written BCD time registers as the new base time.
func (d *pcf85063) rebase() {
	month := fromBCD(d.regs[0x09] & 0x1F)
	if month < 1 || month > 12 {
		return
	}
	h := fromBCD(d.regs[0x06] & 0x3F)
	if d.regs[0x00]&0x02 != 0 { // 12-hour mode: bit 5 is AMPM, hour is 1..12
		h = fromBCD(d.regs[0x06] & 0x1F)
		if d.regs[0x06]&0x20 != 0 && h != 12 {
			h += 12
		}
		if d.regs[0x06]&0x20 == 0 && h == 12 {
			h = 0
		}
	}
	t := time.Date(2000+fromBCD(d.regs[0x0A]), time.Month(month), fromBCD(d.regs[0x07]&0x3F),
		h, fromBCD(d.regs[0x05]&0x7F), fromBCD(d.regs[0x04]&0x7F), 0, time.UTC)
	if t.Year() < 2000 || t.Year() > 2099 {
		return
	}
	d.base = t
	d.baseMicros = d.now()
	d.refresh()
}

func (d *pcf85063) writeReg(reg, v byte) {
	switch reg {
	case 0x00: // Control_1
		d.regs[reg] = v
	case 0x01: // Control_2: AF is cleared by writing it low (logic AND)
		af := d.regs[reg] & p85063AF & v
		d.regs[reg] = (v &^ p85063AF) | af
		d.updateINT()
	case 0x04: // Seconds: writing clears the oscillator-stop flag
		d.regs[reg] = v & 0x7F
		d.osf = false
		d.timeDirty = true
	case 0x05, 0x06, 0x07, 0x09, 0x0A:
		d.regs[reg] = v
		d.timeDirty = true
	case 0x08: // Weekday
		d.regs[reg] = v & 0x07
	default:
		d.regs[reg] = v
	}
}

func (d *pcf85063) BeginTransaction() { d.ptrSet = false }

func (d *pcf85063) EndTransaction() {
	if d.timeDirty {
		d.timeDirty = false
		d.rebase()
	}
}

func (d *pcf85063) Write(b byte) { _ = d.WriteAck(b) }

// WriteAck consumes the register pointer, then data bytes.
func (d *pcf85063) WriteAck(b byte) bool {
	if d.ptrSet {
		d.writeReg(d.ptr, b)
		d.advancePtr()
		return true
	}
	d.ptr = b & 0x1F
	d.ptrSet = true
	return true
}

func (d *pcf85063) Read() byte {
	v, _ := d.ReadAck()
	return v
}

func (d *pcf85063) ReadAck() (byte, bool) {
	if d.ptr >= 0x04 && d.ptr <= 0x0A {
		d.refresh()
	}
	v := d.regs[d.ptr]
	d.advancePtr()
	return v, true
}

func (d *pcf85063) advancePtr() {
	d.ptr++
	if d.ptr > 0x11 {
		d.ptr = 0
	}
}

// tick runs once per virtual second: refresh and evaluate the alarm.
func (d *pcf85063) tick() {
	d.refresh()
	d.checkAlarm()
}

func (d *pcf85063) checkAlarm() {
	now := d.current()
	fields := []struct {
		reg int
		val byte
	}{
		{0x0B, bcd(now.Second())},
		{0x0C, bcd(now.Minute())},
		{0x0D, d.hourReg(now)},
		{0x0E, bcd(now.Day())},
		{0x0F, bcd(int(now.Weekday()))},
	}
	enabled := false
	for _, f := range fields {
		a := d.regs[f.reg]
		if a&0x80 != 0 { // AEN: this field is ignored
			continue
		}
		enabled = true
		// Weekday alarm compares in plain (non-BCD) range; the rest are BCD.
		want := f.val
		if f.reg == 0x0F {
			if a&0x7F != byte(now.Weekday()) {
				return
			}
			continue
		}
		if a&0x7F != want {
			return
		}
	}
	if enabled && d.regs[0x01]&p85063AF == 0 {
		d.regs[0x01] |= p85063AF
		d.alarms++
		d.updateINT()
	}
}

// updateINT drives the active-low INT pin from AF && AIE.
func (d *pcf85063) updateINT() {
	if d.pin < 0 || d.chip == nil {
		return
	}
	if d.regs[0x01]&p85063AF != 0 && d.regs[0x01]&p85063AIE != 0 {
		d.chip.Pins.SetExternal(d.pin, false)
	} else {
		d.chip.Pins.ReleaseExternal(d.pin)
	}
}

func (d *pcf85063) PresetState() []string {
	now := d.current()
	out := []string{
		now.UTC().Format("2006-01-02 15:04:05 UTC"),
		fmt.Sprintf("control1 %02x control2 %02x", d.regs[0x00], d.regs[0x01]),
	}
	if d.osf {
		out = append(out, "OS: oscillator stopped")
	}
	if d.stopped() {
		out = append(out, "STOP: time frozen")
	}
	out = append(out, fmt.Sprintf("alarms %d", d.alarms))
	return out
}
