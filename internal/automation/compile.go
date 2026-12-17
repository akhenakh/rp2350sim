package automation

import (
	"fmt"
	"time"
)

// Compile validates a step list against a board's touch geometry, named
// targets and interactive inputs, resolves target references to coordinates
// and fills in the default durations. The returned list is safe to run.
//
// inputs maps an input id to its kind (button, switch, encoder, adc, bootsel).
func Compile(steps []Step, targets []Target, geom Geometry, inputs map[string]string) ([]Step, error) {
	byID := make(map[string]Target, len(targets))
	for _, t := range targets {
		if t.ID == "" {
			return nil, fmt.Errorf("touch target has no id")
		}
		if _, dup := byID[t.ID]; dup {
			return nil, fmt.Errorf("duplicate touch target %q", t.ID)
		}
		if t.W <= 0 || t.H <= 0 {
			return nil, fmt.Errorf("touch target %q needs a positive width and height", t.ID)
		}
		byID[t.ID] = t
	}
	out := make([]Step, len(steps))
	copy(out, steps)

	resolve := func(p Point, what string) (Point, error) {
		if p.Target != "" {
			t, ok := byID[p.Target]
			if !ok {
				return Point{}, fmt.Errorf("%s: unknown touch target %q", what, p.Target)
			}
			p.X, p.Y = t.Centre()
			p.Native = false
			return p, nil
		}
		limitW, limitH := geom.DisplayW, geom.DisplayH
		if p.Native {
			limitW, limitH = geom.PanelW, geom.PanelH
		}
		if p.X < 0 || p.Y < 0 || p.X >= limitW || p.Y >= limitH {
			return Point{}, fmt.Errorf("%s: point %d,%d is outside the %dx%d %s frame",
				what, p.X, p.Y, limitW, limitH, map[bool]string{true: "native", false: "display"}[p.Native])
		}
		return p, nil
	}

	needInput := func(s *Step, want string) error {
		if s.Input == "" {
			return fmt.Errorf("%s: missing input id", s.Kind)
		}
		kind, ok := inputs[s.Input]
		if !ok {
			return fmt.Errorf("%s: board has no input %q", s.Kind, s.Input)
		}
		if kind != want {
			return fmt.Errorf("%s: input %q is %s, not %s", s.Kind, s.Input, kind, want)
		}
		return nil
	}
	// The bootsel input may carry a custom id; the bootsel: shorthand is
	// spelled without one, so resolve it to whatever the board declares.
	bootselID := func() (string, bool) {
		for id, kind := range inputs {
			if kind == "bootsel" {
				return id, true
			}
		}
		return "", false
	}

	for i := range out {
		s := &out[i]
		switch s.Kind {
		case KindTap:
			if !geom.Valid() {
				return nil, fmt.Errorf("step %d: tap needs an LCD and touch controller on the board", i+1)
			}
			p, err := resolve(s.Point, fmt.Sprintf("step %d: tap", i+1))
			if err != nil {
				return nil, err
			}
			s.Point = p
			if s.Hold < 0 {
				return nil, fmt.Errorf("step %d: tap hold must not be negative", i+1)
			}
			if s.Hold == 0 && s.Gesture == GestureNone {
				s.Hold = 80 * time.Millisecond
			}
			if s.Gesture == GestureLong && s.Hold < 500*time.Millisecond {
				s.Hold = 500 * time.Millisecond
			}
		case KindDrag:
			if !geom.Valid() {
				return nil, fmt.Errorf("step %d: drag needs an LCD and touch controller on the board", i+1)
			}
			from, err := resolve(s.Point, fmt.Sprintf("step %d: drag from", i+1))
			if err != nil {
				return nil, err
			}
			to, err := resolve(s.To, fmt.Sprintf("step %d: drag to", i+1))
			if err != nil {
				return nil, err
			}
			s.Point, s.To = from, to
			if s.Duration <= 0 {
				s.Duration = 200 * time.Millisecond
			}
			if s.Interval <= 0 {
				s.Interval = 10 * time.Millisecond
			}
		case KindPress, KindRelease, KindButton:
			if s.Input == "bootsel" {
				if _, ok := inputs[s.Input]; !ok {
					if id, ok := bootselID(); ok {
						s.Input = id
					}
				}
			}
			kind, ok := inputs[s.Input]
			if !ok {
				return nil, fmt.Errorf("step %d: %s: board has no input %q", i+1, s.Kind, s.Input)
			}
			if kind != "button" && kind != "bootsel" {
				return nil, fmt.Errorf("step %d: %s: input %q is %s; use switch for a switch", i+1, s.Kind, s.Input, kind)
			}
			if s.Hold < 0 {
				return nil, fmt.Errorf("step %d: %s hold must not be negative", i+1, s.Kind)
			}
			if s.Kind == KindButton && s.Hold == 0 {
				s.Hold = 80 * time.Millisecond
			}
		case KindSwitch:
			if err := needInput(s, "switch"); err != nil {
				return nil, fmt.Errorf("step %d: %w", i+1, err)
			}
		case KindEncoder:
			if err := needInput(s, "encoder"); err != nil {
				return nil, fmt.Errorf("step %d: %w", i+1, err)
			}
			if s.Interval <= 0 {
				s.Interval = 5 * time.Millisecond
			}
		case KindADC:
			if err := needInput(s, "adc"); err != nil {
				return nil, fmt.Errorf("step %d: %w", i+1, err)
			}
		case KindBootsel:
			if s.Input == "" || inputs[s.Input] != "bootsel" {
				id, ok := bootselID()
				if !ok {
					return nil, fmt.Errorf("step %d: bootsel: board has no bootsel input", i+1)
				}
				s.Input = id
			}
		case KindWaitPixel, KindAssertPixel:
			if !geom.HasDisplay() {
				return nil, fmt.Errorf("step %d: %s needs an LCD", i+1, s.Kind)
			}
			if s.Pixel.X < 0 || s.Pixel.Y < 0 || s.Pixel.X >= geom.DisplayW || s.Pixel.Y >= geom.DisplayH {
				return nil, fmt.Errorf("step %d: pixel %d,%d is outside the %dx%d display",
					i+1, s.Pixel.X, s.Pixel.Y, geom.DisplayW, geom.DisplayH)
			}
		case KindWaitFrame, KindWaitPixels:
			if !geom.HasDisplay() {
				return nil, fmt.Errorf("step %d: %s needs an LCD", i+1, s.Kind)
			}
			if s.Count == 0 {
				return nil, fmt.Errorf("step %d: %s needs a positive count", i+1, s.Kind)
			}
		case KindAssertPin:
			if s.Pin < 0 || s.Pin > 47 {
				return nil, fmt.Errorf("step %d: pin GP%d is outside 0..47", i+1, s.Pin)
			}
		case KindWait:
			if s.Wait < 0 {
				return nil, fmt.Errorf("step %d: wait must not be negative", i+1)
			}
		case KindNRF24:
			if s.Op != "rx" && s.Op != "ack" {
				return nil, fmt.Errorf("step %d: nrf24 needs op rx or ack", i+1)
			}
			if s.Op == "rx" {
				if len(s.Data) == 0 || len(s.Data) > 32 {
					return nil, fmt.Errorf("step %d: nrf24 rx data must be 1..32 bytes", i+1)
				}
				if s.Pipe < 0 || s.Pipe > 5 {
					return nil, fmt.Errorf("step %d: nrf24 pipe must be 0..5", i+1)
				}
			}
			if len(s.Data) > 32 {
				return nil, fmt.Errorf("step %d: nrf24 payload must be at most 32 bytes", i+1)
			}
		case KindWaitNRF24:
			if !s.TXSet && !s.RXSet && !s.FailSet {
				return nil, fmt.Errorf("step %d: wait_nrf24 needs a counter", i+1)
			}
			if s.Timeout < 0 {
				return nil, fmt.Errorf("step %d: wait_nrf24 timeout must not be negative", i+1)
			}
		case KindAssertNRF24:
			if !s.TXSet && !s.RXSet && !s.FailSet &&
				len(s.TXPayload) == 0 && len(s.RXPayload) == 0 {
				return nil, fmt.Errorf("step %d: assert_nrf24 needs a counter or payload", i+1)
			}
		case KindScreenshot:
			if !geom.HasDisplay() {
				return nil, fmt.Errorf("step %d: screenshot needs an LCD", i+1)
			}
			if s.Path == "" {
				return nil, fmt.Errorf("step %d: screenshot needs a path", i+1)
			}
		case KindConsole, KindAssertConsole, KindLog, KindWaitConsole:
			if s.Text == "" {
				return nil, fmt.Errorf("step %d: %s needs text", i+1, s.Kind)
			}
		case KindFault:
			if err := s.Fault.Validate(); err != nil {
				return nil, fmt.Errorf("step %d: fault: %w", i+1, err)
			}
		case KindTrap:
			if err := s.Trap.Validate(); err != nil {
				return nil, fmt.Errorf("step %d: trap: %w", i+1, err)
			}
		}
	}
	return out, nil
}
