//go:build !js

package cyw43439

import (
	"encoding/binary"
	"net"
	"testing"
)

func arpReplyMAC(t *testing.T, d *Device) [6]byte {
	t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.queue) == 0 {
		t.Fatal("no ARP reply queued")
	}
	frame := d.queue[0][sdpcmHeaderLen+4:]
	return [6]byte(frame[14+8 : 14+14])
}

// TestARPOnLinkHostUsesItsOwnMAC: a DNS server on another LAN address answers
// ARP with its own MAC, while the gateway keeps the AP's MAC.
func TestARPOnLinkHostUsesItsOwnMAC(t *testing.T) {
	cfg := &NetConfig{DNSIPs: [][4]byte{{10, 0, 2, 4}, {10, 0, 2, 3}}}
	d, n := newTestNetwork(t, cfg)
	src := [6]byte{2, 0, 0, 0, 0, 1}

	lanIP := [4]byte{10, 0, 2, 4}
	n.handleARP(arpRequest(lanIP), src)
	mac := arpReplyMAC(t, d)
	if mac == cfg.APMAC {
		t.Fatal("on-link host answered ARP with the AP MAC")
	}
	if mac != cfg.LanMACs[lanIP] {
		t.Fatalf("on-link host MAC = %v, want %v", mac, cfg.LanMACs[lanIP])
	}

	d.queue = nil
	n.handleARP(arpRequest([4]byte{10, 0, 2, 2}), src)
	if mac := arpReplyMAC(t, d); mac != cfg.APMAC {
		t.Fatalf("gateway MAC = %v, want the AP MAC", mac)
	}
}

func guestUDPFrame(dstMAC, srcMAC [6]byte, srcIP, dstIP [4]byte, dstPort uint16, payload []byte) []byte {
	udp := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint16(udp[0:], 40000)
	binary.BigEndian.PutUint16(udp[2:], dstPort)
	binary.BigEndian.PutUint16(udp[4:], uint16(len(udp)))
	copy(udp[8:], payload)

	ip := make([]byte, 20+len(udp))
	ip[0] = 0x45
	binary.BigEndian.PutUint16(ip[2:], uint16(len(ip)))
	ip[8] = 64
	ip[9] = udpProto
	copy(ip[12:16], srcIP[:])
	copy(ip[16:20], dstIP[:])
	copy(ip[20:], udp)

	frame := make([]byte, 14+len(ip))
	copy(frame[0:6], dstMAC[:])
	copy(frame[6:12], srcMAC[:])
	frame[12] = 0x08
	frame[13] = 0x00
	copy(frame[14:], ip)
	return frame
}

// TestNoHairpinDropsFrameSentToTheAP: a stack that sends everything to the
// gateway MAC cannot reach another on-link host when the bridge does not
// hairpin, but reaches it through the host's own MAC.
func TestNoHairpinDropsFrameSentToTheAP(t *testing.T) {
	cfg := &NetConfig{
		DNSIPs:    [][4]byte{{10, 0, 2, 4}, {10, 0, 2, 3}},
		Hosts:     map[string][]net.IP{"pool.test": {net.IPv4(10, 0, 2, 10)}},
		NoHairpin: true,
	}
	d, n := newTestNetwork(t, cfg)
	guestMAC := d.cfg.MAC // station MAC is not needed by the parser
	guestIP := [4]byte{10, 0, 2, 15}
	server := [4]byte{10, 0, 2, 4}
	query := dnsQuery(3, "pool.test", 1)

	n.handleFrame(guestUDPFrame(cfg.APMAC, guestMAC, guestIP, server, 53, query))
	if len(d.queue) != 0 {
		t.Fatal("frame to the AP MAC was hairpinned to the on-link host")
	}

	n.handleFrame(guestUDPFrame(cfg.LanMACs[server], guestMAC, guestIP, server, 53, query))
	if len(d.queue) != 1 {
		t.Fatalf("frame to the host MAC queued %d replies, want 1", len(d.queue))
	}
}
