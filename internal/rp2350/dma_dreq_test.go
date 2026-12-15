package rp2350

import (
	"runtime"
	"testing"
)

// TestDMAPIOTXPacing: a DMA channel feeding a PIO TX FIFO must stall while
// the FIFO is full instead of pushing a word that sets TXOVER.
func TestDMAPIOTXPacing(t *testing.T) {
	c := New()
	c.CPU0.Parked = true
	c.CPU1.Parked = true
	p := c.pio[0]
	for i := range 4 {
		p.sm[0].pushTx(uint32(i))
	}
	if !p.sm[0].txFull() {
		t.Fatal("TX FIFO not full")
	}
	c.Write32(SRAMBase, 0x11223344)
	dmaConfigure(c, 0, SRAMBase, pioBase0+0x10, 8,
		dmaCtrlINCRRead|2<<2|0<<17) // word, DREQ_PIO0_TX0
	c.Write32(dmaBase+0x450, 1)
	c.dma.tick()
	if p.fdebug&(1<<16) != 0 {
		t.Fatal("DMA wrote into a full PIO TX FIFO")
	}
	if c.dma.ch[0].count != 8 {
		t.Fatalf("count = %d, want 8", c.dma.ch[0].count)
	}
	p.sm[0].popTx()
	c.dma.tick()
	if c.dma.ch[0].count != 7 {
		t.Fatalf("count = %d, want 7 after room appeared", c.dma.ch[0].count)
	}
	if got := p.sm[0].tx[3]; got != 0x11223344 {
		t.Fatalf("queued %#x, want 0x11223344", got)
	}
}

// TestDMAPIOGating: a channel blocked on a full TX FIFO is parked out of
// tick's mask until popTx re-arms it (instead of polling dreq per cycle).
func TestDMAPIOGating(t *testing.T) {
	c := New()
	c.CPU0.Parked = true
	c.CPU1.Parked = true
	p := c.pio[0]
	for i := range 4 {
		p.sm[0].pushTx(uint32(i))
	}
	c.Write32(SRAMBase, 0x11223344)
	dmaConfigure(c, 0, SRAMBase, pioBase0+0x10, 8,
		dmaCtrlINCRRead|2<<2|0<<17) // word, DREQ_PIO0_TX0
	c.Write32(dmaBase+0x450, 1)

	c.dma.tick() // observes the full FIFO and parks the channel
	if c.dma.runnable&1 != 0 {
		t.Fatal("channel not parked after deasserted DREQ")
	}
	if c.dma.pioTXWait[0][0]&1 == 0 {
		t.Fatal("channel not registered as TX waiter")
	}
	c.dma.tick()
	if c.dma.ch[0].count != 8 {
		t.Fatalf("count = %d, want 8 while parked", c.dma.ch[0].count)
	}

	p.sm[0].popTx() // frees a slot and re-arms the channel
	if c.dma.runnable&1 == 0 {
		t.Fatal("popTx did not re-arm the channel")
	}
	c.dma.tick()
	if c.dma.ch[0].count != 7 {
		t.Fatalf("count = %d, want 7 after wakeup transfer", c.dma.ch[0].count)
	}
	if got := p.sm[0].tx[3]; got != 0x11223344 {
		t.Fatalf("queued %#x, want 0x11223344", got)
	}

	// RX direction parks and wakes symmetrically.
	c2 := New()
	c2.CPU0.Parked = true
	c2.CPU1.Parked = true
	dst := uint32(SRAMBase + 0x100)
	dmaConfigure(c2, 0, pioBase0+0x20, dst, 4,
		dmaCtrlINCRWrit|2<<2|4<<17) // word, DREQ_PIO0_RX0
	c2.Write32(dmaBase+0x450, 1)
	c2.dma.tick()
	if c2.dma.runnable&1 != 0 || c2.dma.pioRXWait[0][0]&1 == 0 {
		t.Fatal("RX channel not parked/registered")
	}
	c2.pio[0].sm[0].pushRx(0x55667788)
	if c2.dma.runnable&1 == 0 {
		t.Fatal("pushRx did not re-arm the channel")
	}
	c2.dma.tick()
	if c2.dma.ch[0].count != 3 {
		t.Fatalf("RX count = %d, want 3 after wakeup", c2.dma.ch[0].count)
	}
}

// TestDMAPIORXPacing: a DMA read from a PIO RX FIFO waits for a word.
func TestDMAPIORXPacing(t *testing.T) {
	c := New()
	c.CPU0.Parked = true
	c.CPU1.Parked = true
	dst := uint32(SRAMBase + 0x100)
	dmaConfigure(c, 0, pioBase0+0x20, dst, 4,
		dmaCtrlINCRWrit|2<<2|4<<17) // word, DREQ_PIO0_RX0
	c.Write32(dmaBase+0x450, 1)
	c.dma.tick()
	if c.dma.ch[0].count != 4 {
		t.Fatal("DMA consumed an empty PIO RX FIFO")
	}
	c.pio[0].sm[0].pushRx(0x55667788)
	c.dma.tick()
	if c.dma.ch[0].count != 3 {
		t.Fatalf("count = %d, want 3", c.dma.ch[0].count)
	}
	if got := c.Read32(dst); got != 0x55667788 {
		t.Fatalf("copied %#x", got)
	}
}

// TestDMAUARTRXPacingConcurrentHostInput: host transports call SendUART from
// their own goroutines, so the DMA RX DREQ check must read the receive queues
// under the UART lock. Run with -race.
func TestDMAUARTRXPacingConcurrentHostInput(t *testing.T) {
	c := New()
	c.CPU0.Parked = true
	c.CPU1.Parked = true

	const base = 0x40070000 // UART0
	const want = 1024
	dst := uint32(SRAMBase + 0x200)
	dmaConfigure(c, 0, base, dst, want, dmaCtrlINCRWrit|0<<2|29<<17) // byte, DREQ_UART0_RX
	c.Write32(dmaBase+0x450, 1)

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range want {
			c.SendUART(0, []byte{byte(i)})
		}
	}()
	for i := 0; i < 100000 && c.dma.ch[0].active; i++ {
		c.dma.tick()
		if i&0x3f == 0 {
			runtime.Gosched()
		}
	}
	<-done
	for i := 0; i < 100000 && c.dma.ch[0].active; i++ {
		c.dma.tick()
	}
	if c.dma.ch[0].active {
		t.Fatal("DMA did not drain the host UART input")
	}
	for i := range want {
		if got := c.Read8(dst + uint32(i)); got != byte(i) {
			t.Fatalf("byte %d = %#x, want %#x", i, got, byte(i))
		}
	}
}

// TestDMAOtherDREQs checks the SPI/UART/I2C/PWM/SHA dispatch table.
func TestDMAOtherDREQs(t *testing.T) {
	c := New()
	setTreq := func(treq uint32) { c.dma.ch[0].ctrl = treq << 17 }

	setTreq(24) // SPI0 TX is immediate
	if !c.dma.dreq(0) {
		t.Fatal("SPI0 TX not ready")
	}
	setTreq(25) // SPI0 RX
	if c.dma.dreq(0) {
		t.Fatal("SPI0 RX ready while empty")
	}
	c.spi[0].rx = append(c.spi[0].rx, 1)
	if !c.dma.dreq(0) {
		t.Fatal("SPI0 RX not ready with data")
	}

	setTreq(29) // UART0 RX
	if c.dma.dreq(0) {
		t.Fatal("UART0 RX ready while empty")
	}
	c.uart[0].rx = append(c.uart[0].rx, 1)
	if !c.dma.dreq(0) {
		t.Fatal("UART0 RX not ready with data")
	}

	setTreq(45) // I2C0 RX
	if c.dma.dreq(0) {
		t.Fatal("I2C0 RX ready while empty")
	}
	c.i2c[0].rx = append(c.i2c[0].rx, 1)
	if !c.dma.dreq(0) {
		t.Fatal("I2C0 RX not ready with data")
	}

	setTreq(32) // PWM wrap 0
	if c.dma.dreq(0) {
		t.Fatal("PWM wrap DREQ set without a wrap")
	}
	c.Write32(pwmBase+0x10, 3)
	c.Write32(pwmBase, 1)
	for range 4 {
		c.Step()
	}
	if !c.dma.dreq(0) {
		t.Fatal("PWM wrap DREQ did not pulse")
	}
	c.pwm.tick()
	if !c.dma.dreq(0) {
		t.Fatal("PWM wrap DREQ credit did not survive the pulse cycle")
	}
	c.dma.dreqCount[0] = 0 // spend it before checking the next source

	setTreq(54) // SHA256
	if !c.dma.dreq(0) {
		t.Fatal("SHA256 not ready at reset")
	}
	c.sha.ready = false
	if c.dma.dreq(0) {
		t.Fatal("SHA256 ready while busy")
	}
}

// TestDMASimultaneousPWMWrapCredits: two channels paced by different PWM
// slices that wrap in the same cycle must both transfer. The DMA issues one
// element per cycle, so the second wrap's one-cycle pulse has to stay in the
// channel's DREQ credit counter instead of being cleared with the PWM tick.
func TestDMASimultaneousPWMWrapCredits(t *testing.T) {
	c := New()
	c.CPU0.Parked = true
	c.CPU1.Parked = true

	// TOP=0 makes both slices wrap on their first enabled clock.
	c.Write32(pwmBase+0x10, 0)
	c.Write32(pwmBase+pwmStride+0x10, 0)
	c.Write32(pwmBase, pwmCSREN)
	c.Write32(pwmBase+pwmStride, pwmCSREN)

	c.Write32(SRAMBase, 0x11)
	c.Write32(SRAMBase+0x100, 0x22)
	dmaConfigure(c, 0, SRAMBase, SRAMBase+0x200, 1, 0<<2|32<<17)
	dmaConfigure(c, 1, SRAMBase+0x100, SRAMBase+0x300, 1, 0<<2|33<<17)
	c.Write32(dmaBase+0x450, 3)

	c.Step() // both slices wrap this cycle; DMA services ch0 in the same cycle
	if c.dma.ch[0].active {
		t.Fatal("ch0 did not transfer in the wrap cycle")
	}
	if !c.dma.dreq(1) {
		t.Fatal("ch1 wrap credit was lost while the DMA serviced ch0")
	}
	c.dma.tick()
	if c.dma.ch[0].active || c.dma.ch[1].active {
		t.Fatalf("channels still busy: ch0=%v ch1=%v", c.dma.ch[0].active, c.dma.ch[1].active)
	}
	if got := c.Read8(SRAMBase + 0x200); got != 0x11 {
		t.Fatalf("ch0 wrote %#x", got)
	}
	if got := c.Read8(SRAMBase + 0x300); got != 0x22 {
		t.Fatalf("ch1 wrote %#x", got)
	}
}
