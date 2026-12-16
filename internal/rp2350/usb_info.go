package rp2350

import (
	"fmt"

	hidpkg "github.com/akhenakh/rp2350sim/internal/hid"
)

// USBHIDInfo is one HID interface discovered from the configuration
// descriptor.
type USBHIDInfo struct {
	Interface        int      `json:"interface"`
	Kinds            []string `json:"kinds,omitempty"`
	Subclass         uint8    `json:"subclass"`
	Protocol         uint8    `json:"protocol"`
	InEndpoint       int      `json:"in_endpoint,omitempty"`
	OutEndpoint      int      `json:"out_endpoint,omitempty"`
	ReportLength     int      `json:"report_length,omitempty"`
	ReportID         byte     `json:"report_id,omitempty"`
	KeyboardReportID byte     `json:"keyboard_report_id,omitempty"`
	OutputReportID   byte     `json:"output_report_id,omitempty"`
}

// USBMSCLunInfo is one LUN probed by the Mass Storage host client.
type USBMSCLunInfo struct {
	Lun        int    `json:"lun"`
	Ready      bool   `json:"ready"`
	BlockCount uint32 `json:"block_count,omitempty"`
	BlockSize  uint16 `json:"block_size,omitempty"`
	ReadOK     bool   `json:"read_ok"`
}

// USBMSCInfo reports the BOT probe of a Mass Storage function.
type USBMSCInfo struct {
	Present bool            `json:"present"`
	Active  bool            `json:"active"`
	Done    bool            `json:"done"`
	MaxLun  int             `json:"max_lun"`
	Inquiry []string        `json:"inquiry,omitempty"`
	LUNs    []USBMSCLunInfo `json:"luns,omitempty"`
}

// USBNetInfo reports the CDC-NCM/ECM host's deterministic DHCP/ARP/TCP/HTTP
// probe.
type USBNetInfo struct {
	Kind         string `json:"kind"`
	Active       bool   `json:"active"`
	Done         bool   `json:"done"`
	OK           bool   `json:"ok"`
	Phase        string `json:"phase,omitempty"`
	DeviceMAC    string `json:"device_mac,omitempty"`
	HostMAC      string `json:"host_mac,omitempty"`
	IP           string `json:"ip,omitempty"`
	Mask         string `json:"mask,omitempty"`
	Router       string `json:"router,omitempty"`
	DNS          string `json:"dns,omitempty"`
	Target       string `json:"target,omitempty"`
	HTTPStatus   string `json:"http_status,omitempty"`
	HTTPBytes    int    `json:"http_bytes,omitempty"`
	HTTPBody     string `json:"http_body,omitempty"`
	NTBInMax     uint32 `json:"ntb_in_max,omitempty"`
	NTBOutMax    uint32 `json:"ntb_out_max,omitempty"`
	NTBDatagrams uint16 `json:"ntb_out_datagrams,omitempty"`
}

// USBInfo is the USB host/device controller view returned to the MCP layer.
type USBInfo struct {
	Attached  bool         `json:"attached"`
	HostState string       `json:"host_state,omitempty"`
	Address   uint32       `json:"address,omitempty"`
	CDC       bool         `json:"cdc"`
	MIDI      bool         `json:"midi"`
	HID       []USBHIDInfo `json:"hid,omitempty"`
	MSC       *USBMSCInfo  `json:"msc,omitempty"`
	Net       *USBNetInfo  `json:"net,omitempty"`
}

func usbHostStateName(s usbHostState) string {
	switch s {
	case usbHostDetached:
		return "detached"
	case usbHostResetWait:
		return "reset"
	case usbHostAfterReset:
		return "after-reset"
	case usbHostControl:
		return "control"
	case usbHostRunning:
		return "running"
	}
	return ""
}

func usbNetPhaseName(p usbNetPhase) string {
	switch p {
	case netPhaseIdle:
		return "idle"
	case netPhaseDHCPDiscover:
		return "dhcp-discover"
	case netPhaseDHCPRequest:
		return "dhcp-request"
	case netPhaseARP:
		return "arp"
	case netPhaseTCPSyn:
		return "tcp-syn"
	case netPhaseTCPData:
		return "tcp-data"
	case netPhaseDone:
		return "done"
	}
	return ""
}

func usbIPText(b [4]byte) string {
	if b == [4]byte{} {
		return ""
	}
	return fmt.Sprintf("%d.%d.%d.%d", b[0], b[1], b[2], b[3])
}

func usbMacText(b [6]byte) string {
	if b == [6]byte{} {
		return ""
	}
	return fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x", b[0], b[1], b[2], b[3], b[4], b[5])
}

// USBInfo reports the emulated USB host's enumeration and class probes
// without snapshotting flash or SRAM.
func (c *Chip) USBInfo() USBInfo {
	if c == nil || c.usb == nil {
		return USBInfo{}
	}
	u := c.usb
	info := USBInfo{
		Attached:  u.attached,
		HostState: usbHostStateName(u.state),
		Address:   u.addr,
		CDC:       u.hasCDC,
		MIDI:      u.midi,
	}
	for _, h := range u.hids {
		kinds := h.kinds()
		names := make([]string, len(kinds))
		for i, k := range kinds {
			names[i] = string(k)
		}
		info.HID = append(info.HID, USBHIDInfo{
			Interface:        h.number,
			Kinds:            names,
			Subclass:         h.subclass,
			Protocol:         h.protocol,
			InEndpoint:       h.inEP,
			OutEndpoint:      h.outEP,
			ReportLength:     h.reportLen,
			ReportID:         h.device.PrimaryReportID(),
			KeyboardReportID: h.device.ReportIDForKind(hidpkg.Keyboard),
			OutputReportID:   h.device.OutputReportID(),
		})
	}
	if u.hasMSC {
		m := &u.msc
		msc := &USBMSCInfo{
			Present: true,
			Active:  m.active,
			Done:    m.done,
			MaxLun:  m.maxLun,
			Inquiry: append([]string(nil), m.inquiry...),
		}
		for lun := range 2 {
			msc.LUNs = append(msc.LUNs, USBMSCLunInfo{
				Lun:        lun,
				Ready:      m.lunOK[lun],
				BlockCount: m.blockCount[lun],
				BlockSize:  m.blockSize[lun],
				ReadOK:     m.readOK[lun],
			})
		}
		info.MSC = msc
	}
	if u.netKind != usbNetNone {
		n := &u.net
		net := &USBNetInfo{
			Kind:       u.netKind.String(),
			Active:     n.active,
			Done:       n.done,
			OK:         n.ok,
			Phase:      usbNetPhaseName(n.phase),
			DeviceMAC:  usbMacText(n.devMAC),
			HostMAC:    usbMacText(n.hostMAC),
			IP:         usbIPText(n.ip),
			Mask:       usbIPText(n.mask),
			Router:     usbIPText(n.router),
			DNS:        usbIPText(n.dns),
			Target:     usbIPText(n.target),
			HTTPStatus: n.httpStatus,
			HTTPBytes:  len(n.httpResponse),
		}
		if len(n.httpResponse) > 0 {
			body := n.httpResponse
			if len(body) > 1024 {
				body = body[:1024]
			}
			net.HTTPBody = string(body)
		}
		if u.netKind == usbNetNCM {
			net.NTBInMax = u.netNtbInMax
			net.NTBOutMax = u.netNtbOutMax
			net.NTBDatagrams = u.netNtbOutDatagrams
		}
		info.Net = net
	}
	return info
}
