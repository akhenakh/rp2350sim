//go:build !js

package cyw43439

import (
	"encoding/binary"
	"testing"
)

func udpIPv4(srcIP, dstIP [4]byte, srcPort, dstPort uint16, payload []byte) []byte {
	udp := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint16(udp[0:], srcPort)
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
	return ip
}

// TestNTPPassthrough: with the option off the virtual AP answers NTP; with it
// on the packet falls through to the gVisor UDP NAT.
func TestNTPPassthrough(t *testing.T) {
	packet := udpIPv4([4]byte{10, 0, 2, 15}, [4]byte{10, 0, 2, 2}, 40000, 123, make([]byte, 48))

	d, n := newTestNetwork(t, &NetConfig{NTPPassthrough: true})
	if n.handleUDPFrame(packet) {
		t.Fatal("NTP was answered locally with passthrough enabled")
	}
	if len(d.queue) != 0 {
		t.Fatalf("passthrough queued %d frames", len(d.queue))
	}

	d, n = newTestNetwork(t, &NetConfig{})
	if !n.handleUDPFrame(packet) {
		t.Fatal("NTP was not answered locally by default")
	}
	if len(d.queue) != 1 {
		t.Fatalf("local NTP queued %d replies, want 1", len(d.queue))
	}
}
