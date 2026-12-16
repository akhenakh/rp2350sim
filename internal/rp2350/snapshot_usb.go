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

// USBMSCState mirrors usbMSC (the BOT host probe).
type USBMSCState struct {
	Active     bool
	Done       bool
	Reported   bool
	InEP       int
	OutEP      int
	Phase      int
	MaxLun     int
	Idx        int
	Tag        uint32
	Data       []byte
	CSW        []byte
	Wait       int
	MaxWait    int
	Inquiry    []string
	BlockCount [2]uint32
	BlockSize  [2]uint16
	ReadOK     [2]bool
	LunOK      [2]bool
}

// USBNetState mirrors usbNetHost (the DHCP/ARP/TCP/HTTP probe and framing).
type USBNetState struct {
	Active bool
	Done   bool
	OK     bool
	Phase  int
	Kind   uint8

	InEP  int
	OutEP int

	InBuf  []byte
	InWant int

	OutPending []byte
	OutNeedZLP bool
	TxQueue    [][]byte

	HostMAC [6]byte
	DevMAC  [6]byte
	IP      [4]byte
	Mask    [4]byte
	Router  [4]byte
	DNS     [4]byte
	Target  [4]byte
	Server  [4]byte

	DHCPOffered [4]byte
	DHCPMask    [4]byte
	DHCPRouter  [4]byte
	DHCPDNS     [4]byte

	XID  uint32
	Seq  uint32
	Ack  uint32
	IPID uint16

	HTTPRequest  []byte
	HTTPResponse []byte
	HTTPStatus   string

	NextAction uint64
	Retries    int

	NTBTxSeq        uint16
	NTBInMax        uint32
	NTBOutMax       uint32
	NTBOutDatagrams uint16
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
	BufDone         [16][2]uint8

	SOFNum  uint32
	NextSof uint64
	SOFOn   bool

	Attached bool
	Addr     uint32
	MIDI     bool

	HIDs            []USBHIDState
	HasCDC          bool
	CDCControlIface int

	HasMSC     bool
	MSCIn      int
	MSCOut     int
	MSCIface   int
	MSCMaxLun  int
	MSC        USBMSCState
	NetKind    uint8
	NetControl int
	NetData    int
	NetNotify  int
	NetIn      int
	NetOut     int
	NetParams  []byte
	NetNtbIn   uint32
	NetNtbOut  uint32
	NetNtbData uint16
	Net        USBNetState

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
		BufDone:         u.bufDone,
		SOFNum:          u.sofNum,
		NextSof:         u.nextSof,
		SOFOn:           u.sofOn,
		Attached:        u.attached,
		Addr:            u.addr,
		MIDI:            u.midi,
		HasCDC:          u.hasCDC,
		CDCControlIface: u.cdcControlIface,
		HasMSC:          u.hasMSC,
		MSCIn:           u.mscIn,
		MSCOut:          u.mscOut,
		MSCIface:        u.mscIface,
		MSCMaxLun:       u.mscMaxLun,
		NetKind:         uint8(u.netKind),
		NetControl:      u.netControlIface,
		NetData:         u.netDataIface,
		NetNotify:       u.netNotify,
		NetIn:           u.netIn,
		NetOut:          u.netOut,
		NetParams:       append([]byte(nil), u.netParams...),
		NetNtbIn:        u.netNtbInMax,
		NetNtbOut:       u.netNtbOutMax,
		NetNtbData:      u.netNtbOutDatagrams,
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
	m := &u.msc
	s.MSC = USBMSCState{
		Active: m.active, Done: m.done, Reported: m.reported,
		InEP: m.inEP, OutEP: m.outEP, Phase: m.phase, MaxLun: m.maxLun,
		Idx: m.idx, Tag: m.tag,
		Data: append([]byte(nil), m.data...), CSW: append([]byte(nil), m.csw...),
		Wait: m.wait, MaxWait: m.maxWait,
		Inquiry:    append([]string(nil), m.inquiry...),
		BlockCount: m.blockCount, BlockSize: m.blockSize,
		ReadOK: m.readOK, LunOK: m.lunOK,
	}
	nt := &u.net
	s.Net = USBNetState{
		Active: nt.active, Done: nt.done, OK: nt.ok, Phase: int(nt.phase), Kind: uint8(nt.kind),
		InEP: nt.inEP, OutEP: nt.outEP,
		InBuf: append([]byte(nil), nt.inBuf...), InWant: nt.inWant,
		OutPending: append([]byte(nil), nt.outPending...), OutNeedZLP: nt.outNeedZLP,
		HostMAC: nt.hostMAC, DevMAC: nt.devMAC, IP: nt.ip, Mask: nt.mask,
		Router: nt.router, DNS: nt.dns, Target: nt.target, Server: nt.server,
		DHCPOffered: nt.dhcpOffered, DHCPMask: nt.dhcpMask,
		DHCPRouter: nt.dhcpRouter, DHCPDNS: nt.dhcpDNS,
		XID: nt.xid, Seq: nt.seq, Ack: nt.ack, IPID: nt.ipID,
		HTTPRequest:  append([]byte(nil), nt.httpRequest...),
		HTTPResponse: append([]byte(nil), nt.httpResponse...),
		HTTPStatus:   nt.httpStatus, NextAction: nt.nextAction, Retries: nt.retries,
		NTBTxSeq: nt.ntbTxSeq, NTBInMax: nt.ntbInMax, NTBOutMax: nt.ntbOutMax,
		NTBOutDatagrams: nt.ntbOutDatagrams,
	}
	for _, q := range nt.txQueue {
		s.Net.TxQueue = append(s.Net.TxQueue, append([]byte(nil), q...))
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
	u.bufDone = s.BufDone
	u.sofNum = s.SOFNum
	u.nextSof = s.NextSof
	u.sofOn = s.SOFOn
	u.attached = s.Attached
	u.addr = s.Addr
	u.midi = s.MIDI
	u.hasCDC = s.HasCDC
	u.cdcControlIface = s.CDCControlIface
	u.hasMSC = s.HasMSC
	u.mscIn = s.MSCIn
	u.mscOut = s.MSCOut
	u.mscIface = s.MSCIface
	u.mscMaxLun = s.MSCMaxLun
	m := s.MSC
	u.msc = usbMSC{
		active: m.Active, done: m.Done, reported: m.Reported,
		inEP: m.InEP, outEP: m.OutEP, phase: m.Phase, maxLun: m.MaxLun,
		cmds: mscCommands(0), idx: m.Idx, tag: m.Tag,
		data: append([]byte(nil), m.Data...), csw: append([]byte(nil), m.CSW...),
		wait: m.Wait, maxWait: m.MaxWait,
		inquiry:    append([]string(nil), m.Inquiry...),
		blockCount: m.BlockCount, blockSize: m.BlockSize,
		readOK: m.ReadOK, lunOK: m.LunOK,
	}
	if u.msc.maxLun >= 1 {
		u.msc.cmds = append(u.msc.cmds, mscCommands(1)...)
	}
	u.netKind = usbNetKind(s.NetKind)
	u.netControlIface = s.NetControl
	u.netDataIface = s.NetData
	u.netNotify = s.NetNotify
	u.netIn = s.NetIn
	u.netOut = s.NetOut
	u.netParams = append([]byte(nil), s.NetParams...)
	u.netNtbInMax = s.NetNtbIn
	u.netNtbOutMax = s.NetNtbOut
	u.netNtbOutDatagrams = s.NetNtbData
	ns := s.Net
	u.net = usbNetHost{
		active: ns.Active, done: ns.Done, ok: ns.OK, phase: usbNetPhase(ns.Phase), kind: usbNetKind(ns.Kind),
		inEP: ns.InEP, outEP: ns.OutEP,
		inBuf: append([]byte(nil), ns.InBuf...), inWant: ns.InWant,
		outPending: append([]byte(nil), ns.OutPending...), outNeedZLP: ns.OutNeedZLP,
		hostMAC: ns.HostMAC, devMAC: ns.DevMAC, ip: ns.IP, mask: ns.Mask,
		router: ns.Router, dns: ns.DNS, target: ns.Target, server: ns.Server,
		dhcpOffered: ns.DHCPOffered, dhcpMask: ns.DHCPMask,
		dhcpRouter: ns.DHCPRouter, dhcpDNS: ns.DHCPDNS,
		xid: ns.XID, seq: ns.Seq, ack: ns.Ack, ipID: ns.IPID,
		httpRequest:  append([]byte(nil), ns.HTTPRequest...),
		httpResponse: append([]byte(nil), ns.HTTPResponse...),
		httpStatus:   ns.HTTPStatus, nextAction: ns.NextAction, retries: ns.Retries,
		ntbTxSeq: ns.NTBTxSeq, ntbInMax: ns.NTBInMax, ntbOutMax: ns.NTBOutMax,
		ntbOutDatagrams: ns.NTBOutDatagrams,
	}
	for _, q := range ns.TxQueue {
		u.net.txQueue = append(u.net.txQueue, append([]byte(nil), q...))
	}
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
