package ble

import (
	"bytes"
	"crypto/aes"
	"encoding/binary"
	"fmt"
	"io"
	"math/rand"

	"github.com/akhenakh/rp2350sim/internal/m33"
	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

const (
	// attCID and smCID are the fixed L2CAP channels for ATT and SMP.
	attCID uint16 = 0x0004
	smCID  uint16 = 0x0006
	// connHandle is the first dynamic LE connection handle.
	connHandle uint16 = 0x0040
	// maxConnections bounds the per-controller connection table.
	maxConnections = 4
	// defaultMTU is the initial ATT MTU; the peer and host negotiate up.
	defaultMTU uint16 = 23
	// defaultInterval is 30 ms in 1.25 ms units.
	defaultInterval uint16 = 24

	hciRoleCentral    byte = 0x00
	hciRolePeripheral byte = 0x01

	incomingDelay = 5 * 1000 * rp2350.CyclesPerMicrosecond // 5 ms
)

// Options configures the virtual controller.
type Options struct {
	// HostWake is the CYW43 HOST_WAKE GPIO. The controller drives it low while
	// an HCI event is queued, matching the radio's falling-edge interrupt.
	HostWake int
	// Address is the advertised peer address in display order
	// (C0:DE:12:34:56:78).
	Address [6]byte
	// Seed seeds the controller's private PRNG. The global math/rand source is
	// never used, so two runs with the same firmware and seed are identical.
	Seed int64
}

// Controller is the logical BLE controller behind the CYW43 HCI transport.
type Controller struct {
	chip     *rp2350.Chip
	hostWake int
	addr     [6]byte
	hostAddr [6]byte
	// centralAddr is the virtual central that connects to the host when the
	// host advertises as a peripheral.
	centralAddr [6]byte
	rng         *rand.Rand

	events   [][]byte
	wakeLow  bool
	hciLog   *PCAPNG
	observer func(dir string, pkt []byte)

	conns      map[uint16]*connection
	pendingOut *connection
	scanning   bool
	advOn      bool
	advData    []byte

	scanDeadline       *rp2350.Deadline
	connectDeadline    *rp2350.Deadline
	incomingDeadline   *rp2350.Deadline
	disconnectDeadline *rp2350.Deadline
	notifyDeadline     *rp2350.Deadline
	updateDeadline     *rp2350.Deadline
	featuresDeadline   *rp2350.Deadline
	probeDeadline      *rp2350.Deadline

	pendingDisconnect []disconnectRequest
	pendingUpdate     []uint16
	pendingFeatures   []uint16
}

type connection struct {
	handle   uint16
	peerAddr [6]byte
	peerType byte
	role     byte // hciRoleCentral when the host is master, hciRolePeripheral otherwise
	mtu      uint16
	l2buf    []byte

	peer    *peer         // remote GATT server when the host is central
	central *centralProbe // scripted GATT client when the host is peripheral
	smp     *smpSession

	notifyLeft int
	notifyAt   uint64

	encrypted bool
	paired    bool
}

type disconnectRequest struct {
	handle uint16
	reason byte
}

// New creates a controller and registers its deadlines. Call BindCYW43 to
// install the firmware symbol hooks.
func New(c *rp2350.Chip, opts Options) *Controller {
	ctrl := &Controller{
		chip:     c,
		hostWake: opts.HostWake,
		addr:     opts.Address,
		conns:    make(map[uint16]*connection),
		rng:      rand.New(rand.NewSource(opts.Seed)),
	}
	// The host's own address is only cosmetic; derive it deterministically
	// from the peer address so Read BD_ADDR is stable.
	ctrl.hostAddr = opts.Address
	ctrl.hostAddr[5] ^= 0x5A
	ctrl.centralAddr = opts.Address
	ctrl.centralAddr[0] ^= 0x01

	ctrl.scanDeadline = c.AddDeadline(ctrl.scanTick)
	ctrl.connectDeadline = c.AddDeadline(ctrl.connectComplete)
	ctrl.incomingDeadline = c.AddDeadline(ctrl.incomingConnect)
	ctrl.disconnectDeadline = c.AddDeadline(ctrl.disconnectComplete)
	ctrl.notifyDeadline = c.AddDeadline(ctrl.notifyTick)
	ctrl.updateDeadline = c.AddDeadline(ctrl.updateComplete)
	ctrl.featuresDeadline = c.AddDeadline(ctrl.remoteFeaturesComplete)
	ctrl.probeDeadline = c.AddDeadline(ctrl.probeTick)
	c.AddResetHook(ctrl.Reset)
	return ctrl
}

// Reset clears protocol state when the chip resets. Symbol hooks and deadline
// registrations stay installed.
func (c *Controller) Reset() {
	c.resetState()
}

func (c *Controller) resetState() {
	c.conns = make(map[uint16]*connection)
	c.pendingOut = nil
	c.scanning = false
	c.advOn = false
	c.advData = nil
	c.pendingDisconnect = nil
	c.pendingUpdate = nil
	c.pendingFeatures = nil
	c.events = nil
	for _, d := range []*rp2350.Deadline{
		c.scanDeadline, c.connectDeadline, c.incomingDeadline,
		c.disconnectDeadline, c.notifyDeadline, c.updateDeadline,
		c.featuresDeadline, c.probeDeadline,
	} {
		if d != nil {
			d.Cancel()
		}
	}
	c.updateWake()
}

func (c *Controller) resetForCommand() {
	c.resetState()
}

// Status is a snapshot for the UI and summaries. The single-connection fields
// describe the lowest-handle active link; Connections counts all links.
type Status struct {
	Address       [6]byte
	Connected     bool
	Peer          [6]byte
	MTU           uint16
	Notifications bool
	Pending       int
	Connections   int
	Role          byte
	Encrypted     bool
	Paired        bool
}

func (c *Controller) primaryConn() *connection {
	for h := connHandle; h < connHandle+maxConnections; h++ {
		if conn := c.conns[h]; conn != nil {
			return conn
		}
	}
	return nil
}

// Status reports the current controller state.
func (c *Controller) Status() Status {
	s := Status{Address: c.addr, Pending: len(c.events), Connections: len(c.conns)}
	if conn := c.primaryConn(); conn != nil {
		s.Connected = true
		s.Peer = conn.peerAddr
		s.MTU = conn.mtu
		s.Role = conn.role
		s.Encrypted = conn.encrypted
		s.Paired = conn.paired
		if conn.role == hciRoleCentral && conn.peer != nil {
			s.Notifications = conn.peer.notify
		} else if conn.central != nil {
			s.Notifications = conn.central.notifications
		}
	}
	return s
}

// SetObserver receives every HCI packet as it crosses the transport. dir is
// ">" for host-to-controller and "<" for controller-to-host.
func (c *Controller) SetObserver(fn func(dir string, pkt []byte)) {
	c.observer = fn
}

// QueueLen returns the number of pending HCI packets.
func (c *Controller) QueueLen() int { return len(c.events) }

// WriteHCI feeds one HCI packet into the controller. packetType is the HCI
// packet indicator (1 command, 2 ACL) and data is the packet without it.
func (c *Controller) WriteHCI(packetType byte, data []byte) { c.writeHCI(packetType, data) }

// PopEvent removes and returns the first queued HCI packet. Byte 0 is the
// packet type and the rest is the HCI payload.
func (c *Controller) PopEvent() []byte { return c.popEvent() }

// PeekEvent returns the first queued HCI packet without removing it, so a
// transport can size it before claiming ring space.
func (c *Controller) PeekEvent() []byte {
	if len(c.events) == 0 {
		return nil
	}
	return c.events[0]
}

// HasEvents reports whether an HCI event or ACL packet is queued.
func (c *Controller) HasEvents() bool { return len(c.events) > 0 }

func (c *Controller) popEvent() []byte {
	if len(c.events) == 0 {
		return nil
	}
	pkt := c.events[0]
	c.events = c.events[1:]
	c.updateWake()
	return pkt
}

func (c *Controller) queue(pkt []byte) {
	if len(pkt) == 0 {
		return
	}
	c.logHCI("<", pkt)
	c.events = append(c.events, pkt)
	c.updateWake()
}

func (c *Controller) updateWake() {
	if c.hostWake < 0 || c.hostWake > 47 {
		return
	}
	wantLow := len(c.events) > 0
	if wantLow == c.wakeLow {
		return
	}
	c.wakeLow = wantLow
	// HOST_WAKE is active low.
	c.chip.Pins.SetExternal(c.hostWake, !wantLow)
}

// busInit replaces cyw43_ll_bus_init: no chip, no firmware download.
func (c *Controller) busInit(cpu *m33.CPU) {
	cpu.R[0] = 0
	cpu.R[15] = cpu.R[14] &^ 1
}

// busSleep replaces cyw43_ll_bus_sleep.
func (c *Controller) busSleep(cpu *m33.CPU) {
	cpu.R[15] = cpu.R[14] &^ 1
}

// wifiGetMAC replaces cyw43_ll_wifi_get_mac: the virtual chip has no OTP MAC,
// so return the board address instead of touching the backplane.
func (c *Controller) wifiGetMAC(cpu *m33.CPU) {
	ptr := cpu.R[1]
	for i := range 6 {
		c.chip.Write8(ptr+uint32(i), c.hostAddr[i])
	}
	cpu.R[0] = 0
	cpu.R[15] = cpu.R[14] &^ 1
}

// btbusInit replaces cyw43_btbus_init.
func (c *Controller) btbusInit(cpu *m33.CPU) {
	cpu.R[0] = 0
	cpu.R[15] = cpu.R[14] &^ 1
}

// btbusWrite replaces cyw43_btbus_write(buf, size). buf points at the four-byte
// CYW43 header, buf[3] is the HCI packet type and the HCI packet starts at
// buf+4.
func (c *Controller) btbusWrite(cpu *m33.CPU) {
	buf := cpu.R[0]
	size := int(cpu.R[1])
	if size < 4 {
		cpu.R[0] = 1
		cpu.R[15] = cpu.R[14] &^ 1
		return
	}
	data, ok := c.chip.PeekBytes(buf, size)
	cpu.R[0] = 0
	cpu.R[15] = cpu.R[14] &^ 1
	if !ok {
		cpu.R[0] = 1
		return
	}
	c.writeHCI(data[3], data[4:])
}

// btbusRead replaces cyw43_btbus_read(buf, max, len_ptr). The transport expects
// buf[3] to hold the packet type and the HCI packet at buf+4; *len includes the
// four-byte header.
func (c *Controller) btbusRead(cpu *m33.CPU) {
	buf := cpu.R[0]
	max := int(cpu.R[1])
	lenPtr := cpu.R[2]
	pkt := c.popEvent()
	if pkt == nil {
		if lenPtr != 0 {
			c.chip.Write32(lenPtr, 0)
		}
		cpu.R[0] = 0
		cpu.R[15] = cpu.R[14] &^ 1
		return
	}
	total := 4 + len(pkt) - 1
	if total > max {
		// Leave the packet queued; the transport's buffers are always large
		// enough for controller events, so this is a host/firmware bug.
		c.events = append([][]byte{pkt}, c.events...)
		if lenPtr != 0 {
			c.chip.Write32(lenPtr, 0)
		}
		cpu.R[0] = 1
		cpu.R[15] = cpu.R[14] &^ 1
		return
	}
	c.chip.Write8(buf, 0)
	c.chip.Write8(buf+1, 0)
	c.chip.Write8(buf+2, 0)
	c.chip.Write8(buf+3, pkt[0])
	for i := 1; i < len(pkt); i++ {
		c.chip.Write8(buf+4+uint32(i-1), pkt[i])
	}
	if lenPtr != 0 {
		c.chip.Write32(lenPtr, uint32(total))
	}
	cpu.R[0] = 0
	cpu.R[15] = cpu.R[14] &^ 1
}

// btHasWork replaces cyw43_ll_bt_has_work: report queued controller events.
func (c *Controller) btHasWork(cpu *m33.CPU) {
	if len(c.events) > 0 {
		cpu.R[0] = 1
	} else {
		cpu.R[0] = 0
	}
	cpu.R[15] = cpu.R[14] &^ 1
}

// wifiHasWork replaces cyw43_ll_has_work: the virtual chip never has Wi-Fi
// work, so the poll path cannot touch an unmodelled backplane.
func (c *Controller) wifiHasWork(cpu *m33.CPU) {
	cpu.R[0] = 0
	cpu.R[15] = cpu.R[14] &^ 1
}

// gpioSet replaces cyw43_gpio_set: the LED is cosmetic.
func (c *Controller) gpioSet(cpu *m33.CPU) {
	cpu.R[0] = 0
	cpu.R[15] = cpu.R[14] &^ 1
}

// SetHCILog starts writing host/controller HCI traffic as Bluetooth HCI H4 in
// a pcapng file.
func (c *Controller) SetHCILog(w io.Writer) error {
	p, err := NewPCAPNG(w)
	if err != nil {
		return err
	}
	c.hciLog = p
	return nil
}

func (c *Controller) logHCI(dir string, pkt []byte) {
	if len(pkt) == 0 {
		return
	}
	if c.observer != nil {
		c.observer(dir, pkt)
	}
	if c.hciLog != nil {
		_ = c.hciLog.Packet(c.chip.Cycles/rp2350.CyclesPerMicrosecond, pkt)
	}
}

func (c *Controller) writeHCI(packetType byte, data []byte) {
	pkt := make([]byte, 1+len(data))
	pkt[0] = packetType
	copy(pkt[1:], data)
	c.logHCI(">", pkt)
	switch packetType {
	case packetCommand:
		if len(data) < 3 {
			return
		}
		opcode := binary.LittleEndian.Uint16(data[0:])
		c.command(opcode, data[3:])
	case packetACL:
		c.acl(data)
	}
}

func (c *Controller) command(opcode uint16, p []byte) {
	switch opcode {
	case opReset:
		c.resetForCommand()
		c.complete(opcode, statusSuccess)
	case opReadLocalVersion:
		c.complete(opcode, statusSuccess,
			8, 0x00, 0x00, // HCI 4.2
			8,          // LMP
			0x0F, 0x00, // Broadcom
			0x00, 0x00)
	case opReadLocalSupportedCommands:
		c.complete(opcode, append([]byte{statusSuccess}, supportedCommands()...)...)
	case opReadLocalSupportedFeatures:
		c.complete(opcode, append([]byte{statusSuccess}, localFeatures()...)...)
	case opReadBufferSize:
		c.complete(opcode, statusSuccess,
			251, 0, // ACL packet length
			0,    // SCO
			3, 0, // ACL packets
			0, 0) // SCO packets
	case opReadBDAddr:
		addr := reverse6(c.hostAddr[:])
		c.complete(opcode, append([]byte{statusSuccess}, addr[:]...)...)
	case opSetControllerToHostFlow:
		c.complete(opcode, statusSuccess)
	case opHostBufferSize, opHostNumberOfCompleted:
		c.complete(opcode, statusSuccess)
	case opSetEventMask:
		c.complete(opcode, statusSuccess)
	case opWriteLEHostSupported:
		c.complete(opcode, statusSuccess)
	case opLESetEventMask:
		c.complete(opcode, statusSuccess)
	case opLEReadBufferSize:
		c.complete(opcode, statusSuccess, 251, 0, 3, 0)
	case opLEReadLocalFeatures:
		c.complete(opcode, append([]byte{statusSuccess}, make([]byte, 8)...)...)
	case opLEReadWhiteListSize:
		c.complete(opcode, statusSuccess, 16)
	case opVendorSetBDAddr:
		if len(p) >= 6 {
			c.hostAddr = reverse6(p[:6])
		}
		c.complete(opcode, statusSuccess)
	case opLESetRandomAddress:
		c.complete(opcode, statusSuccess)
	case opLESetAdvParams:
		c.complete(opcode, statusSuccess)
	case opLESetAdvData:
		if len(p) >= 1 {
			n := min(int(p[0]), len(p)-1)
			c.advData = append([]byte(nil), p[1:1+n]...)
		}
		c.complete(opcode, statusSuccess)
	case opLESetScanResponseData:
		c.complete(opcode, statusSuccess)
	case opLESetAdvEnable:
		enable := len(p) > 0 && p[0] != 0
		c.setAdvertise(enable)
		c.complete(opcode, statusSuccess)
	case opLESetScanParams:
		c.complete(opcode, statusSuccess)
	case opLESetScanEnable:
		enable := len(p) > 0 && p[0] != 0
		c.setScan(enable)
		c.complete(opcode, statusSuccess)
	case opLECreateConnection:
		c.createConnection(p)
	case opLEEncrypt:
		c.leEncrypt(opcode, p)
	case opLERand:
		random := make([]byte, 8)
		if _, err := c.rng.Read(random); err != nil {
			panic("ble: deterministic PRNG failed")
		}
		c.complete(opcode, append([]byte{statusSuccess}, random...)...)
	case opLEStartEncryption:
		c.startEncryption(opcode, p)
	case opLELongTermKeyRequestReply:
		c.longTermKeyReply(opcode, p)
	case opLELongTermKeyNegativeReply:
		c.longTermKeyNegativeReply(opcode, p)
	case opLEConnectionUpdate:
		if len(p) >= 2 {
			handle := binary.LittleEndian.Uint16(p)
			if c.conns[handle] == nil {
				c.queue(commandStatus(opcode, statusUnknownConnection))
			} else {
				c.queue(commandStatus(opcode, statusSuccess))
				c.pendingUpdate = append(c.pendingUpdate, handle)
				if !c.updateDeadline.Live() {
					c.updateDeadline.Schedule(c.chip.Cycles + 5*rp2350.CyclesPerMicrosecond)
				}
			}
		} else {
			c.complete(opcode, statusInvalidParams)
		}
	case opLEReadRemoteFeatures:
		if len(p) >= 2 {
			handle := binary.LittleEndian.Uint16(p)
			if c.conns[handle] == nil {
				c.queue(commandStatus(opcode, statusUnknownConnection))
			} else {
				c.queue(commandStatus(opcode, statusSuccess))
				c.pendingFeatures = append(c.pendingFeatures, handle)
				if !c.featuresDeadline.Live() {
					c.featuresDeadline.Schedule(c.chip.Cycles + 5*rp2350.CyclesPerMicrosecond)
				}
			}
		} else {
			c.complete(opcode, statusInvalidParams)
		}
	case opDisconnect:
		if len(p) >= 2 {
			handle := binary.LittleEndian.Uint16(p)
			if c.conns[handle] == nil {
				c.queue(commandStatus(opcode, statusUnknownConnection))
			} else {
				reason := byte(0x13)
				if len(p) >= 3 {
					reason = p[2]
				}
				c.queue(commandStatus(opcode, statusSuccess))
				c.pendingDisconnect = append(c.pendingDisconnect, disconnectRequest{handle: handle, reason: reason})
				if !c.disconnectDeadline.Live() {
					c.disconnectDeadline.Schedule(c.chip.Cycles + 2*rp2350.CyclesPerMicrosecond)
				}
			}
		} else {
			c.complete(opcode, statusInvalidParams)
		}
	default:
		// Never silently accept an unknown command: btstack will surface the
		// error and the opcode stays in the log.
		c.complete(opcode, statusUnknownCommand)
	}
}

func (c *Controller) complete(opcode uint16, params ...byte) {
	c.queue(commandComplete(opcode, params))
}

func (c *Controller) setScan(enable bool) {
	c.scanning = enable
	c.scanDeadline.Cancel()
	if enable {
		c.sendAdvertisingReport()
		c.scanDeadline.Schedule(c.chip.Cycles + 100*rp2350.CyclesPerMicrosecond)
	}
}

func (c *Controller) scanTick() {
	if !c.scanning {
		return
	}
	c.sendAdvertisingReport()
	c.scanDeadline.Schedule(c.chip.Cycles + 100*rp2350.CyclesPerMicrosecond)
}

func (c *Controller) sendAdvertisingReport() {
	adv := c.advData
	if len(adv) == 0 {
		adv = defaultAdvData()
	}
	data := make([]byte, 0, 13+len(adv))
	data = append(data, 1)    // one report
	data = append(data, 0x00) // connectable undirected
	data = append(data, 0x00) // public address
	a := reverse6(c.addr[:])
	data = append(data, a[:]...)
	data = append(data, byte(len(adv)))
	data = append(data, adv...)
	data = append(data, byte(0xC0+c.rng.Intn(16))) // -64..-49 dBm
	c.queue(leMeta(leAdvertisingReport, data))
}

func (c *Controller) allocHandle() uint16 {
	for h := connHandle; h < connHandle+maxConnections; h++ {
		if c.conns[h] != nil {
			continue
		}
		if c.pendingOut != nil && c.pendingOut.handle == h {
			continue
		}
		return h
	}
	return 0
}

func (c *Controller) createConnection(p []byte) {
	if len(p) < 13 {
		c.complete(opLECreateConnection, statusUnknownCommand)
		return
	}
	if c.pendingOut != nil || len(c.conns) >= maxConnections {
		c.queue(commandStatus(opLECreateConnection, statusCommandDisallowed))
		return
	}
	handle := c.allocHandle()
	if handle == 0 {
		c.queue(commandStatus(opLECreateConnection, statusCommandDisallowed))
		return
	}
	conn := &connection{
		handle:   handle,
		peerAddr: reverse6(p[6:12]),
		peerType: p[5],
		role:     hciRoleCentral,
		mtu:      defaultMTU,
		peer:     newPeer(),
	}
	conn.smp = newSMP(c, conn, false)
	c.pendingOut = conn
	c.scanning = false
	c.scanDeadline.Cancel()
	c.queue(commandStatus(opLECreateConnection, statusSuccess))
	c.connectDeadline.Schedule(c.chip.Cycles + 20*rp2350.CyclesPerMicrosecond)
}

func (c *Controller) connectComplete() {
	conn := c.pendingOut
	if conn == nil {
		return
	}
	c.pendingOut = nil
	c.conns[conn.handle] = conn
	c.emitConnectionComplete(conn)
}

func (c *Controller) emitConnectionComplete(conn *connection) {
	data := make([]byte, 0, 18)
	data = append(data, statusSuccess)
	data = append(data, byte(conn.handle), byte(conn.handle>>8))
	data = append(data, conn.role)
	data = append(data, conn.peerType)
	a := reverse6(conn.peerAddr[:])
	data = append(data, a[:]...)
	data = append(data, byte(defaultInterval), byte(defaultInterval>>8))
	data = append(data, 0, 0)       // latency
	data = append(data, 0xC8, 0x00) // supervision timeout 2 s
	data = append(data, 0)          // master clock accuracy
	c.queue(leMeta(leConnectionComplete, data))
}

func (c *Controller) setAdvertise(enable bool) {
	c.advOn = enable
	if !enable {
		c.incomingDeadline.Cancel()
		return
	}
	if len(c.conns) < maxConnections && !c.incomingDeadline.Live() {
		c.incomingDeadline.Schedule(c.chip.Cycles + incomingDelay)
	}
}

func (c *Controller) incomingConnect() {
	if !c.advOn || len(c.conns) >= maxConnections {
		return
	}
	handle := c.allocHandle()
	if handle == 0 {
		return
	}
	conn := &connection{
		handle:   handle,
		peerAddr: c.centralAddr,
		peerType: 0x00,
		role:     hciRolePeripheral,
		mtu:      defaultMTU,
	}
	conn.smp = newSMP(c, conn, true)
	conn.central = newCentralProbe(c, conn)
	c.conns[handle] = conn
	c.advOn = false
	c.emitConnectionComplete(conn)
	conn.central.start(c.chip.Cycles + centralGrace)
}

func (c *Controller) disconnectComplete() {
	pending := c.pendingDisconnect
	c.pendingDisconnect = nil
	for _, req := range pending {
		conn := c.conns[req.handle]
		if conn == nil {
			continue
		}
		delete(c.conns, req.handle)
		c.armProbe()
		c.queue(event(evtDisconnectionComplete, []byte{
			statusSuccess, byte(req.handle), byte(req.handle >> 8), req.reason,
		}))
	}
}

func (c *Controller) updateComplete() {
	pending := c.pendingUpdate
	c.pendingUpdate = nil
	for _, handle := range pending {
		if c.conns[handle] == nil {
			continue
		}
		data := []byte{statusSuccess,
			byte(handle), byte(handle >> 8),
			byte(defaultInterval), byte(defaultInterval >> 8),
			0, 0,
			0xC8, 0x00}
		c.queue(leMeta(leConnectionUpdateComplete, data))
	}
}

func (c *Controller) remoteFeaturesComplete() {
	pending := c.pendingFeatures
	c.pendingFeatures = nil
	for _, handle := range pending {
		if c.conns[handle] == nil {
			continue
		}
		data := []byte{statusSuccess,
			byte(handle), byte(handle >> 8)}
		data = append(data, make([]byte, 8)...)
		c.queue(leMeta(leReadRemoteFeatures, data))
	}
}

func (c *Controller) leEncrypt(opcode uint16, p []byte) {
	if len(p) < 32 {
		c.complete(opcode, statusInvalidParams)
		return
	}
	key := reverseBytes(p[:16])
	plaintext := reverseBytes(p[16:32])
	block, err := aes.NewCipher(key)
	if err != nil {
		c.complete(opcode, statusInvalidParams)
		return
	}
	var encrypted [16]byte
	block.Encrypt(encrypted[:], plaintext)
	rsp := append([]byte{statusSuccess}, reverseBytes(encrypted[:])...)
	c.complete(opcode, rsp...)
}

func (c *Controller) startEncryption(opcode uint16, p []byte) {
	if len(p) < 28 {
		c.queue(commandStatus(opcode, statusInvalidParams))
		return
	}
	handle := binary.LittleEndian.Uint16(p)
	conn := c.conns[handle]
	if conn == nil {
		c.queue(commandStatus(opcode, statusUnknownConnection))
		return
	}
	c.queue(commandStatus(opcode, statusSuccess))
	wireLTK := p[12:28]
	if conn.smp != nil && conn.smp.hasLTK {
		internal := reverseBytes(wireLTK)
		if !bytes.Equal(internal, conn.smp.ltk[:]) {
			c.encryptionResult(conn, statusAuthenticationFailure, false)
			return
		}
	}
	c.encryptionResult(conn, statusSuccess, true)
}

func (c *Controller) longTermKeyReply(opcode uint16, p []byte) {
	if len(p) < 18 {
		c.complete(opcode, statusInvalidParams)
		return
	}
	handle := binary.LittleEndian.Uint16(p)
	conn := c.conns[handle]
	if conn == nil {
		c.complete(opcode, statusUnknownConnection, byte(handle), byte(handle>>8))
		return
	}
	internal := reverseBytes(p[2:18])
	if conn.smp != nil && conn.smp.hasLTK {
		if !bytes.Equal(internal, conn.smp.ltk[:]) {
			c.complete(opcode, statusAuthenticationFailure, byte(handle), byte(handle>>8))
			c.encryptionResult(conn, statusAuthenticationFailure, false)
			return
		}
	}
	c.complete(opcode, statusSuccess, byte(handle), byte(handle>>8))
	c.encryptionResult(conn, statusSuccess, true)
}

func (c *Controller) longTermKeyNegativeReply(opcode uint16, p []byte) {
	if len(p) < 2 {
		c.complete(opcode, statusInvalidParams)
		return
	}
	handle := binary.LittleEndian.Uint16(p)
	conn := c.conns[handle]
	c.complete(opcode, statusSuccess, byte(handle), byte(handle>>8))
	if conn != nil {
		c.encryptionResult(conn, statusAuthenticationFailure, false)
	}
}

func (c *Controller) encryptionResult(conn *connection, status byte, enabled bool) {
	handle := conn.handle
	if !enabled {
		conn.encrypted = false
		c.queue(event(evtEncryptionChange, []byte{status, byte(handle), byte(handle >> 8), 0}))
		return
	}
	conn.encrypted = true
	if conn.smp != nil {
		conn.smp.markEncrypted()
		conn.paired = conn.smp.paired
	}
	c.queue(event(evtEncryptionChange, []byte{statusSuccess, byte(handle), byte(handle >> 8), 1}))
	if conn.central != nil {
		conn.central.onEncrypted()
	}
}

// requestLTK asks the host peripheral (SMP responder) for its LTK when the
// virtual central starts link encryption.
func (c *Controller) requestLTK(conn *connection) {
	if conn == nil {
		return
	}
	payload := make([]byte, 12)
	binary.LittleEndian.PutUint16(payload[0:], conn.handle)
	// random = 0, ediv = 0 for LE Secure Connections.
	c.queue(leMeta(leLongTermKeyRequest, payload))
}

func (c *Controller) acl(data []byte) {
	if len(data) < 4 {
		return
	}
	handle := binary.LittleEndian.Uint16(data) & 0x0FFF
	length := int(binary.LittleEndian.Uint16(data[2:]))
	if 4+length > len(data) {
		length = len(data) - 4
	}
	payload := data[4 : 4+length]
	// Acknowledge the host packet so btstack's controller-to-host flow control
	// does not stall after MAX_NR_CONTROLLER_ACL_BUFFERS.
	c.queue(event(evtNumberOfCompletedPacket, []byte{
		1, byte(handle), byte(handle >> 8), 1, 0,
	}))
	conn := c.conns[handle]
	if conn == nil {
		return
	}
	pb := (binary.LittleEndian.Uint16(data) >> 12) & 0x3
	switch pb {
	case 0x2, 0x0: // first fragment
		conn.l2buf = append(conn.l2buf[:0], payload...)
	case 0x1: // continuation
		conn.l2buf = append(conn.l2buf, payload...)
	default:
		return
	}
	c.processL2CAP(conn)
}

func (c *Controller) processL2CAP(conn *connection) {
	for len(conn.l2buf) >= 4 {
		n := int(binary.LittleEndian.Uint16(conn.l2buf[0:]))
		if n < 0 || 4+n > len(conn.l2buf) {
			return
		}
		cid := binary.LittleEndian.Uint16(conn.l2buf[2:])
		payload := conn.l2buf[4 : 4+n]
		conn.l2buf = conn.l2buf[4+n:]
		switch cid {
		case attCID:
			if conn.role == hciRoleCentral && conn.peer != nil {
				resp, notify := conn.peer.handleATT(payload)
				if resp != nil {
					c.sendL2CAP(conn, attCID, resp)
				}
				if notify && conn.peer.notify {
					conn.notifyLeft = 8
					conn.notifyAt = c.chip.Cycles + 30*rp2350.CyclesPerMicrosecond
					c.armNotify()
				} else if !conn.peer.notify {
					conn.notifyLeft = 0
				}
			} else if conn.central != nil {
				conn.central.handleATT(payload)
			}
		case smCID:
			if conn.smp != nil {
				conn.smp.handle(payload)
			}
		}
	}
}

func (c *Controller) sendL2CAP(conn *connection, cid uint16, payload []byte) {
	if conn == nil {
		return
	}
	c.queue(aclPacket(conn.handle, l2cap(cid, payload)))
}

func (c *Controller) armNotify() {
	var earliest uint64
	for h := connHandle; h < connHandle+maxConnections; h++ {
		conn := c.conns[h]
		if conn == nil || conn.notifyLeft <= 0 {
			continue
		}
		if earliest == 0 || conn.notifyAt < earliest {
			earliest = conn.notifyAt
		}
	}
	if earliest > 0 {
		c.notifyDeadline.Schedule(earliest)
	} else {
		c.notifyDeadline.Cancel()
	}
}

func (c *Controller) notifyTick() {
	now := c.chip.Cycles
	for h := connHandle; h < connHandle+maxConnections; h++ {
		conn := c.conns[h]
		if conn == nil || conn.role != hciRoleCentral || conn.peer == nil {
			continue
		}
		for conn.notifyLeft > 0 && conn.notifyAt <= now {
			if pkt := conn.peer.notification(); pkt != nil {
				c.sendL2CAP(conn, attCID, pkt)
			}
			conn.notifyLeft--
			if conn.notifyLeft > 0 {
				conn.notifyAt = now + 100*rp2350.CyclesPerMicrosecond
			}
		}
	}
	c.armNotify()
}

// armProbe schedules the next scripted-central step across all peripheral
// connections.
func (c *Controller) armProbe() {
	var earliest uint64
	for h := connHandle; h < connHandle+maxConnections; h++ {
		conn := c.conns[h]
		if conn == nil || conn.central == nil || conn.central.due == 0 {
			continue
		}
		if earliest == 0 || conn.central.due < earliest {
			earliest = conn.central.due
		}
	}
	if earliest > 0 {
		c.probeDeadline.Schedule(earliest)
	} else {
		c.probeDeadline.Cancel()
	}
}

func (c *Controller) probeTick() {
	now := c.chip.Cycles
	for h := connHandle; h < connHandle+maxConnections; h++ {
		conn := c.conns[h]
		if conn == nil || conn.central == nil || conn.central.due == 0 || conn.central.due > now {
			continue
		}
		conn.central.step()
	}
	c.armProbe()
}

func reverse6(in []byte) [6]byte {
	var out [6]byte
	for i := 0; i < 6 && i < len(in); i++ {
		out[i] = in[5-i]
	}
	return out
}

func defaultAdvData() []byte {
	return []byte{
		0x02, 0x01, 0x06,
		0x03, 0x03, 0x1A, 0x18,
		0x0B, 0x09, 'r', 'p', '2', '3', '5', '0', 's', 'i', 'm',
	}
}

// supportedCommands returns the 64-byte HCI supported-commands bitmap. Only the
// bits btstack inspects are set; everything else is deliberately absent so
// btstack's optional init steps are skipped.
func supportedCommands() []byte {
	bm := make([]byte, 64)
	bm[14] |= 1 << 7 // Read Buffer Size
	bm[24] |= 1 << 6 // Write LE Host Supported
	return bm
}

// localFeatures returns the 8-byte LMP feature page 0. Byte 4 carries "BR/EDR
// not supported" (bit 5) and "LE supported (controller)" (bit 6).
func localFeatures() []byte {
	f := make([]byte, 8)
	f[4] = (1 << 5) | (1 << 6)
	return f
}

func (c *Controller) String() string {
	return fmt.Sprintf("ble controller addr=%02X:%02X:%02X:%02X:%02X:%02X",
		c.addr[0], c.addr[1], c.addr[2], c.addr[3], c.addr[4], c.addr[5])
}
