package simmcp

import (
	"context"
	"encoding/hex"
	"strings"

	"github.com/akhenakh/rp2350sim/internal/midi"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

func (c *Controller) addPeripheralTools(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("read_peripherals",
		mcp.WithDescription("Read sensors/SD, network, USB, BLE, CAN, nRF24, GPS, HID, MIDI, WS2812 or audio state."),
		mcp.WithString("kind", mcp.Enum("all", "sensors", "network", "usb", "ble", "can", "nrf24", "gps", "hid", "midi", "ws2812", "audio"), mcp.DefaultString("all")),
		limitSchema("events"),
	), c.readPeripherals)

	s.AddTool(mcp.NewTool("peripheral_control",
		mcp.WithDescription("Send a HID output report or MIDI message, update GPS, inject an nRF24 packet, save a CYW pcap / audio WAV, or force-sync a host-backed SD directory."),
		mcp.WithString("action", mcp.Required(), mcp.Enum("hid_out", "midi_out", "gps_set", "nrf24_inject", "nrf24_ack", "save_pcap", "save_wav", "sync_sd")),
		mcp.WithString("hid_hex"),
		mcp.WithString("midi_hex"),
		mcp.WithString("gps_field"),
		mcp.WithNumber("gps_value"),
		mcp.WithString("nrf24_hex"),
		mcp.WithNumber("nrf24_pipe"),
		mcp.WithBoolean("nrf24_ack"),
		mcp.WithString("path"),
	), c.peripheralControl)
}

func (c *Controller) readPeripherals(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	s := c.Mach.Snapshot()
	kind := req.GetString("kind", "all")
	out := map[string]any{"status": c.status()}
	if kind == "all" || kind == "sensors" {
		out["sensors"] = map[string]any{
			"touch": s.Touch, "imu": s.IMU, "battery": s.Battery,
			"backlight": s.Backlight, "sd": s.SD,
		}
	}
	if kind == "all" || kind == "network" {
		out["network"] = s.Network
		out["eth_log"] = paginateRecent(s.EthLog, getLimit(req), getOffset(req))
	}
	if kind == "all" || kind == "usb" {
		out["usb"] = c.Mach.USBInfo()
	}
	if kind == "all" || kind == "ble" {
		out["ble"] = s.BLE
		out["cyw"] = s.CYW
	}
	if kind == "all" || kind == "can" {
		info, frames, ok := c.Mach.CANInfo()
		out["can"] = map[string]any{"present": ok, "info": info, "frames": paginateRecent(frames, getLimit(req), getOffset(req))}
	}
	if kind == "all" || kind == "nrf24" {
		info, ok := c.Mach.NRF24Info()
		pkts := paginateRecent(info.Log, getLimit(req), getOffset(req))
		info.Log = nil
		out["nrf24"] = map[string]any{"present": ok, "info": info, "packets": pkts}
	}
	if kind == "all" || kind == "gps" {
		out["gps"] = c.Mach.GPSInfo()
	}
	if kind == "all" || kind == "hid" {
		out["hid"] = paginateRecent(c.Mach.HIDEvents(), getLimit(req), getOffset(req))
	}
	if kind == "all" || kind == "midi" {
		out["midi"] = paginateRecent(c.Mach.MIDIEvents(), getLimit(req), getOffset(req))
		out["midi_notes"] = c.Mach.SoundingNotes()
	}
	if kind == "all" || kind == "ws2812" {
		out["ws2812"] = map[string]any{
			"colors": s.WSColors, "frames": s.WSFrames, "enabled": s.WSEnabled,
		}
	}
	if kind == "all" || kind == "audio" {
		out["audio"] = c.Mach.AudioInfo()
	}
	return jsonText(out)
}

func (c *Controller) peripheralControl(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	decodeHex := func(s string) ([]byte, error) {
		clean := strings.NewReplacer("0x", "", " ", "", ",", "", ":", "").Replace(s)
		return hex.DecodeString(clean)
	}
	switch req.GetString("action", "") {
	case "hid_out":
		data, err := decodeHex(req.GetString("hid_hex", ""))
		if err != nil || len(data) == 0 {
			return failf("hid_hex is required: %v", err), nil
		}
		c.Mach.SendHID(data)
		return jsonText(map[string]any{"sent": len(data)})
	case "midi_out":
		data, err := decodeHex(req.GetString("midi_hex", ""))
		if err != nil || len(data) < 1 {
			return failf("midi_hex is required: %v", err), nil
		}
		msg := midi.Message{Status: data[0], Len: len(data)}
		if len(data) > 1 {
			msg.Data[0] = data[1]
		}
		if len(data) > 2 {
			msg.Data[1] = data[2]
		}
		c.Mach.SendMIDI(msg)
		return jsonText(map[string]any{"sent": midi.ParseText(data)})
	case "gps_set":
		field := req.GetString("gps_field", "")
		if field == "" {
			return failf("gps_field is required"), nil
		}
		if err := c.Mach.SetGPSField(field, req.GetFloat("gps_value", 0)); err != nil {
			return failf("%v", err), nil
		}
		return jsonText(map[string]any{"gps": c.Mach.GPSInfo()})
	case "nrf24_inject":
		data, err := decodeHex(req.GetString("nrf24_hex", ""))
		if err != nil || len(data) == 0 {
			return failf("nrf24_hex is required: %v", err), nil
		}
		if len(data) > 32 {
			return failf("nrf24_hex must be at most 32 bytes"), nil
		}
		pipe := req.GetInt("nrf24_pipe", 0)
		if pipe < 0 || pipe > 5 {
			return failf("nrf24_pipe must be 0..5"), nil
		}
		if !c.Mach.NRF24Inject(pipe, data) {
			return failf("board has no nRF24 radio"), nil
		}
		return jsonText(map[string]any{"pipe": pipe, "bytes": len(data)})
	case "nrf24_ack":
		data, err := decodeHex(req.GetString("nrf24_hex", ""))
		if err != nil {
			return failf("nrf24_hex: %v", err), nil
		}
		if len(data) > 32 {
			return failf("nrf24_hex must be at most 32 bytes"), nil
		}
		enabled := req.GetBool("nrf24_ack", true)
		if !c.Mach.NRF24ACK(enabled, data) {
			return failf("board has no nRF24 radio"), nil
		}
		return jsonText(map[string]any{"ack": enabled, "payload": len(data)})
	case "save_pcap":
		path, err := c.Mach.SaveCYWCapture()
		if err != nil {
			return failf("%v", err), nil
		}
		return jsonText(map[string]any{"path": path})
	case "save_wav":
		path := req.GetString("path", "")
		if path == "" {
			return failf("path is required"), nil
		}
		if err := c.Mach.SaveAudio(path); err != nil {
			return failf("%v", err), nil
		}
		return jsonText(map[string]any{"path": path})
	case "sync_sd":
		if err := c.Mach.SyncSD(); err != nil {
			return failf("%v", err), nil
		}
		return jsonText(map[string]any{"synced": true})
	}
	return failf("unknown action"), nil
}
