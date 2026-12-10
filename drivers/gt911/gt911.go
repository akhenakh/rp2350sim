// Package gt911 provides a driver for the Goodix GT911 capacitive touch
// controller (5-point, I2C) as fitted on the Waveshare RP2350-Touch-LCD-4.
// tinygo.org/x/drivers has no GT911 driver; this one covers the product-ID
// check and the buffered point report the panel's firmware uses.
package gt911

import (
	"errors"
	"time"

	"tinygo.org/x/drivers"
)

// I2C addresses. The chip selects between them with the INT level during
// its reset pulse: INT low selects 0x5D, INT high selects 0x14.
const (
	AddressAlt  = 0x14
	Address     = 0x5D
	MaxPoints   = 5
	regProduct  = 0x8140
	regStatus   = 0x814E
	regPoint    = 0x814F
	statusReady = 0x80
	statusCount = 0x0F
)

var ErrNotFound = errors.New("gt911: product ID not found")

// Pin is the subset of machine.Pin the reset pulse needs.
type Pin interface {
	High()
	Low()
}

// Config selects the bus address and the optional reset pin.
type Config struct {
	Address uint16 // 0 selects Address (0x5D)
	RST     Pin    // may be nil
}

// Point is one tracked touch.
type Point struct {
	ID   uint8
	X    uint16
	Y    uint16
	Size uint16
}

// Device wraps a GT911 controller on an I2C bus.
type Device struct {
	bus     drivers.I2C
	Address uint16
}

// New creates a device on bus at the default 0x5D address.
func New(bus drivers.I2C) Device {
	return Device{bus: bus, Address: Address}
}

func (d *Device) readReg(reg uint16, buf []byte) error {
	return d.bus.Tx(d.Address, []byte{byte(reg >> 8), byte(reg)}, buf)
}

func (d *Device) writeReg(reg uint16, v byte) error {
	return d.bus.Tx(d.Address, []byte{byte(reg >> 8), byte(reg), v}, nil)
}

// Configure pulses reset when a reset pin is given, then verifies the
// product ID register reads back "911".
func (d *Device) Configure(cfg Config) error {
	if cfg.Address != 0 {
		d.Address = cfg.Address
	}
	if cfg.RST != nil {
		cfg.RST.High()
		time.Sleep(50 * time.Millisecond)
		cfg.RST.Low()
		time.Sleep(50 * time.Millisecond)
		cfg.RST.High()
		time.Sleep(250 * time.Millisecond)
	}
	var id [4]byte
	if err := d.readReg(regProduct, id[:]); err != nil {
		return err
	}
	if id[0] != '9' || id[1] != '1' || id[2] != '1' {
		return ErrNotFound
	}
	return nil
}

// ReadTouch reads one buffered report: up to MaxPoints points when the
// status register's ready bit is set, and clears the buffer either way so
// the chip releases INT. It returns nil points when no report is buffered.
func (d *Device) ReadTouch() ([]Point, error) {
	var status [1]byte
	if err := d.readReg(regStatus, status[:]); err != nil {
		return nil, err
	}
	var points []Point
	if status[0]&statusReady != 0 {
		n := int(status[0] & statusCount)
		if n > MaxPoints {
			n = MaxPoints
		}
		var buf [MaxPoints * 8]byte
		if err := d.readReg(regPoint, buf[:n*8]); err != nil {
			return nil, err
		}
		for i := range n {
			b := buf[i*8:]
			points = append(points, Point{
				ID:   b[0],
				X:    uint16(b[1]) | uint16(b[2])<<8,
				Y:    uint16(b[3]) | uint16(b[4])<<8,
				Size: uint16(b[5]) | uint16(b[6])<<8,
			})
		}
	}
	if err := d.writeReg(regStatus, 0x00); err != nil {
		return nil, err
	}
	return points, nil
}
