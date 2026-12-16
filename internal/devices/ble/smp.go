package ble

import (
	"bytes"
	"crypto/ecdh"
)

// SMP PDU opcodes.
const (
	smpPairingRequest      byte = 0x01
	smpPairingResponse     byte = 0x02
	smpPairingConfirm      byte = 0x03
	smpPairingRandom       byte = 0x04
	smpPairingFailed       byte = 0x05
	smpSecurityRequest     byte = 0x0B
	smpPairingPublicKey    byte = 0x0C
	smpPairingDHKeyCheck   byte = 0x0D
	smpIOcapNoInputOutput  byte = 0x03
	smpAuthReqSecureConns  byte = 0x08
	smpReasonConfirmFailed byte = 0x04
	smpReasonDHKeyFailed   byte = 0x0B
	smpReasonAuthReqs      byte = 0x03
	smpReasonInvalidParams byte = 0x0A
)

type smpState int

const (
	smpIdle smpState = iota
	smpWaitPairingResponse
	smpWaitInitPK
	smpWaitConfirm
	smpWaitInitRandom
	smpWaitRespRandom
	smpWaitRespCheck
	smpWaitInitCheck
	smpWaitStartEncryption
	smpWaitHostEncryption
	smpDone
)

// smpSession is the virtual peer's LE Secure Connections (Just Works) state
// machine for one connection. When the host is central the peer is the SMP
// responder; when the host is the peripheral the peer acts as the central
// initiator and drives the host controller's LE Long Term Key Request flow.
type smpSession struct {
	ctrl      *Controller
	conn      *connection
	initiator bool
	state     smpState

	ioCap      byte
	authReq    byte
	maxKey     byte
	localPair  [7]byte
	peerPair   [7]byte
	haveLocal  bool
	havePeer   bool
	priv       *ecdh.PrivateKey
	localPub   [64]byte
	peerPub    [64]byte
	havePub    bool
	dhkey      [32]byte
	haveDHKey  bool
	localNonce [16]byte
	peerNonce  [16]byte
	localConf  [16]byte
	peerConf   [16]byte
	haveConf   bool
	ltk        [16]byte
	macKey     [16]byte
	hasLTK     bool
	localCheck [16]byte
	peerCheck  [16]byte
	encrypted  bool
	paired     bool
	failed     byte
}

func newSMP(ctrl *Controller, conn *connection, initiator bool) *smpSession {
	return &smpSession{
		ctrl:      ctrl,
		conn:      conn,
		initiator: initiator,
		ioCap:     smpIOcapNoInputOutput,
		authReq:   smpAuthReqSecureConns,
		maxKey:    16,
	}
}

func (s *smpSession) send(pdu []byte) {
	s.ctrl.sendL2CAP(s.conn, smCID, pdu)
}

func (s *smpSession) fail(reason byte) {
	if s.state == smpDone {
		return
	}
	s.failed = reason
	s.state = smpDone
	s.send([]byte{smpPairingFailed, reason})
}

func (s *smpSession) generateKey() {
	priv, pub := generateP256(s.ctrl.rng)
	s.priv = priv
	s.localPub = pub
}

func (s *smpSession) randomNonce() {
	if _, err := s.ctrl.rng.Read(s.localNonce[:]); err != nil {
		panic("ble: deterministic PRNG failed")
	}
}

func (s *smpSession) pairingPacket(code byte) []byte {
	pair := make([]byte, 7)
	pair[0] = code
	pair[1] = s.ioCap
	pair[2] = 0
	pair[3] = s.authReq
	pair[4] = s.maxKey
	// Key distribution: the examples do not bond, so no keys are exchanged.
	pair[5], pair[6] = 0, 0
	copy(s.localPair[:], pair)
	s.haveLocal = true
	return pair
}

func (s *smpSession) validPairing(pair []byte) bool {
	if len(pair) < 7 {
		return false
	}
	if pair[1] > 4 || pair[4] < 7 || pair[4] > 16 {
		return false
	}
	return pair[3]&smpAuthReqSecureConns != 0
}

func (s *smpSession) parsePublicKey(pdu []byte) bool {
	if len(pdu) != 65 {
		return false
	}
	var x, y [32]byte
	reverseCopy(x[:], pdu[1:33])
	reverseCopy(y[:], pdu[33:65])
	pub, err := parseP256(x[:], y[:])
	if err != nil {
		return false
	}
	dh, err := s.priv.ECDH(pub)
	if err != nil {
		return false
	}
	copy(s.peerPub[:32], x[:])
	copy(s.peerPub[32:], y[:])
	copy(s.dhkey[:], dh)
	s.havePub = true
	s.haveDHKey = true
	return true
}

func (s *smpSession) sendPublicKey() {
	pdu := make([]byte, 65)
	pdu[0] = smpPairingPublicKey
	reverseCopy(pdu[1:33], s.localPub[:32])
	reverseCopy(pdu[33:65], s.localPub[32:])
	s.send(pdu)
}

func (s *smpSession) sendConfirm() {
	pdu := make([]byte, 17)
	pdu[0] = smpPairingConfirm
	reverseCopy(pdu[1:17], s.localConf[:])
	s.send(pdu)
}

func (s *smpSession) sendRandom() {
	pdu := make([]byte, 17)
	pdu[0] = smpPairingRandom
	reverseCopy(pdu[1:17], s.localNonce[:])
	s.send(pdu)
}

func (s *smpSession) sendDHKeyCheck() {
	pdu := make([]byte, 17)
	pdu[0] = smpPairingDHKeyCheck
	reverseCopy(pdu[1:17], s.localCheck[:])
	s.send(pdu)
}

func (s *smpSession) masterSlave() (master, slave [7]byte) {
	if s.conn.role == hciRoleCentral {
		copy(master[1:], s.ctrl.hostAddr[:])
		master[0] = 0
		copy(slave[1:], s.conn.peerAddr[:])
		slave[0] = s.conn.peerType
	} else {
		copy(master[1:], s.conn.peerAddr[:])
		master[0] = s.conn.peerType
		copy(slave[1:], s.ctrl.hostAddr[:])
		slave[0] = 0
	}
	return master, slave
}

func (s *smpSession) deriveKeys() {
	master, slave := s.masterSlave()
	na, nb := s.localNonce, s.peerNonce
	if !s.initiator {
		na, nb = s.peerNonce, s.localNonce
	}
	s.macKey, s.ltk = smpF5(s.dhkey[:], na[:], nb[:], master[:], slave[:])
	s.hasLTK = true
}

func (s *smpSession) localConfirm() [16]byte {
	return smpF4(s.localPub[:], s.peerPub[:], s.localNonce[:], 0)
}

func (s *smpSession) peerConfirmMatches() bool {
	want := smpF4(s.peerPub[:], s.localPub[:], s.peerNonce[:], 0)
	return bytes.Equal(want[:], s.peerConf[:])
}

// checkForLocal computes the DHKey check this side sends.
func (s *smpSession) checkForLocal() [16]byte {
	master, slave := s.masterSlave()
	var zero [16]byte
	if s.initiator {
		return smpF6(s.macKey[:], s.localNonce[:], s.peerNonce[:], zero[:],
			smpIOcap(s.localPair[:]), master[:], slave[:])
	}
	return smpF6(s.macKey[:], s.localNonce[:], s.peerNonce[:], zero[:],
		smpIOcap(s.localPair[:]), slave[:], master[:])
}

// checkPeerExpected computes the DHKey check the peer is expected to send.
func (s *smpSession) checkPeerExpected() [16]byte {
	master, slave := s.masterSlave()
	var zero [16]byte
	if s.initiator {
		// Peer is the responder: Eb = f6(W, Nb, Na, rb, IOcapB, slave, master).
		return smpF6(s.macKey[:], s.peerNonce[:], s.localNonce[:], zero[:],
			smpIOcap(s.peerPair[:]), slave[:], master[:])
	}
	// Peer is the initiator: Ea = f6(W, Na, Nb, ra, IOcapA, master, slave).
	return smpF6(s.macKey[:], s.peerNonce[:], s.localNonce[:], zero[:],
		smpIOcap(s.peerPair[:]), master[:], slave[:])
}

func (s *smpSession) handle(pdu []byte) {
	if len(pdu) == 0 {
		return
	}
	switch pdu[0] {
	case smpPairingFailed:
		s.state = smpDone
		if len(pdu) > 1 {
			s.failed = pdu[1]
		}
		return
	case smpSecurityRequest:
		if s.initiator && s.state == smpIdle {
			if s.conn.central != nil {
				s.conn.central.onSecurityRequest()
			}
			s.startInitiator()
		}
		return
	case smpPairingRequest:
		if !s.initiator && s.state == smpIdle {
			s.onPairingRequest(pdu)
		}
		return
	}

	if s.state == smpDone {
		return
	}
	code := pdu[0]
	if s.initiator {
		s.handleInitiator(code, pdu)
	} else {
		s.handleResponder(code, pdu)
	}
}

func (s *smpSession) startInitiator() {
	s.generateKey()
	s.randomNonce()
	s.state = smpWaitPairingResponse
	s.send(s.pairingPacket(smpPairingRequest))
}

func (s *smpSession) onPairingRequest(pdu []byte) {
	if len(pdu) != 7 || !s.validPairing(pdu) {
		s.fail(smpReasonInvalidParams)
		return
	}
	copy(s.peerPair[:], pdu[:7])
	s.havePeer = true
	s.generateKey()
	s.randomNonce()
	s.state = smpWaitInitPK
	s.send(s.pairingPacket(smpPairingResponse))
}

func (s *smpSession) handleInitiator(code byte, pdu []byte) {
	switch code {
	case smpPairingResponse:
		if s.state != smpWaitPairingResponse || len(pdu) != 7 || !s.validPairing(pdu) {
			s.fail(smpReasonInvalidParams)
			return
		}
		copy(s.peerPair[:], pdu[:7])
		s.havePeer = true
		s.state = smpWaitInitPK
		s.sendPublicKey()
	case smpPairingPublicKey:
		if s.state != smpWaitInitPK || !s.parsePublicKey(pdu) {
			s.fail(smpReasonInvalidParams)
			return
		}
		s.state = smpWaitConfirm
	case smpPairingConfirm:
		if s.state != smpWaitConfirm || len(pdu) != 17 {
			s.fail(smpReasonInvalidParams)
			return
		}
		reverseCopy(s.peerConf[:], pdu[1:17])
		s.haveConf = true
		s.state = smpWaitRespRandom
		// BTstack's initiator sends Pairing Random after receiving the
		// responder's confirm value (no initiator confirm in Just Works).
		s.sendRandom()
	case smpPairingRandom:
		if s.state != smpWaitRespRandom || len(pdu) != 17 || !s.haveConf {
			s.fail(smpReasonInvalidParams)
			return
		}
		reverseCopy(s.peerNonce[:], pdu[1:17])
		if !s.peerConfirmMatches() {
			s.fail(smpReasonConfirmFailed)
			return
		}
		s.deriveKeys()
		s.localCheck = s.checkForLocal()
		s.state = smpWaitRespCheck
		s.sendDHKeyCheck()
	case smpPairingDHKeyCheck:
		if s.state != smpWaitRespCheck || len(pdu) != 17 {
			s.fail(smpReasonInvalidParams)
			return
		}
		reverseCopy(s.peerCheck[:], pdu[1:17])
		want := s.checkPeerExpected()
		if !bytes.Equal(want[:], s.peerCheck[:]) {
			s.fail(smpReasonDHKeyFailed)
			return
		}
		s.state = smpWaitHostEncryption
		s.ctrl.requestLTK(s.conn)
	default:
		s.fail(smpReasonInvalidParams)
	}
}

func (s *smpSession) handleResponder(code byte, pdu []byte) {
	switch code {
	case smpPairingPublicKey:
		if s.state != smpWaitInitPK || !s.parsePublicKey(pdu) {
			s.fail(smpReasonInvalidParams)
			return
		}
		s.localConf = s.localConfirm()
		s.state = smpWaitInitRandom
		s.sendPublicKey()
		s.sendConfirm()
	case smpPairingConfirm:
		if len(pdu) != 17 {
			s.fail(smpReasonInvalidParams)
			return
		}
		reverseCopy(s.peerConf[:], pdu[1:17])
		s.haveConf = true
	case smpPairingRandom:
		if s.state != smpWaitInitRandom || len(pdu) != 17 {
			s.fail(smpReasonInvalidParams)
			return
		}
		reverseCopy(s.peerNonce[:], pdu[1:17])
		if s.haveConf {
			want := smpF4(s.peerPub[:], s.localPub[:], s.peerNonce[:], 0)
			if !bytes.Equal(want[:], s.peerConf[:]) {
				s.fail(smpReasonConfirmFailed)
				return
			}
		}
		s.deriveKeys()
		s.localCheck = s.checkForLocal()
		s.state = smpWaitInitCheck
		s.sendRandom()
	case smpPairingDHKeyCheck:
		if s.state != smpWaitInitCheck || len(pdu) != 17 {
			s.fail(smpReasonInvalidParams)
			return
		}
		reverseCopy(s.peerCheck[:], pdu[1:17])
		want := s.checkPeerExpected()
		if !bytes.Equal(want[:], s.peerCheck[:]) {
			s.fail(smpReasonDHKeyFailed)
			return
		}
		s.state = smpWaitStartEncryption
		s.sendDHKeyCheck()
	default:
		s.fail(smpReasonInvalidParams)
	}
}

// markEncrypted completes the pairing when the controller enables link
// encryption (from HCI_LE_Start_Encryption when the host is central, or the
// LTK reply flow when the host is peripheral).
func (s *smpSession) markEncrypted() {
	s.encrypted = true
	if s.state == smpWaitStartEncryption || s.state == smpWaitHostEncryption {
		s.paired = true
		s.state = smpDone
	}
}
