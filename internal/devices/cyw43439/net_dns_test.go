//go:build !js

package cyw43439

import (
	"encoding/binary"
	"net"
	"strings"
	"testing"
	"time"
)

func newTestNetwork(t *testing.T, cfg *NetConfig) (*Device, *network) {
	t.Helper()
	cfg.defaults()
	d := newDevice(&fakeBus{}, Config{Network: cfg})
	d.linkUp = true
	n := &network{d: d, cfg: cfg, log: discardLogger, netLog: discardLogger}
	d.hostNet = n
	return d, n
}

func dnsQuery(id uint16, name string, qtype uint16) []byte {
	q := make([]byte, 12)
	binary.BigEndian.PutUint16(q[0:], id)
	binary.BigEndian.PutUint16(q[2:], 0x0100) // RD
	binary.BigEndian.PutUint16(q[4:], 1)      // QDCOUNT
	for label := range strings.SplitSeq(name, ".") {
		q = append(q, byte(len(label)))
		q = append(q, label...)
	}
	q = append(q, 0)
	q = binary.BigEndian.AppendUint16(q, qtype)
	q = binary.BigEndian.AppendUint16(q, 1) // IN
	return q
}

type dnsReply struct {
	id      uint16
	rcode   uint16
	answers []net.IP
}

func parseDNSReply(t *testing.T, d *Device) dnsReply {
	t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.queue) == 0 {
		t.Fatal("no DNS reply queued")
	}
	pkt := d.queue[0]
	frame := pkt[sdpcmHeaderLen+4:]
	if len(frame) < 14+20+8 {
		t.Fatalf("reply frame is %d bytes", len(frame))
	}
	udp := frame[14+20:]
	p := udp[8:]
	if len(p) < 12 {
		t.Fatalf("DNS payload is %d bytes", len(p))
	}
	var out dnsReply
	out.id = binary.BigEndian.Uint16(p[0:])
	out.rcode = binary.BigEndian.Uint16(p[2:]) & 0xF
	an := int(binary.BigEndian.Uint16(p[6:]))
	off := 12
	for off < len(p) && p[off] != 0 {
		off += int(p[off]) + 1
	}
	off += 1 + 4 // root label + qtype/qclass
	for range an {
		if off+12 > len(p) {
			t.Fatalf("truncated answer at %d", off)
		}
		// Name is a compression pointer in the replies this model builds.
		off += 2
		typ := binary.BigEndian.Uint16(p[off:])
		class := binary.BigEndian.Uint16(p[off+2:])
		rdlen := int(binary.BigEndian.Uint16(p[off+8:]))
		off += 10
		if off+rdlen > len(p) {
			t.Fatalf("truncated rdata at %d", off)
		}
		if typ == 1 && class == 1 && rdlen == 4 {
			out.answers = append(out.answers, net.IPv4(p[off], p[off+1], p[off+2], p[off+3]))
		}
		off += rdlen
	}
	return out
}

// TestDNSReturnsAllRecords: a resolver answer with four A records must reach
// firmware as four records in the resolver's order. Returning only the first
// hides stacks that size their answer buffer for one address.
func TestDNSReturnsAllRecords(t *testing.T) {
	pool := []net.IP{
		net.IPv4(10, 0, 2, 10), net.IPv4(10, 0, 2, 11),
		net.IPv4(10, 0, 2, 12), net.IPv4(10, 0, 2, 13),
	}
	cfg := &NetConfig{Hosts: map[string][]net.IP{"pool.test": pool}}
	d, n := newTestNetwork(t, cfg)

	n.handleDNS([4]byte{10, 0, 2, 15}, 41000, cfg.DNSIP, 53, dnsQuery(0x1234, "pool.test", 1))
	reply := parseDNSReply(t, d)
	if reply.id != 0x1234 || reply.rcode != 0 {
		t.Fatalf("id=%#x rcode=%d", reply.id, reply.rcode)
	}
	if len(reply.answers) != len(pool) {
		t.Fatalf("answers = %v, want %v", reply.answers, pool)
	}
	for i := range pool {
		if !reply.answers[i].Equal(pool[i]) {
			t.Fatalf("answer %d = %v, want %v", i, reply.answers[i], pool[i])
		}
	}
}

// TestDNSNoDataForMissingFamily: a name that resolved but has no record of the
// requested type is NODATA (rcode 0, no answers), not NXDOMAIN.
func TestDNSNoDataForMissingFamily(t *testing.T) {
	cfg := &NetConfig{Hosts: map[string][]net.IP{"v4.test": {net.IPv4(10, 0, 2, 10)}}}
	d, n := newTestNetwork(t, cfg)

	n.handleDNS([4]byte{10, 0, 2, 15}, 41000, cfg.DNSIP, 53, dnsQuery(7, "v4.test", 28))
	reply := parseDNSReply(t, d)
	if reply.rcode != 0 || len(reply.answers) != 0 {
		t.Fatalf("AAAA for an IPv4-only name: rcode=%d answers=%v", reply.rcode, reply.answers)
	}
}

// TestDNSRotateConfiguredPool: dns_rotate rotates a configured pool by one
// answer per query.
func TestDNSRotateConfiguredPool(t *testing.T) {
	cfg := &NetConfig{
		Hosts: map[string][]net.IP{"pool.test": {
			net.IPv4(10, 0, 2, 10), net.IPv4(10, 0, 2, 11),
		}},
		DNSRotate: true,
	}
	d, n := newTestNetwork(t, cfg)

	n.handleDNS([4]byte{10, 0, 2, 15}, 41000, cfg.DNSIP, 53, dnsQuery(1, "pool.test", 1))
	first := parseDNSReply(t, d).answers
	d.queue = nil
	n.handleDNS([4]byte{10, 0, 2, 15}, 41000, cfg.DNSIP, 53, dnsQuery(2, "pool.test", 1))
	second := parseDNSReply(t, d).answers

	if !first[0].Equal(net.IPv4(10, 0, 2, 10)) || !second[0].Equal(net.IPv4(10, 0, 2, 11)) {
		t.Fatalf("rotation: first=%v second=%v", first, second)
	}
	if len(first) != 2 || len(second) != 2 {
		t.Fatalf("rotation lost records: %v / %v", first, second)
	}
}

// TestDNSFaultModes: drop sends nothing, servfail and nxdomain carry their
// RCODE, and a delay holds the answer until virtual time reaches it.
func TestDNSFaultModes(t *testing.T) {
	hosts := map[string][]net.IP{"pool.test": {net.IPv4(10, 0, 2, 10)}}
	for _, tc := range []struct {
		fault DNSFault
		rcode uint16
		reply bool
	}{
		{DNSFault{Mode: "drop"}, 0, false},
		{DNSFault{Mode: "servfail"}, 2, true},
		{DNSFault{Mode: "nxdomain"}, 3, true},
	} {
		cfg := &NetConfig{Hosts: hosts}
		cfg.defaults()
		cfg.DNSFaults = map[[4]byte]DNSFault{cfg.DNSIP: tc.fault}
		d, n := newTestNetwork(t, cfg)
		n.handleDNS([4]byte{10, 0, 2, 15}, 41000, cfg.DNSIP, 53, dnsQuery(1, "pool.test", 1))
		if !tc.reply {
			if len(d.queue) != 0 {
				t.Fatalf("%s: reply was sent", tc.fault.Mode)
			}
			continue
		}
		if got := parseDNSReply(t, d).rcode; got != tc.rcode {
			t.Fatalf("%s: rcode = %d, want %d", tc.fault.Mode, got, tc.rcode)
		}
	}

	cfg := &NetConfig{Hosts: hosts}
	cfg.defaults()
	cfg.DNSFaults = map[[4]byte]DNSFault{cfg.DNSIP: {Mode: "delay", Delay: 2 * time.Second}}
	d, n := newTestNetwork(t, cfg)
	d.nowMicros.Store(1000)
	n.handleDNS([4]byte{10, 0, 2, 15}, 41000, cfg.DNSIP, 53, dnsQuery(9, "pool.test", 1))
	if len(d.queue) != 0 {
		t.Fatal("delay fault replied immediately")
	}
	n.drainDelayedDNS(1000 + 1_999_000)
	if len(d.queue) != 0 {
		t.Fatal("delay fault replied early")
	}
	n.drainDelayedDNS(1000 + 2_000_000)
	if got := parseDNSReply(t, d).rcode; got != 0 {
		t.Fatalf("delayed reply rcode = %d", got)
	}
}
