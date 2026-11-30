package w6300

import (
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"

	"tinygo.org/x/drivers/netdev"
)

// fakeSPI answers the socket status and receive-size registers so the netdev
// state machine can be exercised without a chip.
type fakeSPI struct {
	hdr    [4]byte
	have   bool
	pos    int
	status byte
	// rxSizes is consumed one word per Sn_RX_RSR read; an empty queue reads 0.
	rxSizes []uint16
	// irq is returned from Sn_IR.
	irq       byte
	rxSizeNow uint16
}

func (f *fakeSPI) Tx(w, r []byte) error {
	switch {
	case len(w) == 4 && len(r) == 0:
		copy(f.hdr[:], w)
		f.have = true
		f.pos = 0
	case len(w) == 0:
		for i := range r {
			r[i] = f.read()
		}
	}
	return nil
}

func (f *fakeSPI) Transfer(b byte) (byte, error) {
	if !f.have || f.hdr[0]&0x20 != 0 { // write frame
		if f.have && f.hdr[0]&0x20 != 0 {
			addr := uint16(f.hdr[1])<<8 | uint16(f.hdr[2])
			if addr == sockCmd {
				switch b {
				case sockCmdOpen:
					f.status = sockStatusInit
				case sockCmdListen:
					f.status = sockStatusListen
				case sockCmdConnect:
					f.status = sockStatusEstablished
				case sockCmdClose:
					f.status = sockStatusClosed
				}
			}
		}
		return 0, nil
	}
	return f.read(), nil
}

func (f *fakeSPI) read() byte {
	addr := uint16(f.hdr[1])<<8 | uint16(f.hdr[2])
	f.pos++
	switch addr {
	case sockRXRecvSize:
		if f.pos == 1 {
			f.rxSizeNow = 0
			if len(f.rxSizes) > 0 {
				f.rxSizeNow = f.rxSizes[0]
				f.rxSizes = f.rxSizes[1:]
			}
			return byte(f.rxSizeNow >> 8)
		}
		return byte(f.rxSizeNow)
	case sockStatus:
		return f.status
	case sockInt:
		return f.irq
	}
	return 0
}

type fakePin struct{}

func (fakePin) Set(bool) {}

// TestRecvClosedAfterSendAcknowledgedDisconnect: Sn_IR.DISCON is cleared by the
// SEND_OK acknowledgement, so a later Recv must read the socket status instead
// of waiting for an interrupt that will never come again.
func TestRecvClosedAfterSendAcknowledgedDisconnect(t *testing.T) {
	bus := &fakeSPI{status: sockStatusCloseWait}
	d := New(bus, fakePin{})
	err := d.Configure(Config{
		MAC:        net.HardwareAddr{2, 0, 0, 0, 0, 1},
		IP:         netip.MustParseAddr("10.0.0.2"),
		SubnetMask: netip.MustParseAddr("255.255.255.0"),
		Gateway:    netip.MustParseAddr("10.0.0.1"),
		MaxSockets: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	fd, err := d.Socket(netdev.AF_INET, netdev.SOCK_STREAM, netdev.IPPROTO_TCP)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Recv(fd, make([]byte, 8), 0, time.Now().Add(-time.Second)); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("Recv error = %v, want net.ErrClosed", err)
	}
}

// A peer can put its last payload and FIN in one segment. The model keeps the
// bytes in Sn_RX_RSR and reports RECV|DISCON, so the close must not discard
// them.
func TestRecvDrainsPayloadBeforeDisconnect(t *testing.T) {
	bus := &fakeSPI{
		status:  sockStatusEstablished,
		rxSizes: []uint16{0, 4},
		irq:     sockIntReceive | sockIntDisconnect,
	}
	d := New(bus, fakePin{})
	if err := d.Configure(Config{
		MAC:        net.HardwareAddr{2, 0, 0, 0, 0, 1},
		IP:         netip.MustParseAddr("10.0.0.2"),
		SubnetMask: netip.MustParseAddr("255.255.255.0"),
		Gateway:    netip.MustParseAddr("10.0.0.1"),
		MaxSockets: 1,
	}); err != nil {
		t.Fatal(err)
	}
	fd, err := d.Socket(netdev.AF_INET, netdev.SOCK_STREAM, netdev.IPPROTO_TCP)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 8)
	if n, err := d.Recv(fd, buf, 0, time.Now().Add(time.Second)); err != nil {
		t.Fatalf("Recv error = %v, want the buffered payload", err)
	} else if n != 4 {
		t.Fatalf("Recv returned %d bytes, want 4", n)
	}
	if _, err := d.Recv(fd, buf, 0, time.Now().Add(time.Second)); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("Recv after drain = %v, want net.ErrClosed", err)
	}
}

// The accepted TCP socket must remember the listener's protocol so Recv does
// not treat it as an unknown (0) mode.
func TestAcceptInheritsListenerProtocol(t *testing.T) {
	bus := &fakeSPI{status: sockStatusEstablished}
	d := New(bus, fakePin{})
	if err := d.Configure(Config{
		MAC:        net.HardwareAddr{2, 0, 0, 0, 0, 1},
		IP:         netip.MustParseAddr("10.0.0.2"),
		SubnetMask: netip.MustParseAddr("255.255.255.0"),
		Gateway:    netip.MustParseAddr("10.0.0.1"),
		MaxSockets: 2,
	}); err != nil {
		t.Fatal(err)
	}
	fd, err := d.Socket(netdev.AF_INET, netdev.SOCK_STREAM, netdev.IPPROTO_TCP)
	if err != nil {
		t.Fatal(err)
	}
	csfd, _, err := d.Accept(fd)
	if err != nil {
		t.Fatal(err)
	}
	if got := d.sockets[csfd].protocol; got != 1 {
		t.Fatalf("accepted socket protocol = %d, want TCP", got)
	}
}
