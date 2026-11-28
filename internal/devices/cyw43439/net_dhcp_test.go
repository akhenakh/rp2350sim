//go:build !js

package cyw43439

import (
	"encoding/binary"
	"net"
	"testing"
)

func dhcpDiscover(xid uint32) []byte {
	p := make([]byte, dhcpMinLen+4)
	p[0] = 1 // BOOTREQUEST
	binary.BigEndian.PutUint32(p[4:], xid)
	copy(p[28:34], []byte{2, 0, 0, 0, 0, 1})
	p[236], p[237], p[238], p[239] = 0x63, 0x82, 0x53, 0x63
	p[240], p[241], p[242] = 53, 1, 1 // DHCPDISCOVER
	p[243] = 255
	return p
}

func dhcpOption(t *testing.T, payload []byte, code byte) []byte {
	t.Helper()
	if len(payload) < dhcpMinLen {
		t.Fatalf("DHCP payload is %d bytes", len(payload))
	}
	for i := dhcpMinLen; i < len(payload); {
		c := payload[i]
		if c == 255 {
			return nil
		}
		if c == 0 {
			i++
			continue
		}
		if i+1 >= len(payload) {
			break
		}
		l := int(payload[i+1])
		if i+2+l > len(payload) {
			break
		}
		if c == code {
			return payload[i+2 : i+2+l]
		}
		i += 2 + l
	}
	return nil
}

// TestDHCPOption6ListsEveryServer: option 6 carries the whole configured DNS
// list, and a server other than the gateway can come first.
func TestDHCPOption6ListsEveryServer(t *testing.T) {
	cfg := &NetConfig{DNSIPs: [][4]byte{{10, 0, 2, 4}, {10, 0, 2, 3}}}
	d, n := newTestNetwork(t, cfg)

	n.handleDHCP([4]byte{}, 68, [4]byte{255, 255, 255, 255}, 67, dhcpDiscover(0x11223344))
	if len(d.queue) == 0 {
		t.Fatal("no DHCP reply queued")
	}
	frame := d.queue[0][sdpcmHeaderLen+4:]
	p := frame[14+20+8:]
	got := dhcpOption(t, p, 6)
	want := []byte{10, 0, 2, 4, 10, 0, 2, 3}
	if len(got) != len(want) {
		t.Fatalf("option 6 = %v, want %v", net.IP(got), net.IP(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("option 6 = %v, want %v", net.IP(got), net.IP(want))
		}
	}
	if cfg.DNSIP != ([4]byte{10, 0, 2, 4}) {
		t.Fatalf("default DNSIP = %v, want the first server", net.IP(cfg.DNSIP[:]))
	}
}
