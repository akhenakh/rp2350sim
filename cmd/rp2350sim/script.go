package main

import (
	"fmt"
	"os"

	"github.com/akhenakh/rp2350sim/internal/automation"
	"github.com/akhenakh/rp2350sim/internal/board"
	"github.com/akhenakh/rp2350sim/internal/debug"
	"github.com/akhenakh/rp2350sim/internal/devices"
	"github.com/akhenakh/rp2350sim/internal/faultinj"
	"github.com/akhenakh/rp2350sim/internal/rp2350"
	"github.com/akhenakh/rp2350sim/internal/trap"
)

// boardControls is the CLI's live state for the interactive board inputs, so
// scripted steps can drive buttons, switches, the encoder and the ADC. The UI
// keeps the same state in Emu.
type boardControls struct {
	chip    *rp2350.Chip
	board   *board.BoardDef
	on      map[string]bool
	volts   map[string]float64
	phase   map[string]uint8
	bootsel bool
}

func newBoardControls(c *rp2350.Chip, b *board.BoardDef, bootsel bool) *boardControls {
	bc := &boardControls{
		chip: c, board: b, bootsel: bootsel,
		on: map[string]bool{}, volts: map[string]float64{}, phase: map[string]uint8{},
	}
	if b != nil {
		for i := range b.Inputs {
			in := &b.Inputs[i]
			switch in.Kind {
			case "button", "switch", "bootsel":
				bc.on[in.ID] = in.Initial
			case "adc":
				bc.volts[in.ID] = in.DefaultVolts()
			}
		}
	}
	c.AddResetHook(bc.apply)
	bc.apply()
	return bc
}

func (bc *boardControls) def(id string) *board.InputDef {
	if bc.board == nil {
		return nil
	}
	for i := range bc.board.Inputs {
		if bc.board.Inputs[i].ID == id {
			return &bc.board.Inputs[i]
		}
	}
	return nil
}

func (bc *boardControls) apply() {
	if bc.chip == nil || bc.board == nil {
		return
	}
	c := bc.chip
	for i := range bc.board.Inputs {
		in := &bc.board.Inputs[i]
		low := in.IsActiveLow()
		switch in.Kind {
		case "button", "switch":
			level := bc.on[in.ID]
			if low {
				level = !level
			}
			c.Pins.SetExternal(in.Pin, level)
		case "encoder":
			a, b := boardQuadrature(bc.phase[in.ID])
			if low {
				a, b = !a, !b
			}
			c.Pins.SetExternal(in.PinA, a)
			c.Pins.SetExternal(in.PinB, b)
		case "adc":
			c.Pins.SetAnalog(in.Pin, float32(bc.volts[in.ID]))
		}
	}
	c.SetBootsel(bc.bootsel)
}

func (bc *boardControls) SetInput(id string, on bool) bool {
	in := bc.def(id)
	if in == nil {
		return false
	}
	switch in.Kind {
	case "button", "switch":
		bc.on[id] = on
	case "bootsel":
		bc.bootsel = on
	default:
		return false
	}
	bc.apply()
	return true
}

func (bc *boardControls) SetADC(id string, volts float64) bool {
	in := bc.def(id)
	if in == nil || in.Kind != "adc" {
		return false
	}
	bc.volts[id] = min(max(volts, in.Min), in.Max)
	bc.apply()
	return true
}

func (bc *boardControls) StepEncoder(id string, delta int) bool {
	in := bc.def(id)
	if in == nil || in.Kind != "encoder" {
		return false
	}
	bc.phase[id] = uint8((int(bc.phase[id]) + delta) & 3)
	bc.apply()
	return true
}

// cliScriptHost adapts the headless machine to the automation runner. All
// methods run on the emulator thread (the runner ticks inside Chip.Run while
// debugMu is already held), so sending console bytes must not take that lock
// again.
type cliScriptHost struct {
	chip      *rp2350.Chip
	debugInfo *debug.Info
	lcd       devices.Display
	touch     devices.TouchController
	nrf       *devices.NRF24
	controls  *boardControls
	console   func([]byte)
	logf      func(string)
}

func (h *cliScriptHost) Cycles() uint64 { return h.chip.Cycles }

func (h *cliScriptHost) Touch(x, y int, pressed bool) {
	if h.touch != nil {
		h.touch.SetTouch(x, y, pressed)
	}
}

func (h *cliScriptHost) Gesture(g byte) {
	if h.touch != nil {
		h.touch.SetGesture(g)
	}
}

func (h *cliScriptHost) Input(id string, on bool) bool {
	if h.controls == nil {
		return false
	}
	return h.controls.SetInput(id, on)
}

func (h *cliScriptHost) ADC(id string, volts float64) bool {
	if h.controls == nil {
		return false
	}
	return h.controls.SetADC(id, volts)
}

func (h *cliScriptHost) Encoder(id string, delta int) bool {
	if h.controls == nil {
		return false
	}
	return h.controls.StepEncoder(id, delta)
}

func (h *cliScriptHost) SendConsole(text string) { h.console([]byte(text)) }

func (h *cliScriptHost) PinLevel(pin int) (bool, bool) {
	if pin < 0 || pin >= h.chip.GPIOs() {
		return false, false
	}
	return h.chip.Pins.Level(pin), true
}

func (h *cliScriptHost) Pixel(x, y int) (uint8, uint8, uint8, bool) {
	if h.lcd == nil {
		return 0, 0, 0, false
	}
	return h.lcd.PixelAt(x, y)
}

func (h *cliScriptHost) PixelsWritten() (uint64, bool) {
	if h.lcd == nil {
		return 0, false
	}
	return h.lcd.PixelCount(), true
}

func (h *cliScriptHost) Draws() (uint64, bool) {
	if h.lcd == nil {
		return 0, false
	}
	return h.lcd.Draws(), true
}

func (h *cliScriptHost) Screenshot(path string) error {
	if h.lcd == nil {
		return fmt.Errorf("board has no LCD")
	}
	return h.lcd.WritePNG(path)
}

func (h *cliScriptHost) NRF24Inject(pipe int, data []byte) bool {
	if h.nrf == nil {
		return false
	}
	h.nrf.Inject(pipe, data)
	return true
}

func (h *cliScriptHost) NRF24ACK(enabled bool, payload []byte) bool {
	if h.nrf == nil {
		return false
	}
	h.nrf.SetACK(enabled, payload)
	return true
}

func (h *cliScriptHost) NRF24Status() automation.NRF24Status {
	if h.nrf == nil {
		return automation.NRF24Status{}
	}
	c := h.nrf.Counters()
	return automation.NRF24Status{
		Present: true, TX: c.TX, RX: c.RX, Failed: c.Failed,
		LastTX: c.LastTX, LastRX: c.LastRX, ACK: c.ACK, ACKPayload: c.ACKPayload,
	}
}

func (h *cliScriptHost) InjectFault(spec faultinj.Spec) error {
	_, err := faultinj.Inject(h.chip, spec, h.debugInfo)
	return err
}

func (h *cliScriptHost) ArmTrap(spec trap.Spec) error {
	_, err := trap.Add(h.chip, spec, h.debugInfo)
	return err
}

func (h *cliScriptHost) Logf(format string, args ...any) {
	if h.logf != nil {
		h.logf(fmt.Sprintf(format, args...))
	}
}

// printScenarios lists the named scenarios of one board or all boards.
func printScenarios(path, id string) {
	var bs []board.BoardDef
	var err error
	if path != "" {
		bs, err = board.LoadFile(path)
	} else {
		bs, err = board.Load()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		exit(2)
	}
	printed := false
	matched := false
	for i := range bs {
		b := &bs[i]
		if id != "" && b.ID != id {
			continue
		}
		matched = true
		if id != "" && len(b.Scenarios) == 0 {
			fmt.Printf("%s: no scenarios\n", b.ID)
			return
		}
		for _, sc := range b.Scenarios {
			printed = true
			desc := sc.Description
			if desc == "" {
				desc = fmt.Sprintf("%d steps", len(sc.Steps))
			}
			fmt.Printf("%-20s %-16s %s\n", b.ID, sc.Name, desc)
		}
	}
	if id != "" && !matched {
		fmt.Fprintf(os.Stderr, "unknown board %q\n", id)
		exit(2)
	}
	if !printed && id == "" {
		fmt.Println("no scenarios defined")
	}
}

// compileScript combines a named board scenario with -do steps and validates
// the result against the board.
func compileScript(b *board.BoardDef, scenario string, do []string, geom automation.Geometry, inputs map[string]string) ([]automation.Step, string, error) {
	var steps []automation.Step
	name := ""
	if scenario != "" {
		if b == nil {
			return nil, "", fmt.Errorf("-scenario needs -board (scenarios live in boards.yaml)")
		}
		sc, err := automation.FindScenario(b.Scenarios, scenario)
		if err != nil {
			return nil, "", err
		}
		steps = append(steps, sc.Steps...)
		name = sc.Name
	}
	if len(do) > 0 {
		extra, err := automation.ParseDSL(do)
		if err != nil {
			return nil, "", err
		}
		compiled, err := automation.Compile(extra, touchTargets(b), geom, inputs)
		if err != nil {
			return nil, "", err
		}
		steps = append(steps, compiled...)
		if name == "" {
			name = "inline"
		}
	}
	if len(steps) == 0 {
		return nil, "", nil
	}
	if len(do) == 0 && scenario != "" {
		// Already compiled by the board loader.
		return steps, name, nil
	}
	compiled, err := automation.Compile(steps, touchTargets(b), geom, inputs)
	if err != nil {
		return nil, "", err
	}
	return compiled, name, nil
}

func touchTargets(b *board.BoardDef) []automation.Target {
	if b == nil || b.Touch == nil {
		return nil
	}
	return b.Touch.Targets
}

func inputKinds(b *board.BoardDef) map[string]string {
	if b == nil {
		return nil
	}
	out := make(map[string]string, len(b.Inputs))
	for i := range b.Inputs {
		out[b.Inputs[i].ID] = b.Inputs[i].Kind
	}
	return out
}
