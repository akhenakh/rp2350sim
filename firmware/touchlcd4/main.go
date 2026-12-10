// Drive the Waveshare RP2350-Touch-LCD-4's on-board devices that have
// TinyGo drivers: GT911 touch, QMI8658C IMU and PCF85063 RTC on I2C1, and
// the XL2515 CAN controller (an MCP2515 register clone) on SPI0. The
// ST7701 RGB panel has no TinyGo driver yet (its pixel stream is a
// multi-state-machine PIO program), so this demo reports over UART0,
// which the board routes to GP46/GP45.
package main

import (
	"machine"
	"time"

	"github.com/akhenakh/rp2350sim/drivers/gt911"
	"github.com/akhenakh/rp2350sim/drivers/pcf85063"
	"tinygo.org/x/drivers/mcp2515"
	imu "tinygo.org/x/drivers/qmi8658c"
)

const (
	touchRST = machine.GP16
	touchINT = machine.GP17
	canCS    = machine.GP5
)

var uart = machine.UART0

func logf(s string) {
	uart.Write([]byte(s))
	uart.Write([]byte("\r\n"))
}

func main() {
	uart.Configure(machine.UARTConfig{BaudRate: 115200, TX: machine.Pin(machine.GPIO46), RX: machine.Pin(machine.GPIO45)})
	logf("touchlcd4 boot")

	i2c := machine.I2C1
	if err := i2c.Configure(machine.I2CConfig{Frequency: 400_000, SDA: machine.GP6, SCL: machine.GP7}); err != nil {
		logf("touchlcd4 i2c fail")
		return
	}

	touchRST.Configure(machine.PinConfig{Mode: machine.PinOutput})
	touchINT.Configure(machine.PinConfig{Mode: machine.PinInputPullup})
	touch := gt911.New(i2c)
	if err := touch.Configure(gt911.Config{RST: touchRST}); err != nil {
		logf("touchlcd4 gt911 fail")
		return
	}
	logf("touchlcd4 gt911 ok")

	acc := imu.New(i2c)
	if !acc.Connected() {
		logf("touchlcd4 imu fail")
		return
	}
	acc.Configure(imu.DefaultConfig())
	logf("touchlcd4 imu ok")

	rtc := pcf85063.New(i2c)
	if stopped, err := rtc.OscillatorStopped(); err == nil && stopped {
		_ = rtc.SetTime(time.Date(2024, 11, 22, 10, 15, 30, 0, time.UTC))
	}
	logf("touchlcd4 rtc ok")

	machine.SPI0.Configure(machine.SPIConfig{
		Frequency: 1_000_000,
		SCK:       machine.GP2,
		SDO:       machine.GP3,
		SDI:       machine.GP4,
		Mode:      0,
	})
	can := mcp2515.New(machine.SPI0, canCS)
	can.Configure(mcp2515.Configuration{})
	if err := can.Begin(mcp2515.CAN500kBps, mcp2515.Clock8MHz); err != nil {
		logf("touchlcd4 can fail: " + err.Error())
		return
	}
	logf("touchlcd4 can ok")
	logf("touchlcd4 ready")

	var lastX, lastY int32 = -1, -1
	var frame int
	for {
		if pts, err := touch.ReadTouch(); err == nil && len(pts) > 0 {
			p := pts[0]
			if int32(p.X) != lastX || int32(p.Y) != lastY {
				logf("touchlcd4 touch x=" + itoa(int(p.X)) + " y=" + itoa(int(p.Y)))
				lastX, lastY = int32(p.X), int32(p.Y)
			}
		} else if lastX >= 0 {
			logf("touchlcd4 release")
			lastX, lastY = -1, -1
		}

		if frame%10 == 0 {
			ax, ay, az := acc.ReadAcceleration()
			logf("touchlcd4 imu ax=" + itoa(int(ax)) + " ay=" + itoa(int(ay)) + " az=" + itoa(int(az)))
			if t, err := rtc.ReadTime(); err == nil {
				logf("touchlcd4 rtc " + t.Format("2006-01-02 15:04:05"))
			}
			_ = can.Tx(0x123, 4, []byte{0x12, 0x34, 0x56, 0x78})
		}
		if can.Received() {
			if msg, err := can.Rx(); err == nil {
				logf("touchlcd4 can rx id=" + itoa(int(msg.ID)) + " len=" + itoa(int(msg.Dlc)))
			}
		}
		if frame%20 == 0 {
			logf("touchlcd4 alive")
		}
		frame++
		time.Sleep(100 * time.Millisecond)
	}
}

// itoa is a tiny decimal formatter so the demo needs no fmt in flash.
func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [12]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
