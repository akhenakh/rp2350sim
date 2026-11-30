package devices

import (
	"math"
	"testing"

	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

func i2cWrite(t *testing.T, dev rp2350.I2CDevice, reg byte, data ...byte) {
	t.Helper()
	if tr, ok := dev.(rp2350.I2CTransaction); ok {
		tr.BeginTransaction()
	}
	if wd, ok := dev.(rp2350.I2CWireDevice); ok {
		if !wd.WriteAck(reg) {
			t.Fatalf("register %#x NAKed", reg)
		}
		for _, b := range data {
			if !wd.WriteAck(b) {
				t.Fatalf("data %#x NAKed", b)
			}
		}
		if tr, ok := dev.(rp2350.I2CTransaction); ok {
			tr.EndTransaction()
		}
		return
	}
	dev.Write(reg)
	for _, b := range data {
		dev.Write(b)
	}
}

func i2cRead(t *testing.T, dev rp2350.I2CDevice, reg byte, n int) []byte {
	t.Helper()
	if tr, ok := dev.(rp2350.I2CTransaction); ok {
		tr.BeginTransaction()
	}
	dev.Write(reg)
	out := make([]byte, n)
	for i := range out {
		out[i] = dev.Read()
	}
	if tr, ok := dev.(rp2350.I2CTransaction); ok {
		tr.EndTransaction()
	}
	return out
}

func TestBME280Preset(t *testing.T) {
	dev, addr, err := NewI2CPreset("bme280", 0, PresetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if addr != 0x76 {
		t.Fatalf("default address = %#x, want 0x76", addr)
	}
	if got := i2cRead(t, dev, 0xD0, 1); got[0] != 0x60 {
		t.Fatalf("chip id = %#x, want 0x60", got[0])
	}
	// Temperature and pressure registers are populated and non-zero.
	data := i2cRead(t, dev, 0xF7, 8)
	if data[0] == 0 && data[1] == 0 && data[2] == 0 {
		t.Fatalf("pressure registers are zero: % x", data[:3])
	}
	if data[3] == 0 && data[4] == 0 && data[5] == 0 {
		t.Fatalf("temperature registers are zero: % x", data[3:6])
	}
	// Second address and reset.
	if _, addr, err := NewI2CPreset("bme280", 0x77, PresetOptions{}); err != nil || addr != 0x77 {
		t.Fatalf("0x77 address: addr=%#x err=%v", addr, err)
	}
	if _, _, err := NewI2CPreset("bme280", 0x50, PresetOptions{}); err == nil {
		t.Fatal("unsupported address was accepted")
	}
	i2cWrite(t, dev, 0xE0, 0xB6)
	if got := i2cRead(t, dev, 0xD0, 1); got[0] != 0x60 {
		t.Fatalf("chip id after reset = %#x", got[0])
	}
	if _, _, err := NewI2CPreset("w25q16", 0, PresetOptions{}); err == nil {
		t.Fatal("SPI preset was accepted as I2C")
	}
}

func TestMPU6050Preset(t *testing.T) {
	dev, addr, err := NewI2CPreset("mpu6050", 0, PresetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if addr != 0x68 {
		t.Fatalf("default address = %#x, want 0x68", addr)
	}
	if got := i2cRead(t, dev, 0x75, 1); got[0] != 0x68 {
		t.Fatalf("WHO_AM_I = %#x, want 0x68", got[0])
	}
	// Accel burst: X=0, Y=0, Z=1 g.
	got := i2cRead(t, dev, 0x3B, 6)
	want := []byte{0x00, 0x00, 0x00, 0x00, 0x40, 0x00}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("accel burst = % x, want % x", got, want)
		}
	}
	// Waking the part must not lose WHO_AM_I.
	i2cWrite(t, dev, 0x6B, 0x00)
	if got := i2cRead(t, dev, 0x75, 1); got[0] != 0x68 {
		t.Fatalf("WHO_AM_I after wake = %#x", got[0])
	}
}

func TestSSD1306Preset(t *testing.T) {
	dev, addr, err := NewI2CPreset("ssd1306", 0, PresetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if addr != 0x3C {
		t.Fatalf("default address = %#x, want 0x3c", addr)
	}
	oled := dev.(*ssd1306)
	i2cWrite(t, dev, 0x00, 0xAF) // display on
	if !oled.DisplayOn() {
		t.Fatal("display did not turn on")
	}
	// Set the column window to 2..4 and page 1, then write three pixels.
	i2cWrite(t, dev, 0x00, 0x21, 0x02, 0x04)
	i2cWrite(t, dev, 0x00, 0x22, 0x01, 0x01)
	i2cWrite(t, dev, 0x40, 0xAA, 0xBB, 0xCC)
	gram := oled.GRAM()
	if got := gram[128+2 : 128+5]; got[0] != 0xAA || got[1] != 0xBB || got[2] != 0xCC {
		t.Fatalf("GRAM window = % x", got)
	}
	if v, ok := dev.(rp2350.I2CWireDevice).ReadAck(); !ok || v != 0 {
		t.Fatalf("read = %#x, %v", v, ok)
	}
}

func TestW25Q16Preset(t *testing.T) {
	p, err := NewSPIPreset("w25q16", PresetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	jdec := []byte{0xEF, 0x40, 0x15}
	p.Select()
	for i, want := range jdec {
		if got := p.Transfer(0x9F); got != want {
			t.Fatalf("JEDEC byte %d = %#x, want %#x", i, got, want)
		}
	}
	// Write enable, page program three bytes, read them back.
	p.Select()
	p.Transfer(0x06)
	p.Select()
	for _, b := range []byte{0x02, 0x00, 0x10, 0x00} {
		p.Transfer(b)
	}
	for _, b := range []byte{0x12, 0x34, 0x56} {
		p.Transfer(b)
	}
	p.Select()
	for _, b := range []byte{0x03, 0x00, 0x10, 0x00} {
		p.Transfer(b)
	}
	for i, want := range []byte{0x12, 0x34, 0x56} {
		if got := p.Transfer(0); got != want {
			t.Fatalf("read %d = %#x, want %#x", i, got, want)
		}
	}
	// Erase the 4 KiB sector and confirm the bytes are 0xFF again.
	p.Select()
	for _, b := range []byte{0x20, 0x00, 0x10, 0x00} {
		p.Transfer(b)
	}
	p.Select()
	for _, b := range []byte{0x03, 0x00, 0x10, 0x00} {
		p.Transfer(b)
	}
	if got := p.Transfer(0); got != 0xFF {
		t.Fatalf("erased byte = %#x, want 0xff", got)
	}
}

func TestBusPresetRegistry(t *testing.T) {
	list := BusPresetList()
	if len(list) < 4 {
		t.Fatalf("preset list = %+v", list)
	}
	for _, name := range []string{"bme280", "ssd1306", "mpu6050", "w25q16"} {
		if _, ok := FindBusPreset(name); !ok {
			t.Fatalf("preset %q missing", name)
		}
	}
	if _, ok := FindBusPreset("BME280"); !ok {
		t.Fatal("preset lookup is not case-insensitive")
	}
	if _, ok := FindBusPreset("nope"); ok {
		t.Fatal("unknown preset accepted")
	}
	if _, err := NewSPIPreset("bme280", PresetOptions{}); err == nil {
		t.Fatal("I2C preset accepted as SPI")
	}
}

// TestAT24CPreset covers the two-byte address, page wrap and the write-cycle
// address NACK that makes ACK polling observable.
func TestAT24CPreset(t *testing.T) {
	dev, addr, err := NewI2CPreset("at24cx", 0, PresetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if addr != 0x50 {
		t.Fatalf("default address = %#x, want 0x50", addr)
	}
	d := dev.(*at24c)
	var now uint64
	d.now = func() uint64 { return now }

	tr := dev.(rp2350.I2CTransaction)
	wd := dev.(rp2350.I2CWireDevice)
	tr.BeginTransaction()
	if !wd.WriteAck(0x00) || !wd.WriteAck(0x10) {
		t.Fatal("address bytes NAKed")
	}
	for i := range 34 {
		if !wd.WriteAck(byte(i)) {
			t.Fatalf("page byte %d NAKed", i)
		}
	}
	tr.EndTransaction()
	if d.AckAddress() {
		t.Fatal("address ACKed during the write cycle")
	}
	now = 2_000 // microseconds
	if !d.AckAddress() {
		t.Fatal("address still NAKed after the write cycle")
	}

	tr.BeginTransaction()
	if !wd.WriteAck(0x00) || !wd.WriteAck(0x10) {
		t.Fatal("read address NAKed")
	}
	tr.BeginTransaction() // repeated start
	got := make([]byte, 16)
	for i := range got {
		v, ok := d.ReadAck()
		if !ok {
			t.Fatalf("read byte %d NAKed", i)
		}
		got[i] = v
	}
	// 32 bytes wrap to 0x00..0x0f, the last two return to 0x10/0x11.
	want := []byte{32, 33, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	if string(got) != string(want) {
		t.Fatalf("page read = % x, want % x", got, want)
	}
}

// TestSHT4xPreset checks the command/measurement window, the CRC and the
// temperature/humidity encoding against the datasheet formulas.
func TestSHT4xPreset(t *testing.T) {
	dev, addr, err := NewI2CPreset("sht4x", 0, PresetOptions{Values: map[string]float64{
		"temperature": 25, "humidity": 50,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if addr != 0x44 {
		t.Fatalf("default address = %#x", addr)
	}
	d := dev.(*sht4x)
	var now uint64
	d.now = func() uint64 { return now }
	tr := dev.(rp2350.I2CTransaction)
	wd := dev.(rp2350.I2CWireDevice)

	tr.BeginTransaction()
	if !wd.WriteAck(0xfd) {
		t.Fatal("measurement command NAKed")
	}
	tr.EndTransaction()
	if _, ok := d.ReadAck(); ok {
		t.Fatal("read ACKed before the measurement window closed")
	}
	now = 8300
	tr.BeginTransaction()
	data := make([]byte, 6)
	for i := range data {
		v, ok := d.ReadAck()
		if !ok {
			t.Fatalf("read byte %d NAKed", i)
		}
		data[i] = v
	}
	if data[2] != shtCRC(data[0], data[1]) || data[5] != shtCRC(data[3], data[4]) {
		t.Fatalf("bad CRC: % x", data)
	}
	tRaw := int(data[0])<<8 | int(data[1])
	hRaw := int(data[3])<<8 | int(data[4])
	temp := -45 + 175*float64(tRaw)/65535
	rh := -6 + 125*float64(hRaw)/65535
	if temp < 24.9 || temp > 25.1 {
		t.Fatalf("temperature = %.2f C", temp)
	}
	if rh < 49.9 || rh > 50.1 {
		t.Fatalf("humidity = %.2f %%", rh)
	}

	// Serial number command answers immediately with two CRC-protected words.
	tr.BeginTransaction()
	wd.WriteAck(0x89)
	tr.BeginTransaction()
	serial := make([]byte, 6)
	for i := range serial {
		serial[i], _ = d.ReadAck()
	}
	if serial[2] != shtCRC(serial[0], serial[1]) || serial[5] != shtCRC(serial[3], serial[4]) {
		t.Fatalf("bad serial CRC: % x", serial)
	}
}

// TestMCP3008Preset drives the exact three-byte frame the TinyGo driver sends
// and decodes it with the driver's formula.
func TestMCP3008Preset(t *testing.T) {
	volts := []float64{0.1, 0.5, 1.0, 1.5, 2.0, 2.5, 3.0, 3.29}
	p, err := NewSPIPreset("mcp3008", PresetOptions{Volts: volts})
	if err != nil {
		t.Fatal(err)
	}
	for ch := range 8 {
		p.Select()
		r0 := p.Transfer(0x01)
		r1 := p.Transfer(byte(8+ch) << 4)
		r2 := p.Transfer(0x00)
		_ = r0
		got := uint16(r1&3)<<14 | uint16(r2)<<6
		want := uint16(math.Round(volts[ch]/3.3*1023)) << 6
		if got != want {
			t.Fatalf("ch%d = %d, want %d", ch, got>>6, want>>6)
		}
	}
	// Differential CH0+ / CH1- = 0x08: 512 + 511*(v0-v1)/VREF.
	p.Select()
	p.Transfer(0x01)
	r1 := p.Transfer(0x08)
	r2 := p.Transfer(0x00)
	got := int(uint16(r1&3)<<8 | uint16(r2))
	want := int(math.Round(512 + 511*(volts[0]-volts[1])/3.3))
	if got != want {
		t.Fatalf("differential = %d, want %d", got, want)
	}
}

// TestPCA9685Preset checks the register pointer, the prescaler gate, the
// ON/OFF duty computation and RESTART arming.
func TestPCA9685Preset(t *testing.T) {
	dev, addr, err := NewI2CPreset("pca9685", 0, PresetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if addr != 0x40 {
		t.Fatalf("default address = %#x", addr)
	}
	d := dev.(*pca9685)
	if got := i2cRead(t, dev, 0x00, 1)[0]; got != 0x11 {
		t.Fatalf("MODE1 reset = %#x, want 0x11", got)
	}
	// PRESCALE is ignored while awake and clamped to 3 while asleep.
	i2cWrite(t, dev, 0x00, 0x01) // wake, ALLCALL
	i2cWrite(t, dev, 0xfe, 0x05)
	if got := i2cRead(t, dev, 0xfe, 1)[0]; got != 0x1e {
		t.Fatalf("PRESCALE changed while awake: %#x", got)
	}
	i2cWrite(t, dev, 0x00, 0x11) // sleep
	i2cWrite(t, dev, 0xfe, 0x01)
	if got := i2cRead(t, dev, 0xfe, 1)[0]; got != 3 {
		t.Fatalf("PRESCALE = %d, want the minimum 3", got)
	}
	i2cWrite(t, dev, 0xfe, 0x1e)
	// Wake with AI enabled, then set channel 0 to 50% at ~200 Hz.
	i2cWrite(t, dev, 0x00, 0x21)
	i2cWrite(t, dev, 0x06, 0x00, 0x00, 0x00, 0x08) // ON=0, OFF=0x800
	c := d.channel(0)
	if math.Abs(c.duty()-0.5) > 1e-9 {
		t.Fatalf("duty = %v, want 0.5", c.duty())
	}
	// Full-on wins over ON/OFF.
	i2cWrite(t, dev, 0x07, 0x10)
	if c := d.channel(0); c.duty() != 1 {
		t.Fatalf("full-on duty = %v", c.duty())
	}
	i2cWrite(t, dev, 0x07, 0x00)
	i2cWrite(t, dev, 0x09, 0x10) // full off
	if c := d.channel(0); c.duty() != 0 {
		t.Fatalf("full-off duty = %v", c.duty())
	}
	// Sleeping with an active channel arms RESTART; writing 1 clears it.
	i2cWrite(t, dev, 0x09, 0x00)
	i2cWrite(t, dev, 0x06, 0x00, 0x00, 0x00, 0x08)
	i2cWrite(t, dev, 0x00, 0x11) // sleep
	if got := i2cRead(t, dev, 0x00, 1)[0]; got&0x80 == 0 {
		t.Fatalf("RESTART not armed after sleeping: %#x", got)
	}
	i2cWrite(t, dev, 0x00, 0x91) // clear RESTART
	if got := i2cRead(t, dev, 0x00, 1)[0]; got&0x80 != 0 {
		t.Fatalf("RESTART not cleared: %#x", got)
	}
}

// TestDS3231Preset covers BCD time, rebasing on a write, natural ticking,
// alarm flags and the INT assertion.
func TestDS3231Preset(t *testing.T) {
	dev, addr, err := NewI2CPreset("ds3231", 0, PresetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if addr != 0x68 {
		t.Fatalf("default address = %#x", addr)
	}
	d := dev.(*ds3231)
	var now uint64
	d.now = func() uint64 { return now }
	d.baseMicros = 0
	if got := i2cRead(t, dev, 0x00, 7); got[0] != 0 || got[1] != 0 || got[2] != 0 {
		t.Fatalf("reset time = % x", got)
	}
	if st := i2cRead(t, dev, 0x0F, 1)[0]; st&dsOSF == 0 {
		t.Fatalf("OSF not set at reset: %#x", st)
	}
	// 2025-03-14 15:09:26 Friday; the driver clears OSF then writes 7 bytes.
	i2cWrite(t, dev, 0x0F, 0x10) // clear OSF, keep EN32kHz
	i2cWrite(t, dev, 0x00, 0x26, 0x09, 0x15, 0x06, 0x14, 0x03, 0x25)
	got := i2cRead(t, dev, 0x00, 7)
	want := []byte{0x26, 0x09, 0x15, 0x06, 0x14, 0x03, 0x25}
	if string(got) != string(want) {
		t.Fatalf("time = % x, want % x", got, want)
	}
	// One minute and five seconds later.
	now = 65_000_000
	got = i2cRead(t, dev, 0x00, 7)
	if got[0] != 0x31 || got[1] != 0x10 || got[2] != 0x15 {
		t.Fatalf("ticked time = % x, want 15:10:31", got)
	}
	// Alarm 1 at second 31, minutes/hours/date masked, INTCN|A1IE on.
	i2cWrite(t, dev, 0x07, 0x31, 0x80, 0x80, 0x80)
	i2cWrite(t, dev, 0x0E, 0x1D)
	d.tick()
	if st := i2cRead(t, dev, 0x0F, 1)[0]; st&dsA1F == 0 {
		t.Fatalf("A1F not set: %#x", st)
	}
	if len(d.PresetState()) == 0 {
		t.Fatal("no preset state")
	}
	// Clearing A1F releases the flag.
	i2cWrite(t, dev, 0x0F, 0x10)
	if st := i2cRead(t, dev, 0x0F, 1)[0]; st&dsA1F != 0 {
		t.Fatalf("A1F not cleared: %#x", st)
	}
}

// TestDS3231AlarmPin: an enabled alarm match drives INT/SQW low (open drain)
// and clearing the flag releases it.
func TestDS3231AlarmPin(t *testing.T) {
	c := rp2350.New()
	c.Pins.ExtPullUp |= 1 << 21
	dev, _, err := NewI2CPreset("ds3231", 0, PresetOptions{Chip: c, Pins: map[string]int{"sqw": 21}})
	if err != nil {
		t.Fatal(err)
	}
	d := dev.(*ds3231)
	d.regs[0x0E] = dsINTCN | dsA1IE
	d.regs[0x0F] |= dsA1F
	d.updateINT()
	if level := c.Pins.Level(21); level {
		t.Fatal("INT/SQW not asserted low")
	}
	d.regs[0x0F] &^= dsA1F
	d.updateINT()
	if level := c.Pins.Level(21); !level {
		t.Fatal("INT/SQW not released after clearing A1F")
	}
}

// TestMCP23017Preset covers the paired register map, output latches, polarity
// and the interrupt-on-change path including the INT pin.
func TestMCP23017Preset(t *testing.T) {
	c := rp2350.New()
	c.Pins.ExtPullUp |= 1 << 21
	dev, addr, err := NewI2CPreset("mcp23017", 0, PresetOptions{
		Chip: c, Pins: map[string]int{"int": 21}, Inputs: 0x0201,
	})
	if err != nil {
		t.Fatal(err)
	}
	if addr != 0x20 {
		t.Fatalf("default address = %#x", addr)
	}
	if got := i2cRead(t, dev, 0x00, 1)[0]; got != 0xff {
		t.Fatalf("IODIRA reset = %#x", got)
	}
	// Two-byte GPIO read returns port A then port B (driver readRegisterAB).
	got := i2cRead(t, dev, 0x12, 2)
	if got[0] != 0x01 || got[1] != 0x02 {
		t.Fatalf("GPIO = % x, want 01 02", got)
	}
	// Port A bit 0 output high: IODIRA bit0=0, OLATA bit0=1.
	i2cWrite(t, dev, 0x00, 0xfe)
	i2cWrite(t, dev, 0x14, 0x01)
	if got := i2cRead(t, dev, 0x12, 1)[0]; got&1 != 1 {
		t.Fatalf("GPIOA output = %#x", got)
	}
	// IPOL inverts input bits.
	i2cWrite(t, dev, 0x02, 0x02)
	if got := i2cRead(t, dev, 0x12, 1)[0]; got&2 == 0 {
		t.Fatalf("IPOL did not invert bit 1: %#x", got)
	}
	i2cWrite(t, dev, 0x02, 0x00)

	// Interrupt on any change of GPA1 (input), INTCON=0.
	i2cWrite(t, dev, 0x04, 0x02) // GPINTENA bit1
	d := dev.(*mcp23017)
	d.ToggleInput(0, 1)
	if f := i2cRead(t, dev, 0x0e, 1)[0]; f&0x02 == 0 {
		t.Fatalf("INTFA = %#x, want bit 1", f)
	}
	if c.Pins.Level(21) {
		t.Fatal("INT not asserted low")
	}
	if cap := i2cRead(t, dev, 0x10, 1)[0]; cap&0x02 == 0 {
		t.Fatalf("INTCAPA = %#x", cap)
	}
	if !c.Pins.Level(21) {
		t.Fatal("INT not released after reading INTCAP")
	}
	if f := i2cRead(t, dev, 0x0e, 1)[0]; f != 0 {
		t.Fatalf("INTF not cleared: %#x", f)
	}

	// BANK=1 maps port B IODIR at 0x11 and IOCON at 0x15.
	i2cWrite(t, dev, 0x0a, 0x80)
	if got := i2cRead(t, dev, 0x10, 1)[0]; got != 0xff {
		t.Fatalf("BANK=1 IODIRB = %#x", got)
	}
}
