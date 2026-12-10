package devices

import (
	"testing"

	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

func st7701Pin(c *rp2350.Chip, pin int, level bool) {
	c.Pins.SetExternal(pin, level)
}

// st7701Unit bit-bangs one 9-bit init word (D/C in the ninth bit).
func st7701Unit(c *rp2350.Chip, pins ST7701Pins, dc bool, b byte) {
	v := uint16(b)
	if dc {
		v |= 0x100
	}
	st7701Pin(c, pins.CS, false)
	for i := 8; i >= 0; i-- {
		st7701Pin(c, pins.SDA, v>>uint(i)&1 != 0)
		st7701Pin(c, pins.SCK, true)
		st7701Pin(c, pins.SCK, false)
	}
	st7701Pin(c, pins.CS, true)
}

// TestST7701RGBFrame drives a full scan through the pin listener and
// checks pixel capture, the init-link command decode, frame counting and
// sleep blanking.
func TestST7701RGBFrame(t *testing.T) {
	c := rp2350.New()
	pins := ST7701Pins{CS: 18, SCK: 2, SDA: 3, RST: 19, DE: 20, VSYNC: 21, HSYNC: 22, PCLK: 23, Data0: 24}
	d := NewST7701RGB(c, pins, 3, 2)

	// Reset pulse, then SLPOUT, COLMOD=0x60, DISPON over the init link.
	st7701Pin(c, pins.RST, true)
	st7701Pin(c, pins.RST, false)
	st7701Pin(c, pins.RST, true)
	st7701Unit(c, pins, false, 0x11)
	st7701Unit(c, pins, false, 0x3A)
	st7701Unit(c, pins, true, 0x60)
	st7701Unit(c, pins, false, 0x29)

	if !d.On() || d.Sleeping() {
		t.Fatalf("after DISPON: on=%v sleeping=%v, want on and awake", d.On(), d.Sleeping())
	}
	if d.ColMod() != 0x60 {
		t.Fatalf("colmod = %#x, want 0x60", d.ColMod())
	}

	px := func(x, y int, v uint16) {
		st7701Pin(c, pins.DE, true)
		for i := range 16 {
			st7701Pin(c, pins.Data0+i, v>>uint(i)&1 != 0)
		}
		st7701Pin(c, pins.PCLK, true)
		st7701Pin(c, pins.PCLK, false)
		_ = x
		_ = y
	}
	st7701Pin(c, pins.VSYNC, true)
	st7701Pin(c, pins.VSYNC, false)
	// Line 0: red, green, blue. Line 1: white, black, magenta.
	for _, v := range []uint16{0xF800, 0x07E0, 0x001F} {
		px(0, 0, v)
	}
	st7701Pin(c, pins.DE, false)
	for _, v := range []uint16{0xFFFF, 0x0000, 0xF81F} {
		px(0, 1, v)
	}
	st7701Pin(c, pins.DE, false)

	if d.Draws() != 1 {
		t.Fatalf("draws = %d, want 1 completed scan", d.Draws())
	}
	if d.PixelCount() != 6 {
		t.Fatalf("pixels = %d, want 6", d.PixelCount())
	}
	r, g, b, ok := d.PixelAt(0, 0)
	if !ok || r != 0xF8 || g != 0 || b != 0 {
		t.Fatalf("pixel(0,0) = %d,%d,%d,%v, want 248,0,0,true", r, g, b, ok)
	}
	r, g, b, _ = d.PixelAt(2, 1)
	if r != 0xF8 || g != 0 || b != 0xF8 {
		t.Fatalf("pixel(2,1) = %d,%d,%d, want 248,0,248 (magenta)", r, g, b)
	}
	if _, _, _, ok := d.PixelAt(3, 0); ok {
		t.Fatal("pixel(3,0) reported in range")
	}

	// A PCLK edge with DE low captures nothing.
	before := d.PixelCount()
	st7701Pin(c, pins.PCLK, true)
	st7701Pin(c, pins.PCLK, false)
	if d.PixelCount() != before {
		t.Fatal("pixel captured while DE was low")
	}

	// SLPIN blanks the exported image without discarding the frame.
	st7701Unit(c, pins, false, 0x10)
	if !d.Sleeping() {
		t.Fatal("panel not sleeping after SLPIN")
	}
	r, g, b, _ = d.PixelAt(0, 0)
	if r|g|b != 0 {
		t.Fatalf("sleeping pixel = %d,%d,%d, want black", r, g, b)
	}
}

// TestST7701VisualGeneration checks the generation contract the machine
// image cache relies on: pixels alone do not move the generation, a
// completed scan does, and Framebuffer still converts the rows written
// since the previous call.
func TestST7701VisualGeneration(t *testing.T) {
	c := rp2350.New()
	pins := ST7701Pins{CS: 18, SCK: 2, SDA: 3, RST: 19, DE: 20, VSYNC: 21, HSYNC: 22, PCLK: 23, Data0: 24}
	d := NewST7701RGB(c, pins, 3, 2)
	st7701Unit(c, pins, false, 0x11)
	st7701Unit(c, pins, false, 0x29)

	px := func(v uint16) {
		st7701Pin(c, pins.DE, true)
		for i := range 16 {
			st7701Pin(c, pins.Data0+i, v>>uint(i)&1 != 0)
		}
		st7701Pin(c, pins.PCLK, true)
		st7701Pin(c, pins.PCLK, false)
	}
	st7701Pin(c, pins.VSYNC, true)
	st7701Pin(c, pins.VSYNC, false)
	gen := d.VisualGeneration()
	for range 3 {
		px(0xF800)
	}
	st7701Pin(c, pins.DE, false)
	if got := d.VisualGeneration(); got != gen {
		t.Fatalf("generation moved mid-frame: %d -> %d", gen, got)
	}
	for range 3 {
		px(0x07E0)
	}
	st7701Pin(c, pins.DE, false) // second line fall completes the scan
	if got := d.VisualGeneration(); got != gen+1 {
		t.Fatalf("generation after completed scan = %d, want %d", got, gen+1)
	}

	img := d.Framebuffer()
	if got := img.RGBAAt(0, 0); got.R != 248 || got.G != 0 || got.B != 0 {
		t.Fatalf("framebuffer red pixel = %v", got)
	}
	if got := img.RGBAAt(0, 1); got.G != 252 {
		t.Fatalf("framebuffer green pixel = %v", got)
	}

	// Rewrite only the first row, then reconvert: the dirty row must
	// update and the untouched row must be retained.
	st7701Pin(c, pins.VSYNC, true)
	st7701Pin(c, pins.VSYNC, false)
	px(0x001F)
	st7701Pin(c, pins.DE, false)
	img = d.Framebuffer()
	if got := img.RGBAAt(0, 0); got.B != 248 || got.R != 0 {
		t.Fatalf("rewritten pixel = %v, want blue", got)
	}
	if got := img.RGBAAt(0, 1); got.G != 252 {
		t.Fatalf("retained pixel = %v, want green", got)
	}
}

func gt911Read16(dev interface {
	Write(byte)
	Read() byte
	BeginTransaction()
	EndTransaction()
}, reg uint16, n int) []byte {
	dev.BeginTransaction()
	dev.Write(byte(reg >> 8))
	dev.Write(byte(reg))
	dev.BeginTransaction()
	out := make([]byte, n)
	for i := range out {
		out[i] = dev.Read()
	}
	dev.EndTransaction()
	return out
}

func gt911Write16(dev interface {
	Write(byte)
	BeginTransaction()
	EndTransaction()
}, reg uint16, vals ...byte) {
	dev.BeginTransaction()
	dev.Write(byte(reg >> 8))
	dev.Write(byte(reg))
	for _, v := range vals {
		dev.Write(v)
	}
	dev.EndTransaction()
}

// TestGT911Report covers the product ID, the buffered point report, INT
// assertion/release through the status register, and release reporting.
func TestGT911Report(t *testing.T) {
	c := rp2350.New()
	d := NewGT911(c, 0x5D, 16, 17, 480, 480)

	id := gt911Read16(d, gt911ProductID, 4)
	if string(id[:3]) != "911" {
		t.Fatalf("product id = %q, want 911...", id)
	}
	if c.Pins.Level(17) != true {
		t.Fatal("INT should idle high")
	}

	d.SetTouch(300, 400, true)
	if c.Pins.Level(17) {
		t.Fatal("INT not asserted low on touch")
	}
	if st := gt911Read16(d, gt911Status, 1)[0]; st != 0x81 {
		t.Fatalf("status = %#x, want 0x81 (ready, 1 point)", st)
	}
	pt := gt911Read16(d, gt911PointBase, 8)
	x := int(pt[1]) | int(pt[2])<<8
	y := int(pt[3]) | int(pt[4])<<8
	if x != 300 || y != 400 {
		t.Fatalf("point = %d,%d, want 300,400 (raw % x)", x, y, pt)
	}

	// The host consumes the report by writing 0 to the status register.
	gt911Write16(d, gt911Status, 0x00)
	if !c.Pins.Level(17) {
		t.Fatal("INT stayed low after the report was consumed")
	}
	if st := gt911Read16(d, gt911Status, 1)[0]; st != 0 {
		t.Fatalf("status after consume = %#x, want 0", st)
	}

	// Release buffers a zero-count report.
	d.SetTouch(300, 400, false)
	if c.Pins.Level(17) {
		t.Fatal("INT not asserted on release")
	}
	if st := gt911Read16(d, gt911Status, 1)[0]; st != 0x80 {
		t.Fatalf("release status = %#x, want 0x80", st)
	}
	if _, _, pressed := d.Last(); pressed {
		t.Fatal("Last reports pressed after release")
	}
}

// TestGT911ResetReplay checks that a touch injected during reset is
// replayed when the reset line is released.
func TestGT911ResetReplay(t *testing.T) {
	c := rp2350.New()
	d := NewGT911(c, 0x5D, 16, 17, 480, 480)
	c.Pins.OE |= 1 << 16
	c.Pins.Out &^= 1 << 16 // hold reset low
	d.SetTouch(10, 20, true)
	if !c.Pins.Level(17) {
		t.Fatal("touch accepted while held in reset")
	}
	c.Pins.Out |= 1 << 16
	d.Tick()
	if c.Pins.Level(17) {
		t.Fatal("queued touch not replayed after reset release")
	}
	if x, y, pressed := d.Last(); !pressed || x != 10 || y != 20 {
		t.Fatalf("Last = %d,%d,%v, want 10,20,true", x, y, pressed)
	}
}
