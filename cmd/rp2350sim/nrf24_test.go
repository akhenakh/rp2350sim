package main

import "testing"

func TestParseNRF24(t *testing.T) {
	cs, ce, irq, err := parseNRF24("17:20:21")
	if err != nil || cs != 17 || ce != 20 || irq != 21 {
		t.Fatalf("parse = %d %d %d %v", cs, ce, irq, err)
	}
	if _, _, irq, err = parseNRF24("17:20"); err != nil || irq != -1 {
		t.Fatalf("optional IRQ = %d %v", irq, err)
	}
	for _, spec := range []string{"", "17", "17:17", "48:20", "17:20:17", "20:17:17"} {
		if _, _, _, err := parseNRF24(spec); err == nil {
			t.Fatalf("accepted %q", spec)
		}
	}
}
