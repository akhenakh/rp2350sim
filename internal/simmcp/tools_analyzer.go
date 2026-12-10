package simmcp

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/akhenakh/rp2350sim/internal/devices"
	"github.com/akhenakh/rp2350sim/internal/sim"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

func (c *Controller) addAnalyzerTools(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("configure_logic",
		mcp.WithDescription("Configure the 2 MHz logic sampler and its protocol trigger."),
		mcp.WithBoolean("active", mcp.DefaultBool(true)),
		mcp.WithString("trigger", mcp.Enum("off", "any", "uart", "i2c", "spi"), mcp.DefaultString("off")),
		mcp.WithBoolean("pause_on_trigger", mcp.DefaultBool(false)),
		mcp.WithBoolean("rearm", mcp.DefaultBool(false)),
		mcp.WithString("export_trace_path"),
		mcp.WithString("export_vcd_path"),
	), c.configureLogic)

	s.AddTool(mcp.NewTool("read_logic",
		mcp.WithDescription("Read decoded logic events and optionally raw samples."),
		mcp.WithString("protocol", mcp.Enum("all", "uart", "i2c", "spi", "usb"), mcp.DefaultString("all")),
		mcp.WithBoolean("include_samples", mcp.DefaultBool(false)),
		mcp.WithBoolean("clear", mcp.DefaultBool(false)),
		mcp.WithNumber("sample_limit", mcp.Description("Most recent samples to return (default 100)."), mcp.DefaultNumber(100), mcp.Min(1), mcp.Max(10000)),
		limitSchema("events"),
	), c.readLogic)

	s.AddTool(mcp.NewTool("configure_scope",
		mcp.WithDescription("Select scope channels, arm a pin trigger, or control a board analog signal."),
		mcp.WithArray("pins", mcp.Description("GPIO numbers to sample."), mcp.WithNumberItems()),
		mcp.WithString("trigger_mode", mcp.Enum("off", "rise", "fall", "high", "low"), mcp.DefaultString("off")),
		mcp.WithNumber("trigger_pin", mcp.DefaultNumber(-1)),
		mcp.WithBoolean("rearm", mcp.DefaultBool(false)),
		mcp.WithNumber("signal_pin", mcp.DefaultNumber(-1)),
		mcp.WithString("signal_wave", mcp.Enum("sine", "square", "triangle", "ramp", "noise")),
		mcp.WithBoolean("signal_enabled", mcp.DefaultBool(true)),
	), c.configureScope)

	s.AddTool(mcp.NewTool("read_scope_data",
		mcp.WithDescription("Read scope metadata, trigger state and per-channel measurements."),
		mcp.WithNumber("zoom", mcp.DefaultNumber(1.0), mcp.Min(0.01)),
		mcp.WithBoolean("include_samples", mcp.DefaultBool(false)),
		limitSchema("samples"),
	), c.readScopeData)

	s.AddTool(mcp.NewTool("get_bus_state",
		mcp.WithDescription("Report board devices, presets, TCP bridges and scripted plugins."),
		mcp.WithNumber("log_limit", mcp.Description("Most recent plugin log lines per plugin (default 100)."), mcp.DefaultNumber(100), mcp.Min(1), mcp.Max(10000)),
	), c.getBusState)

	s.AddTool(mcp.NewTool("read_bus_events",
		mcp.WithDescription("Read tapped I2C, SPI, USB or timed-device log events."),
		mcp.WithString("kind", mcp.Enum("all", "i2c", "spi", "usb", "devices"), mcp.DefaultString("all")),
		mcp.WithNumber("bus", mcp.DefaultNumber(-1), mcp.Min(-1), mcp.Max(1)),
		mcp.WithBoolean("clear", mcp.DefaultBool(false)),
		limitSchema("events"),
	), c.readBusEvents)

	s.AddTool(mcp.NewTool("bus_control",
		mcp.WithDescription("Toggle a preset input, clear device/plugin logs, or queue Bus Pirate tokens in the UI."),
		mcp.WithString("action", mcp.Required(), mcp.Enum("toggle_preset_input", "clear_device_logs", "clear_plugin_logs", "queue_bridge_tokens")),
		mcp.WithNumber("bus", mcp.DefaultNumber(0)),
		mcp.WithNumber("addr", mcp.DefaultNumber(0)),
		mcp.WithNumber("port", mcp.DefaultNumber(0), mcp.Min(0), mcp.Max(1)),
		mcp.WithNumber("bit", mcp.DefaultNumber(0), mcp.Min(0), mcp.Max(7)),
		mcp.WithNumber("plugin_index", mcp.DefaultNumber(0), mcp.Min(0)),
		mcp.WithString("listen_addr"),
		mcp.WithString("tokens"),
	), c.busControl)
}

func (c *Controller) configureLogic(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	c.Mach.SetLogicTabActive(req.GetBool("active", true))
	trig := req.GetString("trigger", "off")
	if trig == "off" {
		trig = ""
	}
	c.Mach.SetLogicTrigger(sim.LogicTrigger{Kind: trig, Pause: req.GetBool("pause_on_trigger", false)})
	if req.GetBool("rearm", false) {
		c.Mach.RearmLogic()
	}
	if path := req.GetString("export_vcd_path", ""); path != "" {
		pins, samples, interval := c.Mach.LogicData()
		f, err := os.Create(path)
		if err != nil {
			return failf("vcd: %v", err), nil
		}
		err = devices.WriteVCD(f, pins, samples, interval)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return failf("vcd: %v", err), nil
		}
	}
	if path := req.GetString("export_trace_path", ""); path != "" {
		pins, samples, interval := c.Mach.LogicData()
		b := c.Mach.Board()
		trace := devices.LogicTrace{Captured: time.Now(), Interval: interval, Pins: pins, Samples: samples}
		if b != nil {
			trace.BoardID, trace.BoardName = b.ID, b.Name
		}
		f, err := os.Create(path)
		if err != nil {
			return failf("trace: %v", err), nil
		}
		err = devices.WriteLogicTrace(f, trace)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return failf("trace: %v", err), nil
		}
	}
	ok, info := c.Mach.LogicTriggered()
	return jsonText(map[string]any{
		"active": req.GetBool("active", true), "trigger": trig,
		"triggered": ok, "trigger_info": info,
	})
}

func (c *Controller) readLogic(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	pins, samples, interval := c.Mach.LogicData()
	protocol := req.GetString("protocol", "all")
	if req.GetBool("clear", false) {
		c.Mach.ClearUARTEvents()
		c.Mach.ClearI2CEvents()
		c.Mach.ClearSPIEvents()
		c.Mach.ClearUSBEvents()
	}
	type event struct {
		Kind  string `json:"kind"`
		Bus   int    `json:"bus,omitempty"`
		Cycle uint64 `json:"cycle,omitempty"`
		Data  string `json:"data"`
	}
	var events []event
	if protocol == "all" || protocol == "uart" {
		for _, ev := range c.Mach.UARTEvents() {
			events = append(events, event{Kind: "uart", Bus: ev.Bus, Cycle: ev.Cycle,
				Data: fmt.Sprintf("%s 0x%02x", map[bool]string{true: "rx", false: "tx"}[ev.In], ev.Data)})
		}
	}
	if protocol == "all" || protocol == "i2c" {
		for _, ev := range c.Mach.I2CEvents() {
			events = append(events, event{Kind: "i2c", Bus: ev.Bus, Cycle: ev.Cycle,
				Data: fmt.Sprintf("%s addr=0x%02x data=0x%02x ack=%v", ev.Kind, ev.Addr, ev.Data, ev.Ack)})
		}
	}
	if protocol == "all" || protocol == "spi" {
		for _, ev := range c.Mach.SPIEvents() {
			events = append(events, event{Kind: "spi", Bus: ev.Bus, Cycle: ev.Cycle,
				Data: fmt.Sprintf("mosi=0x%02x miso=0x%02x", ev.TX, ev.RX)})
		}
	}
	if protocol == "all" || protocol == "usb" {
		for _, ev := range c.Mach.USBEvents() {
			events = append(events, event{Kind: "usb", Cycle: ev.Cycle,
				Data: fmt.Sprintf("%s %q", map[bool]string{true: "in", false: "out"}[ev.In], string(ev.Data))})
		}
	}
	out := map[string]any{
		"pins": pins, "interval_cycles": interval, "samples": len(samples),
		"events": paginateRecent(events, getLimit(req), getOffset(req)),
	}
	ok, info := c.Mach.LogicTriggered()
	out["triggered"], out["trigger"] = ok, info
	if req.GetBool("include_samples", false) {
		out["sample_data"] = paginateRecent(samples, req.GetInt("sample_limit", 100), 0)
	}
	return jsonText(out)
}

func (c *Controller) configureScope(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if pins := req.GetIntSlice("pins", nil); len(pins) > 0 {
		c.Mach.SetScopePins(pins)
	}
	mode := req.GetString("trigger_mode", "off")
	if mode == "off" {
		mode = ""
	}
	if mode != "" || req.GetInt("trigger_pin", -1) >= 0 {
		c.Mach.SetScopeTrigger(sim.ScopeTriggerConfig{Mode: mode, Pin: req.GetInt("trigger_pin", -1)})
	}
	if req.GetBool("rearm", false) {
		c.Mach.RearmScope()
	}
	if pin := req.GetInt("signal_pin", -1); pin >= 0 {
		if wave := req.GetString("signal_wave", ""); wave != "" {
			c.Mach.SetSignalWave(pin, wave)
		}
		c.Mach.SetSignalEnabled(pin, req.GetBool("signal_enabled", true))
	}
	ok, info := c.Mach.ScopeTriggered()
	return jsonText(map[string]any{"signals": c.Mach.Signals(), "triggered": ok, "trigger_info": info})
}

func (c *Controller) readScopeData(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	pins, samples, interval := c.Mach.ScopeData()
	zoom := req.GetFloat("zoom", 1)
	if zoom > 1 && len(samples) > 1 {
		n := int(float64(len(samples)) / zoom)
		if n >= 2 {
			samples = samples[len(samples)-n:]
		}
	}
	type channel struct {
		Pin     int                    `json:"pin"`
		Measure devices.DigitalMeasure `json:"measure"`
	}
	chs := make([]channel, 0, len(pins))
	for i, p := range pins {
		chs = append(chs, channel{Pin: p, Measure: devices.MeasureDigital(samples, i, interval)})
	}
	out := map[string]any{
		"pins": pins, "samples": len(samples), "interval_cycles": interval,
		"window_ms": float64(len(samples)) * float64(interval) / 150e3,
		"channels":  chs,
	}
	ok, info := c.Mach.ScopeTriggered()
	out["triggered"], out["trigger"] = ok, info
	if req.GetBool("include_samples", false) {
		out["sample_data"] = paginateRecent(samples, getLimit(req), getOffset(req))
	}
	return jsonText(out)
}

func (c *Controller) getBusState(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	logLimit := req.GetInt("log_limit", 100)
	b := c.Mach.Board()
	boardDevices := []map[string]any{}
	if b != nil {
		add := func(name, where string) {
			boardDevices = append(boardDevices, map[string]any{"name": name, "where": where})
		}
		if d := b.LCD; d != nil {
			if d.Kind == "st7701rgb" {
				add("ST7701 RGB LCD", fmt.Sprintf("DE GP%d · PCLK GP%d · DATA GP%d", d.DE, d.PCLK, d.Data0))
			} else {
				add("ST7789 LCD", fmt.Sprintf("SPI%d CS%d", d.SPI, d.CS))
			}
		}
		if d := b.Touch; d != nil {
			add(d.ControllerName()+" touch", fmt.Sprintf("I2C%d 0x%02x", d.Bus, d.Addr))
		}
		if d := b.IMU; d != nil {
			add("QMI8658 IMU", fmt.Sprintf("I2C%d 0x%02x", d.Bus, d.Addr))
		}
		if d := b.SD; d != nil {
			add("microSD", fmt.Sprintf("SPI%d CS%d", d.SPI, d.CS))
		}
		if d := b.CAN; d != nil {
			add("MCP2515 CAN", fmt.Sprintf("SPI%d CS%d", d.Bus, d.CS))
		}
		if d := b.NRF24; d != nil {
			add("nRF24L01+", fmt.Sprintf("SPI%d CS%d · CE GP%d · IRQ GP%d", d.Bus, d.CS, d.CE, d.IRQPin()))
		}
		if d := b.Ethernet; d != nil {
			if d.Kind == "ch9120" {
				add("CH9120 Ethernet", fmt.Sprintf("UART%d CFG0 GP%d RST GP%d TCPCS GP%d", d.UART, d.CFG0, d.RST, d.TCPCS))
			} else {
				add(strings.ToUpper(d.Kind), fmt.Sprintf("SPI%d CS%d", d.SPI, d.CS))
			}
		}
		if d := b.Wifi; d != nil {
			if d.Kind == "cyw43439" {
				add("CYW43439 Wi-Fi", fmt.Sprintf("gSPI clk GP%d cs GP%d data GP%d", d.CLK, d.CS, d.Data))
			} else {
				add("CH9120 Wi-Fi", fmt.Sprintf("UART%d CFG0 GP%d RST GP%d TCPCS GP%d", d.UART, d.CFG0, d.RST, d.TCPCS))
			}
		}
		if d := b.WS2812; d != nil {
			add("WS2812B", fmt.Sprintf("GP%d", d.Pin))
		}
		if d := b.PSRAM; d != nil {
			add("QSPI PSRAM", fmt.Sprintf("CS%d %d MiB", d.CS, d.SizeMB))
		}
		if d := b.GPS; d != nil {
			add("GPS NMEA", fmt.Sprintf("UART%d", d.UART))
		}
		for _, d := range b.OneWire {
			add("DS18B20", fmt.Sprintf("GP%d", d.Pin))
		}
		for _, d := range b.DHT {
			add(strings.ToUpper(d.Kind), fmt.Sprintf("GP%d", d.Pin))
		}
		for _, d := range b.Ultrasonic {
			add("HC-SR04", fmt.Sprintf("trig GP%d echo GP%d", d.Trig, d.Echo))
		}
		if d := b.BLE; d != nil {
			add("CYW43439 BLE", fmt.Sprintf("host wake GP%d", d.HostWake))
		}
	}
	plugins := c.Mach.Plugins()
	type plugin struct {
		Index int      `json:"index"`
		Name  string   `json:"name"`
		Lang  string   `json:"lang"`
		Kind  string   `json:"kind"`
		Slot  string   `json:"slot"`
		Error string   `json:"error,omitempty"`
		Logs  []string `json:"logs,omitempty"`
	}
	pl := make([]plugin, 0, len(plugins))
	for _, p := range plugins {
		logs := p.Logs
		if len(logs) > logLimit {
			logs = logs[len(logs)-logLimit:]
		}
		pl = append(pl, plugin{Index: p.Index, Name: p.Name, Lang: p.Lang, Kind: p.Kind, Slot: p.Slot, Error: p.Error, Logs: logs})
	}
	return jsonText(map[string]any{
		"board_devices": boardDevices,
		"presets":       c.Mach.BusPresetStates(),
		"bridges":       c.Mach.BusBridges(),
		"plugins":       pl,
		"device_logs":   paginateRecent(c.Mach.Snapshot().DeviceLogs, logLimit, 0),
	})
}

func (c *Controller) readBusEvents(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	kind := req.GetString("kind", "all")
	bus := req.GetInt("bus", -1)
	type item struct {
		Kind  string `json:"kind"`
		Bus   int    `json:"bus,omitempty"`
		Cycle uint64 `json:"cycle,omitempty"`
		Text  string `json:"text"`
	}
	var all []item
	if kind == "all" || kind == "i2c" {
		for _, e := range c.Mach.I2CEvents() {
			if bus >= 0 && e.Bus != bus {
				continue
			}
			all = append(all, item{Kind: "i2c", Bus: e.Bus, Cycle: e.Cycle,
				Text: fmt.Sprintf("%s addr=0x%02x data=0x%02x ack=%v", e.Kind, e.Addr, e.Data, e.Ack)})
		}
	}
	if kind == "all" || kind == "spi" {
		for _, e := range c.Mach.SPIEvents() {
			if bus >= 0 && e.Bus != bus {
				continue
			}
			all = append(all, item{Kind: "spi", Bus: e.Bus, Cycle: e.Cycle,
				Text: fmt.Sprintf("mosi=0x%02x miso=0x%02x", e.TX, e.RX)})
		}
	}
	if kind == "all" || kind == "usb" {
		for _, e := range c.Mach.USBEvents() {
			all = append(all, item{Kind: "usb", Cycle: e.Cycle,
				Text: fmt.Sprintf("%s %q", map[bool]string{true: "in", false: "out"}[e.In], string(e.Data))})
		}
	}
	if kind == "all" || kind == "devices" {
		for _, l := range c.Mach.Snapshot().DeviceLogs {
			all = append(all, item{Kind: "device", Text: l})
		}
	}
	if req.GetBool("clear", false) {
		c.Mach.ClearI2CEvents()
		c.Mach.ClearSPIEvents()
		c.Mach.ClearUSBEvents()
	}
	return jsonText(paginateRecent(all, getLimit(req), getOffset(req)))
}

func (c *Controller) busControl(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	switch req.GetString("action", "") {
	case "toggle_preset_input":
		ok := c.Mach.TogglePresetInput(req.GetInt("bus", 0), req.GetInt("addr", 0), req.GetInt("port", 0), req.GetInt("bit", 0))
		if !ok {
			return failf("preset input not found"), nil
		}
		return jsonText(map[string]any{"toggled": true})
	case "clear_device_logs":
		c.Mach.ClearDeviceLogs()
		return jsonText(map[string]any{"cleared": true})
	case "clear_plugin_logs":
		c.Mach.ClearPluginLogs(req.GetInt("plugin_index", 0))
		return jsonText(map[string]any{"cleared": true})
	case "queue_bridge_tokens":
		listen, tokens := req.GetString("listen_addr", ""), req.GetString("tokens", "")
		if listen == "" || tokens == "" {
			return failf("listen_addr and tokens are required"), nil
		}
		if err := c.Host.BusTerminal(listen, tokens); err != nil {
			return failf("%v", err), nil
		}
		return jsonText(map[string]any{"queued": true})
	}
	return failf("unknown action"), nil
}
