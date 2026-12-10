package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

// TestTouchPointRotation checks the LCD click mapping for the Touch-LCD-2's
// 90-degree rotation: the displayed 320x240 frame runs along the panel's
// native Y axis, and MX mirrors native X.
func TestTouchPointRotation(t *testing.T) {
	b := &BoardDef{
		LCD:   &LCDDevice{Width: 240, Height: 320, Rotation: 90},
		Touch: &TouchDevice{Width: 240, Height: 320},
	}
	cases := []struct {
		fx, fy float32
		x, y   int
	}{
		{0, 0, 239, 0},
		{1, 1, 0, 319},
		{0.5, 0.5, 119, 160},
	}
	for _, c := range cases {
		x, y := touchPoint(b, c.fx, c.fy, 320, 240)
		if x != c.x || y != c.y {
			t.Errorf("touchPoint(%v,%v) = %d,%d, want %d,%d", c.fx, c.fy, x, y, c.x, c.y)
		}
	}
}

// TestBoardsIncludeTouchLCD2 guards the embedded board list and the GEEK card
// bus (the LCD is SPI1, the card is SPI0).
func TestBoardsIncludeTouchLCD2(t *testing.T) {
	boards, err := LoadBoards()
	if err != nil {
		t.Fatal(err)
	}
	var touch, geek *BoardDef
	for i := range boards {
		switch boards[i].ID {
		case "touch-lcd2":
			touch = &boards[i]
		case "geek":
			geek = &boards[i]
		}
	}
	if touch == nil {
		t.Fatal("touch-lcd2 board is missing")
	}
	if touch.LCD == nil || touch.LCD.Rotation != 90 || touch.LCD.BacklightPin() != 15 {
		t.Fatalf("touch-lcd2 LCD = %+v", touch.LCD)
	}
	// The YAML is the logical post-rotation frame. The native panel is
	// 240x320 portrait; rotation 90 must display the runner's 320x240.
	if touch.LCD.Width != 320 || touch.LCD.Height != 240 {
		t.Fatalf("touch-lcd2 logical LCD = %dx%d, want 320x240", touch.LCD.Width, touch.LCD.Height)
	}
	if touch.Touch == nil || touch.Touch.Addr != 0x15 || touch.Touch.RSTPin() != 20 {
		t.Fatalf("touch-lcd2 touch = %+v", touch.Touch)
	}
	// The native touch frame is the portrait panel; the logical LCD is the
	// same panel rotated 90, so the axes must be swapped.
	if touch.Touch.Width != touch.LCD.Height || touch.Touch.Height != touch.LCD.Width {
		t.Fatalf("touch-lcd2 touch %dx%d vs logical LCD %dx%d",
			touch.Touch.Width, touch.Touch.Height, touch.LCD.Width, touch.LCD.Height)
	}
	if touch.IMU == nil || touch.IMU.Addr != 0x6b {
		t.Fatalf("touch-lcd2 imu = %+v", touch.IMU)
	}
	if touch.Battery == nil || touch.Battery.Divider != 3 {
		t.Fatalf("touch-lcd2 battery = %+v", touch.Battery)
	}
	if touch.SD == nil || touch.SD.SPI != 1 || touch.SD.CS != 25 {
		t.Fatalf("touch-lcd2 sd = %+v", touch.SD)
	}
	if geek == nil || geek.SD == nil || geek.SD.SPI != 0 || geek.SD.CS != 23 {
		t.Fatalf("geek sd = %+v", geek)
	}
}

// writeBoards writes a temporary board file and points LoadBoards at it.
func writeBoards(t *testing.T, yaml string) {
	t.Helper()
	path := t.TempDir() + "/boards.yaml"
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RP2350SIM_BOARDS", path)
}

// TestBoardsAllowSharedSPI checks that an LCD and an Ethernet controller may
// share a controller when they have different chip selects.
func TestBoardsAllowSharedSPI(t *testing.T) {
	writeBoards(t, `boards:
  - id: shared
    lcd: { spi: 0, cs: 17, dc: 16, rst: 21, width: 240, height: 320 }
    ethernet: { kind: w5500, spi: 0, cs: 20 }
`)
	if _, err := LoadBoards(); err != nil {
		t.Fatalf("shared bus rejected: %v", err)
	}
}

// TestBoardsAllowSharedLCDTouchReset checks that the panel and touch resets may
// share one GPIO, as on the Touch-LCD-2.
func TestBoardsAllowSharedLCDTouchReset(t *testing.T) {
	writeBoards(t, `boards:
  - id: panel
    lcd: { spi: 0, cs: 17, dc: 16, rst: 20, width: 240, height: 320 }
    touch: { bus: 0, addr: 0x15, int: 29, rst: 20, width: 240, height: 320 }
`)
	if _, err := LoadBoards(); err != nil {
		t.Fatalf("shared LCD/touch reset rejected: %v", err)
	}
}

// TestBoardsRejectCrossDevicePinReuse checks that two devices may not silently
// claim the same GPIO: the old owner map kept only the last writer.
func TestBoardsRejectCrossDevicePinReuse(t *testing.T) {
	writeBoards(t, `boards:
  - id: clash
    lcd: { spi: 0, cs: 17, dc: 16, rst: 20, width: 240, height: 320 }
    ethernet: { kind: w5500, spi: 0, cs: 20 }
`)
	if _, err := LoadBoards(); err == nil {
		t.Fatal("LCD reset and Ethernet chip select shared GP20")
	}
}

// TestBoardsRejectChipSelectOnTwoControllers checks that a GPIO used as a chip
// select cannot select a device on both SPI0 and SPI1.
func TestBoardsRejectChipSelectOnTwoControllers(t *testing.T) {
	writeBoards(t, `boards:
  - id: clash
    lcd: { spi: 0, cs: 17, dc: 16, rst: 20, width: 240, height: 320 }
    spi_tcp:
      - { bus: 1, cs: 17 }
`)
	if _, err := LoadBoards(); err == nil {
		t.Fatal("GP17 accepted as a chip select on both SPI controllers")
	}
}

// TestBoardsRejectSameChipSelect checks the real conflict: one CS on one bus.
func TestBoardsRejectSameChipSelect(t *testing.T) {
	writeBoards(t, `boards:
  - id: clash
    lcd: { spi: 0, cs: 17, dc: 16, rst: 20, width: 240, height: 320 }
    ethernet: { kind: w5500, spi: 0, cs: 17 }
`)
	if _, err := LoadBoards(); err == nil {
		t.Fatal("same CS on one bus was accepted")
	}
}

// TestLCDAspectUsesLogicalSize checks the pre-frame placeholder uses the
// YAML's post-rotation size, matching the framebuffer once firmware runs.
func TestLCDAspectUsesLogicalSize(t *testing.T) {
	old := selectedBoard
	defer func() { selectedBoard = old }()
	selectedBoard = &BoardDef{LCD: &LCDDevice{Width: 320, Height: 240, Rotation: 90}}
	if w, h := lcdAspect(MachineState{}); w != 320 || h != 240 {
		t.Fatalf("lcdAspect = %dx%d, want 320x240", w, h)
	}
}

// TestBoardsRejectSharedEthernetUART checks that CH9120 and Wi-Fi cannot
// claim the same hardware UART.
func TestBoardsRejectSharedEthernetUART(t *testing.T) {
	writeBoards(t, `boards:
  - id: uart-clash
    ethernet: { kind: ch9120, uart: 1 }
    wifi: { uart: 1 }
`)
	if _, err := LoadBoards(); err == nil {
		t.Fatal("CH9120 and Wi-Fi accepted the same UART")
	}
}

func TestBoardsIncludeBus(t *testing.T) {
	boards, err := LoadBoards()
	if err != nil {
		t.Fatal(err)
	}
	var bus *BoardDef
	for i := range boards {
		if boards[i].ID == "pico2-bus" {
			bus = &boards[i]
		}
	}
	if bus == nil {
		t.Fatal("pico2-bus board is missing")
	}
	if len(bus.I2CTCP) != 1 || bus.I2CTCP[0].Bus != 0 ||
		len(bus.I2CTCP[0].Addrs) != 1 || bus.I2CTCP[0].Addrs[0] != 0x50 {
		t.Fatalf("pico2-bus i2c_tcp = %+v", bus.I2CTCP)
	}
	if len(bus.SPITCP) != 1 || bus.SPITCP[0].Bus != 0 || bus.SPITCP[0].CS != 17 {
		t.Fatalf("pico2-bus spi_tcp = %+v", bus.SPITCP)
	}
}

func TestBoardsRejectBusConflicts(t *testing.T) {
	writeBoards(t, `
boards:
  - id: dup
    touch: { bus: 0, addr: 0x50, int: 1, width: 240, height: 320 }
    i2c_tcp:
      - { bus: 0, addrs: [0x50] }
`)
	if _, err := LoadBoards(); err == nil {
		t.Fatal("duplicate I2C address was accepted")
	}
	writeBoards(t, `
boards:
  - id: dup
    lcd: { spi: 0, cs: 17, dc: 16, rst: 20, width: 240, height: 320 }
    spi_tcp:
      - { bus: 0, cs: 17 }
`)
	if _, err := LoadBoards(); err == nil {
		t.Fatal("duplicate SPI CS was accepted")
	}
}

// TestBoardsValidateInputs checks the interactive-control schema: unique ids,
// valid package pins, package ADC pins (26-29 on qfn60, 40-47 on qfn80),
// distinct encoder lines, no shared GPIO and a single BOOTSEL.
func TestBoardsValidateInputs(t *testing.T) {
	bad := []string{
		`inputs: [{ kind: adc, id: p, pin: 20 }]`,
		`inputs: [{ kind: button, id: b, pin: 40 }]`,
		`inputs: [{ kind: button, id: b, pin: 15 }, { kind: switch, id: s, pin: 15 }]`,
		`inputs: [{ kind: encoder, id: e, pin_a: 12, pin_b: 12 }]`,
		`inputs: [{ kind: button, id: b, pin: 15 }, { kind: button, id: b, pin: 16 }]`,
		`inputs: [{ kind: nope, id: x, pin: 15 }]`,
		`inputs: [{ kind: bootsel, id: a }, { kind: bootsel, id: b }]`,
	}
	for _, snippet := range bad {
		writeBoards(t, "boards:\n  - id: t\n    "+snippet+"\n")
		if _, err := LoadBoards(); err == nil {
			t.Fatalf("invalid inputs accepted: %s", snippet)
		}
	}

	writeBoards(t, `boards:
  - id: ok
    package: qfn80
    inputs:
      - { kind: Button, id: b, pin: 40 }
      - { kind: slide, id: s, pin: 14, initial: true }
      - { kind: rotary, id: e, pin_a: 12, pin_b: 13 }
      - { kind: pot, id: p, pin: 44 }
      - { kind: boot, id: boot }
`)
	boards, err := LoadBoards()
	if err != nil {
		t.Fatal(err)
	}
	in := boards[0].Inputs
	if in[0].Kind != "button" || in[1].Kind != "switch" || in[2].Kind != "encoder" ||
		in[3].Kind != "adc" || in[4].Kind != "bootsel" {
		t.Fatalf("kinds not normalized: %+v", in)
	}
	if in[3].Min != 0 || in[3].Max != 3.3 || in[3].DefaultVolts() != 1.65 {
		t.Fatalf("adc defaults = %+v", in[3])
	}
	if in[0].Label != "B" {
		t.Fatalf("label default = %q", in[0].Label)
	}
	if !in[1].Initial {
		t.Fatal("switch initial position lost")
	}
}

// TestEmbeddedInputsBoard guards the pico2-inputs demo board and the BOOTSEL
// entry on the default Pico 2 board.
func TestEmbeddedInputsBoard(t *testing.T) {
	boards, err := LoadBoards()
	if err != nil {
		t.Fatal(err)
	}
	var demo, pico *BoardDef
	for i := range boards {
		switch boards[i].ID {
		case "pico2-inputs":
			demo = &boards[i]
		case "pico2":
			pico = &boards[i]
		}
	}
	if demo == nil {
		t.Fatal("pico2-inputs board is missing")
	}
	kinds := map[string]bool{}
	for _, in := range demo.Inputs {
		kinds[in.Kind] = true
	}
	for _, k := range []string{"button", "switch", "encoder", "adc", "bootsel"} {
		if !kinds[k] {
			t.Fatalf("pico2-inputs is missing a %s control: %+v", k, demo.Inputs)
		}
	}
	if pico == nil || len(pico.Inputs) != 1 || pico.Inputs[0].Kind != "bootsel" {
		t.Fatalf("pico2 bootsel input = %+v", pico)
	}
}

// TestBoardsADCAndDevicePinValidation covers the audit fixes: min-only ADC
// ranges default max to 3.3 V, and an input may not claim a device pin.
func TestBoardsADCAndDevicePinValidation(t *testing.T) {
	writeBoards(t, `boards:
  - id: adc
    inputs:
      - { kind: adc, id: p, pin: 26, min: 1.0 }
`)
	boards, err := LoadBoards()
	if err != nil {
		t.Fatal(err)
	}
	if got := boards[0].Inputs[0]; got.Min != 1.0 || got.Max != 3.3 {
		t.Fatalf("min-only ADC range = %v..%v, want 1..3.3", got.Min, got.Max)
	}
	writeBoards(t, `boards:
  - id: clash
    lcd: { spi: 0, cs: 17, dc: 16, rst: 20, width: 240, height: 135 }
    inputs:
      - { kind: button, id: b, pin: 17 }
`)
	if _, err := LoadBoards(); err == nil {
		t.Fatal("input on the LCD chip select was accepted")
	}
}

// TestEmbeddedPresetBoard guards the built-in bus preset board.
func TestEmbeddedPresetBoard(t *testing.T) {
	boards, err := LoadBoards()
	if err != nil {
		t.Fatal(err)
	}
	var b *BoardDef
	for i := range boards {
		if boards[i].ID == "pico2-presets" {
			b = &boards[i]
		}
	}
	if b == nil {
		t.Fatal("pico2-presets board is missing")
	}
	if len(b.I2CPresets) != 3 || len(b.SPIPresets) != 1 {
		t.Fatalf("presets = %+v / %+v", b.I2CPresets, b.SPIPresets)
	}
	if b.I2CPresets[0].Preset != "bme280" || b.I2CPresets[0].Addr != 0x76 {
		t.Fatalf("bme280 = %+v", b.I2CPresets[0])
	}
	if b.SPIPresets[0].Preset != "w25q16" || b.SPIPresets[0].CS != 17 {
		t.Fatalf("w25q16 = %+v", b.SPIPresets[0])
	}
}

func TestBoardsValidateGeometryAndOwnership(t *testing.T) {
	bad := []string{
		`lcd: { spi: 0, cs: 17, dc: 16, rst: 20, height: 135 }`,
		`lcd: { spi: 0, cs: 17, dc: 16, rst: 20, width: 240, height: 135, rotation: 45 }`,
		`lcd: { spi: 0, cs: 17, dc: 16, rst: 20, width: 320, height: 240, rotation: 90 }
		 touch: { bus: 0, addr: 0x15, int: 29, width: 240, height: 320 }`,
		`logic: { uart: { tx: 40, rx: 41, baud: 115200 } }`,
		`scope: [40]`,
		`audio: { kind: i2s, bclk: 0, lrclk: 0, data: 1 }`,
		`lcd: { spi: 0, cs: 17, dc: 16, rst: 20, width: 240, height: 135, backlight: 25 }
		 audio: { kind: pwm, pin: 25 }`,
		`analog: [{ pin: 26 }]
		 audio: { kind: pwm, pin: 26 }`,
		`onewire: [{ pin: 40 }]`,
		`dht: [{ pin: 40 }]`,
		`ultrasonic: [{ trig: 40, echo: 41 }]`,
		`can: { bus: 0, cs: 40 }`,
		`serial_plugins: [{ file: foo.lua, uart: 0, pins: { x: 40 } }]`,
		`onewire: [{ pin: 17 }]
		 lcd: { spi: 0, cs: 18, dc: 16, rst: 20, width: 240, height: 135 }`,
		`serial_plugins: [{ file: foo.lua, uart: 0, pins: { x: 17 } }]
		 lcd: { spi: 0, cs: 18, dc: 16, rst: 20, width: 240, height: 135 }`,
	}
	for _, snippet := range bad {
		writeBoards(t, "boards:\n  - id: t\n    "+snippet+"\n")
		if _, err := LoadBoards(); err == nil {
			t.Fatalf("invalid board accepted: %s", snippet)
		}
	}

	writeBoards(t, "boards:\n  - id: defaulted\n")
	boards, err := LoadBoards()
	if err != nil {
		t.Fatal(err)
	}
	if boards[0].Package != "qfn60" {
		t.Fatalf("default package = %q, want qfn60", boards[0].Package)
	}
	if len(boards[0].Inputs) != 1 || boards[0].Inputs[0].ID != "bootsel" {
		t.Fatalf("default BOOTSEL input = %+v", boards[0].Inputs)
	}
}

func TestBoardsValidatePresets(t *testing.T) {
	good := `boards:
  - id: ok
    i2c_presets:
      - { bus: 0, preset: bme280 }
      - { bus: 1, preset: ssd1306, addr: 0x3d }
    spi_presets:
      - { bus: 0, cs: 17, preset: w25q16 }
`
	writeBoards(t, good)
	boards, err := LoadBoards()
	if err != nil {
		t.Fatal(err)
	}
	if got := boards[0].I2CPresets[0].Addr; got != 0x76 {
		t.Fatalf("default address = %#x, want 0x76", got)
	}
	bad := []string{
		`i2c_presets: [{ bus: 0, preset: nope }]`,
		`i2c_presets: [{ bus: 0, preset: w25q16 }]`,
		`i2c_presets: [{ bus: 2, preset: bme280 }]`,
		`i2c_presets: [{ bus: 0, preset: bme280, addr: 0x50 }]`,
		`spi_presets: [{ bus: 0, cs: 17, preset: bme280 }]`,
		`spi_presets: [{ bus: 0, cs: 99, preset: w25q16 }]`,
		`touch: { bus: 0, addr: 0x76, int: 1, width: 240, height: 320 }
		 i2c_presets: [{ bus: 0, preset: bme280, addr: 0x76 }]`,
		`lcd: { spi: 0, cs: 17, dc: 16, rst: 20, width: 240, height: 320 }
		 spi_presets: [{ bus: 0, cs: 17, preset: w25q16 }]`,
	}
	for _, snippet := range bad {
		writeBoards(t, "boards:\n  - id: t\n    "+snippet+"\n")
		if _, err := LoadBoards(); err == nil {
			t.Fatalf("invalid preset config accepted: %s", snippet)
		}
	}
}

func TestEmbeddedPluginBoard(t *testing.T) {
	boards, err := LoadBoards()
	if err != nil {
		t.Fatal(err)
	}
	var b *BoardDef
	for i := range boards {
		if boards[i].ID == "pico2-plugins" {
			b = &boards[i]
		}
	}
	if b == nil {
		t.Fatal("pico2-plugins board is missing")
	}
	if len(b.I2CPlugins) != 3 || len(b.SPIPlugins) != 2 || len(b.UARTPlugins) != 1 {
		t.Fatalf("plugins = %d/%d/%d", len(b.I2CPlugins), len(b.SPIPlugins), len(b.UARTPlugins))
	}
	if b.I2CPlugins[0].Addr != 0x76 || b.SPIPlugins[0].CS != 17 || b.SPIPlugins[1].CS != 21 {
		t.Fatalf("plugin slots = %+v / %+v", b.I2CPlugins[0], b.SPIPlugins)
	}
	if !strings.HasSuffix(b.SPIPlugins[1].File, ".wasm") {
		t.Fatalf("second SPI plugin = %q, want the compiled WASM flash", b.SPIPlugins[1].File)
	}
}

func TestBoardsValidatePlugins(t *testing.T) {
	bad := []string{
		`i2c_plugins: [{ bus: 0, addr: 0x76 }]`,
		`i2c_plugins: [{ bus: 2, addr: 0x76, file: p.lua }]`,
		`i2c_plugins: [{ bus: 0, addr: 0x76, file: p.lua }, { bus: 0, addr: 0x76, file: q.lua }]`,
		`i2c_presets: [{ bus: 0, preset: bme280, addr: 0x76 }]
		 i2c_plugins: [{ bus: 0, addr: 0x76, file: p.lua }]`,
		`spi_plugins: [{ bus: 0, cs: 17, file: p.wasm }, { bus: 0, cs: 17, file: q.wasm }]`,
		`serial_plugins: [{ uart: 2, file: p.lua }]`,
	}
	for _, snippet := range bad {
		writeBoards(t, "boards:\n  - id: t\n    "+snippet+"\n")
		if _, err := LoadBoards(); err == nil {
			t.Fatalf("invalid plugin accepted: %s", snippet)
		}
	}
	writeBoards(t, `boards:
  - id: ok
    i2c_plugins: [{ bus: 0, addr: 0x76, file: p.lua }]
    spi_plugins: [{ bus: 1, cs: 9, file: p.wasm }]
    serial_plugins: [{ uart: 1, file: p.lua }]
`)
	if _, err := LoadBoards(); err != nil {
		t.Fatal(err)
	}
}

func TestGPSFixPointer(t *testing.T) {
	writeBoards(t, `boards:
  - id: gps
    gps: { uart: 1, lat: 45.5, lon: -73.5 }
  - id: nofix
    gps: { uart: 1, lat: 45.5, lon: -73.5, fix: false }
`)
	boards, err := LoadBoards()
	if err != nil {
		t.Fatal(err)
	}
	if boards[0].GPS.Fix != nil {
		t.Fatal("omitted GPS fix did not stay unset")
	}
	if boards[1].GPS.Fix == nil || *boards[1].GPS.Fix {
		t.Fatal("explicit GPS fix:false was not preserved")
	}
}

// TestBoardsLoadOTPSeed checks the file plus inline rows, including the
// inline override of a file row.
func TestBoardsLoadOTPSeed(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "otp.json"),
		[]byte(`{"rows":[{"row":1024,"data":"0xfa1a"},{"row":1025,"data":"0x0001"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "boards.yaml"), []byte(`boards:
  - id: otp
    otp:
      file: otp.json
      rows:
        - { row: 1025, data: 0x0002 }
        - { row: 1030, raw: 0x123456 }
`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RP2350SIM_BOARDS", filepath.Join(dir, "boards.yaml"))
	boards, err := LoadBoards()
	if err != nil {
		t.Fatal(err)
	}
	b := &boards[0]
	if b.OTP == nil || b.OTP.Source != "otp.json + inline" {
		t.Fatalf("otp config = %+v", b.OTP)
	}
	want := map[int]uint32{
		1024: uint32(rp2350.OTPEncodeRow(0xfa1a)),
		1025: uint32(rp2350.OTPEncodeRow(0x0002)),
		1030: 0x123456,
	}
	if len(b.OTP.Seed) != len(want) {
		t.Fatalf("seed rows = %d, want %d", len(b.OTP.Seed), len(want))
	}
	for _, r := range b.OTP.Seed {
		if r.Raw != want[r.Row] {
			t.Fatalf("row %d = %#x, want %#x", r.Row, r.Raw, want[r.Row])
		}
	}
}

// TestBoardsRejectBadOTP checks the load-time validation.
func TestBoardsRejectBadOTP(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		seed string
	}{
		{name: "missing file", yaml: "boards:\n  - id: otp\n    otp: { file: missing.json }\n"},
		{name: "data too wide", yaml: "boards:\n  - id: otp\n    otp:\n      rows:\n        - { row: 1, data: 0x10000 }\n"},
		{name: "raw too wide", yaml: "boards:\n  - id: otp\n    otp:\n      rows:\n        - { row: 1, raw: 0x1000000 }\n"},
		{name: "row out of range", yaml: "boards:\n  - id: otp\n    otp:\n      rows:\n        - { row: 4096, data: 1 }\n"},
		{name: "empty otp", yaml: "boards:\n  - id: otp\n    otp: {}\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "boards.yaml"), []byte(tt.yaml), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("RP2350SIM_BOARDS", filepath.Join(dir, "boards.yaml"))
			if _, err := LoadBoards(); err == nil {
				t.Fatal("bad otp config accepted")
			}
		})
	}
}

// TestBoardsOTPPersistWins checks that an existing persist file overrides the
// board seed file.
func TestBoardsOTPPersistWins(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "seed.json"),
		[]byte(`{"rows":[{"row":1024,"data":"0x1111"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "persist.json"),
		[]byte(`{"rows":[{"row":1024,"data":"0x2222"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "boards.yaml"), []byte(`boards:
  - id: otp
    otp: { file: seed.json, persist: persist.json }
`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RP2350SIM_BOARDS", filepath.Join(dir, "boards.yaml"))
	boards, err := LoadBoards()
	if err != nil {
		t.Fatal(err)
	}
	o := boards[0].OTP
	if o == nil || o.Source != "persist.json" {
		t.Fatalf("otp source = %+v", o)
	}
	if len(o.Seed) != 1 || o.Seed[0].Raw != uint32(rp2350.OTPEncodeRow(0x2222)) {
		t.Fatalf("seed = %+v", o.Seed)
	}
}

// TestBoardsOTPPersistMayNotExist allows a new session to start from the
// file while creating the persist target later.
func TestBoardsOTPPersistMayNotExist(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "seed.json"),
		[]byte(`{"rows":[{"row":1024,"data":"0x1111"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "boards.yaml"), []byte(`boards:
  - id: otp
    otp: { file: seed.json, persist: new.json }
`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RP2350SIM_BOARDS", filepath.Join(dir, "boards.yaml"))
	boards, err := LoadBoards()
	if err != nil {
		t.Fatal(err)
	}
	if o := boards[0].OTP; o == nil || len(o.Seed) != 1 || o.Source != "seed.json" {
		t.Fatalf("otp = %+v", o)
	}
}

// The CYW43439's four gSPI pins must be reserved like any other device pin.
func TestBoardsRejectCYWPinConflict(t *testing.T) {
	writeBoards(t, `boards:
  - id: clash
    wifi: { kind: cyw43439, reg_on: 23, data: 24, cs: 25, clk: 29, mac: 02:11:22:33:44:55 }
    lcd: { spi: 0, cs: 25, dc: 16, rst: 20, width: 240, height: 320 }
`)
	if _, err := LoadBoards(); err == nil {
		t.Fatal("LCD chip select reused the CYW43439 CS pin")
	}
}

// TestBoardsIncludePlusW guards the Waveshare RP2350B-Plus-W wiring: QFN-80
// package and the radio on GP36-39.
func TestBoardsIncludePlusW(t *testing.T) {
	boards, err := LoadBoards()
	if err != nil {
		t.Fatal(err)
	}
	for i := range boards {
		b := &boards[i]
		if b.ID != "plusw" {
			continue
		}
		if b.Package != "qfn80" {
			t.Fatalf("plusw package = %q", b.Package)
		}
		w := b.Wifi
		if w == nil || w.Kind != "cyw43439" {
			t.Fatalf("plusw wifi = %+v", w)
		}
		if w.RegOn != 36 || w.Data != 37 || w.CS != 38 || w.CLK != 39 {
			t.Fatalf("plusw pins = %d/%d/%d/%d", w.RegOn, w.Data, w.CS, w.CLK)
		}
		return
	}
	t.Fatal("plusw board is missing")
}

// TestBoardsIncludeDeviceLab guards the device-lab wiring: five I2C presets
// (MCP23017, PCA9685, SHT4x, AT24C on bus 0 and DS3231 on bus 1) and the
// MCP3008/W25Q16 pair on SPI0.
func TestBoardsIncludeDeviceLab(t *testing.T) {
	boards, err := LoadBoards()
	if err != nil {
		t.Fatal(err)
	}
	for i := range boards {
		b := &boards[i]
		if b.ID != "pico2-devicelab" {
			continue
		}
		if len(b.I2CPresets) != 5 || len(b.SPIPresets) != 2 {
			t.Fatalf("devicelab presets = %d I2C, %d SPI", len(b.I2CPresets), len(b.SPIPresets))
		}
		want := map[string]struct {
			bus  int
			addr int
		}{
			"mcp23017": {0, 0x20}, "pca9685": {0, 0x40}, "sht4x": {0, 0x44},
			"at24cx": {0, 0x50}, "ds3231": {1, 0x68},
		}
		for _, p := range b.I2CPresets {
			w, ok := want[p.Preset]
			if !ok || p.Bus != w.bus || p.Addr != w.addr {
				t.Fatalf("unexpected I2C preset %+v", p)
			}
			if p.Preset == "mcp23017" && (p.Int == nil || *p.Int != 21 || p.ToggleMS != 500) {
				t.Fatalf("mcp23017 wiring = %+v", p)
			}
			if p.Preset == "at24cx" && p.File == "" {
				t.Fatal("at24cx has no persistence file")
			}
		}
		if b.SPIPresets[0].Preset != "w25q16" || b.SPIPresets[1].Preset != "mcp3008" {
			t.Fatalf("SPI presets = %+v", b.SPIPresets)
		}
		return
	}
	t.Fatal("pico2-devicelab board is missing")
}
