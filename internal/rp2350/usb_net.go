package rp2350

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
)

// usbNetKind selects the CDC networking protocol carried over the bulk pair.
type usbNetKind uint8

const (
	usbNetNone usbNetKind = iota
	usbNetNCM
	usbNetECM
)

func (k usbNetKind) String() string {
	switch k {
	case usbNetNCM:
		return "ncm"
	case usbNetECM:
		return "ecm"
	}
	return ""
}

const (
	usbNthsig      = 0x484D434E // NTH16_SIGNATURE
	usbNdpsig0     = 0x304D434E // NDP16_SIGNATURE_NCM0
	usbNdpsig1     = 0x314D434E // NDP16_SIGNATURE_NCM1
	usbNetPort     = 40000
	usbHTTPPort    = 80
	usbNetRetries  = 4
	usbNetTimeout  = 50  // ms per request
	usbNetHTTPWait = 150 // ms after the TCP handshake to finish the response
)

type usbNetPhase uint8

const (
	netPhaseIdle usbNetPhase = iota
	netPhaseDHCPDiscover
	netPhaseDHCPRequest
	netPhaseARP
	netPhaseTCPSyn
	netPhaseTCPData
	netPhaseDone
)

// usbNetHost is a small deterministic USB network client used to validate the
// emulated link end to end: DHCP -> ARP -> TCP SYN -> HTTP GET. It also holds
// the NCM/ECM framing state for the bulk endpoint pair.
type usbNetHost struct {
	active bool
	done   bool
	ok     bool
	phase  usbNetPhase
	kind   usbNetKind

	inEP  int
	outEP int

	inBuf  []byte
	inWant int

	outPending []byte
	outNeedZLP bool
	txQueue    [][]byte

	hostMAC [6]byte
	devMAC  [6]byte
	ip      [4]byte
	mask    [4]byte
	router  [4]byte
	dns     [4]byte
	target  [4]byte
	server  [4]byte

	dhcpOffered [4]byte
	dhcpMask    [4]byte
	dhcpRouter  [4]byte
	dhcpDNS     [4]byte

	xid  uint32
	seq  uint32
	ack  uint32
	ipID uint16

	httpRequest  []byte
	httpResponse []byte
	httpStatus   string

	nextAction uint64
	retries    int

	ntbTxSeq        uint16
	ntbInMax        uint32
	ntbOutMax       uint32
	ntbOutDatagrams uint16
}

// logNetParams logs the NTB parameters returned by NCM_GET_NTB_PARAMETERS.
func (u *usbBlock) logNetParams() {
	if len(u.netParams) < 28 {
		u.chip.Logger.Debug("usb ncm parameters truncated", slog.Int("bytes", len(u.netParams)))
		return
	}
	p := u.netParams
	u.netNtbInMax = binary.LittleEndian.Uint32(p[4:])
	u.netNtbOutMax = binary.LittleEndian.Uint32(p[16:])
	u.netNtbOutDatagrams = binary.LittleEndian.Uint16(p[26:])
	u.chip.Logger.Debug("usb ncm parameters",
		slog.Int("formats", int(binary.LittleEndian.Uint16(p[2:]))),
		slog.Uint64("in_max", uint64(u.netNtbInMax)),
		slog.Uint64("out_max", uint64(u.netNtbOutMax)),
		slog.Int("out_max_datagrams", int(u.netNtbOutDatagrams)))
}

func (u *usbBlock) startNet(c *Chip) {
	u.net = usbNetHost{
		active:  true,
		phase:   netPhaseDHCPDiscover,
		kind:    u.netKind,
		inEP:    u.netIn,
		outEP:   u.netOut,
		hostMAC: [6]byte{0x02, 0x00, 0x23, 0x50, 0x00, 0x01},
		xid:     0x52350001,
		ipID:    1,
	}
	if u.netKind == usbNetNCM {
		u.net.ntbInMax = u.netNtbInMax
		u.net.ntbOutMax = u.netNtbOutMax
		u.net.ntbOutDatagrams = u.netNtbOutDatagrams
	}
	u.net.nextAction = c.Cycles
	c.Logger.Debug("usb net start",
		slog.String("kind", u.netKind.String()),
		slog.Int("in_ep", u.netIn), slog.Int("out_ep", u.netOut))
}

func (n *usbNetHost) queueFrame(frame []byte) {
	n.txQueue = append(n.txQueue, append([]byte(nil), frame...))
}

// netStep flushes queued Ethernet frames onto the bulk OUT endpoint and
// advances retry timers. It is called every 64 cycles with the endpoint poll.
func (u *usbBlock) netStep(c *Chip) {
	n := &u.net
	if !n.active || n.done {
		return
	}
	n.flush(u)
	if len(n.outPending) == 0 && len(n.txQueue) == 0 && c.Cycles >= n.nextAction {
		n.act(c)
	}
}

func (n *usbNetHost) flush(u *usbBlock) {
	for {
		if len(n.outPending) > 0 {
			if !u.epOutReady(n.outEP) {
				return
			}
			chunk := min(64, len(n.outPending))
			if !u.sendOUT(n.outEP, n.outPending[:chunk]) {
				return
			}
			n.outPending = n.outPending[chunk:]
			if len(n.outPending) == 0 && chunk == 64 {
				n.outNeedZLP = true
			}
			continue
		}
		if n.outNeedZLP {
			if !u.epOutReady(n.outEP) {
				return
			}
			if !u.sendOUT(n.outEP, nil) {
				return
			}
			n.outNeedZLP = false
			continue
		}
		if len(n.txQueue) == 0 {
			return
		}
		frame := n.txQueue[0]
		n.txQueue = n.txQueue[1:]
		n.outPending = n.encodeTransfer(frame)
	}
}

// encodeTransfer wraps one Ethernet frame in the selected CDC transport.
func (n *usbNetHost) encodeTransfer(frame []byte) []byte {
	if n.kind == usbNetECM {
		return append([]byte(nil), frame...)
	}
	// NCM 16-bit NTB: NTH16 (12 bytes), NDP16 at offset 12, then the
	// 4-byte aligned datagram. One datagram entry plus its terminator makes
	// the NDP 16 bytes long, so the payload starts at offset 28.
	ntb := make([]byte, 28+((len(frame)+3)&^3))
	n.ntbTxSeq++
	binary.LittleEndian.PutUint32(ntb[0:], usbNthsig)
	binary.LittleEndian.PutUint16(ntb[4:], 12)
	binary.LittleEndian.PutUint16(ntb[6:], n.ntbTxSeq)
	binary.LittleEndian.PutUint16(ntb[8:], uint16(len(ntb)))
	binary.LittleEndian.PutUint16(ntb[10:], 12)

	binary.LittleEndian.PutUint32(ntb[12:], usbNdpsig0)
	binary.LittleEndian.PutUint16(ntb[16:], 16)
	binary.LittleEndian.PutUint16(ntb[18:], 0)
	binary.LittleEndian.PutUint16(ntb[20:], 28)
	binary.LittleEndian.PutUint16(ntb[22:], uint16(len(frame)))
	binary.LittleEndian.PutUint16(ntb[24:], 0)
	binary.LittleEndian.PutUint16(ntb[26:], 0)
	copy(ntb[28:], frame)
	return ntb
}

func cycMs(ms int) uint64 { return uint64(ms) * uint64(cyclesPerMicrosecond) * 1000 }

func (n *usbNetHost) act(c *Chip) {
	timeout := cycMs(usbNetTimeout)
	switch n.phase {
	case netPhaseDHCPDiscover:
		if n.retries >= usbNetRetries {
			n.finish(c, false, "dhcp discover timeout")
			return
		}
		n.retries++
		n.nextAction = c.Cycles + timeout
		n.sendDHCP(1)
	case netPhaseDHCPRequest:
		if n.retries >= usbNetRetries {
			n.finish(c, false, "dhcp request timeout")
			return
		}
		n.retries++
		n.nextAction = c.Cycles + timeout
		n.sendDHCP(3)
	case netPhaseARP:
		if n.retries >= usbNetRetries {
			n.finish(c, false, "arp timeout")
			return
		}
		n.retries++
		n.nextAction = c.Cycles + timeout
		n.sendARPRequest()
	case netPhaseTCPSyn:
		if n.retries >= usbNetRetries*2 {
			n.finish(c, false, "tcp syn timeout")
			return
		}
		n.retries++
		n.nextAction = c.Cycles + timeout
		n.seq = 1000 + uint32(n.retries)*2
		n.sendTCPSegment(0x02, nil)
	case netPhaseTCPData:
		if c.Cycles >= n.nextAction {
			if len(n.httpResponse) > 0 {
				if n.httpStatus == "" {
					if idx := bytes.Index(n.httpResponse, []byte("\r\n")); idx > 0 {
						n.httpStatus = strings.TrimSpace(string(n.httpResponse[:idx]))
					}
				}
				n.finishHTTP(c)
			} else {
				n.finish(c, false, "http timeout")
			}
		}
	}
}

func (n *usbNetHost) finish(c *Chip, ok bool, why string) {
	if n.done {
		return
	}
	n.done = true
	n.ok = ok
	attrs := []any{
		slog.String("kind", n.kind.String()),
		slog.Bool("ok", n.ok),
		slog.String("mac", macString(n.hostMAC)),
		slog.String("ip", ipString(n.ip)),
		slog.String("mask", ipString(n.mask)),
		slog.String("router", ipString(n.router)),
		slog.String("dns", ipString(n.dns)),
		slog.String("target", ipString(n.target)),
		slog.Bool("arp", n.devMAC != [6]byte{}),
		slog.String("http_status", n.httpStatus),
		slog.Int("http_bytes", len(n.httpResponse)),
	}
	if why != "" {
		attrs = append(attrs, slog.String("error", why))
	}
	c.Logger.Info("usb net", attrs...)
	n.active = false
}

func (n *usbNetHost) finishHTTP(c *Chip) {
	n.finish(c, true, "")
}

func ipString(ip [4]byte) string {
	return fmt.Sprintf("%d.%d.%d.%d", ip[0], ip[1], ip[2], ip[3])
}

func macString(mac [6]byte) string {
	return fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x", mac[0], mac[1], mac[2], mac[3], mac[4], mac[5])
}

func (n *usbNetHost) sendDHCP(msgType byte) {
	dhcp := make([]byte, 240)
	dhcp[0] = 1 // BOOTREQUEST
	dhcp[1] = 1 // Ethernet
	dhcp[2] = 6 // MAC length
	binary.BigEndian.PutUint32(dhcp[4:], n.xid)
	binary.BigEndian.PutUint16(dhcp[10:], 0x8000) // request broadcast replies
	copy(dhcp[28:], n.hostMAC[:])
	copy(dhcp[236:], []byte{0x63, 0x82, 0x53, 0x63})
	dhcp = append(dhcp, 53, 1, msgType)
	if msgType == 3 {
		dhcp = append(dhcp, 50, 4)
		dhcp = append(dhcp, n.dhcpOffered[:]...)
		server := n.server
		if server == ([4]byte{}) {
			server = [4]byte{192, 168, 7, 1}
		}
		dhcp = append(dhcp, 54, 4)
		dhcp = append(dhcp, server[:]...)
	}
	dhcp = append(dhcp, 55, 3, 1, 3, 6)
	dhcp = append(dhcp, 255)
	udp := makeUDP(68, 67, dhcp)
	ip := buildIPv4([4]byte{}, [4]byte{255, 255, 255, 255}, 17, udp)
	frame := makeEth([6]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}, n.hostMAC, 0x0800, ip)
	n.queueFrame(frame)
}

func (n *usbNetHost) sendARPRequest() {
	arp := make([]byte, 28)
	binary.BigEndian.PutUint16(arp[0:], 1)      // Ethernet
	binary.BigEndian.PutUint16(arp[2:], 0x0800) // IPv4
	arp[4] = 6
	arp[5] = 4
	binary.BigEndian.PutUint16(arp[6:], 1) // request
	copy(arp[8:], n.hostMAC[:])
	copy(arp[14:], n.ip[:])
	copy(arp[24:], n.target[:])
	frame := makeEth([6]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}, n.hostMAC, 0x0806, arp)
	n.queueFrame(frame)
}

func (n *usbNetHost) sendTCPSegment(flags byte, payload []byte) {
	tcp := make([]byte, 20+len(payload))
	binary.BigEndian.PutUint16(tcp[0:], usbNetPort)
	binary.BigEndian.PutUint16(tcp[2:], usbHTTPPort)
	binary.BigEndian.PutUint32(tcp[4:], n.seq)
	binary.BigEndian.PutUint32(tcp[8:], n.ack)
	tcp[12] = 5 << 4
	tcp[13] = flags
	binary.BigEndian.PutUint16(tcp[14:], 65535)
	copy(tcp[20:], payload)
	binary.BigEndian.PutUint16(tcp[16:], transportChecksum(n.ip, n.target, 6, tcp))
	ip := buildIPv4(n.ip, n.target, 6, tcp)
	dst := n.devMAC
	if dst == ([6]byte{}) {
		dst = [6]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}
	}
	n.queueFrame(makeEth(dst, n.hostMAC, 0x0800, ip))
}

func makeEth(dst, src [6]byte, etherType uint16, payload []byte) []byte {
	total := max(14+len(payload), 60)
	frame := make([]byte, total)
	copy(frame[0:], dst[:])
	copy(frame[6:], src[:])
	binary.BigEndian.PutUint16(frame[12:], etherType)
	copy(frame[14:], payload)
	return frame
}

func checksum16(b []byte) uint16 {
	var sum uint32
	for i := 0; i+1 < len(b); i += 2 {
		sum += uint32(b[i])<<8 | uint32(b[i+1])
	}
	if len(b)&1 != 0 {
		sum += uint32(b[len(b)-1]) << 8
	}
	for sum>>16 != 0 {
		sum = (sum & 0xffff) + (sum >> 16)
	}
	return ^uint16(sum)
}

func transportChecksum(src, dst [4]byte, proto byte, seg []byte) uint16 {
	pseudo := make([]byte, 12+len(seg))
	copy(pseudo[0:], src[:])
	copy(pseudo[4:], dst[:])
	pseudo[9] = proto
	binary.BigEndian.PutUint16(pseudo[10:], uint16(len(seg)))
	copy(pseudo[12:], seg)
	return checksum16(pseudo)
}

func makeUDP(sport, dport uint16, payload []byte) []byte {
	udp := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint16(udp[0:], sport)
	binary.BigEndian.PutUint16(udp[2:], dport)
	binary.BigEndian.PutUint16(udp[4:], uint16(len(udp)))
	copy(udp[8:], payload)
	return udp
}

func buildIPv4(src, dst [4]byte, proto byte, payload []byte) []byte {
	total := 20 + len(payload)
	ip := make([]byte, total)
	ip[0] = 0x45
	binary.BigEndian.PutUint16(ip[2:], uint16(total))
	binary.BigEndian.PutUint16(ip[4:], 0x1234)
	ip[8] = 64
	ip[9] = proto
	copy(ip[12:], src[:])
	copy(ip[16:], dst[:])
	binary.BigEndian.PutUint16(ip[10:], checksum16(ip[:20]))
	copy(ip[20:], payload)
	return ip
}

// netHandleIN consumes one IN packet (up to 64 bytes) from the network bulk
// endpoint and reassembles a NCM NTB or an ECM Ethernet frame.
func (u *usbBlock) netHandleIN(c *Chip, data []byte) {
	n := &u.net
	if !n.active || n.done {
		return
	}
	if n.kind == usbNetECM {
		if len(data) == 0 {
			if len(n.inBuf) > 0 {
				u.netHandleFrame(c, n.inBuf)
				n.inBuf = n.inBuf[:0]
			}
			return
		}
		n.inBuf = append(n.inBuf, data...)
		if len(data) < 64 {
			u.netHandleFrame(c, n.inBuf)
			n.inBuf = n.inBuf[:0]
		}
		return
	}
	// NCM: the first packet carries the NTH16 header and wBlockLength.
	if len(data) == 0 {
		return
	}
	n.inBuf = append(n.inBuf, data...)
	if n.inWant == 0 && len(n.inBuf) >= 12 {
		n.inWant = int(binary.LittleEndian.Uint16(n.inBuf[8:10]))
		if n.inWant < 16 {
			n.inBuf = n.inBuf[:0]
			n.inWant = 0
			return
		}
	}
	if n.inWant == 0 || len(n.inBuf) < n.inWant {
		if len(data) < 64 && n.inWant == 0 {
			n.inBuf = n.inBuf[:0]
		}
		return
	}
	ntb := append([]byte(nil), n.inBuf[:n.inWant]...)
	n.inBuf = n.inBuf[n.inWant:]
	n.inWant = 0
	if len(n.inBuf) > 0 && n.inBuf[0] != 0 {
		// Should not happen with a valid NCM device; drop stray bytes.
		n.inBuf = n.inBuf[:0]
	}
	u.netHandleNTB(c, ntb)
}

func (u *usbBlock) netHandleNTB(c *Chip, ntb []byte) {
	if len(ntb) < 28 || binary.LittleEndian.Uint32(ntb[0:]) != usbNthsig {
		c.Logger.Debug("usb ncm invalid nth16", slog.Int("bytes", len(ntb)), slog.String("head", fmt.Sprintf("% x", ntb[:min(16, len(ntb))])))
		return
	}
	hdrLen := int(binary.LittleEndian.Uint16(ntb[4:]))
	blockLen := int(binary.LittleEndian.Uint16(ntb[8:]))
	ndpIndex := int(binary.LittleEndian.Uint16(ntb[10:]))
	if hdrLen != 12 || blockLen > len(ntb) || ndpIndex+8 > len(ntb) {
		return
	}
	ndp := ntb[ndpIndex:]
	if binary.LittleEndian.Uint32(ndp[0:]) != usbNdpsig0 && binary.LittleEndian.Uint32(ndp[0:]) != usbNdpsig1 {
		return
	}
	ndpLen := int(binary.LittleEndian.Uint16(ndp[4:]))
	if ndpLen < 16 || ndpIndex+ndpLen > len(ntb) {
		return
	}
	entries := ndp[8 : 8+(ndpLen-8)]
	for i := 0; i+4 <= len(entries); i += 4 {
		idx := int(binary.LittleEndian.Uint16(entries[i:]))
		ln := int(binary.LittleEndian.Uint16(entries[i+2:]))
		if idx == 0 && ln == 0 {
			break
		}
		if idx+ln > len(ntb) {
			return
		}
		u.netHandleFrame(c, ntb[idx:idx+ln])
	}
}

func (u *usbBlock) netHandleFrame(c *Chip, frame []byte) {
	n := &u.net
	if len(frame) < 14 || n.done || !n.active {
		return
	}
	etherType := binary.BigEndian.Uint16(frame[12:])
	switch etherType {
	case 0x0806:
		n.handleARP(c, frame[14:])
	case 0x0800:
		n.handleIPv4(c, frame[14:])
	}
}

func (n *usbNetHost) handleARP(c *Chip, arp []byte) {
	if len(arp) < 28 || binary.BigEndian.Uint16(arp[6:]) != 2 {
		return
	}
	target := [4]byte(arp[24:28])
	sender := [4]byte(arp[14:18])
	if target != n.ip {
		return
	}
	copy(n.devMAC[:], arp[8:14])
	c.Logger.Debug("usb net arp",
		slog.String("peer", ipString(sender)),
		slog.String("mac", macString(n.devMAC)))
	if n.phase == netPhaseARP {
		n.retries = 0
		n.phase = netPhaseTCPSyn
		n.nextAction = c.Cycles
	}
}

func (n *usbNetHost) handleIPv4(c *Chip, ip []byte) {
	if len(ip) < 20 || ip[0]>>4 != 4 {
		return
	}
	ihl := int(ip[0]&0x0f) * 4
	if ihl < 20 || len(ip) < ihl {
		return
	}
	total := int(binary.BigEndian.Uint16(ip[2:4]))
	if total < ihl {
		return
	}
	if total > len(ip) {
		total = len(ip)
	}
	src := [4]byte(ip[12:16])
	dst := [4]byte(ip[16:20])
	payload := ip[ihl:total]
	switch ip[9] {
	case 17:
		n.handleUDP(c, src, dst, payload)
	case 6:
		n.handleTCP(c, src, dst, payload)
	}
}

func (n *usbNetHost) handleUDP(c *Chip, src, dst [4]byte, udp []byte) {
	if len(udp) < 8 {
		return
	}
	dport := binary.BigEndian.Uint16(udp[2:])
	ulen := int(binary.BigEndian.Uint16(udp[4:]))
	if dport != 68 || ulen < 8 || ulen > len(udp) {
		return
	}
	n.handleDHCP(c, src, udp[8:ulen])
}

func (n *usbNetHost) handleDHCP(c *Chip, src [4]byte, msg []byte) {
	if len(msg) < 240 || msg[0] != 2 { // BOOTREPLY
		return
	}
	if binary.BigEndian.Uint32(msg[4:]) != n.xid {
		return
	}
	if !bytes.Equal(msg[236:240], []byte{0x63, 0x82, 0x53, 0x63}) {
		return
	}
	var offered, mask, router, dns, server [4]byte
	copy(offered[:], msg[16:20]) // yiaddr
	if si := msg[20:24]; (si[0] | si[1] | si[2] | si[3]) != 0 {
		copy(server[:], si)
	}
	msgType := byte(0)
	for off := 240; off < len(msg); {
		code := msg[off]
		off++
		if code == 0 {
			continue
		}
		if code == 255 {
			break
		}
		if off >= len(msg) {
			break
		}
		ln := int(msg[off])
		off++
		if off+ln > len(msg) {
			break
		}
		val := msg[off : off+ln]
		off += ln
		switch code {
		case 53:
			if ln >= 1 {
				msgType = val[0]
			}
		case 1:
			if ln >= 4 {
				copy(mask[:], val[:4])
			}
		case 3:
			if ln >= 4 {
				copy(router[:], val[:4])
			}
		case 6:
			if ln >= 4 && (dns == [4]byte{}) {
				copy(dns[:], val[:4])
			}
		case 54:
			if ln >= 4 {
				copy(server[:], val[:4])
			}
		}
	}
	if msgType == 2 { // OFFER
		n.dhcpOffered = offered
		if server == ([4]byte{}) {
			server = src
		}
		n.server = server
		n.dhcpMask = mask
		n.dhcpRouter = router
		n.dhcpDNS = dns
		c.Logger.Debug("usb net dhcp offer",
			slog.String("ip", ipString(offered)),
			slog.String("server", ipString(server)))
		if n.phase == netPhaseDHCPDiscover {
			n.phase = netPhaseDHCPRequest
			n.retries = 0
			n.nextAction = c.Cycles
		}
		return
	}
	if msgType == 5 { // ACK
		n.ip = offered
		if n.ip == ([4]byte{}) {
			n.ip = n.dhcpOffered
		}
		n.mask = mask
		if n.mask == ([4]byte{}) {
			n.mask = n.dhcpMask
		}
		if n.mask == ([4]byte{}) {
			n.mask = [4]byte{255, 255, 255, 0}
		}
		n.router = router
		if n.router == ([4]byte{}) {
			n.router = n.dhcpRouter
		}
		n.dns = dns
		if n.dns == ([4]byte{}) {
			n.dns = n.dhcpDNS
		}
		if server != ([4]byte{}) {
			n.server = server
		}
		if n.server == ([4]byte{}) {
			n.server = src
		}
		n.target = n.server
		if n.target == ([4]byte{}) {
			n.target = n.router
		}
		if n.target == ([4]byte{}) {
			n.target = n.dns
		}
		if n.target == ([4]byte{}) {
			n.target = [4]byte{192, 168, 7, 1}
		}
		c.Logger.Debug("usb net dhcp ack",
			slog.String("ip", ipString(n.ip)),
			slog.String("mask", ipString(n.mask)),
			slog.String("router", ipString(n.router)),
			slog.String("dns", ipString(n.dns)),
			slog.String("target", ipString(n.target)))
		n.phase = netPhaseARP
		n.retries = 0
		n.nextAction = c.Cycles
		return
	}
	if msgType == 6 { // NAK
		n.phase = netPhaseDHCPDiscover
		n.retries = 0
		n.nextAction = c.Cycles
	}
}

func (n *usbNetHost) handleTCP(c *Chip, src, dst [4]byte, tcp []byte) {
	if len(tcp) < 20 {
		return
	}
	sport := binary.BigEndian.Uint16(tcp[0:])
	dport := binary.BigEndian.Uint16(tcp[2:])
	if dport != usbNetPort || sport != usbHTTPPort {
		return
	}
	seq := binary.BigEndian.Uint32(tcp[4:])
	ack := binary.BigEndian.Uint32(tcp[8:])
	doff := int(tcp[12]>>4) * 4
	if doff < 20 || doff > len(tcp) {
		return
	}
	flags := tcp[13]
	payload := tcp[doff:]
	_ = dst
	if n.phase != netPhaseTCPSyn && n.phase != netPhaseTCPData {
		return
	}
	if flags&0x02 != 0 && flags&0x10 != 0 { // SYN-ACK
		if n.phase != netPhaseTCPSyn || ack != n.seq+1 {
			return
		}
		n.ack = seq + 1
		n.seq++
		n.retries = 0
		n.phase = netPhaseTCPData
		n.nextAction = c.Cycles + cycMs(usbNetHTTPWait)
		n.httpRequest = []byte("GET / HTTP/1.1\r\nHost: " + ipString(n.target) +
			"\r\nConnection: close\r\n\r\n")
		n.sendTCPSegment(0x18, n.httpRequest) // PSH|ACK
		n.seq += uint32(len(n.httpRequest))
		c.Logger.Debug("usb net tcp connected", slog.String("peer", ipString(src)))
		return
	}
	if n.phase != netPhaseTCPData {
		return
	}
	if flags&0x04 != 0 || flags&0x02 != 0 { // RST or stray SYN
		n.finish(c, false, "tcp reset")
		return
	}
	fin := flags&0x01 != 0
	changed := false
	if len(payload) > 0 && seq == n.ack {
		n.httpResponse = append(n.httpResponse, payload...)
		n.ack += uint32(len(payload))
		changed = true
	}
	if fin && seq+uint32(len(payload)) == n.ack {
		n.ack++
		changed = true
	}
	if n.httpStatus == "" {
		if idx := bytes.Index(n.httpResponse, []byte("\r\n")); idx > 0 {
			n.httpStatus = strings.TrimSpace(string(n.httpResponse[:idx]))
		}
	}
	if changed {
		n.sendTCPSegment(0x10, nil) // ACK
	}
	if n.httpStatus != "" && n.httpResponseComplete(fin) {
		n.finishHTTP(c)
	}
}

func (n *usbNetHost) httpResponseComplete(fin bool) bool {
	idx := bytes.Index(n.httpResponse, []byte("\r\n\r\n"))
	if idx < 0 {
		return false
	}
	head := string(n.httpResponse[:idx])
	bodyLen := len(n.httpResponse) - (idx + 4)
	cl := -1
	for line := range strings.SplitSeq(head, "\r\n") {
		if strings.HasPrefix(strings.ToLower(line), "content-length:") {
			v := strings.TrimSpace(line[len("content-length:"):])
			if parsed, err := strconv.Atoi(v); err == nil {
				cl = parsed
			}
			break
		}
	}
	if cl >= 0 {
		return bodyLen >= cl
	}
	return fin
}
