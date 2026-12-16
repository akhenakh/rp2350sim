package ble

import (
	"bytes"
	"testing"
)

func TestPeerFindInfoAndReadGroup(t *testing.T) {
	p := newPeer()
	p.handleATT([]byte{attExchangeMTUReq, 0xF7, 0x00})
	rsp, _ := p.handleATT([]byte{attFindInfoReq, 0x10, 0x00, 0x14, 0x00})
	if len(rsp) < 2 || rsp[0] != attFindInfoRsp || rsp[1] != 1 {
		t.Fatalf("find info = % x", rsp)
	}
	// 0x0011 declaration, 0x0012 temperature, 0x0013 CCCD.
	if got := (len(rsp) - 2) / 4; got < 2 {
		t.Fatalf("find info entries = %d (% x)", got, rsp)
	}
	rsp, _ = p.handleATT([]byte{attReadByGroupReq, 0x01, 0x00, 0x10, 0x00, 0x00, 0x28})
	if len(rsp) < 8 || rsp[0] != attReadByGroupRsp || rsp[1] != 6 {
		t.Fatalf("read by group = % x", rsp)
	}
}

func TestPeerReadBlobAndReadMultiple(t *testing.T) {
	p := newPeer()
	p.handleATT([]byte{attExchangeMTUReq, 23, 0})
	// Manufacturer name is longer than the 23-byte default MTU.
	rsp, _ := p.handleATT([]byte{attReadReq, byte(manufacturerValueHandle), byte(manufacturerValueHandle >> 8)})
	if len(rsp) != 23 || rsp[0] != attReadRsp {
		t.Fatalf("manufacturer read = % x", rsp)
	}
	want := []byte("rp2350sim virtual controller")
	first := append([]byte(nil), rsp[1:]...)
	if !bytes.Equal(first, want[:22]) {
		t.Fatalf("first read = %q, want %q", first, want[:22])
	}
	rsp, _ = p.handleATT([]byte{attReadBlobReq, byte(manufacturerValueHandle), byte(manufacturerValueHandle >> 8), 22, 0})
	if rsp[0] != attReadBlobRsp || !bytes.Equal(rsp[1:], want[22:]) {
		t.Fatalf("read blob = % x, want % x", rsp, want[22:])
	}
	rsp, _ = p.handleATT([]byte{attReadBlobReq, byte(manufacturerValueHandle), byte(manufacturerValueHandle >> 8), 0xFF, 0})
	if rsp[0] != attErrorResponse || rsp[4] != attErrInvalidOffset {
		t.Fatalf("invalid offset blob = % x", rsp)
	}
	// Read Multiple of temperature (2) and gap name (9).
	req := []byte{attReadMultipleReq,
		byte(charValueHandle), byte(charValueHandle >> 8),
		byte(gapNameValueHandle), byte(gapNameValueHandle >> 8)}
	rsp, _ = p.handleATT(req)
	wantMulti := append([]byte{attReadMultipleRsp, 0x29, 0x09}, []byte("rp2350sim")...)
	if !bytes.Equal(rsp, wantMulti) {
		t.Fatalf("read multiple = % x, want % x", rsp, wantMulti)
	}
}

func TestPeerPrepareExecuteWrite(t *testing.T) {
	p := newPeer()
	req := []byte{attPrepareWriteReq, byte(vendorValueHandle), byte(vendorValueHandle >> 8), 0x02, 0x00, 0xAA, 0xBB}
	rsp, _ := p.handleATT(req)
	if rsp[0] != attPrepareWriteRsp || !bytes.Equal(rsp[1:], []byte{byte(vendorValueHandle), byte(vendorValueHandle >> 8), 0x02, 0x00, 0xAA, 0xBB}) {
		t.Fatalf("prepare write response = % x", rsp)
	}
	rsp, _ = p.handleATT([]byte{attExecuteWriteReq, 0x01})
	if !bytes.Equal(rsp, []byte{attExecuteWriteRsp}) {
		t.Fatalf("execute write response = % x", rsp)
	}
	rsp, _ = p.handleATT([]byte{attReadReq, byte(vendorValueHandle), byte(vendorValueHandle >> 8)})
	if !bytes.Equal(rsp, []byte{attReadRsp, 0x11, 0x22, 0xAA, 0xBB}) {
		t.Fatalf("vendor value after execute = % x", rsp)
	}
	// Write Command has no response and updates the same value.
	if rsp, _ := p.handleATT([]byte{attWriteCommand, byte(vendorValueHandle), byte(vendorValueHandle >> 8), 0x7E, 0x7F}); rsp != nil {
		t.Fatalf("write command response = % x", rsp)
	}
	rsp, _ = p.handleATT([]byte{attReadReq, byte(vendorValueHandle), byte(vendorValueHandle >> 8)})
	if !bytes.Equal(rsp, []byte{attReadRsp, 0x7E, 0x7F, 0xAA, 0xBB}) {
		t.Fatalf("vendor value after write cmd = % x", rsp)
	}
}

func TestPeerBatteryAndErrors(t *testing.T) {
	p := newPeer()
	rsp, _ := p.handleATT([]byte{attReadReq, byte(batteryValueHandle), byte(batteryValueHandle >> 8)})
	if !bytes.Equal(rsp, []byte{attReadRsp, 87}) {
		t.Fatalf("battery = % x", rsp)
	}
	if _, notify := p.handleATT([]byte{attWriteReq, byte(batteryCCCDHandle), byte(batteryCCCDHandle >> 8), 1, 0}); notify {
		t.Fatal("battery CCCD enabled temperature notifications")
	}
	rsp, _ = p.handleATT([]byte{attWriteReq, byte(batteryValueHandle), byte(batteryValueHandle >> 8), 1})
	if rsp[0] != attErrorResponse || rsp[4] != attErrWriteNotPermitted {
		t.Fatalf("write read-only = % x", rsp)
	}
	rsp, _ = p.handleATT([]byte{attReadReq, 0x99, 0x00})
	if rsp[0] != attErrorResponse || rsp[4] != attErrInvalidHandle {
		t.Fatalf("read unknown handle = % x", rsp)
	}
	rsp, _ = p.handleATT([]byte{attReadByTypeReq, 0x01, 0x00, 0x03, 0x00, 0x55, 0x99})
	if rsp[0] != attErrorResponse || rsp[4] != attErrAttributeNotFound {
		t.Fatalf("read by unknown type = % x", rsp)
	}
	// Minimum MTU clamp (23) keeps Read Blob chunks at 22 value bytes.
	p.handleATT([]byte{attExchangeMTUReq, 10, 0})
	rsp, _ = p.handleATT([]byte{attReadBlobReq, byte(manufacturerValueHandle), byte(manufacturerValueHandle >> 8), 0, 0})
	if len(rsp) != 23 || rsp[0] != attReadBlobRsp {
		t.Fatalf("min-mtu blob = % x", rsp)
	}
}
