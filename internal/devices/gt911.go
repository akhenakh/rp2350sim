package devices

import "github.com/akhenakh/rp2350sim/internal/rp2350"

// GT911 register map. Addressing is 16-bit, big-endian on the wire. The
// touch report lives at 0x814E: bit 7 marks a buffered report, bits 3:0 the
// point count, and each point is 8 bytes starting at 0x814F (track id,
// X, Y and size little-endian, reserved). Writing 0 to the
// status register consumes the report.
const (
	gt911Config    = 0x8047
	gt911ProductID = 0x8140
	gt911Status    = 0x814E
	gt911PointBase = 0x814F
	gt911MaxPoints = 5
)

// GT911 models the Goodix capacitive touch controller on the
// RP2350-Touch-LCD-4. One injected point is reported (the automation host
// expresses single taps and swipes); the register layout supports the
// standard status/point poll the Pico SDK drivers use. INT is active low
// and pulses when a report is buffered; the host clears it by writing 0 to
// the status register.
type GT911 struct {
	Chip *rp2350.Chip

	Addr        uint8
	INT, RST    int
	Width       int
	Height      int
	TouchRotate int // panel rotation applied by the host driver

	regs map[uint16]byte

	readPtr   uint16
	addrBytes int  // address bytes consumed in this write transaction
	writeBase bool // next bytes are the register address
	resetting bool

	x, y    int
	pressed bool
	pending bool // an unread report is buffered

	// Input injected while reset is asserted is replayed on release.
	wantValid   bool
	wantX       int
	wantY       int
	wantPressed bool
}

// NewGT911 creates a touch controller at addr (0x5D or 0x14) wired to the
// given reset and interrupt pins. Use -1 for pins that are not connected.
func NewGT911(chip *rp2350.Chip, addr uint8, rst, intPin, width, height int) *GT911 {
	if width <= 0 {
		width = 480
	}
	if height <= 0 {
		height = 480
	}
	d := &GT911{
		Chip: chip, Addr: addr, RST: rst, INT: intPin,
		Width: width, Height: height,
		regs: make(map[uint16]byte),
	}
	d.reset()
	return d
}

func (d *GT911) reset() {
	clear(d.regs)
	// Product ID reads back as "911\0" (the Waveshare BSP searches the
	// four-byte read for the substring "911").
	d.regs[gt911ProductID+0] = '9'
	d.regs[gt911ProductID+1] = '1'
	d.regs[gt911ProductID+2] = '1'
	d.regs[gt911ProductID+3] = 0
	d.readPtr = 0
	d.addrBytes = 0
	d.writeBase = true
	d.x, d.y = 0, 0
	d.pressed = false
	d.pending = false
	d.driveINT(false)
}

func (d *GT911) inReset() bool { return resetAsserted(d.Chip, d.RST) }

// syncReset applies reset-line transitions even with no I2C traffic; a
// finger held through reset is re-reported on the release edge.
func (d *GT911) syncReset() bool {
	if d.inReset() {
		if !d.resetting {
			d.resetting = true
			if d.pressed {
				d.wantValid = true
				d.wantX, d.wantY, d.wantPressed = d.x, d.y, true
			}
			d.reset()
		}
		d.driveINT(false)
		return true
	}
	if d.resetting {
		d.resetting = false
		d.applyPending()
	}
	return false
}

func (d *GT911) applyPending() {
	if d.wantValid {
		d.wantValid = false
		d.setPoint(d.wantX, d.wantY, d.wantPressed)
	}
}

// SetTouch injects a touch point in panel coordinates. A press, a move or a
// release buffers a report and asserts INT until the host consumes it by
// clearing the status register.
func (d *GT911) SetTouch(x, y int, pressed bool) {
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	if x >= d.Width {
		x = d.Width - 1
	}
	if y >= d.Height {
		y = d.Height - 1
	}
	if d.syncReset() {
		d.wantValid = true
		d.wantX, d.wantY, d.wantPressed = x, y, pressed
		return
	}
	d.setPoint(x, y, pressed)
}

func (d *GT911) setPoint(x, y int, pressed bool) {
	changed := pressed != d.pressed || (pressed && (x != d.x || y != d.y))
	d.x, d.y, d.pressed = x, y, pressed
	if !changed && d.pending {
		// Keep the buffered report current without re-asserting INT.
		d.writePoint()
		return
	}
	if !changed && !pressed {
		return
	}
	d.writePoint()
	d.pending = true
	d.regs[gt911Status] = 0x80
	if pressed {
		d.regs[gt911Status] |= 1
	}
	d.driveINT(true)
}

// writePoint refreshes the point registers and the count bits of the
// buffered status, without touching INT or the ready bit ownership.
func (d *GT911) writePoint() {
	if d.pressed {
		d.regs[gt911PointBase+0] = 0 // track id
		d.regs[gt911PointBase+1] = byte(d.x)
		d.regs[gt911PointBase+2] = byte(d.x >> 8)
		d.regs[gt911PointBase+3] = byte(d.y)
		d.regs[gt911PointBase+4] = byte(d.y >> 8)
		d.regs[gt911PointBase+5] = 0x20 // size, arbitrary units
		d.regs[gt911PointBase+6] = 0
		d.regs[gt911PointBase+7] = 0 // reserved
		return
	}
	for i := uint16(0); i < gt911MaxPoints*8; i++ {
		d.regs[gt911PointBase+i] = 0
	}
}

// SetGesture is a no-op: the GT911 report carries no gesture register in
// this usage, unlike the CST816D gesture byte.
func (d *GT911) SetGesture(g byte) {}

// Last returns the current injected point and whether a finger is down.
func (d *GT911) Last() (x, y int, pressed bool) { return d.x, d.y, d.pressed }

// Gesture always reports 0 for this controller.
func (d *GT911) Gesture() byte { return 0 }

// driveINT drives the active-low interrupt through SetExternal so the
// falling edge reaches the firmware's GPIO IRQ, not just level reads.
func (d *GT911) driveINT(assert bool) {
	if d.INT < 0 {
		return
	}
	d.Chip.Pins.SetExternal(d.INT, !assert)
}

// BeginTransaction starts a new I2C transfer; the next two write bytes are
// the register address.
func (d *GT911) BeginTransaction() {
	d.syncReset()
	d.addrBytes = 0
	d.writeBase = true
}

// EndTransaction completes the transfer.
func (d *GT911) EndTransaction() {
	d.writeBase = true
	d.addrBytes = 0
}

// Write consumes the two address bytes, then stores data bytes with an
// auto-incrementing pointer. Writing 0 to the status register consumes the
// buffered report and releases INT.
func (d *GT911) Write(b byte) {
	if d.syncReset() {
		return
	}
	if d.writeBase {
		if d.addrBytes == 0 {
			d.readPtr = uint16(b) << 8
			d.addrBytes++
			return
		}
		d.readPtr |= uint16(b)
		d.addrBytes = 0
		d.writeBase = false
		return
	}
	d.regs[d.readPtr] = b
	if d.readPtr == gt911Status && b&0x80 == 0 {
		d.regs[gt911Status] = 0
		d.pending = false
		d.driveINT(false)
	}
	d.readPtr++
}

// Read returns the pointed register and advances the pointer.
func (d *GT911) Read() byte {
	if d.syncReset() {
		return 0
	}
	v := d.regs[d.readPtr]
	d.readPtr++
	return v
}

// Tick applies reset-line transitions every cycle.
func (d *GT911) Tick() {
	if d.syncReset() {
		d.driveINT(false)
		return
	}
	if d.wantValid {
		d.applyPending()
	}
}
