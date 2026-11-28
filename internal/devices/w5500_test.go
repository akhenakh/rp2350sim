package devices

import (
	"net"
	"testing"

	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

func newTestW5500() (*W5500, *rp2350.Chip) {
	c := rp2350.New()
	w := NewW5500(c, 5)
	c.Pins.SetExternal(5, false) // chip select asserted (low)
	return w, c
}

// xfer sends bytes with CS low.
func (w *W5500) xfer(b ...byte) []byte {
	out := make([]byte, len(b))
	for i, v := range b {
		out[i] = w.Transfer(v)
	}
	return out
}

func (w *W5500) endFrame(c *rp2350.Chip) {
	c.Pins.SetExternal(5, true)
	c.Pins.SetExternal(5, false)
}

func (w *W5500) writeReg(c *rp2350.Chip, addr uint16, bsb uint8, data ...byte) {
	w.xfer(byte(addr>>8), byte(addr), bsb<<3|0x04)
	w.xfer(data...)
	w.endFrame(c)
}

func (w *W5500) readReg(c *rp2350.Chip, addr uint16, bsb uint8, n int) []byte {
	w.xfer(byte(addr>>8), byte(addr), bsb<<3)
	out := w.xfer(make([]byte, n)...)
	w.endFrame(c)
	return out
}

func TestW5500Registers(t *testing.T) {
	w, c := newTestW5500()
	if got := w.readReg(c, w5CommonChipVer, 0, 1); got[0] != 0x04 {
		t.Fatalf("chip version = %#x", got[0])
	}
	if got := w.readReg(c, w5CommonPHYCfg, 0, 1); got[0]&1 == 0 {
		t.Fatalf("PHYCFG = %#x, link down", got[0])
	}
	// Common register write/read.
	w.writeReg(c, 0x0009, 0, 0x02, 0x11, 0x22, 0x33, 0x44, 0x55, 0x66)
	if got := w.readReg(c, 0x0009, 0, 6); string(got) != string([]byte{2, 0x11, 0x22, 0x33, 0x44, 0x55}) {
		t.Fatalf("MAC readback = % x", got)
	}
}

func TestW5500ReservedSocketRegisters(t *testing.T) {
	w, c := newTestW5500()
	for off := uint16(0x30); off < 0x40; off++ {
		if got := w.readReg(c, off, 1, 1); got[0] != 0 {
			t.Fatalf("reserved read %#x = %#x", off, got[0])
		}
		w.writeReg(c, off, 1, 0xaa)
	}
	if got := w.readReg(c, w5SockMode, 1, 1); got[0] != 0 {
		t.Fatalf("reserved writes changed socket mode to %#x", got[0])
	}
}

func TestW5500SocketOpenClose(t *testing.T) {
	w, c := newTestW5500()
	// UDP socket: mode 2, then OPEN.
	w.writeReg(c, w5SockMode, 1, 2)
	w.writeReg(c, w5SockCmd, 1, w5CmdOpen)
	if got := w.readReg(c, w5SockStatus, 1, 1); got[0] != w5StatusUDP {
		t.Fatalf("status after open = %#x", got[0])
	}
	w.writeReg(c, w5SockCmd, 1, w5CmdClose)
	if got := w.readReg(c, w5SockStatus, 1, 1); got[0] != w5StatusClosed {
		t.Fatalf("status after close = %#x", got[0])
	}
}

func TestW5500BuffersAndPointers(t *testing.T) {
	w, c := newTestW5500()
	w.writeReg(c, w5SockTXBufSize, 1, 2) // 2 KB
	w.writeReg(c, w5SockMode, 1, 1)      // TCP
	w.writeReg(c, w5SockCmd, 1, w5CmdOpen)

	// Fill three bytes at TX offset 0 and publish the write pointer.
	w.writeReg(c, 0, 2, 'a', 'b', 'c')
	w.writeReg(c, w5SockTXWritePtr, 1, 0x00, 0x03)
	if got := w.readReg(c, w5SockTXWritePtr, 1, 2); got[0] != 0 || got[1] != 3 {
		t.Fatalf("TX write ptr = % x", got)
	}
	if got := w.readReg(c, w5SockTXFreeSize, 1, 2); int(got[0])<<8|int(got[1]) != 2045 {
		t.Fatalf("TX free = % x", got)
	}
	// Read the payload back through the TX block.
	if got := w.readReg(c, 0, 2, 3); string(got) != "abc" {
		t.Fatalf("TX buffer = %q", got)
	}
}

func TestW5500CloseLazyUDP(t *testing.T) {
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	w := &W5500{}
	w.socks[0] = &w5sock{udp: conn}
	w.closeSocket(0)
	if _, err := conn.WriteToUDP([]byte("x"), &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1}); err == nil {
		t.Fatal("lazy UDP socket still open after closeSocket")
	}
}

// TestW5500UDPDatagramMustFitWhole: a datagram that does not fit in the free
// RX space is dropped entirely, not stored with a truncated header or payload.
func TestW5500UDPDatagramMustFitWhole(t *testing.T) {
	w, _ := newTestW5500()
	s := w.socks[0]
	size := w.sockRXSize(0)
	peer := &net.UDPAddr{IP: net.IPv4(1, 2, 3, 4), Port: 9}

	s.rxPending = size - 4
	s.rxWritePtr = 100
	w.rxAppendUDP(0, []byte{1, 2}, peer)
	if s.rxPending != size-4 || s.rxWritePtr != 100 {
		t.Fatalf("partial datagram stored: pending=%d ptr=%d", s.rxPending, s.rxWritePtr)
	}

	// Header plus a 4-byte payload fits exactly.
	s.rxPending = size - 12
	s.rxWritePtr = 0
	w.rxAppendUDP(0, []byte{0xaa, 0xbb, 0xcc, 0xdd}, peer)
	if s.rxPending != size {
		t.Fatalf("pending = %d, want %d", s.rxPending, size)
	}
	want := []byte{1, 2, 3, 4, 0, 9, 0, 4, 0xaa, 0xbb, 0xcc, 0xdd}
	if got := w.rxMem[0][:len(want)]; string(got) != string(want) {
		t.Fatalf("datagram = % x, want % x", got, want)
	}
}
