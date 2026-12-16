package ble

import (
	"bytes"
	"encoding/binary"
)

// The peer exposes the Environmental Sensing service (0x181A) with a
// Temperature characteristic (0x2A6E), matching the stock Pico W
// ble_temp_reader example. The handle layout is kept stable; additional GAP,
// battery, device-information and vendor characteristics exercise the wider
// ATT protocol surface.
const (
	serviceStart    uint16 = 0x0010
	serviceEnd      uint16 = 0x0014
	charDeclHandle  uint16 = 0x0011
	charValueHandle uint16 = 0x0012
	cccdHandle      uint16 = 0x0013
	envSensingUUID  uint16 = 0x181A
	temperatureUUID uint16 = 0x2A6E

	gapNameValueHandle      uint16 = 0x0003
	batteryValueHandle      uint16 = 0x0022
	batteryCCCDHandle       uint16 = 0x0023
	manufacturerValueHandle uint16 = 0x0032
	modelValueHandle        uint16 = 0x0034
	firmwareValueHandle     uint16 = 0x0036
	vendorValueHandle       uint16 = 0x0042
)

type peerAttr struct {
	handle uint16
	typ    uint16
	value  []byte
	read   bool
	write  bool
}

var serviceEnds = map[uint16]uint16{
	0x0001:       0x0003,
	serviceStart: serviceEnd,
	0x0020:       0x0023,
	0x0030:       0x0036,
	0x0040:       0x0042,
}

type preparedWrite struct {
	handle uint16
	offset uint16
	data   []byte
}

// peer is the scripted GATT server on the other side of the air.
type peer struct {
	mtu          uint16
	temperature  uint16
	notify       bool
	notifyHandle uint16
	battery      byte
	attrs        []peerAttr
	cccd         map[uint16]uint16
	prepared     []preparedWrite
}

func newPeer() *peer {
	p := &peer{
		mtu:         defaultMTU,
		temperature: 2345,
		battery:     87,
		cccd:        make(map[uint16]uint16),
	}
	p.buildAttrs()
	return p
}

func (p *peer) addAttr(handle, typ uint16, value []byte, read, write bool) {
	p.attrs = append(p.attrs, peerAttr{
		handle: handle,
		typ:    typ,
		value:  append([]byte(nil), value...),
		read:   read,
		write:  write,
	})
}

func uuidBytes(uuid uint16) []byte {
	return []byte{byte(uuid), byte(uuid >> 8)}
}

func (p *peer) addService(handle, uuid uint16) {
	p.addAttr(handle, gattPrimaryServiceUUID, uuidBytes(uuid), true, false)
}

func (p *peer) addCharDecl(handle, valueHandle, uuid uint16, props byte) {
	p.addAttr(handle, gattCharacteristicUUID, []byte{
		props,
		byte(valueHandle), byte(valueHandle >> 8),
		byte(uuid), byte(uuid >> 8),
	}, true, false)
}

func (p *peer) addCCCD(handle uint16) {
	p.addAttr(handle, gattClientConfigUUID, []byte{0, 0}, true, true)
}

func (p *peer) buildAttrs() {
	p.addService(0x0001, 0x1800) // Generic Access
	p.addCharDecl(0x0002, gapNameValueHandle, 0x2A00, 0x02)
	p.addAttr(gapNameValueHandle, 0x2A00, []byte("rp2350sim"), true, false)

	p.addService(serviceStart, envSensingUUID)
	p.addCharDecl(charDeclHandle, charValueHandle, temperatureUUID, 0x12) // READ|NOTIFY
	p.addAttr(charValueHandle, temperatureUUID, nil, true, false)
	p.addCCCD(cccdHandle)

	p.addService(0x0020, 0x180F) // Battery Service
	p.addCharDecl(0x0021, batteryValueHandle, 0x2A19, 0x12)
	p.addAttr(batteryValueHandle, 0x2A19, nil, true, false)
	p.addCCCD(batteryCCCDHandle)

	p.addService(0x0030, 0x180A) // Device Information
	p.addCharDecl(0x0031, manufacturerValueHandle, 0x2A29, 0x02)
	p.addAttr(manufacturerValueHandle, 0x2A29, []byte("rp2350sim virtual controller"), true, false)
	p.addCharDecl(0x0033, modelValueHandle, 0x2A24, 0x02)
	p.addAttr(modelValueHandle, 0x2A24, []byte("RP2350"), true, false)
	p.addCharDecl(0x0035, firmwareValueHandle, 0x2A26, 0x02)
	p.addAttr(firmwareValueHandle, 0x2A26, []byte("1.0"), true, false)

	p.addService(0x0040, 0xFF00)                           // Vendor data (readable/writable)
	p.addCharDecl(0x0041, vendorValueHandle, 0xFF01, 0x0E) // READ|WRITE|WRITE_NO_RSP
	p.addAttr(vendorValueHandle, 0xFF01, []byte{0x11, 0x22, 0x33, 0x44}, true, true)
}

func (p *peer) findAttr(handle uint16) *peerAttr {
	for i := range p.attrs {
		if p.attrs[i].handle == handle {
			return &p.attrs[i]
		}
	}
	return nil
}

func (p *peer) value(a *peerAttr) []byte {
	switch a.handle {
	case charValueHandle:
		v := make([]byte, 2)
		binary.LittleEndian.PutUint16(v, p.temperature)
		return v
	case cccdHandle:
		v := make([]byte, 2)
		if p.notify {
			v[0] = 1
		}
		return v
	case batteryValueHandle:
		return []byte{p.battery}
	case batteryCCCDHandle:
		v := make([]byte, 2)
		binary.LittleEndian.PutUint16(v, p.cccd[a.handle])
		return v
	}
	return a.value
}

func (p *peer) errorRsp(op byte, handle uint16, reason byte) []byte {
	return []byte{attErrorResponse, op, byte(handle), byte(handle >> 8), reason}
}

// handleATT processes one ATT request and returns the response PDU. It also
// reports whether the request enabled the temperature notifications.
func (p *peer) handleATT(req []byte) ([]byte, bool) {
	if len(req) == 0 {
		return p.errorRsp(0, 0, attErrInvalidPDU), false
	}
	op := req[0]
	switch op {
	case attExchangeMTUReq:
		if len(req) != 3 {
			return p.errorRsp(op, 0, attErrInvalidPDU), false
		}
		p.mtu = max(min(binary.LittleEndian.Uint16(req[1:]), 247), 23)
		return []byte{attExchangeMTURsp, byte(p.mtu), byte(p.mtu >> 8)}, false

	case attFindInfoReq:
		if len(req) != 5 {
			return p.errorRsp(op, 0, attErrInvalidPDU), false
		}
		start := binary.LittleEndian.Uint16(req[1:])
		end := binary.LittleEndian.Uint16(req[3:])
		if start == 0 || start > end {
			return p.errorRsp(op, start, attErrInvalidHandle), false
		}
		rsp := []byte{attFindInfoRsp, 0x01}
		for _, a := range p.attrs {
			if a.handle < start || a.handle > end {
				continue
			}
			if len(rsp)+4 > int(p.mtu)-1 {
				break
			}
			rsp = append(rsp, byte(a.handle), byte(a.handle>>8), byte(a.typ), byte(a.typ>>8))
		}
		if len(rsp) == 2 {
			return p.errorRsp(op, start, attErrAttributeNotFound), false
		}
		return rsp, false

	case attFindByTypeValueReq:
		if len(req) < 9 {
			return p.errorRsp(op, 0, attErrInvalidPDU), false
		}
		start := binary.LittleEndian.Uint16(req[1:])
		end := binary.LittleEndian.Uint16(req[3:])
		typ := binary.LittleEndian.Uint16(req[5:])
		value := req[7:]
		if start == 0 || start > end {
			return p.errorRsp(op, start, attErrInvalidHandle), false
		}
		rsp := []byte{attFindByTypeValueRsp}
		for _, a := range p.attrs {
			if a.handle < start || a.handle > end || a.typ != typ || !bytes.Equal(a.value, value) {
				continue
			}
			groupEnd := serviceEnds[a.handle]
			if groupEnd == 0 {
				groupEnd = a.handle
			}
			if len(rsp)+4 > int(p.mtu)-1 {
				break
			}
			rsp = append(rsp, byte(a.handle), byte(a.handle>>8), byte(groupEnd), byte(groupEnd>>8))
		}
		if len(rsp) == 1 {
			return p.errorRsp(op, start, attErrAttributeNotFound), false
		}
		return rsp, false

	case attReadByTypeReq:
		return p.readByType(req), false

	case attReadByGroupReq:
		if len(req) < 7 {
			return p.errorRsp(op, 0, attErrInvalidPDU), false
		}
		start := binary.LittleEndian.Uint16(req[1:])
		end := binary.LittleEndian.Uint16(req[3:])
		typ := binary.LittleEndian.Uint16(req[5:])
		if start == 0 || start > end {
			return p.errorRsp(op, start, attErrInvalidHandle), false
		}
		entryLen := 6
		uuidLen := 2
		if len(req) == 21 {
			entryLen, uuidLen = 20, 16
		}
		rsp := []byte{attReadByGroupRsp, byte(entryLen)}
		for _, a := range p.attrs {
			if a.handle < start || a.handle > end || a.typ != typ {
				continue
			}
			if len(rsp)+entryLen > int(p.mtu)-1 {
				break
			}
			groupEnd := serviceEnds[a.handle]
			if groupEnd == 0 {
				groupEnd = a.handle
			}
			rsp = append(rsp, byte(a.handle), byte(a.handle>>8), byte(groupEnd), byte(groupEnd>>8))
			if uuidLen == 2 && len(a.value) == 2 {
				rsp = append(rsp, a.value...)
			} else {
				// 128-bit UUIDs are not exposed by the scripted DB.
				rsp = append(rsp, make([]byte, uuidLen)...)
			}
		}
		if len(rsp) == 2 {
			return p.errorRsp(op, start, attErrAttributeNotFound), false
		}
		return rsp, false

	case attReadReq:
		if len(req) != 3 {
			return p.errorRsp(op, 0, attErrInvalidPDU), false
		}
		handle := binary.LittleEndian.Uint16(req[1:])
		a := p.findAttr(handle)
		if a == nil {
			return p.errorRsp(op, handle, attErrInvalidHandle), false
		}
		if !a.read {
			return p.errorRsp(op, handle, attErrReadNotPermitted), false
		}
		v := p.value(a)
		maxLen := int(p.mtu) - 1
		if len(v) > maxLen {
			v = v[:maxLen]
		}
		return append([]byte{attReadRsp}, v...), false

	case attReadBlobReq:
		if len(req) != 5 {
			return p.errorRsp(op, 0, attErrInvalidPDU), false
		}
		handle := binary.LittleEndian.Uint16(req[1:])
		offset := int(binary.LittleEndian.Uint16(req[3:]))
		a := p.findAttr(handle)
		if a == nil {
			return p.errorRsp(op, handle, attErrInvalidHandle), false
		}
		if !a.read {
			return p.errorRsp(op, handle, attErrReadNotPermitted), false
		}
		v := p.value(a)
		if offset > len(v) {
			return p.errorRsp(op, handle, attErrInvalidOffset), false
		}
		if offset == len(v) && offset != 0 {
			return p.errorRsp(op, handle, attErrInvalidOffset), false
		}
		chunk := v[offset:]
		if maxLen := int(p.mtu) - 1; len(chunk) > maxLen {
			chunk = chunk[:maxLen]
		}
		return append([]byte{attReadBlobRsp}, chunk...), false

	case attReadMultipleReq:
		if len(req) < 3 || (len(req)-1)%2 != 0 {
			return p.errorRsp(op, 0, attErrInvalidPDU), false
		}
		rsp := []byte{attReadMultipleRsp}
		for i := 1; i+1 < len(req); i += 2 {
			handle := binary.LittleEndian.Uint16(req[i:])
			a := p.findAttr(handle)
			if a == nil {
				return p.errorRsp(op, handle, attErrAttributeNotFound), false
			}
			if !a.read {
				return p.errorRsp(op, handle, attErrReadNotPermitted), false
			}
			v := p.value(a)
			if len(rsp)+len(v) > int(p.mtu)-1 {
				return p.errorRsp(op, handle, attErrInvalidPDU), false
			}
			rsp = append(rsp, v...)
		}
		return rsp, false

	case attWriteReq:
		if len(req) < 3 {
			return p.errorRsp(op, 0, attErrInvalidPDU), false
		}
		handle := binary.LittleEndian.Uint16(req[1:])
		rsp, notify, errReason := p.writeValue(handle, 0, req[3:], false)
		if errReason != 0 {
			return p.errorRsp(op, handle, errReason), false
		}
		if rsp == nil {
			rsp = []byte{attWriteRsp}
		}
		return rsp, notify

	case attWriteCommand:
		if len(req) < 3 {
			return nil, false
		}
		handle := binary.LittleEndian.Uint16(req[1:])
		_, notify, _ := p.writeValue(handle, 0, req[3:], false)
		return nil, notify

	case attPrepareWriteReq:
		if len(req) < 5 {
			return p.errorRsp(op, 0, attErrInvalidPDU), false
		}
		handle := binary.LittleEndian.Uint16(req[1:])
		offset := binary.LittleEndian.Uint16(req[3:])
		a := p.findAttr(handle)
		if a == nil {
			return p.errorRsp(op, handle, attErrInvalidHandle), false
		}
		if !a.write {
			return p.errorRsp(op, handle, attErrWriteNotPermitted), false
		}
		val := append([]byte(nil), req[5:]...)
		p.prepared = append(p.prepared, preparedWrite{handle: handle, offset: offset, data: val})
		rsp := []byte{attPrepareWriteRsp, byte(handle), byte(handle >> 8), byte(offset), byte(offset >> 8)}
		return append(rsp, val...), false

	case attExecuteWriteReq:
		if len(req) != 2 {
			return p.errorRsp(op, 0, attErrInvalidPDU), false
		}
		notify := false
		if req[1] == 1 {
			for _, pw := range p.prepared {
				_, n, _ := p.writeValue(pw.handle, int(pw.offset), pw.data, true)
				if n {
					notify = true
				}
			}
		}
		p.prepared = p.prepared[:0]
		return []byte{attExecuteWriteRsp}, notify

	case attHandleConfirmation:
		return nil, false

	default:
		return p.errorRsp(op, 0, attErrRequestNotSupported), false
	}
}

func (p *peer) readByType(req []byte) []byte {
	if len(req) < 7 {
		return p.errorRsp(attReadByTypeReq, 0, attErrInvalidPDU)
	}
	start := binary.LittleEndian.Uint16(req[1:])
	end := binary.LittleEndian.Uint16(req[3:])
	uuidLen := len(req) - 5
	if uuidLen != 2 && uuidLen != 16 {
		return p.errorRsp(attReadByTypeReq, 0, attErrInvalidPDU)
	}
	if start == 0 || start > end {
		return p.errorRsp(attReadByTypeReq, start, attErrInvalidHandle)
	}
	typ := binary.LittleEndian.Uint16(req[5:])
	if uuidLen == 16 {
		return p.errorRsp(attReadByTypeReq, start, attErrAttributeNotFound)
	}
	// Collect matching readable attributes. All entries share one length.
	var picked [][]byte
	entryLen := 0
	for i := range p.attrs {
		a := &p.attrs[i]
		if a.handle < start || a.handle > end || a.typ != typ || !a.read {
			continue
		}
		v := p.value(a)
		if entryLen == 0 {
			entryLen = 2 + len(v)
		}
		if 2+len(v) != entryLen {
			break
		}
		entry := make([]byte, 2+len(v))
		binary.LittleEndian.PutUint16(entry, a.handle)
		copy(entry[2:], v)
		picked = append(picked, entry)
	}
	if len(picked) == 0 {
		return p.errorRsp(attReadByTypeReq, start, attErrAttributeNotFound)
	}
	rsp := []byte{attReadByTypeRsp, byte(entryLen)}
	for _, entry := range picked {
		if len(rsp)+len(entry) > int(p.mtu)-1 {
			break
		}
		rsp = append(rsp, entry...)
	}
	if len(rsp) <= 2 {
		return p.errorRsp(attReadByTypeReq, start, attErrInvalidPDU)
	}
	return rsp
}

// writeValue applies a write to an attribute. offset is used by prepared
// writes. It returns a response override, whether notifications were enabled
// and an ATT error reason (0 on success).
func (p *peer) writeValue(handle uint16, offset int, data []byte, prepared bool) ([]byte, bool, byte) {
	a := p.findAttr(handle)
	if a == nil {
		return nil, false, attErrInvalidHandle
	}
	if !a.write {
		return nil, false, attErrWriteNotPermitted
	}
	switch handle {
	case cccdHandle, batteryCCCDHandle:
		if offset != 0 || len(data) != 2 {
			return nil, false, attErrInvalidPDU
		}
		val := binary.LittleEndian.Uint16(data)
		if val > 2 {
			return nil, false, attErrInvalidPDU
		}
		p.cccd[handle] = val
		if handle == cccdHandle {
			p.notify = val&0x0001 != 0
			p.notifyHandle = charValueHandle
			return nil, p.notify, 0
		}
		return nil, false, 0
	case vendorValueHandle:
		if offset < 0 || offset+len(data) > 512 {
			return nil, false, attErrInvalidOffset
		}
		if offset+len(data) > len(a.value) {
			ext := make([]byte, offset+len(data))
			copy(ext, a.value)
			a.value = ext
		}
		copy(a.value[offset:], data)
		return nil, false, 0
	default:
		// Read-only characteristic value or declaration.
		return nil, false, attErrWriteNotPermitted
	}
}

// notification builds a Handle Value Notification carrying the temperature.
func (p *peer) notification() []byte {
	if !p.notify || p.notifyHandle == 0 {
		return nil
	}
	return []byte{attHandleValueNotify,
		byte(p.notifyHandle), byte(p.notifyHandle >> 8),
		byte(p.temperature), byte(p.temperature >> 8)}
}
