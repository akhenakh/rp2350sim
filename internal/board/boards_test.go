package board

import "testing"

func TestBLEHostWakeDefaultAndConflict(t *testing.T) {
	boards, err := parseBoards([]byte(`boards:
  - id: defaults
    ble:
      host_wake: 0
`), "")
	if err != nil {
		t.Fatal(err)
	}
	if boards[0].BLE.HostWake != 24 {
		t.Fatalf("host_wake = %d, want the Pico W default 24", boards[0].BLE.HostWake)
	}

	_, err = parseBoards([]byte(`boards:
  - id: both
    wifi:
      kind: cyw43439
      reg_on: 23
      data: 24
      cs: 25
      clk: 29
    ble: {}
`), "")
	if err == nil {
		t.Fatal("cyw43439 + ble was accepted")
	}

	_, err = parseBoards([]byte(`boards:
  - id: clash
    ble:
      host_wake: 5
    ws2812:
      pin: 5
`), "")
	if err == nil {
		t.Fatal("BLE host_wake pin conflict was accepted")
	}
}

func TestNRF24BoardDefaultsAndValidation(t *testing.T) {
	boards, err := parseBoards([]byte(`boards:
  - id: radio
    nrf24:
      bus: 0
      cs: 17
      ce: 20
      irq: 21
      address: e7:e7:e7:e7:e7
`), "")
	if err != nil {
		t.Fatal(err)
	}
	d := boards[0].NRF24
	if d == nil {
		t.Fatal("nrf24 not parsed")
	}
	if d.ChannelValue() != 76 || !d.AckEnabled() || d.IRQPin() != 21 {
		t.Fatalf("defaults = %+v", d)
	}
	if len(d.Addr) != 5 || d.Addr[0] != 0xE7 {
		t.Fatalf("address = % X", d.Addr)
	}

	boards, err = parseBoards([]byte(`boards:
  - id: radio
    nrf24: { bus: 0, cs: 17, ce: 20, ack: false }
`), "")
	if err != nil || boards[0].NRF24.AckEnabled() {
		t.Fatalf("ack false: %v %+v", err, boards[0].NRF24)
	}

	for _, src := range []string{
		"boards:\n  - id: bad\n    nrf24: { bus: 0, cs: 17, ce: 17 }\n",
		"boards:\n  - id: bad\n    nrf24: { bus: 0, cs: 17, ce: 20, address: \"zz\" }\n",
		"boards:\n  - id: bad\n    nrf24: { bus: 2, cs: 17, ce: 20 }\n",
		"boards:\n  - id: bad\n    nrf24: { bus: 0, cs: 17, ce: 20 }\n    ws2812: { pin: 20 }\n",
	} {
		if _, err := parseBoards([]byte(src), ""); err == nil {
			t.Fatalf("accepted %q", src)
		}
	}
}

func TestLCD4BoardKinds(t *testing.T) {
	boards, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	lcd4, err := Find(boards, "lcd4")
	if err != nil {
		t.Fatal(err)
	}
	if lcd4.LCD == nil || lcd4.LCD.Kind != "st7701rgb" || lcd4.LCD.Data0 != 24 || lcd4.Package != "qfn80" {
		t.Fatalf("lcd4 lcd = %+v package %q", lcd4.LCD, lcd4.Package)
	}
	if lcd4.Touch != nil {
		t.Fatal("lcd4 (non-touch) has a touch controller")
	}
	tl4, err := Find(boards, "touch-lcd4")
	if err != nil {
		t.Fatal(err)
	}
	if tl4.Touch == nil || tl4.Touch.Kind != "gt911" || tl4.Touch.Addr != 0x5D {
		t.Fatalf("touch-lcd4 touch = %+v", tl4.Touch)
	}
	if len(tl4.Scenarios) != 1 {
		t.Fatalf("touch-lcd4 scenarios = %d, want the tap-centre demo", len(tl4.Scenarios))
	}
	if len(tl4.I2CPresets) != 1 || tl4.I2CPresets[0].Preset != "pcf85063" {
		t.Fatalf("touch-lcd4 presets = %+v", tl4.I2CPresets)
	}

	// The st7789 kind is the default when kind is omitted.
	plain, err := parseBoards([]byte(`boards:
  - id: plain
    lcd: { spi: 1, cs: 9, dc: 8, rst: 12, width: 240, height: 135 }
`), "")
	if err != nil {
		t.Fatal(err)
	}
	if plain[0].LCD.Kind != "st7789" || plain[0].Touch != nil {
		t.Fatalf("default kinds = %q", plain[0].LCD.Kind)
	}

	for _, src := range []string{
		"boards:\n  - id: bad\n    lcd: { kind: oled, cs: 1, rst: 2, width: 10, height: 10 }\n",
		"boards:\n  - id: bad\n    lcd: { kind: st7701rgb, cs: 18, rst: 19, width: 480, height: 480 }\n",
		"boards:\n  - id: bad\n    lcd: { kind: st7701rgb, cs: 18, sck: 2, sda: 3, rst: 19, de: 20, vsync: 21, hsync: 22, pclk: 23, data0: 40, width: 480, height: 480 }\n",
		"boards:\n  - id: bad\n    touch: { kind: ft6336, bus: 1, addr: 0x38, int: 17, width: 480, height: 480 }\n",
	} {
		if _, err := parseBoards([]byte(src), ""); err == nil {
			t.Fatalf("accepted %q", src)
		}
	}
}

func TestADCBoardPinsPackageAware(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		ok   bool
	}{
		{"qfn80 battery GP40", "boards:\n  - id: b\n    package: qfn80\n    battery: {pin: 40}\n", true},
		{"qfn80 battery GP47", "boards:\n  - id: b\n    package: qfn80\n    battery: {pin: 47}\n", true},
		{"qfn80 battery GP26 rejected", "boards:\n  - id: b\n    package: qfn80\n    battery: {pin: 26}\n", false},
		{"qfn60 battery GP26", "boards:\n  - id: b\n    battery: {pin: 26}\n", true},
		{"qfn60 battery GP40 rejected", "boards:\n  - id: b\n    battery: {pin: 40}\n", false},
		{"qfn80 adc input GP44", "boards:\n  - id: b\n    package: qfn80\n    inputs:\n      - {id: aux, kind: adc, pin: 44}\n", true},
		{"qfn80 adc input GP29 rejected", "boards:\n  - id: b\n    package: qfn80\n    inputs:\n      - {id: aux, kind: adc, pin: 29}\n", false},
		{"qfn60 adc input GP28", "boards:\n  - id: b\n    inputs:\n      - {id: aux, kind: adc, pin: 28}\n", true},
	}
	for _, tc := range cases {
		_, err := parseBoards([]byte(tc.yaml), "")
		if tc.ok && err != nil {
			t.Errorf("%s: rejected: %v", tc.name, err)
		}
		if !tc.ok && err == nil {
			t.Errorf("%s: accepted, want rejection", tc.name)
		}
	}
}

func TestNRF24ScenarioCompiles(t *testing.T) {
	boards, err := parseBoards([]byte(`boards:
  - id: radio
    nrf24: { bus: 0, cs: 17, ce: 20 }
    scenarios:
      - name: exchange
        steps:
          - nrf24: { op: rx, pipe: 0, data: "01 02" }
          - wait_nrf24: { tx: 1, timeout: 2s }
          - assert_nrf24: { tx: 1 }
`), "")
	if err != nil {
		t.Fatal(err)
	}
	if got := boards[0].Scenarios[0].Steps[0]; got.Kind.String() != "nrf24" || got.Pipe != 0 {
		t.Fatalf("step = %+v", got)
	}
}

func TestFaultsBoardYAML(t *testing.T) {
	boards, err := parseBoards([]byte(`boards:
  - id: fault-lab
    faults:
      - { pc: main.worker, kind: reg-bitflip, reg: r3, bit: 7, when: after, nth: 2 }
      - { core: 1, pc: 0x10000200, kind: skip }
    scenarios:
      - name: inject
        steps:
          - fault: { pc: main.verify, kind: opcode-bitflip, bit: 4, nth: 5 }
          - log: armed
`), "")
	if err != nil {
		t.Fatal(err)
	}
	b := boards[0]
	if len(b.Faults) != 2 {
		t.Fatalf("faults = %+v", b.Faults)
	}
	if f := b.Faults[0]; f.PC != "main.worker" || f.Kind != "reg-bitflip" || f.Reg != "r3" ||
		f.Bit == nil || *f.Bit != 7 || f.When != "after" || f.Nth != 2 {
		t.Fatalf("fault0 = %+v", f)
	}
	if f := b.Faults[1]; f.Core != 1 || f.PC != "0x10000200" || f.Kind != "skip" || f.Nth != 1 {
		t.Fatalf("fault1 = %+v", f)
	}
	if len(b.Scenarios) != 1 || len(b.Scenarios[0].Steps) != 2 {
		t.Fatalf("scenario = %+v", b.Scenarios)
	}
	step := b.Scenarios[0].Steps[0]
	if step.Kind.String() != "fault" || step.Fault.PC != "main.verify" ||
		step.Fault.Kind != "opcode-bitflip" || step.Fault.Bit == nil || *step.Fault.Bit != 4 || step.Fault.Nth != 5 {
		t.Fatalf("fault step = %+v", step)
	}

	for _, src := range []string{
		"boards:\n  - id: bad\n    faults: [{ pc: main, kind: reg-zero }]\n",
		"boards:\n  - id: bad\n    faults: [{ pc: main, kind: skip }, { pc: main, kind: skip }]\n",
		"boards:\n  - id: bad\n    faults: [{ pc: main, kind: skip, bogus: 1 }]\n",
		"boards:\n  - id: bad\n    scenarios:\n      - name: bad\n        steps:\n          - fault: { pc: main, kind: skip, bit: 2 }\n",
	} {
		if _, err := parseBoards([]byte(src), ""); err == nil {
			t.Fatalf("accepted invalid fault board:\n%s", src)
		}
	}
}

func TestTrapsBoardYAML(t *testing.T) {
	boards, err := parseBoards([]byte(`boards:
  - id: trap-lab
    traps:
      - { pc: main.nop_end, label: sled_guard }
      - { pc: 0x10000200, core: 1, label: core1_guard }
    scenarios:
      - name: arm-later
        steps:
          - trap: { pc: main.verify_end, core: 0, label: late_guard }
          - log: armed
`), "")
	if err != nil {
		t.Fatal(err)
	}
	b := boards[0]
	if len(b.Traps) != 2 {
		t.Fatalf("traps = %+v", b.Traps)
	}
	if tr := b.Traps[0]; tr.PC != "main.nop_end" || tr.Core != nil || tr.Label != "sled_guard" {
		t.Fatalf("trap0 = %+v", tr)
	}
	if tr := b.Traps[1]; tr.PC != "0x10000200" || tr.Core == nil || *tr.Core != 1 || tr.Label != "core1_guard" {
		t.Fatalf("trap1 = %+v", tr)
	}
	if len(b.Scenarios) != 1 || len(b.Scenarios[0].Steps) != 2 {
		t.Fatalf("scenario = %+v", b.Scenarios)
	}
	step := b.Scenarios[0].Steps[0]
	if step.Kind.String() != "trap" || step.Trap.PC != "main.verify_end" ||
		step.Trap.Core == nil || *step.Trap.Core != 0 || step.Trap.Label != "late_guard" {
		t.Fatalf("trap step = %+v", step)
	}
	for _, src := range []string{
		"boards:\n  - id: bad\n    traps: [{ pc: 0x10000001 }]\n",
		"boards:\n  - id: bad\n    traps: [{ pc: main, core: 2 }]\n",
		"boards:\n  - id: bad\n    traps: [{ pc: main }, { pc: main, core: 0 }]\n",
		"boards:\n  - id: bad\n    traps: [{ label: guard }]\n",
		"boards:\n  - id: bad\n    scenarios:\n      - name: bad\n        steps:\n          - trap: { pc: main, bogus: 1 }\n",
	} {
		if _, err := parseBoards([]byte(src), ""); err == nil {
			t.Fatalf("accepted invalid trap board:\n%s", src)
		}
	}
}

func TestTrapScalarShorthandSchema(t *testing.T) {
	src := []byte(`boards:
  - id: scalar-traps
    traps:
      - nop_end
      - 0x10000200
`)
	if res := Check(src, ""); len(res.Issues) != 0 {
		t.Fatalf("scalar trap shorthand failed schema/load: %+v", res.Issues)
	}
}

func TestPCM5102ABoardAudio(t *testing.T) {
	boards, err := parseBoards([]byte(`boards:
  - id: pcm
    audio:
      kind: i2s
      bclk: 3
      lrclk: 4
      data: 2
      format: left
      bits: 0
      rate: 0
`), "")
	if err != nil {
		t.Fatal(err)
	}
	a := boards[0].Audio
	if a == nil || a.Format != "left" || a.Bits != 0 || a.Rate != 0 || a.BCLK != 3 || a.LRCLK != 4 || a.Data != 2 {
		t.Fatalf("audio = %+v", a)
	}
	for _, yaml := range []string{
		`boards:
  - id: badformat
    audio: {kind: i2s, bclk: 3, lrclk: 4, data: 2, format: right}
`,
		`boards:
  - id: badbits
    audio: {kind: i2s, bclk: 3, lrclk: 4, data: 2, bits: 40}
`,
		`boards:
  - id: badrate
    audio: {kind: i2s, bclk: 3, lrclk: 4, data: 2, rate: -1}
`,
	} {
		if _, err := parseBoards([]byte(yaml), ""); err == nil {
			t.Fatalf("invalid audio board was accepted:\n%s", yaml)
		}
	}
}

func TestFlashSizeBoard(t *testing.T) {
	boards, err := parseBoards([]byte(`boards:
  - id: small
    flash_size_mb: 4
  - id: default
`), "")
	if err != nil {
		t.Fatal(err)
	}
	if got := boards[0].FlashSizeBytes(); got != 4<<20 {
		t.Fatalf("small board flash = %d, want 4 MiB", got)
	}
	if got := boards[1].FlashSizeBytes(); got != 16<<20 {
		t.Fatalf("default board flash = %d, want 16 MiB", got)
	}
	for _, yaml := range []string{
		`boards:
  - id: bad
    flash_size_mb: 3
`,
		`boards:
  - id: bad32
    flash_size_mb: 32
    psram: {size_mb: 8}
`,
	} {
		if _, err := parseBoards([]byte(yaml), ""); err == nil {
			t.Fatalf("invalid flash board was accepted:\n%s", yaml)
		}
	}
}
