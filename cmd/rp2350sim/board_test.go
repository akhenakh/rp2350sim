package main

import (
	"flag"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akhenakh/rp2350sim/internal/board"
	"github.com/akhenakh/rp2350sim/internal/logging"
	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

func writeBoardFile(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "boards.yaml")
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSelectBoardAndAnchors(t *testing.T) {
	path := writeBoardFile(t, `
boards:
  - &base
    id: base
    name: Base
    package: qfn80
    lcd: { spi: 1, cs: 9, dc: 8, rst: 12, width: 240, height: 135, rotation: 90 }
    i2c_presets:
      - { bus: 0, preset: mcp23017, addr: 0x20 }

  - <<: *base
    id: variant
    name: Variant
    i2c_presets:
      - { bus: 0, preset: pca9685, addr: 0x40 }
`)
	if _, err := selectBoard(path, ""); err == nil || !strings.Contains(err.Error(), "variant") {
		t.Fatalf("selectBoard without an id = %v, want a list of board ids", err)
	}
	b, err := selectBoard(path, "variant")
	if err != nil {
		t.Fatal(err)
	}
	if b.Package != "qfn80" || b.LCD == nil || b.LCD.CS != 9 {
		t.Fatalf("merged board = %+v", b)
	}
	if len(b.I2CPresets) != 1 || b.I2CPresets[0].Preset != "pca9685" {
		t.Fatalf("variant presets = %+v", b.I2CPresets)
	}
	if _, err := selectBoard(path, "missing"); err == nil {
		t.Fatal("unknown board id accepted")
	}
}

func TestRejectDeviceFlags(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.Bool("lcd", false, "")
	fs.Bool("seconds", false, "")
	if err := fs.Parse([]string{"-lcd", "-seconds"}); err != nil {
		t.Fatal(err)
	}
	b := &board.BoardDef{ID: "sensor", LCD: &board.LCDDevice{SPI: 1, CS: 9}}
	err := rejectDeviceFlags(fs, b)
	if err == nil || !strings.Contains(err.Error(), "-lcd") || !strings.Contains(err.Error(), "LCD SPI1 CS GP9") {
		t.Fatalf("rejection = %v", err)
	}
	if strings.Contains(err.Error(), "-seconds") {
		t.Fatalf("behaviour flag was rejected: %v", err)
	}

	fs2 := flag.NewFlagSet("test", flag.ContinueOnError)
	fs2.Bool("seconds", false, "")
	if err := fs2.Parse([]string{"-seconds"}); err != nil {
		t.Fatal(err)
	}
	if err := rejectDeviceFlags(fs2, b); err != nil {
		t.Fatalf("behaviour flags rejected: %v", err)
	}
}

func TestAttachBoardDevicesPresetAndPlugin(t *testing.T) {
	plugin, err := filepath.Abs("../../plugins/examples/bme280.lua")
	if err != nil {
		t.Fatal(err)
	}
	path := writeBoardFile(t, `
boards:
  - id: attach
    i2c_presets:
      - { bus: 0, preset: mcp23017, addr: 0x20 }
    i2c_plugins:
      - { bus: 0, addr: 0x76, file: `+plugin+` }
`)
	b, err := selectBoard(path, "attach")
	if err != nil {
		t.Fatal(err)
	}
	c := rp2350.New()
	var spi [2]int
	addSPI := func(bus, cs int, fn func(byte) byte) { spi[bus]++ }
	presets, plugins, loaded, nrf, err := attachBoardDevices(c, b, testLogger(), addSPI)
	if err != nil {
		t.Fatal(err)
	}
	if nrf != nil {
		t.Fatal("unexpected nRF24")
	}
	if !c.HasI2CDevice(0, 0x20) || !c.HasI2CDevice(0, 0x76) {
		t.Fatal("board preset/plugin were not attached")
	}
	if len(presets) != 0 || len(plugins) != 0 || len(loaded) != 1 {
		t.Fatalf("selects=%v plugins=%v loaded=%d", presets, plugins, len(loaded))
	}
}

func TestBoardLogicSPISpec(t *testing.T) {
	miso, cs := 4, 9
	for _, tc := range []struct {
		name string
		dev  *board.SPIDevice
		want string
	}{
		{"all pins", &board.SPIDevice{SCK: 10, MOSI: 11, MISO: &miso, CS: &cs}, "10,11,4,9"},
		{"no miso", &board.SPIDevice{SCK: 10, MOSI: 11, CS: &cs}, "10,11,-1,9"},
		{"no cs", &board.SPIDevice{SCK: 18, MOSI: 19, MISO: &miso}, "18,19,4"},
		{"sck and mosi", &board.SPIDevice{SCK: 18, MOSI: 19}, "18,19"},
	} {
		if got := boardLogicSPI(tc.dev); got != tc.want {
			t.Errorf("%s: boardLogicSPI = %q, want %q", tc.name, got, tc.want)
		}
	}
	// The rendered form must be accepted by the logic analyzer parser.
	if _, err := newLogicCapture("", "", "", boardLogicSPI(&board.SPIDevice{SCK: 10, MOSI: 11, CS: &cs}), 2e6, 1024, "test"); err != nil {
		t.Fatalf("board logic spec rejected: %v", err)
	}
}

func testLogger() *slog.Logger { return logging.Discard() }

func TestBoardInputsSurviveReset(t *testing.T) {
	c := rp2350.New()
	activeLow := false
	b := &board.BoardDef{
		Inputs: []board.InputDef{
			{Kind: "button", ID: "btn", Pin: 14, ActiveLow: &activeLow, Initial: true},
		},
		Battery: &board.BatteryDevice{Pin: 28, Divider: 3, Volts: 3.9},
	}
	applyBoardInputs(c, b)
	applyBoardBattery(c, b.Battery)
	if !c.Pins.Level(14) {
		t.Fatal("board input was not driven at attach")
	}
	if v := c.Pins.Voltage(28); v < 1.29 || v > 1.31 {
		t.Fatalf("battery voltage at attach = %v", v)
	}
	c.Reset()
	if !c.Pins.Level(14) {
		t.Fatal("reset dropped the held board input")
	}
	if v := c.Pins.Voltage(28); v < 1.29 || v > 1.31 {
		t.Fatalf("battery voltage after reset = %v", v)
	}
}
