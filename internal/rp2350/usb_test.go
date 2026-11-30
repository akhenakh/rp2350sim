package rp2350

import (
	"slices"
	"testing"

	hidpkg "github.com/akhenakh/rp2350sim/internal/hid"
)

// hidKeyboardReport is a compact keyboard report descriptor: report ID 2,
// modifiers, reserved byte and six key slots.
var hidKeyboardReport = []byte{
	0x05, 0x01, 0x09, 0x06, 0xA1, 0x01, 0x85, 0x02,
	0x05, 0x07, 0x19, 0xE0, 0x29, 0xE7,
	0x15, 0x00, 0x25, 0x01, 0x75, 0x01, 0x95, 0x08, 0x81, 0x02,
	0x95, 0x01, 0x75, 0x08, 0x81, 0x01,
	0x95, 0x06, 0x75, 0x08, 0x15, 0x00, 0x25, 0xFF,
	0x05, 0x07, 0x19, 0x00, 0x29, 0xFF, 0x81, 0x00,
	0xC0,
}

func hidConfigDescriptor() []byte {
	desc := []byte{
		9, 2, 0, 0, 3, 1, 0, 0x80, 50, // configuration, 3 interfaces
		9, 4, 0, 0, 1, 0x02, 0x02, 0, 0, // CDC control
		7, 5, 0x81, 0x03, 8, 0, 0xFF, // notification EP1 IN
		9, 4, 1, 0, 2, 0x0A, 0, 0, 0, // CDC data
		7, 5, 0x02, 0x02, 64, 0, 0, // EP2 OUT
		7, 5, 0x82, 0x02, 64, 0, 0, // EP2 IN
		9, 4, 2, 0, 2, 0x03, 0, 0, 0, // HID interface 2
		9, 0x21, 0x11, 0x01, 0, 1, 0x22, 50, 0, // report descriptor, 50 bytes
		7, 5, 0x83, 0x03, 64, 0, 1, // HID EP3 IN
		7, 5, 0x03, 0x03, 64, 0, 1, // HID EP3 OUT
	}
	desc[2] = byte(len(desc))
	return desc
}

// TestUSBDPRAMAccess checks that the DPRAM window behaves like byte-addressed
// memory through the bus (the firmware writes endpoint buffers with copy()).
func TestUSBDPRAMAccess(t *testing.T) {
	c := New()
	want := []byte{0x11, 0x22, 0x33, 0x44, 0x55}
	c.usb.writeBytes(usbBufDataOff(2, false), want)

	for i, b := range want {
		if got := c.Read8(0x50100000 + usbBufDataOff(2, false) + uint32(i)); got != b {
			t.Fatalf("byte %d = %#02x, want %#02x", i, got, b)
		}
	}
	c.Write8(0x50100000+usbBufDataOff(2, false)+1, 0xA5)
	if got := c.Read8(0x50100000 + usbBufDataOff(2, false) + 1); got != 0xA5 {
		t.Fatalf("byte write through bus = %#02x", got)
	}
}

// TestUSBCdcOutControl checks that host-to-device data lands in the OUT buffer
// control: the guest reads the transfer length from there, and the IN control
// must stay unarmed or the host drains a phantom IN packet.
func TestUSBCdcOutControl(t *testing.T) {
	c := New()
	// The device arms the OUT buffer before the host may fill it.
	c.usb.setWord(usbBufCtrlOffOut(2), usbBufAvail)
	c.SendUSBCDC([]byte("hi"))

	out := c.Read32(0x50100000 + usbBufCtrlOffOut(2))
	if got := out & 0x3FF; got != 2 {
		t.Fatalf("EP2 OUT length = %d, want 2", got)
	}
	if out&usbBufFull == 0 {
		t.Fatal("EP2 OUT buffer not marked full")
	}
	if out&usbBufData1 != 0 {
		t.Fatal("first bulk OUT packet should be DATA0")
	}
	if in := c.Read32(0x50100000 + usbBufCtrlOff(2)); in&usbBufFull != 0 {
		t.Fatalf("EP2 IN control armed by SendCDC: %#x", in)
	}

	// The guest consumes the packet and re-arms with the next DATA PID.
	c.usb.setWord(usbBufCtrlOffOut(2), usbBufAvail|usbBufData1)
	c.SendUSBCDC([]byte("yo"))
	out = c.Read32(0x50100000 + usbBufCtrlOffOut(2))
	if out&usbBufData1 == 0 {
		t.Fatal("second bulk OUT packet should be DATA1")
	}
}

// TestUSBMIDIEndpoints checks the EP3 buffers and the IN routing to the MIDI
// callback rather than the CDC console.
func TestUSBMIDIEndpoints(t *testing.T) {
	c := New()
	c.EnableUSBMIDI()
	if c.SendUSBMIDI([]byte{0x09, 0x90, 60, 100}) {
		t.Fatal("MIDI packet accepted before enumeration finished")
	}
	c.usb.state = usbHostRunning
	pkt := []byte{0x09, 0x90, 60, 100}
	c.usb.setWord(usbBufCtrlOffOut(3), usbBufAvail)
	if !c.SendUSBMIDI(pkt) {
		t.Fatal("SendUSBMIDI refused an armed endpoint")
	}
	out := c.usb.word(usbBufCtrlOffOut(3))
	if out&usbBufFull == 0 || out&0x3FF != 4 {
		t.Fatalf("EP3 OUT control = %#x, want full/4", out)
	}
	if in := c.usb.word(usbBufCtrlOff(3)); in&usbBufFull != 0 {
		t.Fatalf("EP3 IN control armed by SendUSBMIDI: %#x", in)
	}
	if got := c.usb.readBytes(usbBufDataOff(3, false), 4); string(got) != string(pkt) {
		t.Fatalf("EP3 OUT data = % x", got)
	}

	var got []byte
	c.SetUSBMIDI(func(b []byte) { got = append([]byte(nil), b...) })
	c.usb.writeBytes(usbBufDataOff(3, true), []byte{0x08, 0x80, 60, 0})
	c.usb.setWord(usbBufCtrlOff(3), 4|usbBufFull|usbBufAvail)
	c.usb.pollEndpoints(c)
	if string(got) != string([]byte{0x08, 0x80, 60, 0}) {
		t.Fatalf("MIDI IN callback = % x", got)
	}
	// The completion keeps the length, clears controller-owned bits and
	// writes back the next DATA PID.
	if ctrl := c.usb.word(usbBufCtrlOff(3)); ctrl != 4|usbBufData1 {
		t.Fatalf("EP3 IN completion control = %#x, want length 4/DATA1", ctrl)
	}
}

// TestUSBControlWaitsForCompletionAck guards the multi-packet control path:
// TinyGo sends the next EP0 chunk from the BUFF_STATUS ISR, so the host must
// not complete a new packet before the firmware clears the previous bit. The
// composite CDC+MIDI descriptor (175 bytes) is the first transfer long enough
// to hit this.
func TestUSBControlWaitsForCompletionAck(t *testing.T) {
	c := New()
	u := c.usb
	u.state = usbHostControl
	u.step = 4 // GET_DESCRIPTOR configuration, 255 bytes
	u.buffStatus = 1
	u.setWord(usbBufCtrlOff(0), 4|usbBufFull|usbBufAvail)
	u.writeBytes(usbBufDataOff(0, true), []byte{1, 2, 3, 4})

	u.pollControl()
	if got := u.word(usbBufCtrlOff(0)); got&usbBufFull == 0 {
		t.Fatal("host completed an EP0 packet before the firmware acked BUFF_STATUS")
	}
	u.write(c, usbBUFFSTATUS, 1)
	u.pollControl()
	if got := u.word(usbBufCtrlOff(0)); got&usbBufFull != 0 {
		t.Fatalf("host did not complete the EP0 packet after the ack: %#x", got)
	}
	if !u.needStatus {
		t.Fatal("control-IN data stage did not request an OUT status packet")
	}
	if u.step != 4 {
		t.Fatalf("step = %d, want to wait in the data stage at step 4", u.step)
	}

	// Arm EP0 OUT: the host sends the zero-length status packet, always as
	// DATA1 with AVAIL cleared.
	u.buffStatus = 0 // the firmware acknowledged the IN completion
	u.setWord(usbBufCtrlOffOut(0), usbBufAvail)
	u.pollControl()
	out := u.word(usbBufCtrlOffOut(0))
	if out&usbBufFull == 0 || out&usbBufData1 == 0 || out&usbBufAvail != 0 {
		t.Fatalf("EP0 status = %#x, want FULL|DATA1 without AVAIL", out)
	}
	// The firmware handles the OUT completion (BUFF_STATUS bit 1); the host
	// can then finish the request.
	u.buffStatus = 0
	u.pollControl()
	if u.step != 5 {
		t.Fatalf("step = %d, want the transfer to finish at step 5", u.step)
	}
}

// TestUSBParseConfig checks that the host follows the configuration descriptor
// instead of assuming TinyGo's EP2/EP3 numbering (pico-sdk TinyUSB may use any
// free endpoint numbers).
func TestUSBParseConfig(t *testing.T) {
	c := New()
	u := c.usb
	desc := []byte{
		9, 2, 0, 0, 3, 1, 0, 0x80, 50, // configuration, 3 interfaces
		9, 4, 0, 0, 1, 0x02, 0x02, 0x00, 0, // CDC control
		7, 5, 0x81, 0x03, 8, 0, 0xFF, // notification EP1 IN interrupt
		9, 4, 1, 0, 2, 0x0A, 0x00, 0x00, 0, // CDC data
		7, 5, 0x04, 0x02, 64, 0, 0, // EP4 OUT bulk
		7, 5, 0x85, 0x02, 64, 0, 0, // EP5 IN bulk
		9, 4, 2, 0, 2, 0x01, 0x03, 0x00, 0, // MIDI streaming
		7, 5, 0x06, 0x02, 64, 0, 0, // EP6 OUT bulk
		7, 5, 0x87, 0x02, 64, 0, 0, // EP7 IN bulk
	}
	desc[2] = byte(len(desc))
	u.parseConfig(desc)
	if u.cdcNotify != 1 || u.cdcOut != 4 || u.cdcIn != 5 || u.midiOut != 6 || u.midiIn != 7 {
		t.Fatalf("endpoints = notify %d, cdc %d/%d, midi %d/%d",
			u.cdcNotify, u.cdcOut, u.cdcIn, u.midiOut, u.midiIn)
	}
}

// TestUSBEndpointControlAddress checks that buffers are read from the address
// the firmware programmed in EP_CONTROL, with the TinyGo layout as fallback.
func TestUSBEndpointControlAddress(t *testing.T) {
	c := New()
	u := c.usb
	if got := u.epDataAddr(2, true); got != 0x240 {
		t.Fatalf("fallback IN address = %#x, want 0x240", got)
	}
	// EP2 IN control lives at 0x008 + (2-1)*8; OUT at +4.
	u.setWord(0x008+8, usbEpCtrlEnable|0x700)
	u.setWord(0x00C+8, usbEpCtrlEnable|0x680)
	if got := u.epDataAddr(2, true); got != 0x700 {
		t.Fatalf("EP_CONTROL IN address = %#x, want 0x700", got)
	}
	if got := u.epDataAddr(2, false); got != 0x680 {
		t.Fatalf("EP_CONTROL OUT address = %#x, want 0x680", got)
	}
	// An address below the shared data pool falls back to the TinyGo layout.
	u.setWord(0x008+8, usbEpCtrlEnable|0x100)
	if got := u.epDataAddr(2, true); got != 0x240 {
		t.Fatalf("out-of-range address = %#x, want fallback 0x240", got)
	}
	// The top 64 bytes fit a single-buffered endpoint.
	u.setWord(0x008+8, usbEpCtrlEnable|0xFC0)
	if got := u.epDataAddr(2, true); got != 0xFC0 {
		t.Fatalf("top-of-DPRAM address = %#x, want 0xFC0", got)
	}
	// A double-buffered endpoint needs 128 bytes and must fall back.
	u.setWord(0x008+8, usbEpCtrlEnable|usbEpCtrlDouble|0xFC0)
	if got := u.epDataAddr(2, true); got != 0x240 {
		t.Fatalf("double-buffered top address = %#x, want fallback 0x240", got)
	}
}

// TestUSBBufferBounds checks that an oversized length near the end of DPRAM
// is clamped instead of indexing past the register file.
func TestUSBBufferBounds(t *testing.T) {
	c := New()
	u := c.usb
	u.writeBytes(0xFFE, []byte{1, 2, 3, 4, 5})
	if got := u.readBytes(0xFFE, 8); len(got) != 8 || got[0] != 1 || got[1] != 2 || got[2] != 0 {
		t.Fatalf("clamped read = % x", got)
	}
}

// TestUSBTakeINDoubleBuffer checks selector flips, PID writeback and the
// BUFF_STATUS reassertion used to process a second completed buffer.
func TestUSBTakeINDoubleBuffer(t *testing.T) {
	c := New()
	u := c.usb
	u.setWord(0x008+16, usbEpCtrlEnable|usbEpCtrlDouble|usbEpCtrlInt1Buf|0x700) // EP3 IN
	u.writeBytes(0x700, []byte{1, 2, 3, 4})
	u.writeBytes(0x740, []byte{5, 6, 7, 8})
	u.setWord(usbBufCtrlOff(3), 4|usbBufFull|usbBufAvail|((4|usbBufFull|usbBufAvail)<<usbBuf1Shift))
	if got := u.takeIN(3); string(got) != string([]byte{1, 2, 3, 4}) {
		t.Fatalf("buffer 0 payload = % x", got)
	}
	if got := u.takeIN(3); string(got) != string([]byte{5, 6, 7, 8}) {
		t.Fatalf("buffer 1 payload = % x", got)
	}
	want := uint32(4|usbBufData1) | uint32(4|usbBufData1)<<usbBuf1Shift
	if ctrl := u.word(usbBufCtrlOff(3)); ctrl != want {
		t.Fatalf("completion control = %#x, want %#x", ctrl, want)
	}
	const bit = uint32(1 << 6)
	if u.buffStatus&bit == 0 || u.buffCPU&bit != 0 {
		t.Fatalf("first completion status=%#x cpu=%#x", u.buffStatus, u.buffCPU)
	}
	u.write(c, usbBUFFSTATUS, bit)
	if u.buffStatus&bit == 0 || u.buffCPU&bit == 0 {
		t.Fatalf("second completion status=%#x cpu=%#x", u.buffStatus, u.buffCPU)
	}
	u.write(c, usbBUFFSTATUS, bit)
	if u.buffStatus&bit != 0 || u.buffCPU&bit != 0 {
		t.Fatalf("acknowledged completion status=%#x cpu=%#x", u.buffStatus, u.buffCPU)
	}
}

// TestUSBTakeINBufferOne checks that readiness follows the private selector,
// not simply whichever half happens to be armed.
func TestUSBTakeINBufferOne(t *testing.T) {
	c := New()
	u := c.usb
	u.setWord(0x008+16, usbEpCtrlEnable|usbEpCtrlDouble|usbEpCtrlInt1Buf|0x700) // EP3 IN
	u.bufSelect[3][0] = true
	u.writeBytes(0x740, []byte{9, 8, 7})
	u.setWord(usbBufCtrlOff(3), (3|usbBufFull)<<usbBuf1Shift) // FULL without AVAIL
	if u.epInReady(3) {
		t.Fatal("half-armed buffer 1 reported ready")
	}
	u.setWord(usbBufCtrlOff(3), (3|usbBufFull|usbBufAvail)<<usbBuf1Shift)
	if !u.epInReady(3) {
		t.Fatal("selected buffer 1 did not report ready")
	}
	if got := u.takeIN(3); string(got) != string([]byte{9, 8, 7}) {
		t.Fatalf("buffer 1 payload = % x", got)
	}
	if ctrl := u.word(usbBufCtrlOff(3)); ctrl != uint32(3|usbBufData1)<<usbBuf1Shift {
		t.Fatalf("completion control = %#x", ctrl)
	}
}

// TestUSBInterruptLatches checks the write-1-to-clear interrupt path used by the
// firmware's USB handler.
func TestUSBInterruptLatches(t *testing.T) {
	c := New()
	u := c.usb
	u.regs.regs[usbINTE/4] = usbINTSetupReq | usbINTBuffStatus
	u.intr = usbINTSetupReq
	u.buffStatus = 1 << 1
	u.intr |= usbINTBuffStatus

	if got, _ := u.read(c, usbINTS); got != usbINTSetupReq|usbINTBuffStatus {
		t.Fatalf("INTS = %#x", got)
	}
	// Clearing BUFF_STATUS clears the buffer interrupt.
	u.write(c, usbBUFFSTATUS, 1<<1)
	if u.intr&usbINTBuffStatus != 0 {
		t.Fatal("BUFF_STATUS interrupt did not clear")
	}
	// Clearing SIE_STATUS.SETUP_REC clears SETUP_REQ.
	u.setSIEStatus(usbSIESetupRec)
	u.write(c, usbSIESTATUS, usbSIESetupRec)
	if u.intr&usbINTSetupReq != 0 {
		t.Fatal("SETUP_REQ interrupt did not clear")
	}
}

// TestUSBInterruptReassertsForNewSource models TinyGo's EP0 ISR: SETUP_REQ is
// active when the handler starts, a buffer completion arrives while it runs,
// and the handler clears SETUP_REQ. The combined USB IRQ never drops, but the
// completion still needs a fresh NVIC pending bit after the current handler.
func TestUSBInterruptReassertsForNewSource(t *testing.T) {
	c := New()
	u := c.usb
	c.Write32(usbRegsBase+usbINTE, usbINTSetupReq|usbINTBuffStatus)
	c.Write32(usbRegsBase+usbSIECTRL, usbSIEEP0Int1Buf)
	u.setSIEStatus(usbSIESetupRec)

	// Exception entry clears NVIC pending while the peripheral latch remains.
	c.ClearPendingIRQ(usbIRQ)
	u.completeBuffer(0, true, 0)
	u.write(c, usbSIESTATUS, usbSIESetupRec)

	if u.ints()&usbINTBuffStatus == 0 {
		t.Fatal("buffer completion did not remain asserted")
	}
	if c.ppb[0].pending[0]&(1<<usbIRQ) == 0 || c.ppb[1].pending[0]&(1<<usbIRQ) == 0 {
		t.Fatal("new USB completion was lost while the combined IRQ stayed active")
	}
}

// TestUSBAttachViaSetAlias checks that TinyUSB's use of the +0x2000 SET alias
// for SIE_CTRL.PULLUP_EN reaches the controller.
func TestUSBAttachViaSetAlias(t *testing.T) {
	c := New()
	c.Write32(usbRegsBase+usbMAINCTRL, usbMainEnable)
	c.Write32(usbRegsBase+0x2000+usbSIECTRL, usbSIEPullupEn)
	if !c.usb.attached {
		t.Fatal("USB did not attach through the SET alias")
	}
	if !c.usb.enabled() {
		t.Fatal("USB controller not enabled")
	}
}

func TestUSBEndpointDirectionGeometry(t *testing.T) {
	c := New()
	u := c.usb
	u.setWord(usbEpCtrlOff(2, true), usbEpCtrlEnable|usbEpCtrlDouble|usbEpCtrlInt1Buf|0x689)
	u.setWord(usbEpCtrlOff(2, false), usbEpCtrlEnable|usbEpCtrlInt1Buf|0x701)
	if got := u.epDataAddr(2, true); got != 0x680 {
		t.Fatalf("unaligned double IN address = %#x, want 0x680", got)
	}
	if got := u.epDataAddr(2, false); got != 0x700 {
		t.Fatalf("unaligned single OUT address = %#x, want 0x700", got)
	}
	if !u.epDouble(2, true) || u.epDouble(2, false) {
		t.Fatal("IN and OUT did not retain independent buffer geometry")
	}

	u.writeBytes(0x680, []byte{1, 2, 3})
	u.writeBytes(0x6C0, []byte{4, 5})
	u.setWord(usbBufCtrlOff(2), 3|usbBufFull|usbBufAvail|((2|usbBufFull|usbBufAvail)<<usbBuf1Shift))
	if got := u.takeIN(2); string(got) != string([]byte{1, 2, 3}) {
		t.Fatalf("mixed-geometry IN payload = % x", got)
	}
	u.setWord(usbBufCtrlOffOut(2), usbBufAvail)
	if !u.sendOUT(2, []byte{6, 7, 8, 9}) {
		t.Fatal("mixed-geometry OUT endpoint was not ready")
	}
	if got := u.readBytes(0x700, 4); string(got) != string([]byte{6, 7, 8, 9}) {
		t.Fatalf("mixed-geometry OUT payload = % x", got)
	}
}

func TestUSBInterruptForceAndReadOnlyStatus(t *testing.T) {
	c := New()
	u := c.usb
	c.Write32(usbRegsBase+usbINTE, usbINTSetupReq)
	c.Write32(usbRegsBase+usbINTF, usbINTSetupReq)
	if got := c.Read32(usbRegsBase + usbINTS); got != usbINTSetupReq {
		t.Fatalf("forced INTS = %#x", got)
	}
	c.Write32(usbRegsBase+usbINTS, usbINTSetupReq)
	if got := c.Read32(usbRegsBase + usbINTS); got != usbINTSetupReq {
		t.Fatal("write to read-only INTS changed interrupt state")
	}
	if u.intr != 0 {
		t.Fatalf("INTS write modified raw INTR: %#x", u.intr)
	}
	if c.ppb[0].pending[0]&(1<<usbIRQ) == 0 || c.ppb[1].pending[0]&(1<<usbIRQ) == 0 {
		t.Fatal("forced USB interrupt did not pend on both cores")
	}
	c.Write32(usbRegsBase+0x3000+usbINTF, usbINTSetupReq)
	if got := c.Read32(usbRegsBase + usbINTS); got != 0 {
		t.Fatalf("cleared INTS = %#x", got)
	}
	if c.ppb[0].pending[0]&(1<<usbIRQ) != 0 || c.ppb[1].pending[0]&(1<<usbIRQ) != 0 {
		t.Fatal("USB interrupt stayed pending after INTS deasserted")
	}
}

func TestUSBInterruptEveryTwoBuffers(t *testing.T) {
	c := New()
	u := c.usb
	u.setWord(usbEpCtrlOff(4, true), usbEpCtrlEnable|usbEpCtrlDouble|usbEpCtrlInt2Buf|0x800)
	u.setWord(usbBufCtrlOff(4), 1|usbBufFull|usbBufAvail|((1|usbBufFull|usbBufAvail)<<usbBuf1Shift))
	u.takeIN(4)
	const bit = uint32(1 << 8)
	if u.buffStatus&bit != 0 {
		t.Fatal("per-two-buffer endpoint interrupted after one buffer")
	}
	u.takeIN(4)
	if u.buffStatus&bit == 0 {
		t.Fatal("per-two-buffer endpoint did not interrupt after two buffers")
	}
}

func TestUSBSetupClearsEP0StallArm(t *testing.T) {
	c := New()
	u := c.usb
	c.Write32(usbRegsBase+usbEPSTALLARM, 3)
	u.setSIEStatus(usbSIESetupRec)
	if u.sieStatus&usbSIESetupRec == 0 || u.intr&usbINTSetupReq == 0 {
		t.Fatal("SETUP did not latch SETUP_REC and SETUP_REQ")
	}
	if got := c.Read32(usbRegsBase + usbEPSTALLARM); got != 0 {
		t.Fatalf("EP0 stall arm after SETUP = %#x", got)
	}
}

func TestUSBParseConfigHID(t *testing.T) {
	c := New()
	u := c.usb
	u.parseConfig(hidConfigDescriptor())
	if !u.hasCDC {
		t.Fatal("CDC interface was not detected")
	}
	if u.cdcNotify != 1 || u.cdcOut != 2 || u.cdcIn != 2 {
		t.Fatalf("CDC endpoints = %d/%d/%d", u.cdcNotify, u.cdcOut, u.cdcIn)
	}
	if len(u.hids) != 1 {
		t.Fatalf("HID interfaces = %d, want 1", len(u.hids))
	}
	h := u.hids[0]
	if h.number != 2 || h.inEP != 3 || h.outEP != 3 || h.reportLen != 50 {
		t.Fatalf("HID interface = %+v", h)
	}
	// The tail must ask for the report descriptor and send SET_IDLE.
	u.requests = append(u.requests[:0], hostEnumerationBase...)
	u.buildTail()
	report, idle := false, false
	for _, r := range u.requests {
		if r.reqType == 0x81 && r.request == 6 && r.value == 0x2200 && r.index == 2 && r.length == 50 {
			report = true
		}
		if r.reqType == 0x21 && r.request == 10 && r.index == 2 {
			idle = true
		}
	}
	if !report || !idle {
		t.Fatalf("tail missing HID requests: report=%v idle=%v", report, idle)
	}
}

func TestUSBHIDRoutingAndSend(t *testing.T) {
	c := New()
	u := c.usb
	u.parseConfig(hidConfigDescriptor())
	u.state = usbHostRunning
	// The CDC/MIDI defaults also use EP2/EP3; HID must take priority.
	u.midiIn = 3
	u.setHIDReport(2, hidKeyboardReport)

	var got USBHIDEvent
	c.SetUSBHID(func(ev USBHIDEvent) { got = ev })
	report := []byte{2, 0x02, 0, 0x04, 0, 0, 0, 0, 0}
	u.writeBytes(usbBufDataOff(3, true), report)
	u.setWord(usbBufCtrlOff(3), uint32(len(report))|usbBufFull|usbBufAvail)
	u.pollEndpoints(c)
	if got.Kind != "keyboard" || got.ReportID != 2 {
		t.Fatalf("HID event = %+v", got)
	}
	if got.Text == "" || got.Text[:3] != "mod" {
		t.Fatalf("HID text = %q", got.Text)
	}

	// Host-to-device LED report.
	u.setWord(usbBufCtrlOffOut(3), usbBufAvail)
	if !c.USBHIDReady() {
		t.Fatal("HID OUT endpoint not ready")
	}
	if !c.SendUSBHID([]byte{2, 0x01}) {
		t.Fatal("SendUSBHID refused an armed endpoint")
	}
	if out := u.word(usbBufCtrlOffOut(3)); out&usbBufFull == 0 || out&0x3FF != 2 {
		t.Fatalf("HID OUT control = %#x", out)
	}
	if data := u.readBytes(usbBufDataOff(3, false), 2); string(data) != "\x02\x01" {
		t.Fatalf("HID OUT data = % x", data)
	}
}

func TestUSBHIDReportDescriptorKinds(t *testing.T) {
	c := New()
	u := c.usb
	u.parseConfig(hidConfigDescriptor())
	u.setHIDReport(2, hidKeyboardReport)
	infos := c.USBHIDInterfaces()
	if len(infos) != 1 {
		t.Fatalf("interfaces = %d", len(infos))
	}
	info := infos[0]
	if len(info.Kinds) != 1 || info.Kinds[0] != string(hidpkg.Keyboard) {
		t.Fatalf("kinds = %v", info.Kinds)
	}
	if info.ReportID != 2 || info.KeyboardReportID != 2 {
		t.Fatalf("report IDs = %d/%d", info.ReportID, info.KeyboardReportID)
	}
}

func TestUSBResetValuesAndDPRAMAliases(t *testing.T) {
	c := New()
	for _, tc := range []struct {
		name string
		off  uint32
		want uint32
	}{
		{"MAIN_CTRL", usbMAINCTRL, usbMainPHYISO},
		{"SIE_CTRL", usbSIECTRL, usbSIEPullDown},
		{"NAK_POLL", usbNAKPOLL, usbNAKPollRst},
		{"USB_MUXING", usbMUXING, usbMuxToPHY},
		{"USBPHY_TRIM", usbPHYTRIM, usbPHYTrimRst},
		{"LINESTATE_TUNING", usbLINETUNING, usbLineTuneRst},
		{"INTS", usbINTS, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := c.Read32(usbRegsBase + tc.off); got != tc.want {
				t.Fatalf("%s reset = %#x, want %#x", tc.name, got, tc.want)
			}
		})
	}

	const off = uint32(0x180)
	c.Write32(usbDPRAMBase+off, 0x12345678)
	alias := usbDPRAMBase + 0x2000 + off
	c.Write32(alias, 0xdeadbeef)
	if got := c.Read32(usbDPRAMBase + off); got != 0x12345678 {
		t.Fatalf("DPRAM changed through atomic alias: %#x", got)
	}
	if c.Unhandled[alias] == 0 {
		t.Fatal("DPRAM atomic alias was not rejected as unmapped")
	}
}

// usbTestConfigDescriptor is a 67-byte CDC-ACM configuration, the size the
// rp2350-native-linux boot stub publishes.
func usbTestConfigDescriptor() []byte {
	desc := []byte{
		9, 2, 67, 0, 2, 1, 0, 0x80, 50, // configuration, 2 interfaces
		9, 4, 0, 0, 1, 0x02, 0x02, 0x01, 0, // CDC control
		5, 0x24, 0x00, 0x10, 1, // header functional
		5, 0x24, 0x01, 0x00, 1, // call management
		4, 0x24, 0x02, 0x02, // ACM
		5, 0x24, 0x06, 0x00, 1, // union
		7, 5, 0x81, 0x03, 8, 0, 0xFF, // notification EP1 IN
		9, 4, 1, 0, 2, 0x0A, 0, 0, 0, // CDC data
		7, 5, 0x02, 0x02, 64, 0, 0, // EP2 OUT
		7, 5, 0x82, 0x02, 64, 0, 0, // EP2 IN
	}
	desc[2] = byte(len(desc))
	return desc
}

// usbTestDeviceDescriptor builds an 18-byte device descriptor with the given
// control endpoint packet size and string indices.
func usbTestDeviceDescriptor(ep0MaxPacket byte, manufacturer, product, serial byte) []byte {
	desc := []byte{
		18, 1, 0x00, 0x02, 0x02, 0x00, 0x00, ep0MaxPacket,
		0x09, 0x12, 0x01, 0x00, 0x01, 0x02,
		manufacturer, product, serial, 1,
	}
	return desc
}

// ep0Fixture plays the firmware side of EP0 for the host enumeration engine: it
// decodes each SETUP, returns descriptor bytes in ep0MaxPacket-sized IN packets
// and acknowledges the completions the controller raises.
type ep0Fixture struct {
	u          *usbBlock
	descs      map[uint16][]byte
	lineCoding []byte
	maxPacket  byte
	resp       []byte
	sent       int
	zlpSent    bool
}

func (f *ep0Fixture) response(req setupRequest) []byte {
	if req.request == 6 {
		d := f.descs[req.value]
		if int(req.length) < len(d) {
			return d[:req.length]
		}
		return d
	}
	if req.reqType == 0xA1 && req.request == 0x21 { // GET_LINE_CODING
		return f.lineCoding
	}
	return nil
}

func (f *ep0Fixture) armIN() {
	u := f.u
	n := min(len(f.resp)-f.sent, int(f.maxPacket))
	u.writeBytes(usbBufDataOff(0, true), f.resp[f.sent:f.sent+n])
	u.setWord(usbBufCtrlOff(0), uint32(n)|usbBufFull|usbBufAvail|usbBufData1)
	f.sent += n
}

func (f *ep0Fixture) armZeroIN() {
	f.u.setWord(usbBufCtrlOff(0), usbBufFull|usbBufAvail|usbBufData1)
}

func (f *ep0Fixture) armOutStatus() {
	f.u.setWord(usbBufCtrlOffOut(0), usbBufAvail)
}

func (f *ep0Fixture) serve() {
	u := f.u
	if u.step >= len(u.requests) {
		return
	}
	req := u.requests[u.step]
	if u.intr&usbINTSetupReq != 0 {
		// The firmware has seen the SETUP: clear it and the previous
		// completion, then arm the response.
		u.write(u.chip, usbSIESTATUS, usbSIESetupRec)
		u.write(u.chip, usbBUFFSTATUS, 1|1<<1)
		f.resp = f.response(req)
		f.sent = 0
		f.zlpSent = false
		if req.reqType&0x80 != 0 && req.length > 0 && len(f.resp) > 0 {
			f.armIN()
		} else {
			f.armZeroIN()
		}
		return
	}
	if u.buffStatus&1 != 0 {
		// EP0 IN completion: send the next chunk, or move to the status stage.
		u.write(u.chip, usbBUFFSTATUS, 1)
		switch {
		case f.sent < len(f.resp):
			f.armIN()
		case req.reqType&0x80 != 0 && req.length > 0 &&
			len(f.resp) > 0 && len(f.resp)%int(f.maxPacket) == 0 && !f.zlpSent:
			// The device's data length is an exact multiple of the control
			// packet size: USB requires a zero-length packet to end it.
			f.zlpSent = true
			f.u.setWord(usbBufCtrlOff(0), usbBufFull|usbBufAvail|usbBufData1)
		case req.reqType&0x80 != 0 && req.length > 0:
			f.armOutStatus()
		}
		return
	}
	if u.buffStatus&(1<<1) != 0 {
		u.write(u.chip, usbBUFFSTATUS, 1<<1)
	}
}

func (f *ep0Fixture) run(t *testing.T) {
	t.Helper()
	u := f.u
	u.beginStep()
	// TinyUSB enables EP0 per-buffer interrupts; the fixture needs them to
	// learn when the host has taken each IN packet.
	u.regs.regs[usbSIECTRL/4] |= usbSIEEP0Int1Buf
	for i := 0; i < 4096 && u.state == usbHostControl; i++ {
		f.serve()
		u.pollControl()
	}
	if u.state != usbHostRunning {
		t.Fatalf("enumeration stalled at step %d/%d (needStatus=%v statusSent=%v collected=%d)",
			u.step, len(u.requests), u.needStatus, u.statusSent, len(u.collected))
	}
}

func stringRequests(requests []setupRequest) []uint16 {
	var got []uint16
	for _, r := range requests {
		if r.request == 6 && r.value&0xFF00 == 0x0300 {
			got = append(got, r.value)
		}
	}
	return got
}

// TestUSBEnumerationHonorsEP0MaxPacket enumerates a device whose control
// endpoint is 8 bytes: every IN packet is short by the old fixed 64-byte rule,
// so the host must learn bMaxPacketSize0 before deciding the data stage ended.
func TestUSBEnumerationHonorsEP0MaxPacket(t *testing.T) {
	c := New()
	u := c.usb
	u.reset()
	u.beginStep()
	u.state = usbHostControl
	u.step = 0

	f := &ep0Fixture{
		u: u,
		descs: map[uint16][]byte{
			0x0100: usbTestDeviceDescriptor(8, 1, 2, 3),
			0x0200: usbTestConfigDescriptor(),
			0x0300: {4, 3, 0x09, 0x04},
			0x0301: {10, 3, 'a', 0, 'c', 0, 'm', 0, 'e', 0},
			0x0302: {8, 3, 'b', 0, 'o', 0, 'a', 0},
			0x0303: {8, 3, '0', 0, '0', 0, '1', 0},
		},
		lineCoding: make([]byte, 7),
		maxPacket:  8,
	}
	f.run(t)

	if u.ep0MaxPacket != 8 {
		t.Fatalf("ep0MaxPacket = %d, want 8 from the device descriptor", u.ep0MaxPacket)
	}
	// A truncated configuration descriptor leaves hasCDC false and the CDC
	// endpoints at zero, so this proves the full 67 bytes were collected.
	if !u.hasCDC || u.cdcNotify != 1 || u.cdcOut != 2 || u.cdcIn != 2 {
		t.Fatalf("CDC not parsed from the full descriptor: hasCDC=%v notify=%d out=%d in=%d",
			u.hasCDC, u.cdcNotify, u.cdcOut, u.cdcIn)
	}
	if got, want := stringRequests(u.requests), []uint16{0x0300, 0x0301, 0x0302, 0x0303}; !slices.Equal(got, want) {
		t.Fatalf("string requests = %#x, want %#x", got, want)
	}
}

// TestUSBEnumerationSkipsAbsentStrings checks that a device with no string
// descriptors is enumerated without string requests.
func TestUSBEnumerationSkipsAbsentStrings(t *testing.T) {
	c := New()
	u := c.usb
	u.reset()

	f := &ep0Fixture{
		u: u,
		descs: map[uint16][]byte{
			0x0100: usbTestDeviceDescriptor(8, 0, 0, 0),
			0x0200: usbTestConfigDescriptor(),
		},
		lineCoding: make([]byte, 7),
		maxPacket:  8,
	}
	f.run(t)

	if got := stringRequests(u.requests); len(got) != 0 {
		t.Fatalf("string requests for a device without strings: %#x", got)
	}
	if !u.hasCDC {
		t.Fatal("enumeration did not complete the configuration")
	}
}

// TestUSBEP0MaxPacketDefaultsTo64 pins the pre-enumeration default: a device
// that never reports a packet size keeps the full-speed control endpoint size.
func TestUSBEP0MaxPacketDefaultsTo64(t *testing.T) {
	c := New()
	if got := c.usb.ep0MaxPacket; got != 64 {
		t.Fatalf("default ep0MaxPacket = %d, want 64", got)
	}
}

// TestUSBSoftDetach checks that clearing SIE_CTRL.PULLUP_EN, including through
// the CLR alias, drops the host and that a later set starts a new enumeration.
func TestUSBSoftDetach(t *testing.T) {
	c := New()
	u := c.usb
	c.Write32(usbRegsBase+usbMAINCTRL, usbMainEnable)
	c.Write32(usbRegsBase+usbSIECTRL, usbSIEPullupEn)
	if !u.attached || u.state != usbHostResetWait {
		t.Fatalf("attach: attached=%v state=%d", u.attached, u.state)
	}
	c.Write32(usbRegsBase+0x3000+usbSIECTRL, usbSIEPullupEn)
	if u.attached || u.state != usbHostDetached {
		t.Fatalf("CLR detach: attached=%v state=%d", u.attached, u.state)
	}
	if u.addr != 0 || u.tailBuilt {
		t.Fatalf("detach kept host state: addr=%d tailBuilt=%v", u.addr, u.tailBuilt)
	}
	c.Write32(usbRegsBase+usbSIECTRL, usbSIEPullupEn)
	if !u.attached || u.state != usbHostResetWait {
		t.Fatal("re-attach did not start a fresh enumeration")
	}
}

// TestUSBAddrEndpClearAlias checks the +0x3000 alias updates the address field
// rather than only the shadow register file.
func TestUSBAddrEndpClearAlias(t *testing.T) {
	c := New()
	c.Write32(usbRegsBase+usbADDRENDP, 5)
	c.Write32(usbRegsBase+0x3000+usbADDRENDP, 1)
	if got := c.Read32(usbRegsBase + usbADDRENDP); got != 4 {
		t.Fatalf("ADDRENDP after clearing bit 0 = %d, want 4", got)
	}
	c.Write32(usbRegsBase+0x3000+usbADDRENDP, 0x7F)
	if got := c.Read32(usbRegsBase + usbADDRENDP); got != 0 {
		t.Fatalf("ADDRENDP after clearing all bits = %d, want 0", got)
	}
}

// TestUSBCompositeCDCInterfaceIndex checks CDC class requests target the
// communication interface discovered in the configuration descriptor, not
// interface 0.
func TestUSBCompositeCDCInterfaceIndex(t *testing.T) {
	c := New()
	u := c.usb
	desc := []byte{
		9, 2, 0, 0, 2, 1, 0, 0x80, 50, // configuration, 2 interfaces
		9, 4, 1, 0, 1, 0x02, 0x02, 0, 0, // CDC communication interface 1
		7, 5, 0x81, 0x03, 8, 0, 0xFF, // notification EP1 IN
		9, 4, 2, 0, 2, 0x0A, 0, 0, 0, // CDC data interface 2
		7, 5, 0x02, 0x02, 64, 0, 0, // EP2 OUT
		7, 5, 0x82, 0x02, 64, 0, 0, // EP2 IN
	}
	desc[2] = byte(len(desc))
	u.parseConfig(desc)
	u.buildTail()
	var line, coding *setupRequest
	for i := range u.requests {
		switch u.requests[i].request {
		case 0x22:
			line = &u.requests[i]
		case 0x21:
			if u.requests[i].reqType == 0xA1 {
				coding = &u.requests[i]
			}
		}
	}
	if line == nil || line.index != 1 {
		t.Fatalf("SET_CONTROL_LINE_STATE = %+v, want index 1", line)
	}
	if coding == nil || coding.index != 1 {
		t.Fatalf("GET_LINE_CODING = %+v, want index 1", coding)
	}
}
