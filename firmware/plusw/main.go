//go:build tinygo

// plusw drives the CYW43439 on a Waveshare RP2350B-Plus-W, where the radio is
// wired to GPIO36-39 instead of the Pico W pins. The stock driver builds
// 1<<pin masks, so the gSPI bus is created from PIO0 with GPIOBASE 16 and
// window-relative indices, then the real pins are routed to PIO0.
package main

import (
	"device/rp"
	"machine"
	"runtime/volatile"
	"time"

	"github.com/soypat/cyw43439"
	pio "github.com/tinygo-org/pio/rp2-pio"
	"github.com/tinygo-org/pio/rp2-pio/piolib"
)

const (
	ssid = "rp2350sim"
	pass = "password"

	pioBase = 16
	wlRegOn = machine.GPIO36
	wlData  = machine.GPIO37
	wlCS    = machine.GPIO38
	wlCLK   = machine.GPIO39
)

func main() {
	time.Sleep(500 * time.Millisecond)
	println("plusw: init")

	wlRegOn.Configure(machine.PinConfig{Mode: machine.PinOutput})
	wlCS.Configure(machine.PinConfig{Mode: machine.PinOutput})
	wlCS.High()
	wlRegOn.Low()
	time.Sleep(10 * time.Millisecond)
	wlRegOn.High()
	time.Sleep(10 * time.Millisecond)

	// PIO window 0 is GPIO0 and window 16 is GPIO16; only those are legal.
	rp.PIO0.SetGPIOBASE(1) // GPIOBASE field is bit 4
	sm, err := pio.PIO0.ClaimStateMachine()
	if err != nil {
		panic(err.Error())
	}
	// NewSPI3w only accepts 32-bit pin masks, so pass the window indices
	// (37-16, 39-16) and remap the actual pads below.
	spi, err := piolib.NewSPI3w(sm, machine.Pin(wlData-pioBase), machine.Pin(wlCLK-pioBase), 25_000_000-1)
	if err != nil {
		panic(err.Error())
	}
	spi.EnableStatus(true)
	if err := spi.EnableDMA(true); err != nil {
		println("plusw: dma init failed:", err.Error())
	}
	pioFunc := sm.PIO().PinMode()
	wlData.Configure(machine.PinConfig{Mode: pioFunc})
	wlCLK.Configure(machine.PinConfig{Mode: pioFunc})
	configurePad(&rp.PADS_BANK0.GPIO37)
	configurePad(&rp.PADS_BANK0.GPIO39)

	dev := cyw43439.New(wlRegOn.Set, wlCS.Set, spi)
	if err := dev.Init(cyw43439.DefaultWifiConfig()); err != nil {
		println("plusw: init failed:", err.Error())
		for {
			time.Sleep(time.Second)
		}
	}
	println("plusw: radio ready")
	if err := dev.Join(ssid, cyw43439.JoinOptions{Passphrase: pass}); err != nil {
		println("plusw: join failed:", err.Error())
	} else {
		println("plusw: joined", ssid)
	}
	on := false
	for {
		on = !on
		if err := dev.GPIOSet(0, on); err != nil {
			println("plusw: led:", err.Error())
		} else if on {
			println("plusw: led on")
		} else {
			println("plusw: led off")
		}
		time.Sleep(time.Second)
	}
}

// configurePad applies the gSPI pad settings piolib uses for the window pins:
// no pulls, Schmitt trigger, 12 mA drive and fast slew.
func configurePad(pad *volatile.Register32) {
	pad.ReplaceBits(0, 1, rp.PADS_BANK0_GPIO0_PUE_Pos)
	pad.ReplaceBits(0, 1, rp.PADS_BANK0_GPIO0_PDE_Pos)
	pad.ReplaceBits(1, 1, rp.PADS_BANK0_GPIO0_SCHMITT_Pos)
	pad.ReplaceBits(rp.PADS_BANK0_GPIO0_DRIVE_12mA,
		rp.PADS_BANK0_GPIO0_DRIVE_Msk>>rp.PADS_BANK0_GPIO0_DRIVE_Pos,
		rp.PADS_BANK0_GPIO0_DRIVE_Pos)
	pad.ReplaceBits(1, 1, rp.PADS_BANK0_GPIO0_SLEWFAST_Pos)
}
