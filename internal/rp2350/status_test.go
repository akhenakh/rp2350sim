package rp2350

import "testing"

func TestUSBInfoSummary(t *testing.T) {
	c := New()
	u := c.usb
	u.attached = true
	u.state = usbHostRunning
	u.addr = 5
	u.hasCDC = true
	u.midi = true
	u.hasMSC = true
	u.msc = usbMSC{
		active:     true,
		done:       true,
		maxLun:     1,
		inquiry:    []string{"RP2350MSC1.0"},
		blockCount: [2]uint32{1024, 2048},
		blockSize:  [2]uint16{512, 512},
		lunOK:      [2]bool{true, true},
		readOK:     [2]bool{true, false},
	}
	u.netKind = usbNetNCM
	u.netNtbInMax = 4096
	u.netNtbOutMax = 8192
	u.netNtbOutDatagrams = 8
	u.net = usbNetHost{
		active: true, done: true, ok: true, phase: netPhaseDone, kind: usbNetNCM,
		devMAC:       [6]byte{2, 2, 0x84, 0x6a, 0x96, 1},
		hostMAC:      [6]byte{2, 0, 0x23, 0x50, 0, 1},
		ip:           [4]byte{192, 168, 7, 2},
		mask:         [4]byte{255, 255, 255, 0},
		router:       [4]byte{192, 168, 7, 1},
		dns:          [4]byte{192, 168, 7, 1},
		target:       [4]byte{192, 168, 7, 1},
		httpStatus:   "HTTP/1.1 200 OK",
		httpResponse: []byte("HTTP/1.1 200 OK\r\n\r\nok"),
	}

	info := c.USBInfo()
	if !info.Attached || info.HostState != "running" || info.Address != 5 || !info.CDC || !info.MIDI {
		t.Fatalf("USBInfo basics = %+v", info)
	}
	if info.MSC == nil || !info.MSC.Done || info.MSC.MaxLun != 1 || len(info.MSC.LUNs) != 2 {
		t.Fatalf("USBInfo MSC = %+v", info.MSC)
	}
	if info.MSC.LUNs[1].BlockCount != 2048 || !info.MSC.LUNs[0].ReadOK || info.MSC.LUNs[1].ReadOK {
		t.Fatalf("USBInfo MSC LUNs = %+v", info.MSC.LUNs)
	}
	if info.Net == nil || info.Net.Kind != "ncm" || !info.Net.OK || info.Net.IP != "192.168.7.2" {
		t.Fatalf("USBInfo Net = %+v", info.Net)
	}
	if info.Net.HTTPStatus != "HTTP/1.1 200 OK" || info.Net.HTTPBytes == 0 || info.Net.NTBOutMax != 8192 {
		t.Fatalf("USBInfo Net details = %+v", info.Net)
	}
}
