package main

import (
	"github.com/akhenakh/rp2350sim/internal/sim"

	"go.hasen.dev/shirei"
)

// Emu and its view types live in internal/sim so the CLI MCP server and the UI
// drive the same machine. The aliases keep the existing UI code and tests
// readable.
type (
	Emu            = sim.Machine
	MachineState   = sim.MachineState
	PinInfo        = sim.PinInfo
	InputValue     = sim.InputValue
	TouchState     = sim.TouchState
	IMUState       = sim.IMUState
	BatteryState   = sim.BatteryState
	BacklightState = sim.BacklightState
	SDState        = sim.SDState
	OTPState       = sim.OTPState
	OTPPageState   = sim.OTPPageState
	HIDDeviceState = sim.HIDDeviceState
	BLEState       = sim.BLEState
	CYWState       = sim.CYWState
	USBEvent       = sim.USBEvent
	UARTEvent      = sim.UARTEvent
	SPIEvent       = sim.SPIEvent
	I2CEvent       = sim.I2CEvent
	MIDIEvent      = sim.MIDIEvent
	HIDEvent       = sim.HIDEvent
	PluginInfo     = sim.PluginInfo
	BusBridgeInfo  = sim.BusBridgeInfo
	SignalInfo     = sim.SignalInfo
	LogicTrigger   = sim.LogicTrigger

	ScopeTriggerConfig = sim.ScopeTriggerConfig

	DebugSnapshot   = sim.DebugSnapshot
	DebugBreakpoint = sim.DebugBreakpoint
	DebugWatch      = sim.DebugWatch
)

// NewEmu builds the UI machine: the loop uses the browser-aware chunk size and
// yields to Shirei, and the browser supplies its fetch-based plugin loader.
func NewEmu() *Emu {
	return sim.New(sim.Options{
		Chunk:        webChunk,
		Yield:        webYield,
		Headless:     func() bool { return shirei.GetHost().HeadlessRender },
		OnFrame:      shirei.RequestNextFrame,
		PluginSource: pluginSource,
	})
}
