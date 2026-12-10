package devices

import (
	"image"
	"image/png"
	"os"

	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

// ST7701Pins is the RP2350 wiring of an ST7701S RGB panel as fitted on the
// Waveshare RP2350-LCD-4 / Touch-LCD-4 boards.
//
// The panel has no GRAM in RGB mode: the host streams pixels over a 16-bit
// parallel bus (Data0 is the first, B1, of sixteen consecutive data pins;
// the transferred word is the firmware's RGB565 value verbatim) while DE
// marks the active area and PCLK clocks one pixel per rising edge. The
// controller's register bank is written over a slow 9-bit GPIO link
// (CS/SCK/SDA, D/C in the ninth bit) that shares GP2/GP3 with the CAN
// controller's SPI0 once the panel is configured.
type ST7701Pins struct {
	CS, SCK, SDA, RST             int
	DE, VSYNC, HSYNC, PCLK, Data0 int
}

// ST7701RGB models the ST7701S panel at the pin level. It observes pin
// transitions only: a PCLK rising edge while DE is high captures the data
// word into the framebuffer, DE falling ends the line and VSYNC resets the
// scan origin. The init link is decoded far enough to track sleep/display
// state and the pixel format command.
type ST7701RGB struct {
	Chip *rp2350.Chip
	Pins ST7701Pins

	Width, Height int
	// Brightness scales the exported image, matching a PWM backlight.
	Brightness float32

	frame []uint16

	x, y int

	// Init-link state (9-bit units, MSB first).
	shift    uint16
	nbits    int
	cmd      byte
	params   []byte
	colmod   byte
	on       bool
	sleeping bool

	visualGen uint64
	de        bool
	dataMask  uint64
	draws     uint64 // completed scans (DE falling past the last line)
	pixels    uint64

	// Cached RGBA conversion backing Framebuffer: only dirty rows are
	// reconverted, and Framebuffer copies the cache out (callers retain
	// the returned image; the UI image cache also keyes on fresh backing).
	img           *image.RGBA
	imgBrightness float32
	dirtyMinY     int
	dirtyMaxY     int // -1 when no row is dirty

	// Cached RGB565 tables for the last effective brightness.
	tabBrightness float32
	tabValid      bool
	rTab          [32]uint8
	gTab          [64]uint8
	bTab          [32]uint8
}

// NewST7701RGB creates a panel model for the given wiring and visible size.
func NewST7701RGB(chip *rp2350.Chip, pins ST7701Pins, width, height int) *ST7701RGB {
	if width <= 0 || height <= 0 {
		width, height = 480, 480
	}
	d := &ST7701RGB{
		Chip: chip, Pins: pins,
		Width: width, Height: height, Brightness: 1,
		frame:     make([]uint16, width*height),
		sleeping:  true,
		dirtyMinY: 0, dirtyMaxY: height - 1,
	}
	d.dataMask = uint64(0xFFFF) << uint(pins.Data0)
	d.de = chip.Pins.Level(pins.DE)
	mask := uint64(1<<uint(pins.CS) | 1<<uint(pins.SCK) | 1<<uint(pins.SDA) |
		1<<uint(pins.RST) | 1<<uint(pins.DE) | 1<<uint(pins.VSYNC) | 1<<uint(pins.PCLK))
	chip.Pins.AddMaskChangeListener(mask, d.onPin)
	return d
}

// resetCmd restores the power-on controller state (sleeping, display off)
// and clears the frame, as a hardware reset pulse does.
func (d *ST7701RGB) resetCmd() {
	d.shift, d.nbits = 0, 0
	d.cmd, d.params = 0, d.params[:0]
	d.colmod = 0
	d.on, d.sleeping = false, true
	d.x, d.y = 0, 0
	clear(d.frame)
	d.dirtyMinY, d.dirtyMaxY = 0, d.Height-1
	d.visualGen++
}

func (d *ST7701RGB) onPin(pin int, level bool) {
	switch pin {
	case d.Pins.PCLK:
		if level {
			d.capturePixel()
		}
	case d.Pins.DE:
		d.de = level
		if !level {
			d.x = 0
			d.y++
			if d.y >= d.Height {
				d.y = 0
				d.draws++
				// Frame completion is the generation boundary: the
				// machine-level image cache reconverts at most once
				// per completed scan instead of on every pixel.
				d.visualGen++
			}
		}
	case d.Pins.VSYNC:
		if level {
			d.x, d.y = 0, 0
		}
	case d.Pins.RST:
		if !level {
			d.resetCmd()
		}
	case d.Pins.SCK:
		if level && !d.Chip.Pins.Level(d.Pins.CS) {
			d.shift = d.shift << 1
			if d.Chip.Pins.Level(d.Pins.SDA) {
				d.shift |= 1
			}
			d.nbits++
			if d.nbits == 9 {
				d.unit(byte(d.shift>>8), byte(d.shift))
				d.shift, d.nbits = 0, 0
			}
		}
	case d.Pins.CS:
		if level {
			d.shift, d.nbits = 0, 0
		}
	}
}

// capturePixel stores one RGB565 word at the scan position when DE is high.
func (d *ST7701RGB) capturePixel() {
	if !d.de {
		return
	}
	var px uint16
	if v, ok := d.Chip.Pins.DataWordFast(d.Pins.Data0); ok {
		px = v
	} else {
		px = uint16((d.Chip.Pins.Levels() >> uint(d.Pins.Data0)) & 0xFFFF)
	}
	if d.x >= 0 && d.x < d.Width && d.y >= 0 && d.y < d.Height {
		d.frame[d.y*d.Width+d.x] = px
		d.pixels++
		if d.y < d.dirtyMinY {
			d.dirtyMinY = d.y
		}
		if d.y > d.dirtyMaxY {
			d.dirtyMaxY = d.y
		}
	}
	d.x++
}

// unit handles one decoded 9-bit init word: dc=1 is a parameter byte for
// the current command, dc=0 starts a new command.
func (d *ST7701RGB) unit(dc, b byte) {
	if dc == 0 {
		d.cmd = b
		d.params = d.params[:0]
		switch b {
		case 0x01: // SWRESET
			d.resetCmd()
			d.cmd = b
		case 0x10: // SLPIN
			d.sleeping = true
			d.visualGen++
		case 0x11: // SLPOUT
			d.sleeping = false
			d.visualGen++
		case 0x28: // DISPOFF
			d.on = false
			d.visualGen++
		case 0x29: // DISPON
			d.on = true
			d.visualGen++
		}
		return
	}
	d.params = append(d.params, b)
	if d.cmd == 0x3A && d.colmod != b { // COLMOD pixel format
		d.colmod = b
		d.visualGen++
	}
}

// ColMod returns the last COLMOD (0x3A) parameter, 0 when never written.
func (d *ST7701RGB) ColMod() byte { return d.colmod }

// On reports whether the display is enabled.
func (d *ST7701RGB) On() bool { return d.on }

// Sleeping reports whether SLPIN is holding the panel in sleep mode.
func (d *ST7701RGB) Sleeping() bool { return d.sleeping }

// VisualGeneration implements Display.
func (d *ST7701RGB) VisualGeneration() uint64 { return d.visualGen }

// Draws implements Display: completed full scans.
func (d *ST7701RGB) Draws() uint64 { return d.draws }

// PixelCount implements Display.
func (d *ST7701RGB) PixelCount() uint64 { return d.pixels }

// SetBrightness implements Display.
func (d *ST7701RGB) SetBrightness(b float32) { d.Brightness = b }

func (d *ST7701RGB) brightness() float32 {
	b := d.Brightness
	if !d.on || d.sleeping {
		b = 0
	}
	if b < 0 {
		b = 0
	}
	if b > 1 {
		b = 1
	}
	return b
}

// tables returns the cached RGB565 expansion for the current effective
// brightness, recomputing only when that brightness changes.
func (d *ST7701RGB) tables() {
	b := d.brightness()
	if d.tabValid && d.tabBrightness == b {
		return
	}
	d.tabValid, d.tabBrightness = true, b
	for i := range d.rTab {
		d.rTab[i] = uint8(float32(uint8(i)<<3) * b)
	}
	for i := range d.gTab {
		d.gTab[i] = uint8(float32(uint8(i)<<2) * b)
	}
	for i := range d.bTab {
		d.bTab[i] = uint8(float32(uint8(i)<<3) * b)
	}
}

// PixelAt implements Display.
func (d *ST7701RGB) PixelAt(x, y int) (r, g, b uint8, ok bool) {
	if x < 0 || y < 0 || x >= d.Width || y >= d.Height {
		return 0, 0, 0, false
	}
	d.tables()
	px := d.frame[y*d.Width+x]
	return d.rTab[(px>>11)&0x1f], d.gTab[(px>>5)&0x3f], d.bTab[px&0x1f], true
}

// Framebuffer implements Display. Sleep blanks the output without
// discarding the captured scan. The conversion is cached in the device and
// only dirty rows are reconverted; each call returns an independent copy
// (callers retain it, and the UI image cache keys on fresh backing).
func (d *ST7701RGB) Framebuffer() *image.RGBA {
	b := d.brightness()
	if d.img == nil {
		d.img = image.NewRGBA(image.Rect(0, 0, d.Width, d.Height))
		d.dirtyMinY, d.dirtyMaxY = 0, d.Height-1
		d.imgBrightness = -1 // force the brightness compare below to miss
	}
	if b != d.imgBrightness {
		d.dirtyMinY, d.dirtyMaxY = 0, d.Height-1
	}
	d.tables()
	if d.dirtyMaxY >= d.dirtyMinY {
		pix := d.img.Pix
		for y := d.dirtyMinY; y <= d.dirtyMaxY; y++ {
			base := y * d.Width
			o := base * 4
			for _, px := range d.frame[base : base+d.Width] {
				pix[o] = d.rTab[(px>>11)&0x1f]
				pix[o+1] = d.gTab[(px>>5)&0x3f]
				pix[o+2] = d.bTab[px&0x1f]
				pix[o+3] = 255
				o += 4
			}
		}
		d.dirtyMinY, d.dirtyMaxY = d.Height, -1
	}
	d.imgBrightness = b
	out := image.NewRGBA(d.img.Rect)
	copy(out.Pix, d.img.Pix)
	return out
}

// WritePNG implements Display.
func (d *ST7701RGB) WritePNG(path string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(f, d.Framebuffer()); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
