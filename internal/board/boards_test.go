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
