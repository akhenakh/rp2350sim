package rp2350

import "testing"

func TestGPIOInterruptEdgeAndLevel(t *testing.T) {
	c := New()
	const pin = 2
	const ctrlBase = 0x40028000
	const pads = 0x40038000
	const proc0Inte = 0x40028248
	const proc0Ints = 0x40028278
	const intr0 = 0x40028230

	c.Write32(pads+4+4*pin, 1<<6) // PADS: IE on, ISO off
	c.Write32(ctrlBase+pin*8+4, 5)
	base := uint32(pin%8) * 4
	edgeHigh := uint32(1) << (base + 3)
	edgeLow := uint32(1) << (base + 2)
	levelHigh := uint32(1) << (base + 1)

	// Edge high while only edge interrupts are enabled.
	c.Write32(proc0Inte, edgeHigh|edgeLow)
	c.Pins.SetExternal(pin, false)
	c.Pins.SetExternal(pin, true)
	if got := c.Read32(intr0); got&edgeHigh == 0 {
		t.Fatalf("INTR0 = %#x, want edge high", got)
	}
	if got := c.Read32(proc0Ints); got&edgeHigh == 0 {
		t.Fatalf("INTS0 = %#x, want edge high", got)
	}
	if c.ppb[0].pending[0]&(1<<gpioIRQ) == 0 {
		t.Fatal("IRQ 21 not pending on core 0")
	}
	if got := c.Read32(ctrlBase + pin*8); got&(1<<17) == 0 {
		t.Fatalf("GPIO%d_STATUS = %#x, want INFROMPAD high", pin, got)
	}
	if got := c.Read32(0x40028200); got&(1<<pin) == 0 {
		t.Fatalf("PROC0 summary = %#x, want GPIO%d", got, pin)
	}

	// W1C clears the edge; INTS and the NVIC line fall with it.
	c.Write32(intr0, edgeHigh)
	if got := c.Read32(proc0Ints); got != 0 {
		t.Fatalf("INTS0 after W1C = %#x", got)
	}
	if c.ppb[0].pending[0]&(1<<gpioIRQ) != 0 {
		t.Fatal("IRQ 21 stayed pending after clearing the edge")
	}

	// Level high is not latched: it follows the pin.
	c.Write32(proc0Inte, levelHigh)
	if got := c.Read32(proc0Ints); got&levelHigh == 0 {
		t.Fatalf("INTS0 = %#x, want level high", got)
	}
	c.Pins.SetExternal(pin, false)
	if got := c.Read32(proc0Ints); got&levelHigh != 0 {
		t.Fatalf("INTS0 = %#x after the pin went low", got)
	}
}

func TestGPIOInterruptPerCoreAndInversion(t *testing.T) {
	c := New()
	const ctrlBase = 0x40028000
	const pads = 0x40038000
	const proc0Inte = 0x40028248
	const proc1Inte = 0x40028290
	const proc1Ints = 0x400282c0

	// Pin 3 drives core 0, pin 4 drives core 1.
	for _, pin := range []int{3, 4} {
		c.Write32(pads+4+4*uint32(pin), 1<<6)
		c.Write32(ctrlBase+uint32(pin)*8+4, 5)
	}
	base3 := uint32(3%8) * 4
	base4 := uint32(4%8) * 4
	c.Write32(proc0Inte, 1<<(base3+3))
	c.Write32(proc1Inte, 1<<(base4+3))

	c.Pins.SetExternal(4, true)
	if c.ppb[1].pending[0]&(1<<gpioIRQ) == 0 {
		t.Fatal("core 1 IRQ not pending")
	}
	if got := c.Read32(proc1Ints); got&(1<<(base4+3)) == 0 {
		t.Fatalf("PROC1 INTS0 = %#x", got)
	}
	if got := c.Read32(0x40028210); got&(1<<4) == 0 {
		t.Fatalf("PROC1 summary = %#x", got)
	}

	// INOVER=invert turns a high pin into a logical low, so the edge is a
	// falling one.
	const pin5 = 5
	c.Write32(pads+4+4*pin5, 1<<6)
	c.Write32(ctrlBase+uint32(pin5)*8+4, 5|1<<16)
	c.Write32(proc0Inte, 1<<((pin5%8)*4+3))
	c.Pins.SetExternal(pin5, false)
	c.Write32(proc0Inte, 1<<((pin5%8)*4+2)) // edge low
	c.Pins.SetExternal(pin5, true)          // logical low after inversion
	if got := c.Read32(0x40028230); got&(1<<((pin5%8)*4+2)) == 0 {
		t.Fatalf("INTR0 = %#x, want inverted falling edge", got)
	}
}

func TestGPIOInterruptSIOOutputEdge(t *testing.T) {
	c := New()
	const pin = 6
	const ctrlBase = 0x40028000
	const pads = 0x40038000
	const proc0Inte = 0x40028248
	const intr0 = 0x40028230
	const sio = uint32(SIOBase)

	c.Write32(pads+4+4*pin, 1<<6) // PADS: IE on
	c.Write32(ctrlBase+uint32(pin)*8+4, 5)
	base := uint32(pin%8) * 4
	edgeHigh := uint32(1) << (base + 3)
	c.Write32(proc0Inte, edgeHigh)

	// No pin listener is attached; the SIO output change must still reach the
	// IO_BANK0 edge detector.
	c.Write32(sio+0x30, 1<<pin) // GPIO_OE
	c.Write32(sio+0x18, 1<<pin) // GPIO_OUT_SET
	if got := c.Read32(intr0); got&edgeHigh == 0 {
		t.Fatalf("INTR0 = %#x, want SIO rising edge", got)
	}
}

// A flip on a pin with no INTE/INTF bit must still latch INTR (firmware may
// read or later enable it) but must not pay for — or trigger — the IRQ scan.
func TestGPIOIRQUnenabledPinFlipLatchesWithoutAsserting(t *testing.T) {
	c := New()
	const ctrlBase = 0x40028000
	const pads = 0x40038000
	const proc0Inte = 0x40028248
	const proc0Intf = 0x40028260
	const intr0 = 0x40028230

	watched, other := 2, 3
	for _, pin := range []int{watched, other} {
		c.Write32(pads+4+4*uint32(pin), 1<<6) // IE on, ISO off
		c.Write32(ctrlBase+uint32(pin)*8+4, 5)
	}
	edgeHigh := func(pin int) uint32 { return 1 << (uint(pin%8)*4 + 3) }
	c.Write32(proc0Inte, edgeHigh(watched))
	if c.io.irqPinMask&(1<<watched) == 0 || c.io.irqPinMask&(1<<other) != 0 {
		t.Fatalf("irqPinMask = %#x, want only pin %d", c.io.irqPinMask, watched)
	}

	c.Pins.SetExternal(other, true)
	if got := c.Read32(intr0); got&edgeHigh(other) == 0 {
		t.Fatalf("INTR0 = %#x, want latched edge for unenabled pin %d", got, other)
	}
	if c.ppb[0].pending[0]&(1<<gpioIRQ) != 0 {
		t.Fatal("unenabled pin flip asserted the GPIO IRQ")
	}

	c.Pins.SetExternal(watched, true)
	if c.ppb[0].pending[0]&(1<<gpioIRQ) == 0 {
		t.Fatal("enabled pin flip did not assert the GPIO IRQ")
	}
	c.Write32(intr0, edgeHigh(watched))
	if c.ppb[0].pending[0]&(1<<gpioIRQ) != 0 {
		t.Fatal("IRQ stayed pending after W1C with the other pin still high")
	}

	// A forced (INTF) bit also joins the pin mask and asserts on write.
	c.Write32(proc0Intf, edgeHigh(other))
	if c.io.irqPinMask&(1<<other) == 0 {
		t.Fatalf("irqPinMask = %#x, want forced pin %d included", c.io.irqPinMask, other)
	}
	if c.ppb[0].pending[0]&(1<<gpioIRQ) == 0 {
		t.Fatal("forced bit did not assert the GPIO IRQ")
	}
	c.Write32(proc0Intf, 0)
	if c.ppb[0].pending[0]&(1<<gpioIRQ) != 0 {
		t.Fatal("IRQ stayed pending after clearing INTF")
	}
}

func TestGPIOInterruptIntrAliases(t *testing.T) {
	c := New()
	const pin = 7
	const ctrlBase = 0x40028000
	const pads = 0x40038000
	const proc0Inte = 0x40028248
	const intr0 = 0x40028230
	const setAlias = 0x2000
	const clrAlias = 0x3000
	const xorAlias = 0x1000

	c.Write32(pads+4+4*pin, 1<<6)
	c.Write32(ctrlBase+uint32(pin)*8+4, 5)
	edgeHigh := uint32(1) << (uint(pin%8)*4 + 3)
	c.Write32(proc0Inte, edgeHigh)
	c.Pins.SetExternal(pin, true)
	if got := c.Read32(intr0); got&edgeHigh == 0 {
		t.Fatalf("INTR0 = %#x, want edge", got)
	}

	// CLR removes exactly the written bit, not the complement of the live
	// latch.
	c.Write32(intr0+clrAlias, edgeHigh)
	if got := c.Read32(intr0); got&edgeHigh != 0 {
		t.Fatalf("INTR0 after CLR = %#x, want cleared", got)
	}

	c.Write32(intr0+setAlias, edgeHigh)
	if got := c.Read32(intr0); got&edgeHigh == 0 {
		t.Fatalf("INTR0 after SET = %#x, want set", got)
	}
	c.Write32(intr0+xorAlias, edgeHigh)
	if got := c.Read32(intr0); got&edgeHigh != 0 {
		t.Fatalf("INTR0 after XOR = %#x, want cleared", got)
	}
}
