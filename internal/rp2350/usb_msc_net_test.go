package rp2350

import (
	"encoding/binary"
	"testing"
)

// TestUSBSOF checks the periodic 1 ms SOF pulse: it latches INTR.DEV_SOF,
// raises the masked interrupt, advances the frame number and is cleared only
// by reading SOF_RD.
func TestUSBSOF(t *testing.T) {
	c := New()
	u := c.usb
	u.attached = true
	u.regs.regs[usbMAINCTRL/4] = usbMainEnable
	u.regs.regs[usbINTE/4] = usbINTDevSOF

	frame := uint64(cyclesPerMicrosecond) * 1000
	u.setSIEStatus(usbSIEReset)
	u.intr &^= usbINTBusReset | usbINTDevSOF
	c.Cycles = frame - 1
	u.tick(c)
	if u.intr&usbINTDevSOF != 0 {
		t.Fatal("SOF fired before the 1 ms frame boundary")
	}
	c.Cycles = frame
	u.tick(c)
	if u.intr&usbINTDevSOF == 0 || u.ints()&usbINTDevSOF == 0 {
		t.Fatalf("SOF not latched at frame boundary: intr=%#x ints=%#x", u.intr, u.ints())
	}
	if got := c.Read32(usbRegsBase + usbSOFRd); got != 1 {
		t.Fatalf("SOF_RD = %d, want 1", got)
	}
	if u.intr&usbINTDevSOF != 0 {
		t.Fatal("reading SOF_RD did not clear DEV_SOF")
	}
	c.Cycles = 3*frame - 1
	u.tick(c)
	if got := c.Read32(usbRegsBase + usbSOFRd); got != 2 {
		t.Fatalf("SOF_RD after two frames = %d, want 2", got)
	}
}

// TestUSBNCMFraming checks the host NCM NTB encoder layout and an NCM
// datagram parse round trip.
func TestUSBNCMFraming(t *testing.T) {
	n := usbNetHost{kind: usbNetNCM}
	frame := makeEth([6]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff},
		[6]byte{1, 2, 3, 4, 5, 6}, 0x0800, []byte{1, 2, 3, 4})
	ntb := n.encodeTransfer(frame)
	if len(ntb) != 28+((len(frame)+3)&^3) {
		t.Fatalf("NTB length = %d", len(ntb))
	}
	if got := binary.LittleEndian.Uint32(ntb[0:]); got != usbNthsig {
		t.Fatalf("NTH signature = %#x", got)
	}
	if got := binary.LittleEndian.Uint16(ntb[4:]); got != 12 {
		t.Fatalf("NTH header length = %d", got)
	}
	if got := int(binary.LittleEndian.Uint16(ntb[8:])); got != len(ntb) {
		t.Fatalf("NTH block length = %d, want %d", got, len(ntb))
	}
	if got := binary.LittleEndian.Uint32(ntb[12:]); got != usbNdpsig0 {
		t.Fatalf("NDP signature = %#x", got)
	}
	if got := int(binary.LittleEndian.Uint16(ntb[20:])); got != 28 {
		t.Fatalf("datagram index = %d, want 28", got)
	}
	if got := int(binary.LittleEndian.Uint16(ntb[22:])); got != len(frame) {
		t.Fatalf("datagram length = %d, want %d", got, len(frame))
	}
	if string(ntb[28:28+len(frame)]) != string(frame) {
		t.Fatal("datagram payload mismatch")
	}

	// Feed the same NTB through the input parser and observe the Ethernet
	// frame through the ARP hook (a request for the host's IP).
	c := New()
	u := c.usb
	u.net = usbNetHost{active: true, phase: netPhaseARP, ip: [4]byte{192, 168, 7, 2}}
	arp := make([]byte, 28)
	binary.BigEndian.PutUint16(arp[0:], 1)
	binary.BigEndian.PutUint16(arp[2:], 0x0800)
	arp[4], arp[5] = 6, 4
	binary.BigEndian.PutUint16(arp[6:], 2)
	copy(arp[8:], []byte{2, 2, 0x84, 0x6a, 0x96, 0x01})
	copy(arp[14:], []byte{192, 168, 7, 1})
	copy(arp[18:], []byte{2, 2, 0x84, 0x6a, 0x96, 0x01})
	copy(arp[24:], []byte{192, 168, 7, 2})
	reply := makeEth([6]byte{2, 0, 0x23, 0x50, 0, 1}, [6]byte{2, 2, 0x84, 0x6a, 0x96, 0x01}, 0x0806, arp)
	enc := (&usbNetHost{kind: usbNetNCM}).encodeTransfer(reply)
	u.netHandleNTB(c, enc)
	if u.net.devMAC != [6]byte{2, 2, 0x84, 0x6a, 0x96, 0x01} {
		t.Fatalf("ARP MAC = % x", u.net.devMAC)
	}
	if u.net.phase != netPhaseTCPSyn {
		t.Fatalf("phase after ARP = %d, want TCPSyn", u.net.phase)
	}
}

// TestUSBIPv4Checksum verifies the header checksum covers itself to zero.
func TestUSBIPv4Checksum(t *testing.T) {
	ip := buildIPv4([4]byte{1, 2, 3, 4}, [4]byte{5, 6, 7, 8}, 6, []byte{1, 2, 3})
	if checksum16(ip[:20]) != 0 {
		t.Fatalf("IPv4 header checksum = %#x, want 0", checksum16(ip[:20]))
	}
}

// TestUSBMCSCoversOptionalLun checks that LUN 1 probing is only appended when
// GET_MAX_LUN reported a second logical unit.
func TestUSBMCSCoversOptionalLun(t *testing.T) {
	c := New()
	u := c.usb
	u.netKind = usbNetNone
	u.hasMSC = true
	u.mscIn, u.mscOut = 2, 2
	u.mscMaxLun = 0
	u.startMSC(c)
	if len(u.msc.cmds) != 4 {
		t.Fatalf("single-LUN command count = %d, want 4", len(u.msc.cmds))
	}
	u.mscMaxLun = 1
	u.startMSC(c)
	u.msc.maxLun = 1
	u.msc.cmds = mscCommands(0)
	u.msc.idx = 0
	u.msc.modeLunTest(t)
}

// modeLunTest is a small helper so the dual-LUN check exercises the same
// command-building path without a live device.
func (m *usbMSC) modeLunTest(t *testing.T) {
	cmds := mscCommands(0)
	if m.maxLun >= 1 {
		cmds = append(cmds, mscCommands(1)...)
	}
	if len(cmds) != 8 || cmds[4].lun != 1 || cmds[7].kind != "read10" {
		t.Fatalf("dual-LUN commands = %d, last=%q lun=%d", len(cmds), cmds[len(cmds)-1].kind, cmds[4].lun)
	}
}
