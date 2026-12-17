package sim

import (
	"fmt"
	"log/slog"

	"github.com/akhenakh/rp2350sim/internal/automation"
	"github.com/akhenakh/rp2350sim/internal/faultinj"
	"github.com/akhenakh/rp2350sim/internal/trap"
)

// uiScriptHost adapts Emu's internals to the automation runner. Every method
// runs on the emulator thread with e.mu held, so it calls the locked helpers
// and never takes the mutex again.
type uiScriptHost struct {
	e *Machine
}

func (h *uiScriptHost) Cycles() uint64 { return h.e.chip.Cycles }

func (h *uiScriptHost) Touch(x, y int, pressed bool) {
	if h.e.touch != nil {
		h.e.touch.SetTouch(x, y, pressed)
	}
}

func (h *uiScriptHost) Gesture(g byte) {
	if h.e.touch != nil {
		h.e.touch.SetGesture(g)
	}
}

func (h *uiScriptHost) Input(id string, on bool) bool {
	return h.e.setInputLocked(id, InputValue{On: on})
}

func (h *uiScriptHost) ADC(id string, volts float64) bool {
	return h.e.setInputLocked(id, InputValue{Volts: float32(volts)})
}

func (h *uiScriptHost) Encoder(id string, delta int) bool {
	in := h.e.inputDefLocked(id)
	if in == nil || in.Kind != "encoder" {
		return false
	}
	h.e.stepEncoderLocked(id, delta)
	return true
}

func (h *uiScriptHost) SendConsole(text string) {
	h.e.sendInputLocked([]byte(text))
}

func (h *uiScriptHost) PinLevel(pin int) (bool, bool) {
	if h.e.chip == nil || pin < 0 || pin >= h.e.chip.GPIOs() {
		return false, false
	}
	return h.e.chip.Pins.Level(pin), true
}

func (h *uiScriptHost) Pixel(x, y int) (uint8, uint8, uint8, bool) {
	if h.e.lcd == nil {
		return 0, 0, 0, false
	}
	return h.e.lcd.PixelAt(x, y)
}

func (h *uiScriptHost) PixelsWritten() (uint64, bool) {
	if h.e.lcd == nil {
		return 0, false
	}
	return h.e.lcd.PixelCount(), true
}

func (h *uiScriptHost) Draws() (uint64, bool) {
	if h.e.lcd == nil {
		return 0, false
	}
	return h.e.lcd.Draws(), true
}

func (h *uiScriptHost) Screenshot(path string) error {
	if h.e.lcd == nil {
		return fmt.Errorf("board has no LCD")
	}
	return h.e.lcd.WritePNG(path)
}

func (h *uiScriptHost) NRF24Inject(pipe int, data []byte) bool {
	if h.e.nrf24 == nil {
		return false
	}
	h.e.nrf24.Inject(pipe, data)
	return true
}

func (h *uiScriptHost) NRF24ACK(enabled bool, payload []byte) bool {
	if h.e.nrf24 == nil {
		return false
	}
	h.e.nrf24.SetACK(enabled, payload)
	return true
}

func (h *uiScriptHost) NRF24Status() automation.NRF24Status {
	if h.e.nrf24 == nil {
		return automation.NRF24Status{}
	}
	c := h.e.nrf24.Counters()
	return automation.NRF24Status{
		Present: true, TX: c.TX, RX: c.RX, Failed: c.Failed,
		LastTX: c.LastTX, LastRX: c.LastRX, ACK: c.ACK, ACKPayload: c.ACKPayload,
	}
}

func (h *uiScriptHost) InjectFault(spec faultinj.Spec) error {
	return h.e.injectFaultLocked(spec)
}

func (h *uiScriptHost) ArmTrap(spec trap.Spec) error {
	return h.e.armTrapLocked(spec)
}

func (h *uiScriptHost) Logf(format string, args ...any) {
	slog.Debug("script", slog.String("line", fmt.Sprintf(format, args...)))
}

// ScriptStart compiles and runs a step list against the selected board. It
// replaces any running script. Recorded UI sequences use the same entry.
func (e *Machine) ScriptStart(name string, steps []automation.Step) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.startScriptLocked(name, steps)
}

func (e *Machine) startScriptLocked(name string, steps []automation.Step) error {
	if e.board == nil || len(steps) == 0 {
		e.clearScriptLocked()
		return nil
	}
	compiled, geom, err := e.compileForBoardLocked(steps)
	if err != nil {
		e.scriptName = "invalid"
		e.script = nil
		e.scriptSteps = nil
		return err
	}
	if e.scriptHost == nil {
		e.scriptHost = &uiScriptHost{e: e}
	}
	e.scriptName = name
	e.scriptGeom = geom
	e.scriptSteps = append([]automation.Step(nil), compiled...)
	e.script = automation.New(e.scriptHost, geom, e.scriptSteps)
	return nil
}

// RunSteps compiles and runs a short one-shot sequence (a target chip, a
// gesture button) without touching the current scenario. It returns the
// compile error so the caller can show why the board rejected the action.
func (e *Machine) RunSteps(steps []automation.Step) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(steps) == 0 {
		return nil
	}
	if e.board == nil {
		return fmt.Errorf("no board selected")
	}
	compiled, geom, err := e.compileForBoardLocked(steps)
	if err != nil {
		return err
	}
	if e.scriptHost == nil {
		e.scriptHost = &uiScriptHost{e: e}
	}
	e.quick = automation.New(e.scriptHost, geom, compiled)
	return nil
}

func (e *Machine) compileForBoardLocked(steps []automation.Step) ([]automation.Step, automation.Geometry, error) {
	geom := e.board.TouchGeometry()
	inputs := make(map[string]string, len(e.board.Inputs))
	for i := range e.board.Inputs {
		inputs[e.board.Inputs[i].ID] = e.board.Inputs[i].Kind
	}
	var targets []automation.Target
	if e.board.Touch != nil {
		targets = e.board.Touch.Targets
	}
	compiled, err := automation.Compile(steps, targets, geom, inputs)
	return compiled, geom, err
}

// ScriptStop cancels the running script.
func (e *Machine) ScriptStop() {
	e.mu.Lock()
	e.clearScriptLocked()
	e.mu.Unlock()
}

// ScriptState returns the script name and progress for the LCD tab.
func (e *Machine) ScriptState() (string, automation.State, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.script == nil {
		return e.scriptName, automation.State{}, false
	}
	return e.scriptName, e.script.State(), true
}

// ScriptSteps returns the compiled program, for the recorder's Copy buttons.
func (e *Machine) ScriptSteps() []automation.Step {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]automation.Step(nil), e.scriptSteps...)
}

// Cycles returns the current virtual cycle count. The UI recorder timestamps
// manual actions with it.
func (e *Machine) Cycles() uint64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.chip == nil {
		return 0
	}
	return e.chip.Cycles
}

func (e *Machine) advanceScriptLocked() {
	if e.script != nil {
		e.script.Tick()
	}
	if e.quick != nil {
		e.quick.Tick()
		if e.quick.Done() || e.quick.Failed() != "" {
			e.quick = nil
		}
	}
}

// restartScriptLocked restarts the current program on the fresh virtual clock
// after a chip reset, so a Reset replays the scenario.
func (e *Machine) restartScriptLocked() {
	if e.script == nil || len(e.scriptSteps) == 0 || e.scriptHost == nil {
		return
	}
	e.script = automation.New(e.scriptHost, e.scriptGeom, e.scriptSteps)
	e.quick = nil
}

func (e *Machine) clearScriptLocked() {
	e.script = nil
	e.scriptName = ""
	e.scriptSteps = nil
	e.quick = nil
}
