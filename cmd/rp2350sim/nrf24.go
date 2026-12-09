package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/akhenakh/rp2350sim/internal/devices"
	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

// parseNRF24 parses the -nrf24 CS:CE[:IRQ] triplet.
func parseNRF24(raw string) (cs, ce, irq int, err error) {
	parts := strings.Split(strings.TrimSpace(raw), ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, 0, 0, fmt.Errorf("nrf24: invalid spec %q (want CS:CE[:IRQ])", raw)
	}
	pin := func(s, what string) (int, error) {
		v, e := strconv.Atoi(strings.TrimSpace(s))
		if e != nil || v < 0 || v > 47 {
			return 0, fmt.Errorf("nrf24: invalid %s %q", what, s)
		}
		return v, nil
	}
	if cs, err = pin(parts[0], "CS"); err != nil {
		return 0, 0, 0, err
	}
	if ce, err = pin(parts[1], "CE"); err != nil {
		return 0, 0, 0, err
	}
	irq = -1
	if len(parts) > 2 && strings.TrimSpace(parts[2]) != "" {
		if irq, err = pin(parts[2], "IRQ"); err != nil {
			return 0, 0, 0, err
		}
	}
	if cs == ce || (irq >= 0 && (irq == cs || irq == ce)) {
		return 0, 0, 0, fmt.Errorf("nrf24: CS, CE and IRQ must be distinct pins")
	}
	return cs, ce, irq, nil
}

// attachNRF24 builds a transceiver with an auto-ACKing scripted peer.
func attachNRF24(c *rp2350.Chip, raw string) (*devices.NRF24, int, error) {
	cs, ce, irq, err := parseNRF24(raw)
	if err != nil {
		return nil, 0, err
	}
	n := devices.NewNRF24(c, devices.NRF24Config{
		CS: cs, CE: ce, IRQ: irq, Channel: -1, ACK: true,
	})
	return n, cs, nil
}
