package main

import "github.com/akhenakh/rp2350sim/internal/board"

// The board schema, loader, validation and embedded board list live in
// internal/board so the headless runner can use the same hardware description.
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

func LoadBoards() ([]BoardDef, error) { return board.Load() }

func prepareOTP(o *OTPDevice, baseDir string) error { return board.PrepareOTP(o, baseDir) }

func parseMAC(s string) ([6]byte, error) { return board.ParseMAC(s) }

// customBoardsPath is set after saving a board to a file, so the running UI
// switches to that file without restarting.
var customBoardsPath string

func loadBoardsWithSource() ([]BoardDef, string, error) {
	if customBoardsPath != "" {
		boards, err := board.LoadFile(customBoardsPath)
		return boards, customBoardsPath, err
	}
	return board.LoadWithSource()
}

func reloadBoards() error {
	bs, src, err := loadBoardsWithSource()
	if err != nil {
		return err
	}
	boards, boardsSource = bs, src
	return nil
}
