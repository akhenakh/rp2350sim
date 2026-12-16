package ble

import (
	"encoding/binary"
	"fmt"

	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

type centralState int

const (
	centralSendMTU centralState = iota
	centralWaitMTU
	centralSendService
	centralWaitService
	centralSendChars
	centralWaitChars
	centralSendValue
	centralWaitValue
	centralSendCCCD
	centralWaitCCCD
	centralDone
)

const (
	centralGrace     = 25 * 1000 * rp2350.CyclesPerMicrosecond
	centralPairGrace = 2 * 1000 * rp2350.CyclesPerMicrosecond
)

// centralProbe is the scripted GATT client on the other side of the air when
// the host advertises as a peripheral. It discovers the Environmental Sensing
// temperature characteristic, reads it, enables notifications and validates
// notifications sent by the host's ATT server.
type centralProbe struct {
	ctrl *Controller
	conn *connection

	state centralState
	due   uint64

	waitingSecurity bool
	encrypted       bool

	serviceStart, serviceEnd uint16
	charDecl, charValue      uint16
	charProps                byte

	notifications         bool
	notificationsReceived int
	lastTemp              uint16
	lastValue             []byte
	err                   string
}

func newCentralProbe(ctrl *Controller, conn *connection) *centralProbe {
	return &centralProbe{
		ctrl:  ctrl,
		conn:  conn,
		state: centralSendMTU,
	}
}

func (p *centralProbe) start(at uint64) {
	p.due = at
	p.ctrl.armProbe()
}

func (p *centralProbe) onSecurityRequest() {
	p.waitingSecurity = true
	p.due = 0
	p.ctrl.armProbe()
}

func (p *centralProbe) onEncrypted() {
	p.encrypted = true
	p.waitingSecurity = false
	if p.state != centralDone {
		p.start(p.ctrl.chip.Cycles + centralPairGrace)
	}
}

func (p *centralProbe) scheduleNext(state centralState) {
	p.state = state
	p.due = p.ctrl.chip.Cycles + centralPairGrace
	p.ctrl.armProbe()
}

func (p *centralProbe) send(pdu []byte) {
	p.ctrl.sendL2CAP(p.conn, attCID, pdu)
}

func (p *centralProbe) step() {
	p.due = 0
	if p.waitingSecurity {
		return
	}
	switch p.state {
	case centralSendMTU:
		p.send([]byte{attExchangeMTUReq, 0xF7, 0x00}) // 247
		p.state = centralWaitMTU
	case centralSendService:
		p.send([]byte{attFindByTypeValueReq,
			0x01, 0x00, 0xFF, 0xFF,
			0x00, 0x28, // primary service
			0x1A, 0x18}) // Environmental Sensing
		p.state = centralWaitService
	case centralSendChars:
		p.send([]byte{attReadByTypeReq,
			byte(p.serviceStart), byte(p.serviceStart >> 8),
			byte(p.serviceEnd), byte(p.serviceEnd >> 8),
			0x03, 0x28}) // characteristic declaration
		p.state = centralWaitChars
	case centralSendValue:
		p.send([]byte{attReadReq, byte(p.charValue), byte(p.charValue >> 8)})
		p.state = centralWaitValue
	case centralSendCCCD:
		cccd := p.charValue + 1
		p.send([]byte{attWriteReq, byte(cccd), byte(cccd >> 8), 0x01, 0x00})
		p.state = centralWaitCCCD
	}
}

func (p *centralProbe) handleATT(pdu []byte) {
	if len(pdu) == 0 {
		return
	}
	switch pdu[0] {
	case attErrorResponse:
		p.err = fmt.Sprintf("ATT error %#x for request %#x on handle %#x",
			attErrAt(pdu, 4), attErrAt(pdu, 1), attErrU16(pdu, 2))
		p.state = centralDone
		p.due = 0
		return
	case attHandleValueNotify, attHandleValueIndication:
		if len(pdu) >= 3 {
			handle := binary.LittleEndian.Uint16(pdu[1:3])
			if handle == p.charValue {
				p.lastValue = append(p.lastValue[:0], pdu[3:]...)
				if len(p.lastValue) >= 2 {
					p.lastTemp = binary.LittleEndian.Uint16(p.lastValue)
				}
				p.notificationsReceived++
			}
		}
		if pdu[0] == attHandleValueIndication {
			p.send([]byte{attHandleConfirmation})
		}
		return
	}

	switch p.state {
	case centralWaitMTU:
		if pdu[0] != attExchangeMTURsp || len(pdu) < 3 {
			return
		}
		mtu := binary.LittleEndian.Uint16(pdu[1:3])
		if mtu > defaultMTU {
			p.conn.mtu = mtu
		}
		p.scheduleNext(centralSendService)
	case centralWaitService:
		if pdu[0] != attFindByTypeValueRsp || len(pdu) < 5 {
			return
		}
		found := false
		for i := 1; i+4 <= len(pdu); i += 4 {
			start := binary.LittleEndian.Uint16(pdu[i:])
			end := binary.LittleEndian.Uint16(pdu[i+2:])
			if start != 0 {
				p.serviceStart, p.serviceEnd = start, end
				found = true
				break
			}
		}
		if !found {
			p.err = "environmental sensing service not found"
			p.state = centralDone
			return
		}
		p.scheduleNext(centralSendChars)
	case centralWaitChars:
		if pdu[0] != attReadByTypeRsp || len(pdu) < 3 {
			return
		}
		entryLen := int(pdu[1])
		if entryLen < 7 {
			p.err = "malformed read-by-type response"
			p.state = centralDone
			return
		}
		found := false
		for i := 2; i+entryLen <= len(pdu); i += entryLen {
			handle := binary.LittleEndian.Uint16(pdu[i:])
			props := pdu[i+2]
			valueHandle := binary.LittleEndian.Uint16(pdu[i+3:])
			uuid := binary.LittleEndian.Uint16(pdu[i+5:])
			if uuid == temperatureUUID {
				p.charDecl, p.charValue, p.charProps = handle, valueHandle, props
				found = true
				break
			}
		}
		if !found {
			p.err = "temperature characteristic not found"
			p.state = centralDone
			return
		}
		p.scheduleNext(centralSendValue)
	case centralWaitValue:
		if pdu[0] != attReadRsp || len(pdu) < 3 {
			return
		}
		p.lastValue = append(p.lastValue[:0], pdu[1:]...)
		p.lastTemp = binary.LittleEndian.Uint16(pdu[1:])
		p.scheduleNext(centralSendCCCD)
	case centralWaitCCCD:
		if pdu[0] != attWriteRsp {
			return
		}
		p.notifications = true
		p.state = centralDone
		p.due = 0
	}
}

func attErrAt(pdu []byte, i int) byte {
	if i < len(pdu) {
		return pdu[i]
	}
	return 0
}

func attErrU16(pdu []byte, i int) uint16 {
	if i+1 < len(pdu) {
		return binary.LittleEndian.Uint16(pdu[i:])
	}
	return 0
}
