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
	rxSize uint16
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
			return byte(f.rxSize >> 8)
		}
		return byte(f.rxSize)
	case sockStatus:
		return f.status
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
