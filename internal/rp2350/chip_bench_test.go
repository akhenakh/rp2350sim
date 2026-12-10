package rp2350

import "testing"

// BenchmarkChipIdle measures the per-cycle cost when both cores are asleep:
// this is the peripheral scheduling path that dominates firmware which sleeps
// or polls, and it must stay close to a handful of instructions per cycle.
func BenchmarkChipIdle(b *testing.B) {
	c := New()
	c.CPU0.Sleeping = true
	c.CPU1.Sleeping = true
	b.ReportAllocs()
	for b.Loop() {
		c.Run(1_000_000)
	}
}

// BenchmarkChipCPU measures one core executing a two-instruction loop in
// SRAM: an add and a branch back. It reports the interpreter plus the
// per-cycle scheduler cost, with no firmware or boot rom involved.
func BenchmarkChipCPU(b *testing.B) {
	c := New()
	// 0x3001 = adds r0, #1; 0xe7fd = b to 0x20000000.
	c.SRAM[0], c.SRAM[1] = 0x01, 0x30
	c.SRAM[2], c.SRAM[3] = 0xfd, 0xe7
	c.CPU0.R[13] = 0x2001_0000
	c.CPU0.R[15] = 0x2000_0000
	c.CPU1.Parked = true
	b.ReportAllocs()
	for b.Loop() {
		c.Run(1_000_000)
	}
}

func pioStreamChip() *Chip {
	c := New()
	c.Write32(pioBase0+0x48, 0x6010)                     // INSTR_MEM0: out pins, 16
	c.Write32(pioBase0+pioSMBase+0x04, 0)                // EXECCTRL wrap top/bottom = 0
	c.Write32(pioBase0+pioSMBase+0x08, (1<<17)|(16<<25)) // SHIFTCTRL autopull, thresh 16
	c.Write32(pioBase0+pioSMBase+0x14, 16<<20)           // PINCTRL out_count=16
	c.pio[0].writeCtrl(1)                                // CTRL: SM0 enabled
	// Route GP0-15 to PIO0 with OE on so OUT PINS takes the bulk path
	// (the lcd4 streaming shape).
	for pin := range 16 {
		c.Write32(0x40028000+0x04+uint32(pin*8), uint32(pioFuncSel(0)))
	}
	c.Pins.OE |= 0xFFFF
	c.Pins.padISO &^= 0xFFFF
	c.Pins.padIE |= 0xFFFF
	// ENDLESS with a 32 KiB read ring so the source address stays in SRAM.
	dmaConfigure(c, 0, SRAMBase, pioBase0+0x10, 0xF<<28|1, dmaCtrlINCRRead|2<<2|15<<8)
	c.Write32(dmaBase+0x450, 1)
	c.CPU0.Sleeping = true
	c.CPU1.Sleeping = true
	return c
}

// BenchmarkChipPIOStream measures the streaming shape: an SM looping
// OUT PINS,16 fed by an endless DMA channel paced by its TX FIFO, with
// both cores asleep. This is the lcd4 pixel path in miniature.
func BenchmarkChipPIOStream(b *testing.B) {
	c := pioStreamChip()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		c.Run(1_000_000)
	}
}

// BenchmarkChipPIOStreamStats runs the streaming shape with visit
// telemetry enabled and reports the per-SM classification (run with -v).
func BenchmarkChipPIOStreamStats(b *testing.B) {
	c := pioStreamChip()
	c.EnablePIOStats(0)
	b.ResetTimer()
	for b.Loop() {
		c.Run(1_000_000)
	}
	st := c.PIOStats(0)
	b.Logf("calls=%d unpulsed=%v blocked=%v delay=%v ticked=%v parkedskips=%v",
		st.Calls, st.Unpulsed, st.Blocked, st.Delay, st.Ticked, st.ParkedSkips)
}

// BenchmarkChipPIOSetLoop measures bare decode/dispatch: an SM looping
// SET Y,1 at divider 1 with no pin or FIFO work. Compared against
// BenchmarkChipPIOStream it sizes the executor's remaining headroom.
func BenchmarkChipPIOSetLoop(b *testing.B) {
	c := New()
	c.Write32(pioBase0+0x48, 0xE021) // INSTR_MEM0: set y, 1
	c.Write32(pioBase0+pioSMBase+0x04, 0)
	c.pio[0].writeCtrl(1)
	c.CPU0.Sleeping = true
	c.CPU1.Sleeping = true
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		c.Run(1_000_000)
	}
}

// BenchmarkChipDMAWaitPIO measures a DMA channel paced by a PIO TX FIFO
// whose SM never pops: after the FIFO fills, every cycle is a wasted
// dreq() poll unless the channel is gated off until the next pop.
func BenchmarkChipDMAWaitPIO(b *testing.B) {
	c := New()
	c.pio[0].writeCtrl(1) // SM0 enabled; program zeros (jmp 0) never pops
	dmaConfigure(c, 0, SRAMBase, pioBase0+0x10, 0xF<<28|1, dmaCtrlINCRRead|2<<2|15<<8)
	c.Write32(dmaBase+0x450, 1)
	c.CPU0.Sleeping = true
	c.CPU1.Sleeping = true
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		c.Run(1_000_000)
	}
}

// BenchmarkChipPIO measures a chip with PIO0 enabled, the shape used by LED
// and protocol firmware. It guards the enabled-block dispatch.
func BenchmarkChipPIO(b *testing.B) {
	c := New()
	c.pio[0].writeCtrl(1) // CTRL: SM0 enabled
	c.CPU0.Sleeping = true
	c.CPU1.Sleeping = true
	b.ReportAllocs()
	for b.Loop() {
		c.Run(1_000_000)
	}
}

// The pixel-pipeline benches measure the irreducible per-pixel cost F:
// popTx + shiftOut + writePinMaskBulk + fireChange->capture (stub with
// the same shape as ST7701RGB.capturePixel) + DMA refill step, at lcd4
// observer settings (GPIO IRQ on GP17, panel attached shape). They bound
// what any fused/event-driven serializer of the streaming loop could
// achieve: ceiling ~= 150M cycles / (12M*F + skeleton).

func pixelPipelineChip(b *testing.B, capture, dma bool) *pioSM {
	c := New()
	p := c.pio[0]
	s := &p.sm[0]
	// Data pins GP24-39 + PCLK GP23 routed to PIO0, pads live.
	for pin := 23; pin < 40; pin++ {
		c.Write32(0x40028000+4+uint32(pin*8), uint32(pioFuncSel(0)))
	}
	c.Pins.OE |= 0xFFFF<<24 | 1<<23
	c.Pins.padISO &^= 0xFFFF<<24 | 1<<23
	c.Pins.padIE |= 0xFFFF<<24 | 1<<23
	c.Write32(pioBase0+pioSMBase+0x14, 16<<20) // PINCTRL out_count=16
	// GPIO IRQ enabled for GP17 only, as lcd4 firmware leaves it: data
	// flips pay pinChanged->syncPinValue but skip the IRQ scan.
	c.Write32(0x40028000+gpioProc0Inte+8, 1<<6)
	if dma {
		for i := range 0x8000 {
			c.SRAM[i*4] = byte(i)
		}
		dmaConfigure(c, 0, SRAMBase, pioBase0+0x10, 0xF<<28|1, dmaCtrlINCRRead|2<<2|15<<8)
		c.Write32(dmaBase+0x450, 1)
	}
	if capture {
		frame := make([]uint16, 480*480)
		x, y := 0, 0
		c.Pins.AddMaskChangeListener(1<<23, func(pin int, level bool) {
			if !level {
				return
			}
			v, ok := c.Pins.DataWordFast(24)
			if !ok {
				v = uint16(c.Pins.Levels() >> 24)
			}
			if x < 480 && y < 480 {
				frame[y*480+x] = v
			}
			x++
			if x >= 480 {
				x = 0
				y++
				if y >= 480 {
					y = 0
				}
			}
		})
		c.Pins.setOutput(20, true) // DE high (GP20, not routed; listener stub only needs PCLK)
		_ = frame
	}
	b.ResetTimer()
	return s
}

func BenchmarkChipPixelPipeline(b *testing.B) {
	s := pixelPipelineChip(b, true, true)
	c := s.p.chip
	for b.Loop() {
		for i := range 1_000_000 {
			v, _ := s.popTx()
			s.osr = v
			s.outCount = 0
			out := s.shiftOutValue(16, true)
			s.writeOutRange(0, 16, out, false)
			c.dma.tick()
			c.Pins.setOutput(23, i&1 == 0)
		}
	}
}

func BenchmarkChipPixelPipelineNoCapture(b *testing.B) {
	s := pixelPipelineChip(b, false, true)
	c := s.p.chip
	s.p.chip.Pins.setOutput(20, false)
	for b.Loop() {
		for i := range 1_000_000 {
			v, _ := s.popTx()
			s.osr = v
			s.outCount = 0
			out := s.shiftOutValue(16, true)
			s.writeOutRange(0, 16, out, false)
			c.dma.tick()
			c.Pins.setOutput(23, i&1 == 0)
		}
	}
}

func BenchmarkChipPixelPipelineNoDMA(b *testing.B) {
	s := pixelPipelineChip(b, true, false)
	c := s.p.chip
	next := uint32(0)
	for b.Loop() {
		for i := range 1_000_000 {
			if s.txN == 0 {
				for range 4 {
					s.pushTx(next)
					next++
				}
			}
			v, _ := s.popTx()
			s.osr = v
			s.outCount = 0
			out := s.shiftOutValue(16, true)
			s.writeOutRange(0, 16, out, false)
			c.Pins.setOutput(23, i&1 == 0)
		}
	}
}
