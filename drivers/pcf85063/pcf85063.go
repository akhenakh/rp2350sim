// Package pcf85063 provides a driver for the NXP PCF85063 RTC/calendar as
// fitted on the Waveshare RP2350-Touch-LCD-4. tinygo.org/x/drivers has the
// related PCF8523/PCF8563 parts, whose register maps differ from the
// PCF85063 by the control/offset/RAM byte prefix, so they cannot drive it.
package pcf85063

import (
	"time"

	"tinygo.org/x/drivers"
)

// Registers.
const (
	RegControl1 = 0x00
	RegControl2 = 0x01
	RegOffset   = 0x02
	RegRAM      = 0x03
	RegSeconds  = 0x04
	RegMinutes  = 0x05
	RegHours    = 0x06
	RegDays     = 0x07
	RegWeekdays = 0x08
	RegMonths   = 0x09
	RegYears    = 0x0A

	Address = 0x51

	oscStopped = 0x80 // Seconds register bit 7
)

// Device wraps a PCF85063 on an I2C bus.
type Device struct {
	bus     drivers.I2C
	Address uint16
}

// New creates a device on bus at the fixed 0x51 address.
func New(bus drivers.I2C) Device {
	return Device{bus: bus, Address: Address}
}

// Configure reads Control_1. It returns an error only when the bus fails:
// a fresh chip reports the oscillator-stop flag in its seconds register,
// which SetTime clears.
func (d *Device) Configure() error {
	var buf [1]byte
	return d.bus.Tx(d.Address, []byte{RegControl1}, buf[:])
}

// OscillatorStopped reports the seconds register's OS flag: the clock has
// not been set since power-up (or its supply was interrupted).
func (d *Device) OscillatorStopped() (bool, error) {
	var buf [1]byte
	if err := d.bus.Tx(d.Address, []byte{RegSeconds}, buf[:]); err != nil {
		return false, err
	}
	return buf[0]&oscStopped != 0, nil
}

// ReadTime returns the RTC time in UTC. Weekday numbering follows the chip
// (Sunday = 0) and is reported in the returned time's Weekday.
func (d *Device) ReadTime() (time.Time, error) {
	var buf [7]byte
	if err := d.bus.Tx(d.Address, []byte{RegSeconds}, buf[:]); err != nil {
		return time.Time{}, err
	}
	month := time.Month(fromBCD(buf[5] & 0x1F))
	return time.Date(2000+fromBCD(buf[6]), month, fromBCD(buf[3]&0x3F),
		fromBCD(buf[2]&0x3F), fromBCD(buf[1]&0x7F), fromBCD(buf[0]&0x7F),
		0, time.UTC), nil
}

// SetTime writes the full BCD time block starting at the seconds register.
// The weekday register takes t's weekday (Sunday = 0) and the seconds
// write clears the oscillator-stop flag.
func (d *Device) SetTime(t time.Time) error {
	buf := [8]byte{
		RegSeconds,
		toBCD(t.Second()),
		toBCD(t.Minute()),
		toBCD(t.Hour()),
		toBCD(t.Day()),
		toBCD(int(t.Weekday())),
		toBCD(int(t.Month())),
		toBCD(t.Year() % 100),
	}
	return d.bus.Tx(d.Address, buf[:], nil)
}

func toBCD(v int) byte { return byte(v/10)<<4 | byte(v%10) }

func fromBCD(v byte) int { return int(v>>4)*10 + int(v&0x0F) }
