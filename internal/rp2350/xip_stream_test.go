package rp2350

import (
	"encoding/binary"
	"testing"
)

// flashWord writes a word to the XIP flash backing store (flash is read-only
// through the bus).
func flashWord(c *Chip, addr uint32, v uint32) {
	binary.LittleEndian.PutUint32(c.Flash[addr-FlashBase:], v)
}

func TestXIPStreamFIFO(t *testing.T) {
	c := New()
	const n = 4
	addr := uint32(FlashBase + 0x4000)
	for i := uint32(0); i < n; i++ {
		flashWord(c, addr+i*4, 0x5a5a0000+i)
	}

	// No transfer armed: FIFO reads return zero.
	if got := c.Read32(xipBase + xipStreamFifoOff); got != 0 {
		t.Fatalf("FIFO read with no transfer = %#x, want 0", got)
	}

	c.Write32(xipBase+xipStreamAddrOff, addr)
	c.Write32(xipBase+xipStreamCtrOff, n)
	if got := c.Read32(xipBase + xipStreamCtrOff); got != n {
		t.Fatalf("STREAM_CTR = %d, want %d", got, n)
	}
	for i := uint32(0); i < n; i++ {
		want := 0x5a5a0000 + i
		if got := c.Read32(xipBase + xipStreamFifoOff); got != want {
			t.Fatalf("FIFO word %d = %#x, want %#x", i, got, want)
		}
	}
	if got := c.Read32(xipBase + xipStreamCtrOff); got != 0 {
		t.Fatalf("STREAM_CTR after drain = %d, want 0", got)
	}
	if got := c.Read32(xipBase + xipStreamFifoOff); got != 0 {
		t.Fatalf("FIFO read after drain = %#x, want 0", got)
	}

	// A zero STREAM_CTR write stops an armed transfer.
	c.Write32(xipBase+xipStreamAddrOff, addr)
	c.Write32(xipBase+xipStreamCtrOff, n)
	c.Write32(xipBase+xipStreamCtrOff, 0)
	if got := c.Read32(xipBase + xipStreamFifoOff); got != 0 {
		t.Fatalf("FIFO read after stop = %#x, want 0", got)
	}
}

// TestXIPStreamDMA is the firmware's pattern: a channel paced by DREQ 49
// drains the XIP stream FIFO into SRAM.
func TestXIPStreamDMA(t *testing.T) {
	c := New()
	c.CPU0.Parked = true
	c.CPU1.Parked = true

	const n = 4
	const addr = FlashBase + 0x8000
	for i := uint32(0); i < n; i++ {
		flashWord(c, addr+i*4, 0x12340000+i)
	}

	src := uint32(xipBase + xipStreamFifoOff)
	dst := uint32(SRAMBase)
	c.Write32(xipBase+xipStreamAddrOff, addr)
	c.Write32(xipBase+xipStreamCtrOff, n)

	c.Write32(dmaBase+0x00, src)
	c.Write32(dmaBase+0x04, dst)
	c.Write32(dmaBase+0x08, n)
	// 32-bit transfers: the XIP stream FIFO is a word FIFO.
	c.Write32(dmaBase+0x0C, dmaCtrlEN|dmaCtrlINCRWrit|(2<<2)|49<<17)

	for range n {
		c.Step()
	}
	for i := uint32(0); i < n; i++ {
		want := 0x12340000 + i
		if got := c.Read32(dst + i*4); got != want {
			t.Fatalf("DMA word %d = %#x, want %#x", i, got, want)
		}
	}
	if ctrl := dmaChanReg(c, 0, 3); ctrl&dmaCtrlBusy != 0 {
		t.Fatalf("DMA still busy: %#x", ctrl)
	}
}
