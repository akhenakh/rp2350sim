package ble

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

func TestLERandDeterministic(t *testing.T) {
	a := New(rp2350.New(), Options{Seed: 7})
	b := New(rp2350.New(), Options{Seed: 7})
	pa := command(t, a, opLERand)
	pb := command(t, b, opLERand)
	if !bytes.Equal(pa, pb) {
		t.Fatalf("same seed: %x vs %x", pa, pb)
	}
	if len(pa) != 15 || pa[6] != statusSuccess {
		t.Fatalf("LE Rand response = % x", pa)
	}
}

func TestLEEncryptAESVector(t *testing.T) {
	ctrl := testController(t)
	key := mustHex(t, "000102030405060708090a0b0c0d0e0f")
	plain := mustHex(t, "00112233445566778899aabbccddeeff")
	want := mustHex(t, "69c4e0d86a7b0430d8cdb78070b4c55a")
	params := append(reverseBytes(key), reverseBytes(plain)...)
	pkt := command(t, ctrl, opLEEncrypt, params...)
	if len(pkt) != 7+16 || pkt[6] != statusSuccess {
		t.Fatalf("LE Encrypt response = % x", pkt)
	}
	if got := pkt[7:]; !bytes.Equal(got, reverseBytes(want)) {
		t.Fatalf("LE Encrypt = % x, want % x", got, reverseBytes(want))
	}
}

func TestLEStartEncryption(t *testing.T) {
	ctrl := testController(t)
	conn := &connection{handle: connHandle, mtu: defaultMTU, role: hciRoleCentral, peer: newPeer()}
	ltk := make([]byte, 16)
	for i := range ltk {
		ltk[i] = byte(i + 1)
	}
	conn.smp = newSMP(ctrl, conn, false)
	conn.smp.hasLTK = true
	copy(conn.smp.ltk[:], ltk)
	ctrl.conns[connHandle] = conn

	params := make([]byte, 28)
	binary.LittleEndian.PutUint16(params, connHandle)
	copy(params[12:28], reverseBytes(ltk))
	data := append([]byte{byte(opLEStartEncryption & 0xff), byte(opLEStartEncryption >> 8), byte(len(params))}, params...)
	ctrl.writeHCI(packetCommand, data)
	status := ctrl.popEvent()
	if status[1] != evtCommandStatus || status[3] != statusSuccess {
		t.Fatalf("start encryption status = % x", status)
	}
	ev := ctrl.popEvent()
	if ev[1] != evtEncryptionChange || len(ev) != 7 || ev[3] != statusSuccess || ev[6] != 1 {
		t.Fatalf("encryption change = % x", ev)
	}
	if !conn.encrypted {
		t.Fatal("connection not marked encrypted")
	}

	// A mismatched key must fail the procedure.
	other := make([]byte, 16)
	copy(params[12:28], reverseBytes(other))
	data = append([]byte{byte(opLEStartEncryption & 0xff), byte(opLEStartEncryption >> 8), byte(len(params))}, params...)
	ctrl.writeHCI(packetCommand, data)
	ctrl.popEvent() // command status
	ev = ctrl.popEvent()
	if ev[1] != evtEncryptionChange || ev[3] != statusAuthenticationFailure || ev[6] != 0 {
		t.Fatalf("bad-key encryption change = % x", ev)
	}
	if conn.encrypted {
		t.Fatal("connection still marked encrypted after bad key")
	}
}

func TestLELongTermKeyReply(t *testing.T) {
	ctrl := testController(t)
	conn := &connection{handle: connHandle, mtu: defaultMTU, role: hciRolePeripheral}
	ltk := bytes.Repeat([]byte{0xA5}, 16)
	conn.smp = newSMP(ctrl, conn, true)
	conn.smp.hasLTK = true
	conn.smp.state = smpWaitHostEncryption
	copy(conn.smp.ltk[:], ltk)
	conn.central = newCentralProbe(ctrl, conn)
	ctrl.conns[connHandle] = conn
	ctrl.requestLTK(conn)
	req := leSubevent(t, ctrl.popEvent(), leLongTermKeyRequest)
	if binary.LittleEndian.Uint16(req) != connHandle {
		t.Fatalf("LTK request = % x", req)
	}
	params := make([]byte, 18)
	binary.LittleEndian.PutUint16(params, connHandle)
	copy(params[2:], reverseBytes(ltk))
	pkt := command(t, ctrl, opLELongTermKeyRequestReply, params...)
	if pkt[6] != statusSuccess || binary.LittleEndian.Uint16(pkt[7:]) != connHandle {
		t.Fatalf("LTK reply complete = % x", pkt)
	}
	ev := ctrl.popEvent()
	if ev[1] != evtEncryptionChange || ev[3] != statusSuccess || ev[6] != 1 {
		t.Fatalf("LTK reply encryption change = % x", ev)
	}
	if !conn.encrypted || !conn.paired || conn.central.due == 0 {
		t.Fatalf("post-reply state encrypted=%v paired=%v centralDue=%d", conn.encrypted, conn.paired, conn.central.due)
	}
}

func TestControllerMultipleConnections(t *testing.T) {
	ctrl := testController(t)
	paramsFor := func(addr [6]byte) []byte {
		p := make([]byte, 25)
		p[5] = 0
		w := reverse6(addr[:])
		copy(p[6:12], w[:])
		return p
	}
	addr1 := [6]byte{0xC0, 0xDE, 0x12, 0x34, 0x56, 0x78}
	addr2 := [6]byte{0xC1, 0xDE, 0x12, 0x34, 0x56, 0x79}
	for _, addr := range [][6]byte{addr1, addr2} {
		p := paramsFor(addr)
		data := append([]byte{byte(opLECreateConnection & 0xff), byte(opLECreateConnection >> 8), byte(len(p))}, p...)
		ctrl.writeHCI(packetCommand, data)
		status := ctrl.popEvent()
		if status[1] != evtCommandStatus || status[3] != statusSuccess {
			t.Fatalf("create connection status = % x", status)
		}
		ctrl.connectComplete()
		connEvent := leSubevent(t, ctrl.popEvent(), leConnectionComplete)
		if connEvent[0] != statusSuccess {
			t.Fatalf("connection complete = % x", connEvent)
		}
	}
	if got := len(ctrl.conns); got != 2 {
		t.Fatalf("connections = %d, want 2", got)
	}
	if st := ctrl.Status(); st.Connections != 2 || !st.Connected {
		t.Fatalf("status = %+v", st)
	}

	// Enabling notifications on the first link must not change the second.
	c1 := ctrl.conns[connHandle]
	c2 := ctrl.conns[connHandle+1]
	if c1 == nil || c2 == nil || c1.peer == c2.peer {
		t.Fatalf("per-connection peers not distinct: %+v %+v", c1, c2)
	}
	c1.peer.temperature = 1111
	c2.peer.temperature = 2222
	if _, notify := c1.peer.handleATT([]byte{attWriteReq, byte(cccdHandle), byte(cccdHandle >> 8), 1, 0}); !notify {
		t.Fatal("first peer did not enable notifications")
	}
	if c2.peer.notify {
		t.Fatal("second peer notifications changed")
	}
	if got := binary.LittleEndian.Uint16(c1.peer.notification()[3:]); got != 1111 {
		t.Fatalf("first notification value = %d", got)
	}

	// Disconnect the first handle; the second link stays up.
	p := make([]byte, 3)
	binary.LittleEndian.PutUint16(p, connHandle)
	p[2] = 0x13
	data := append([]byte{byte(opDisconnect & 0xff), byte(opDisconnect >> 8), byte(len(p))}, p...)
	ctrl.writeHCI(packetCommand, data)
	status := ctrl.popEvent()
	if status[1] != evtCommandStatus || status[3] != statusSuccess {
		t.Fatalf("disconnect status = % x", status)
	}
	ctrl.disconnectComplete()
	ev := ctrl.popEvent()
	if ev[1] != evtDisconnectionComplete || binary.LittleEndian.Uint16(ev[4:]) != connHandle {
		t.Fatalf("disconnection complete = % x", ev)
	}
	if len(ctrl.conns) != 1 || ctrl.conns[connHandle+1] == nil {
		t.Fatalf("connections after disconnect = %v", ctrl.conns)
	}
}

func TestPeripheralAdvertisingAndCentralProbe(t *testing.T) {
	ctrl := testController(t)
	// Enable advertising; a virtual central connects and the probe runs.
	adv := []byte{byte(opLESetAdvEnable & 0xff), byte(opLESetAdvEnable >> 8), 1, 1}
	ctrl.writeHCI(packetCommand, adv)
	if ev := ctrl.popEvent(); ev[1] != evtCommandComplete || ev[6] != statusSuccess {
		t.Fatalf("set advertise enable = % x", ev)
	}
	ctrl.incomingConnect()
	conn := leSubevent(t, ctrl.popEvent(), leConnectionComplete)
	if conn[0] != statusSuccess || conn[3] != hciRolePeripheral {
		t.Fatalf("peripheral connection complete = % x", conn)
	}
	c := ctrl.primaryConn()
	if c == nil || c.central == nil || c.role != hciRolePeripheral {
		t.Fatalf("connection = %+v", c)
	}

	// Simulate the host ATT server responses over ACL.
	sendHostATT := func(pdu []byte) {
		frame := l2cap(attCID, pdu)
		acl := make([]byte, 4+len(frame))
		binary.LittleEndian.PutUint16(acl, connHandle)
		binary.LittleEndian.PutUint16(acl[2:], uint16(len(frame)))
		copy(acl[4:], frame)
		ctrl.writeHCI(packetACL, acl)
	}
	nextProbe := func() []byte {
		// Advance the virtual clock to the scheduled probe step and pop the
		// probe's ACL request.
		if c.central.due > 0 {
			ctrl.chip.Cycles = c.central.due
		}
		ctrl.probeTick()
		for {
			pkt := ctrl.popEvent()
			if pkt == nil {
				t.Fatal("probe sent no ACL request")
			}
			if pkt[0] != packetACL {
				continue
			}
			frame := pkt[5:]
			if len(frame) < 4 || binary.LittleEndian.Uint16(frame[2:]) != attCID {
				t.Fatalf("unexpected probe frame = % x", pkt)
			}
			return frame[4:]
		}
	}
	req := nextProbe()
	if len(req) != 3 || req[0] != attExchangeMTUReq {
		t.Fatalf("MTU req = % x", req)
	}
	sendHostATT([]byte{attExchangeMTURsp, 0xF7, 0x00})
	req = nextProbe()
	if len(req) < 9 || req[0] != attFindByTypeValueReq {
		t.Fatalf("service req = % x", req)
	}
	sendHostATT([]byte{attFindByTypeValueRsp, 0x10, 0x00, 0x14, 0x00})
	req = nextProbe()
	if len(req) != 7 || req[0] != attReadByTypeReq {
		t.Fatalf("char req = % x", req)
	}
	sendHostATT([]byte{attReadByTypeRsp, 7,
		0x11, 0x00, 0x12, 0x12, 0x00, 0x6E, 0x2A})
	req = nextProbe()
	if len(req) != 3 || req[0] != attReadReq {
		t.Fatalf("read req = % x", req)
	}
	sendHostATT([]byte{attReadRsp, 0x29, 0x09})
	req = nextProbe()
	if len(req) != 5 || req[0] != attWriteReq || binary.LittleEndian.Uint16(req[1:]) != cccdHandle {
		t.Fatalf("cccd req = % x", req)
	}
	sendHostATT([]byte{attWriteRsp})
	if !c.central.notifications || c.central.lastTemp != 2345 {
		t.Fatalf("central state = %+v", c.central)
	}
	// A host notification is parsed and counted.
	sendHostATT([]byte{attHandleValueNotify, 0x12, 0x00, 0x44, 0x09})
	if c.central.notificationsReceived != 1 || c.central.lastTemp != 2372 {
		t.Fatalf("notification state = %+v", c.central)
	}
	if st := ctrl.Status(); !st.Notifications || st.Role != hciRolePeripheral {
		t.Fatalf("status = %+v", st)
	}
}

func TestFlowControlCommands(t *testing.T) {
	ctrl := testController(t)
	for _, op := range []uint16{
		opSetControllerToHostFlow,
		opHostBufferSize,
		opHostNumberOfCompleted,
		opLESetScanResponseData,
	} {
		pkt := command(t, ctrl, op)
		if len(pkt) < 7 || pkt[1] != evtCommandComplete || pkt[6] != statusSuccess {
			t.Errorf("opcode %#04x = % x", op, pkt)
		}
	}
}
