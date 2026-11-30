// presets exercises the built-in I2C/SPI device models: a BME280 and MPU6050
// on I2C0, an SSD1306 command stream on I2C0 and the W25Q16 JEDEC ID on SPI0.
// A second W25Q16 on GP21 is the hook for the compiled WASM plugin example.
package main

import (
	"fmt"
	"machine"
	"time"

	"tinygo.org/x/drivers/at24cx"
	"tinygo.org/x/drivers/ds3231"
	"tinygo.org/x/drivers/mcp23017"
	"tinygo.org/x/drivers/mcp3008"
	"tinygo.org/x/drivers/pca9685"
	"tinygo.org/x/drivers/sht4x"
)

func main() {
	uart := machine.UART0
	uart.Configure(machine.UARTConfig{BaudRate: 115200, TX: machine.GPIO0, RX: machine.GPIO1})
	fmt.Fprintf(uart, "presets: start\r\n")

	i2c := machine.I2C0
	if err := i2c.Configure(machine.I2CConfig{
		SDA:       machine.GPIO4,
		SCL:       machine.GPIO5,
		Frequency: 100_000,
	}); err != nil {
		fmt.Fprintf(uart, "i2c configure: %v\r\n", err)
	}

	var bme [1]byte
	if err := i2c.Tx(0x76, []byte{0xD0}, bme[:]); err != nil {
		fmt.Fprintf(uart, "bme280: %v\r\n", err)
	} else {
		fmt.Fprintf(uart, "bme280: %02x\r\n", bme[0])
	}

	var mpu [1]byte
	if err := i2c.Tx(0x68, []byte{0x75}, mpu[:]); err != nil {
		fmt.Fprintf(uart, "mpu6050: %v\r\n", err)
	} else {
		fmt.Fprintf(uart, "mpu6050: %02x\r\n", mpu[0])
	}

	// SSD1306 display-on: control byte 0x00 followed by command 0xAF.
	if err := i2c.Tx(0x3C, []byte{0x00, 0xAF}, nil); err != nil {
		fmt.Fprintf(uart, "ssd1306: %v\r\n", err)
	} else {
		fmt.Fprintf(uart, "ssd1306: ok\r\n")
	}

	cs := machine.GPIO17
	cs.Configure(machine.PinConfig{Mode: machine.PinOutput})
	cs.High()
	csWasm := machine.GPIO21
	csWasm.Configure(machine.PinConfig{Mode: machine.PinOutput})
	csWasm.High()
	csADC := machine.GPIO20
	csADC.Configure(machine.PinConfig{Mode: machine.PinOutput})
	csADC.High()
	spi := machine.SPI0
	if err := spi.Configure(machine.SPIConfig{
		SCK:       machine.GPIO18,
		SDO:       machine.GPIO19,
		SDI:       machine.GPIO16,
		Frequency: 1_000_000,
	}); err != nil {
		fmt.Fprintf(uart, "spi configure: %v\r\n", err)
	} else {
		var id [3]byte
		cs.Low()
		_ = spi.Tx([]byte{0x9F}, id[:])
		cs.High()
		fmt.Fprintf(uart, "w25q16: %02x %02x %02x\r\n", id[0], id[1], id[2])

		var wasmID [3]byte
		csWasm.Low()
		_ = spi.Tx([]byte{0x9F}, wasmID[:])
		csWasm.High()
		fmt.Fprintf(uart, "w25q16 wasm: %02x %02x %02x\r\n", wasmID[0], wasmID[1], wasmID[2])
	}

	// ---- device lab presets (pico2-devicelab) ----
	ee := at24cx.New(i2c)
	ee.Address = 0x50
	ee.Configure(at24cx.Config{PageSize: 32, StartRAMAddress: 0, EndRAMAddress: 4096})
	logo := []byte("devicelab-at24c")
	if _, err := ee.WriteAt(logo, 0x40); err != nil {
		fmt.Fprintf(uart, "at24c: write: %v\r\n", err)
	} else {
		back := make([]byte, len(logo))
		if _, err := ee.ReadAt(back, 0x40); err != nil {
			fmt.Fprintf(uart, "at24c: read: %v\r\n", err)
		} else {
			fmt.Fprintf(uart, "at24c: %s\r\n", back)
		}
	}

	exp, err := mcp23017.NewI2C(i2c, 0x20)
	if err != nil {
		fmt.Fprintf(uart, "mcp23017: %v\r\n", err)
	} else {
		pins, _ := exp.GetPins()
		fmt.Fprintf(uart, "mcp23017: pins %04x\r\n", uint16(pins))
		_ = i2c.Tx(0x20, []byte{0x04, 0x01}, nil) // GPINTENA bit 0
		_ = i2c.Tx(0x20, []byte{0x08, 0x00}, nil) // INTCONA: any change
		time.Sleep(700 * time.Millisecond)
		var irq [1]byte
		if err := i2c.Tx(0x20, []byte{0x0E}, irq[:]); err == nil {
			fmt.Fprintf(uart, "mcp23017: intf %02x\r\n", irq[0])
		}
	}

	pwm := pca9685.New(i2c, 0x40)
	if err := pwm.Configure(pca9685.PWMConfig{Period: 20_000_000}); err != nil {
		fmt.Fprintf(uart, "pca9685: %v\r\n", err)
	} else {
		pwm.Set(0, 4096*1500/20000)
		regs := make([]byte, 4)
		if err := i2c.Tx(0x40, []byte{0x06}, regs); err == nil {
			on := uint16(regs[0]) | uint16(regs[1]&0x0f)<<8
			off := uint16(regs[2]) | uint16(regs[3]&0x0f)<<8
			fmt.Fprintf(uart, "pca9685: on %d off %d\r\n", on, off)
		}
	}

	sht := sht4x.New(i2c)
	if t, h, err := sht.ReadTemperatureHumidity(); err != nil {
		fmt.Fprintf(uart, "sht4x: %v\r\n", err)
	} else {
		fmt.Fprintf(uart, "sht4x: %.1f C %.1f %%\r\n", float32(t)/1000, float32(h)/1000)
	}

	adc := mcp3008.New(spi, csADC)
	adc.Configure()
	for ch := 0; ch < 4; ch++ {
		if raw, err := adc.Read(ch); err == nil {
			fmt.Fprintf(uart, "mcp3008: ch%d %d\r\n", ch, raw)
		}
	}

	i2c1 := machine.I2C1
	if err := i2c1.Configure(machine.I2CConfig{SDA: machine.GPIO2, SCL: machine.GPIO3, Frequency: 100_000}); err != nil {
		fmt.Fprintf(uart, "i2c1 configure: %v\r\n", err)
	} else {
		rtc := ds3231.New(i2c1)
		set := time.Date(2025, 3, 14, 15, 9, 26, 0, time.UTC)
		if err := rtc.SetTime(set); err != nil {
			fmt.Fprintf(uart, "ds3231: set: %v\r\n", err)
		}
		now, _ := rtc.ReadTime()
		fmt.Fprintf(uart, "ds3231: %s\r\n", now.UTC().Format("2006-01-02T15:04:05"))
		if err := rtc.SetAlarm1(now.Add(2*time.Second), ds3231.A1_SECOND); err != nil {
			fmt.Fprintf(uart, "ds3231: alarm: %v\r\n", err)
		} else if err := rtc.SetEnabledAlarm1(true); err == nil {
			time.Sleep(3 * time.Second)
			fmt.Fprintf(uart, "ds3231: alarm %v\r\n", rtc.IsAlarm1Fired())
		}
	}

	for {
		time.Sleep(time.Second)
	}
}
