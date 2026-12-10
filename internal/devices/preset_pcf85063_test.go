package devices

import (
	"testing"

	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

// TestPCF85063Preset covers BCD timekeeping, the oscillator-stop flag,
// rebasing on a write and the alarm flag/INT path.
func TestPCF85063Preset(t *testing.T) {
	dev, addr, err := NewI2CPreset("pcf85063", 0, PresetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if addr != 0x51 {
		t.Fatalf("default address = %#x, want 0x51", addr)
	}
	d := dev.(*pcf85063)
	var now uint64
	d.now = func() uint64 { return now }
	d.baseMicros = 0

	// Power-on: oscillator-stop flag set in the seconds register.
	if got := i2cRead(t, dev, 0x04, 7); got[0]&0x80 == 0 {
		t.Fatalf("OS flag not set at reset: %#x", got[0])
	}

	// 2024-11-22 10:15:30, weekday 5 (Friday). Writing seconds clears OS.
	i2cWrite(t, dev, 0x04, 0x30, 0x15, 0x10, 0x22, 0x05, 0x11, 0x24)
	got := i2cRead(t, dev, 0x04, 7)
	want := []byte{0x30, 0x15, 0x10, 0x22, 0x05, 0x11, 0x24}
	if string(got) != string(want) {
		t.Fatalf("time = % x, want % x", got, want)
	}
	if d.osf {
		t.Fatal("OS flag still set after writing seconds")
	}

	// 65 seconds later the BCD registers have ticked on.
	now = 65_000_000
	got = i2cRead(t, dev, 0x04, 7)
	if got[0] != 0x35 || got[1] != 0x16 || got[2] != 0x10 {
		t.Fatalf("ticked time = % x, want 10:16:35", got[:3])
	}
}

// TestPCF85063AlarmPin checks that an alarm match sets AF and asserts the
// active-low INT pin when AIE is enabled, and that clearing AF by writing
// Control_2 low releases it.
func TestPCF85063AlarmPin(t *testing.T) {
	c := rp2350.New()
	c.Pins.ExtPullUp |= 1 << 0
	dev, _, err := NewI2CPreset("pcf85063", 0, PresetOptions{Chip: c, Pins: map[string]int{"int": 0}})
	if err != nil {
		t.Fatal(err)
	}
	d := dev.(*pcf85063)
	var now uint64
	d.now = func() uint64 { return now }
	d.baseMicros = 0

	// Alarm at second 30, all other fields disabled (AEN=1). AIE on.
	i2cWrite(t, dev, 0x0B, 0x30, 0x80, 0x80, 0x80, 0x80)
	i2cWrite(t, dev, 0x01, p85063AIE)
	// Base time is 2024-01-01 00:00:00; jump to :30.
	now = 30_000_000
	d.tick()
	if d.regs[0x01]&p85063AF == 0 {
		t.Fatal("AF not set on alarm match")
	}
	if level := c.Pins.Level(0); level {
		t.Fatal("INT not asserted low on alarm")
	}
	// Writing AF low clears the flag and releases INT.
	i2cWrite(t, dev, 0x01, p85063AIE)
	if d.regs[0x01]&p85063AF != 0 {
		t.Fatal("AF not cleared by Control_2 write")
	}
	if level := c.Pins.Level(0); !level {
		t.Fatal("INT not released after clearing AF")
	}
	if len(d.PresetState()) == 0 {
		t.Fatal("no preset state")
	}
}
