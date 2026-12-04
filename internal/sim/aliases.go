package sim

import "github.com/akhenakh/rp2350sim/internal/board"

// The board schema types are shared with the CLI and the UI. Aliases keep the
// machine signatures short and make the package a drop-in for the old
// cmd/simui Emu.
type (
	BoardDef         = board.BoardDef
	MIDIDevice       = board.MIDIDevice
	AudioDevice      = board.AudioDevice
	SerialDevice     = board.SerialDevice
	I2CTCPBridge     = board.I2CTCPBridge
	SPITCPBridge     = board.SPITCPBridge
	OneWireDevice    = board.OneWireDevice
	DHTDevice        = board.DHTDevice
	UltrasonicDevice = board.UltrasonicDevice
	GPSDevice        = board.GPSDevice
	CANDevice        = board.CANDevice
	I2CPresetDef     = board.I2CPresetDef
	SPIPresetDef     = board.SPIPresetDef
	PluginDef        = board.PluginDef
	I2CPluginDef     = board.I2CPluginDef
	SPIPluginDef     = board.SPIPluginDef
	UARTPluginDef    = board.UARTPluginDef
	BLEDevice        = board.BLEDevice
	WifiDevice       = board.WifiDevice
	HostDefs         = board.HostDefs
	DNSFaultDef      = board.DNSFaultDef
	LCDDevice        = board.LCDDevice
	TouchDevice      = board.TouchDevice
	IMUDevice        = board.IMUDevice
	BatteryDevice    = board.BatteryDevice
	SDDevice         = board.SDDevice
	EthDevice        = board.EthDevice
	LEDDevice        = board.LEDDevice
	PSRAMDevice      = board.PSRAMDevice
	OTPDevice        = board.OTPDevice
	OTPRowDef        = board.OTPRowDef
	InputDef         = board.InputDef
	SignalDef        = board.SignalDef
	LogicDevice      = board.LogicDevice
	UARTDevice       = board.UARTDevice
	I2CDevice        = board.I2CDevice
	SPIDevice        = board.SPIDevice
)

// touchBootCycles is how much virtual time passes before a host-injected touch
// is delivered. The touch controller and the panel share a reset line, so a
// touch sent while the firmware is still in its driver init would be cleared;
// 100 ms clears the 60 ms init sequence in the bundled examples.
const touchBootCycles = 100 * 150_000 // 100 ms at 150 MHz
