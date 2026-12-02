package rp2350

import hidpkg "github.com/akhenakh/rp2350sim/internal/hid"

// USBSetupState mirrors setupRequest.
type USBSetupState struct {
	ReqType byte
	Request byte
	Value   uint16
	Index   uint16
	Length  uint16
}

// USBHIDState mirrors usbHIDInterface without the parsed report descriptor.
type USBHIDState struct {
	Number    int
	Subclass  byte
	Protocol  byte
	ReportLen int
	InEP      int
	OutEP     int
	Desc      []byte
}

// USBState is the USB device controller and the host enumeration tracker.
type USBState struct {
	Intr       uint32
	Intf       uint32
	BuffStatus uint32
	BuffCPU    uint32
	SIEStatus  uint32
	IRQActive  bool

	BufSelect       [16][2]bool
	BuffPending     [16][2]uint8
	BuffCompletions [16][2]uint8

	Attached bool
	Addr     uint32
	MIDI     bool

	HIDs            []USBHIDState
	HasCDC          bool
	CDCControlIface int

	Requests  []USBSetupState
	TailBuilt bool

	CDCTNotify int
	CDCIn      int
	CDCOut     int
	MIDIIn     int
	MIDIOut    int

	State    int
	Step     int
	Wait     int
	PollTick int
	OutSent  bool

	NeedStatus bool
	StatusSent bool

	Collected []byte

	EP0MaxPacket  uint8
	IManufacturer uint8
	IProduct      uint8
	ISerial       uint8
}

func (u *usbBlock) snapshot() USBState {
	s := USBState{
		Intr:            u.intr,
		Intf:            u.intf,
		BuffStatus:      u.buffStatus,
		BuffCPU:         u.buffCPU,
		SIEStatus:       u.sieStatus,
		IRQActive:       u.irqActive,
		BufSelect:       u.bufSelect,
		BuffPending:     u.buffPending,
		BuffCompletions: u.bufCompletions,
		Attached:        u.attached,
		Addr:            u.addr,
		MIDI:            u.midi,
		HasCDC:          u.hasCDC,
		CDCControlIface: u.cdcControlIface,
		TailBuilt:       u.tailBuilt,
		CDCTNotify:      u.cdcNotify,
		CDCIn:           u.cdcIn,
		CDCOut:          u.cdcOut,
		MIDIIn:          u.midiIn,
		MIDIOut:         u.midiOut,
		State:           int(u.state),
		Step:            u.step,
		Wait:            u.wait,
		PollTick:        u.pollTick,
		OutSent:         u.outSent,
		NeedStatus:      u.needStatus,
		StatusSent:      u.statusSent,
		Collected:       append([]byte(nil), u.collected...),
		EP0MaxPacket:    u.ep0MaxPacket,
		IManufacturer:   u.iManufacturer,
		IProduct:        u.iProduct,
		ISerial:         u.iSerial,
	}
	for _, h := range u.hids {
		s.HIDs = append(s.HIDs, USBHIDState{
			Number:    h.number,
			Subclass:  h.subclass,
			Protocol:  h.protocol,
			ReportLen: h.reportLen,
			InEP:      h.inEP,
			OutEP:     h.outEP,
			Desc:      append([]byte(nil), h.desc...),
		})
	}
	for _, r := range u.requests {
		s.Requests = append(s.Requests, USBSetupState{
			ReqType: r.reqType,
			Request: r.request,
			Value:   r.value,
			Index:   r.index,
			Length:  r.length,
		})
	}
	return s
}

func (u *usbBlock) restore(s USBState) {
	u.intr = s.Intr
	u.intf = s.Intf
	u.buffStatus = s.BuffStatus
	u.buffCPU = s.BuffCPU
	u.sieStatus = s.SIEStatus
	u.irqActive = s.IRQActive
	u.bufSelect = s.BufSelect
	u.buffPending = s.BuffPending
	u.bufCompletions = s.BuffCompletions
	u.attached = s.Attached
	u.addr = s.Addr
	u.midi = s.MIDI
	u.hasCDC = s.HasCDC
	u.cdcControlIface = s.CDCControlIface
	u.tailBuilt = s.TailBuilt
	u.cdcNotify = s.CDCTNotify
	u.cdcIn = s.CDCIn
	u.cdcOut = s.CDCOut
	u.midiIn = s.MIDIIn
	u.midiOut = s.MIDIOut
	u.state = usbHostState(s.State)
	u.step = s.Step
	u.wait = s.Wait
	u.pollTick = s.PollTick
	u.outSent = s.OutSent
	u.needStatus = s.NeedStatus
	u.statusSent = s.StatusSent
	u.collected = append(u.collected[:0], s.Collected...)
	u.ep0MaxPacket = s.EP0MaxPacket
	u.iManufacturer = s.IManufacturer
	u.iProduct = s.IProduct
	u.iSerial = s.ISerial
	u.hids = u.hids[:0]
	for _, h := range s.HIDs {
		desc := append([]byte(nil), h.Desc...)
		u.hids = append(u.hids, usbHIDInterface{
			number:    h.Number,
			subclass:  h.Subclass,
			protocol:  h.Protocol,
			reportLen: h.ReportLen,
			inEP:      h.InEP,
			outEP:     h.OutEP,
			desc:      desc,
			device:    hidpkg.Parse(desc),
		})
	}
	u.requests = u.requests[:0]
	for _, r := range s.Requests {
		u.requests = append(u.requests, setupRequest{
			reqType: r.ReqType,
			request: r.Request,
			value:   r.Value,
			index:   r.Index,
			length:  r.Length,
		})
	}
}
