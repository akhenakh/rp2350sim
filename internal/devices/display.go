package devices

import "image"

// Display is the framebuffer surface every board LCD model exposes to the
// machine snapshot, the automation pixel/draw gates and PNG export. The
// ST7789 (SPI + GRAM) and the ST7701 RGB panel (parallel PIO stream, no
// GRAM) differ entirely below this line.
type Display interface {
	// Framebuffer renders the visible panel as RGBA at the configured size.
	Framebuffer() *image.RGBA
	// PixelAt returns one pixel of the visible framebuffer as written by
	// the firmware (backlight brightness applied), or ok=false outside.
	PixelAt(x, y int) (r, g, b uint8, ok bool)
	// VisualGeneration changes whenever the exported image can change.
	VisualGeneration() uint64
	// Draws reports completed frames: RAMWR flushes for the ST7789, full
	// scans for the RGB panel.
	Draws() uint64
	// PixelCount reports how many pixels were stored since creation.
	PixelCount() uint64
	// SetBrightness scales the exported image (the backlight PWM duty).
	SetBrightness(float32)
	// On reports whether the panel is out of sleep with the display on.
	On() bool
	// WritePNG saves the current framebuffer.
	WritePNG(path string) error
}

// TouchController is the surface every capacitive touch model exposes to the
// machine snapshot and to scripted input: one injected point, an optional
// gesture byte, and the I2C target protocol.
type TouchController interface {
	SetTouch(x, y int, pressed bool)
	SetGesture(g byte)
	Last() (x, y int, pressed bool)
	Gesture() byte
	Tick()
	BeginTransaction()
	Write(b byte)
	Read() byte
	EndTransaction()
}
