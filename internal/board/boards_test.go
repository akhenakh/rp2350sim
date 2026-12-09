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
