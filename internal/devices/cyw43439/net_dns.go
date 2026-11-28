//go:build !js

package cyw43439

import (
	"encoding/binary"
	"log/slog"
	"net"
	"strings"
	"time"
)

// DNS resolver for the virtual AP. Board hosts win and are answered on the
// emulator thread without touching the host resolver; other names are
// resolved in the background so the emulator never blocks. Every A/AAAA
// record the resolver returns is included, in its order.

// pendingDNS is a query waiting for a delay fault's virtual deadline.
type pendingDNS struct {
	at       uint64 // virtual microseconds
	srcIP    [4]byte
	srcPort  uint16
	server   [4]byte
	id       uint16
	qclass   uint16
	qtype    uint16
	question []byte
	name     string
}

func (n *network) handleDNS(srcIP [4]byte, srcPort uint16, dstIP [4]byte, dstPort uint16, p []byte) {
	if len(p) < 12 {
		return
	}
	id := binary.BigEndian.Uint16(p)
	flags := binary.BigEndian.Uint16(p[2:])
	if flags&0x8000 != 0 || binary.BigEndian.Uint16(p[4:]) != 1 {
		return
	}
	name, off, ok := dnsName(p, 12)
	if !ok || off+4 > len(p) {
		return
	}
	qtype := binary.BigEndian.Uint16(p[off:])
	qclass := binary.BigEndian.Uint16(p[off+2:])
	question := append([]byte(nil), p[12:off+4]...)
	server := dstIP
	if n.d.debug {
		n.log.Debug("cyw43439 dns", slog.String("name", name), slog.Int("type", int(qtype)))
	}
	if fault, ok := n.cfg.DNSFaults[server]; ok {
		switch fault.Mode {
		case "drop":
			n.netLog.Warn("dns drop", "server", net.IP(server[:]).String(), "name", name)
			return
		case "servfail":
			n.netLog.Warn("dns servfail", "server", net.IP(server[:]).String(), "name", name)
			n.sendDNS(srcIP, srcPort, server, id, qclass, qtype, question, nil, 2)
			return
		case "nxdomain":
			n.netLog.Info("dns nxdomain", "server", net.IP(server[:]).String(), "name", name)
			n.sendDNS(srcIP, srcPort, server, id, qclass, qtype, question, nil, 3)
			return
		case "delay":
			n.enqueueDNS(fault.Delay, name, srcIP, srcPort, server, id, qclass, qtype, question)
			return
		}
	}
	n.answerDNS(name, srcIP, srcPort, server, id, qclass, qtype, question)
}

// enqueueDNS holds a query until its virtual deadline. A non-positive delay
// answers immediately.
func (n *network) enqueueDNS(delay time.Duration, name string, srcIP [4]byte, srcPort uint16, server [4]byte, id, qclass, qtype uint16, question []byte) {
	if delay <= 0 {
		n.answerDNS(name, srcIP, srcPort, server, id, qclass, qtype, question)
		return
	}
	p := pendingDNS{
		at:       n.d.nowMicros.Load() + uint64(delay/time.Microsecond),
		srcIP:    srcIP,
		srcPort:  srcPort,
		server:   server,
		id:       id,
		qclass:   qclass,
		qtype:    qtype,
		question: question,
		name:     name,
	}
	n.mu.Lock()
	if !n.done {
		n.pendingDNS = append(n.pendingDNS, p)
	}
	n.mu.Unlock()
	if n.d.debug {
		n.log.Debug("cyw43439 dns delay", slog.String("name", name), slog.Duration("delay", delay))
	}
}

// drainDelayedDNS answers every query whose delay has expired. It runs from
// the 100 us network tick on the emulator thread.
func (n *network) drainDelayedDNS(micros uint64) {
	n.mu.Lock()
	var due []pendingDNS
	keep := n.pendingDNS[:0]
	for _, p := range n.pendingDNS {
		if p.at <= micros {
			due = append(due, p)
		} else {
			keep = append(keep, p)
		}
	}
	n.pendingDNS = keep
	n.mu.Unlock()
	for _, p := range due {
		n.netLog.Info("dns delayed reply", "server", net.IP(p.server[:]).String(), "name", p.name)
		n.answerDNS(p.name, p.srcIP, p.srcPort, p.server, p.id, p.qclass, p.qtype, p.question)
	}
}

// answerDNS resolves a name (board map first, host resolver otherwise) and
// sends every matching record.
func (n *network) answerDNS(name string, srcIP [4]byte, srcPort uint16, server [4]byte, id, qclass, qtype uint16, question []byte) {
	if ips, configured := n.cfg.Hosts[name]; configured {
		n.replyDNS(name, srcIP, srcPort, server, id, qclass, qtype, question, n.rotateHost(name, ips))
		return
	}
	go func() {
		ips := n.resolveHost(name)
		// The radio may have been closed or rebuilt while the host resolver
		// ran; a late answer must not enter the new session.
		n.mu.Lock()
		done := n.done
		n.mu.Unlock()
		if done {
			return
		}
		n.replyDNS(name, srcIP, srcPort, server, id, qclass, qtype, question, ips)
	}()
}

// rotateHost advances a configured name's round-robin cursor. Resolver answers
// are left in the host resolver's order.
func (n *network) rotateHost(name string, ips []net.IP) []net.IP {
	if !n.cfg.DNSRotate || len(ips) < 2 {
		return ips
	}
	n.mu.Lock()
	if n.dnsRot == nil {
		n.dnsRot = map[string]int{}
	}
	i := n.dnsRot[name]
	n.dnsRot[name] = (i + 1) % len(ips)
	n.mu.Unlock()
	if i == 0 {
		return ips
	}
	out := make([]net.IP, 0, len(ips))
	out = append(out, ips[i:]...)
	return append(out, ips[:i]...)
}

// replyDNS builds one response with every answer of the requested type. A name
// that resolved but has no record of that type is NODATA (rcode 0, no
// answers), not NXDOMAIN.
func (n *network) replyDNS(name string, srcIP [4]byte, srcPort uint16, server [4]byte, id, qclass, qtype uint16, question []byte, ips []net.IP) {
	answers := dnsAnswers(qtype, ips)
	rcode := uint16(0)
	if len(ips) == 0 {
		rcode = 3 // NXDOMAIN
	}
	switch {
	case rcode != 0:
		n.netLog.Info("dns", "name", name, "result", "nxdomain")
	case len(answers) == 0:
		n.netLog.Info("dns", "name", name, "result", "nodata")
	default:
		attrs := []any{"name", name, "ip", ips[0].String(), "answers", len(answers)}
		if len(ips) > 1 {
			attrs = append(attrs, "all", ipStrings(ips))
		}
		n.netLog.Info("dns", attrs...)
	}
	n.sendDNS(srcIP, srcPort, server, id, qclass, qtype, question, answers, rcode)
}

// sendDNS frames one response. answers is the encoded rdata list.
func (n *network) sendDNS(srcIP [4]byte, srcPort uint16, server [4]byte, id, qclass, qtype uint16, question []byte, answers [][]byte, rcode uint16) {
	resp := dnsResponse(id, qclass, qtype, question, answers, rcode)
	frame := n.udpFrame(n.d.cfg.MAC, server, srcIP, 53, srcPort, resp)
	n.d.queueDataFrame(frame)
}

func ipStrings(ips []net.IP) []string {
	out := make([]string, len(ips))
	for i, ip := range ips {
		out[i] = ip.String()
	}
	return out
}

// dnsAnswers filters the resolver's addresses to the query type, preserving
// the resolver's order.
func dnsAnswers(qtype uint16, ips []net.IP) [][]byte {
	var out [][]byte
	for _, ip := range ips {
		switch qtype {
		case 1:
			if v4 := ip.To4(); v4 != nil {
				out = append(out, append([]byte(nil), v4...))
			}
		case 28:
			if ip.To4() == nil && ip.To16() != nil {
				out = append(out, append([]byte(nil), ip.To16()...))
			}
		}
	}
	return out
}

func dnsName(msg []byte, off int) (string, int, bool) {
	var b strings.Builder
	for {
		if off >= len(msg) {
			return "", 0, false
		}
		l := int(msg[off])
		off++
		if l == 0 {
			return b.String(), off, true
		}
		if l&0xc0 != 0 || off+l > len(msg) {
			return "", 0, false
		}
		if b.Len() > 0 {
			b.WriteByte('.')
		}
		b.Write(msg[off : off+l])
		off += l
		if b.Len() > 255 {
			return "", 0, false
		}
	}
}

func dnsResponse(id, qclass, qtype uint16, question []byte, answers [][]byte, rcode uint16) []byte {
	out := make([]byte, 12, 12+len(question)+len(answers)*16)
	binary.BigEndian.PutUint16(out[0:], id)
	binary.BigEndian.PutUint16(out[2:], 0x8180|rcode) // QR, RD, RA
	binary.BigEndian.PutUint16(out[4:], 1)            // QDCOUNT
	binary.BigEndian.PutUint16(out[6:], uint16(len(answers)))
	out = append(out, question...)
	for _, answer := range answers {
		out = append(out,
			0xc0, 0x0c, // name pointer to offset 12
			byte(qtype>>8), byte(qtype),
			byte(qclass>>8), byte(qclass),
			0, 0, 0, 60, // TTL
			byte(len(answer)>>8), byte(len(answer)),
		)
		out = append(out, answer...)
	}
	return out
}
