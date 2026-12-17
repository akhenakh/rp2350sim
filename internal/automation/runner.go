package automation

import (
	"bytes"
	"fmt"
	"time"

	"github.com/akhenakh/rp2350sim/internal/faultinj"
	"github.com/akhenakh/rp2350sim/internal/trap"
)

// CyclesPerMillisecond is the emulated system clock rate the scenarios
// schedule against: 150 MHz.
const CyclesPerMillisecond = 150_000

// NRF24Status is the scripted radio state a Runner reads. Present is false
// when the board has no nRF24 model.
type NRF24Status struct {
	Present    bool
	TX         uint64
	RX         uint64
	Failed     uint64
	LastTX     []byte
	LastRX     []byte
	ACK        bool
	ACKPayload []byte
}

// Host is the machine surface a Runner drives. Implementations must be safe to
// call from the emulator thread while the chip is stepping.
type Host interface {
	// Cycles is the current virtual cycle count.
	Cycles() uint64
	// Touch injects a CST816D contact in native panel coordinates.
	Touch(x, y int, pressed bool)
	// Gesture sets the controller's gesture register.
	Gesture(g byte)
	// Input drives a board control (button, switch, bootsel). It reports
	// whether the input exists.
	Input(id string, on bool) bool
	// ADC sets an ADC channel in volts.
	ADC(id string, volts float64) bool
	// Encoder advances a rotary encoder by one quadrature phase.
	Encoder(id string, delta int) bool
	// SendConsole sends bytes to USB CDC and UART0.
	SendConsole(text string)
	// PinLevel reads one GPIO level.
	PinLevel(pin int) (level, ok bool)
	// Pixel reads one logical display pixel.
	Pixel(x, y int) (r, g, b uint8, ok bool)
	// PixelsWritten is the LCD's cumulative stored-pixel count.
	PixelsWritten() (uint64, bool)
	// Draws is the LCD's cumulative RAMWR (draw command) count.
	Draws() (uint64, bool)
	// Screenshot writes the current LCD frame to path.
	Screenshot(path string) error
	// NRF24Inject places a packet on the air. It reports whether the board
	// has an nRF24 model.
	NRF24Inject(pipe int, data []byte) bool
	// NRF24ACK configures the scripted peer's acknowledgement and payload.
	NRF24ACK(enabled bool, payload []byte) bool
	// NRF24Status returns the radio counters and last payloads.
	NRF24Status() NRF24Status
	// InjectFault resolves and arms one deterministic CPU fault trigger.
	InjectFault(spec faultinj.Spec) error
	// ArmTrap resolves and adds one sentinel trap address.
	ArmTrap(spec trap.Spec) error
	// Logf records a script line.
	Logf(format string, args ...any)
}

// State is the runner view the UI renders.
type State struct {
	Position int
	Steps    int
	Current  string
	Done     bool
	Failed   string
	Logs     []string
}

const (
	activeRelease = iota
	activeInputRelease
	activeDrag
	activeEncoder
)

type activeState struct {
	kind int
	end  uint64
	next uint64

	x, y int
	id   string

	fromX, fromY int
	toX, toY     int
	start        uint64
	dur          uint64
	interval     uint64

	delta int
	left  int
}

type gateState struct {
	kind       Kind
	text       string
	from       int
	deadline   uint64
	frameBase  uint64
	pixel      PixelCheck
	pixelBase  uint64
	nrfTX      uint64
	nrfRX      uint64
	nrfFail    uint64
	nrfTXSet   bool
	nrfRXSet   bool
	nrfFailSet bool
}

// Runner executes a compiled step list on the host's virtual clock. Tick is
// cheap when nothing is due: it compares the clock and returns.
type Runner struct {
	host   Host
	geom   Geometry
	steps  []Step
	pc     int
	start  uint64
	nextAt uint64

	gate *gateState
	act  *activeState

	console []byte
	logs    []string

	started bool
	done    bool
	failed  string
}

// New creates a runner. The clock origin is the first Tick.
func New(host Host, geom Geometry, steps []Step) *Runner {
	return &Runner{host: host, geom: geom, steps: steps}
}

// Steps returns the compiled program.
func (r *Runner) Steps() []Step { return r.steps }

// State returns a copy of the progress for the UI.
func (r *Runner) State() State {
	st := State{
		Position: min(r.pc, len(r.steps)),
		Steps:    len(r.steps),
		Done:     r.done,
		Failed:   r.failed,
		Logs:     append([]string(nil), r.logs...),
	}
	if r.pc > 0 && r.pc <= len(r.steps) {
		st.Current = r.steps[r.pc-1].Verb()
	} else if r.pc < len(r.steps) {
		st.Current = r.steps[r.pc].Verb()
	}
	return st
}

// Done reports whether every step ran without failing.
func (r *Runner) Done() bool { return r.done }

// Failed returns the first failure, or "".
func (r *Runner) Failed() string { return r.failed }

// FeedConsole appends firmware console bytes for wait_console and
// assert_console. The runner does not re-tick here: console taps fire while the
// CPU is stepping, and the periodic Tick picks the bytes up immediately after.
func (r *Runner) FeedConsole(b []byte) {
	r.console = append(r.console, b...)
	if len(r.console) > 1<<20 {
		const keep = 512 << 10
		drop := len(r.console) - keep
		r.console = append(r.console[:0], r.console[drop:]...)
		// A pending wait_console gate indexes into the buffer. Move its start
		// back by the dropped prefix so unsearched bytes are not skipped.
		if r.gate != nil && r.gate.from > 0 {
			r.gate.from = max(r.gate.from-drop, 0)
		}
	}
}

// Tick advances the program. It must be called from the emulator thread with
// the machine lock held.
func (r *Runner) Tick() {
	if r.done || r.failed != "" {
		return
	}
	now := r.host.Cycles()
	if !r.started {
		r.started = true
		r.start = now
		r.nextAt = now
	}
	for range 10_000 {
		switch {
		case r.act != nil:
			if !r.tickActive(now) {
				return
			}
		case r.gate != nil:
			if !r.checkGate(now) {
				return
			}
			r.gate = nil
			r.pc++
		case now < r.nextAt:
			return
		case r.pc >= len(r.steps):
			r.done = true
			r.logf("scenario complete")
			return
		default:
			if !r.runStep(now) {
				return
			}
		}
	}
	r.failf("script made no progress (internal loop guard)")
}

func (r *Runner) runStep(now uint64) bool {
	i := r.pc
	s := r.steps[i]
	stepErr := func(format string, args ...any) bool {
		r.failf("step %d (%s): %s", i+1, s.Kind, fmt.Sprintf(format, args...))
		return false
	}
	switch s.Kind {
	case KindWait:
		r.pc++
		r.nextAt = now + durationCycles(s.Wait)
		return true

	case KindWaitConsole:
		r.gate = &gateState{kind: s.Kind, text: s.Text, from: len(r.console), deadline: deadline(now, s.Timeout)}
		return true

	case KindWaitFrame:
		base, _ := r.host.Draws()
		r.gate = &gateState{kind: s.Kind, frameBase: base}
		return true

	case KindWaitPixels:
		base, _ := r.host.PixelsWritten()
		r.gate = &gateState{kind: s.Kind, pixelBase: base}
		return true

	case KindWaitPixel:
		if s.Pixel.Timeout > 0 {
			r.gate = &gateState{kind: s.Kind, pixel: s.Pixel, deadline: deadline(now, s.Pixel.Timeout)}
		} else {
			r.gate = &gateState{kind: s.Kind, pixel: s.Pixel}
		}
		return true

	case KindTap:
		nx, ny := r.native(s.Point)
		r.host.Touch(nx, ny, true)
		if s.Gesture != GestureNone {
			r.host.Gesture(s.Gesture)
		}
		r.pc++
		r.act = &activeState{kind: activeRelease, end: now + durationCycles(s.Hold), x: nx, y: ny}
		r.logf("tap %d,%d (native %d,%d), hold %s", s.Point.X, s.Point.Y, nx, ny, FormatDuration(s.Hold))
		return false

	case KindDrag:
		fx, fy := r.native(s.Point)
		tx, ty := r.native(s.To)
		r.host.Touch(fx, fy, true)
		if s.Gesture != GestureNone {
			r.host.Gesture(s.Gesture)
		}
		r.pc++
		r.act = &activeState{
			kind: activeDrag, start: now, end: now + durationCycles(s.Duration),
			dur:  durationCycles(s.Duration),
			next: now, fromX: fx, fromY: fy, toX: tx, toY: ty,
			interval: max(uint64(1), durationCycles(s.Interval)),
		}
		r.logf("drag %d,%d -> %d,%d over %s", s.Point.X, s.Point.Y, s.To.X, s.To.Y, FormatDuration(s.Duration))
		return false

	case KindPress:
		if !r.host.Input(s.Input, true) {
			return stepErr("unknown input %q", s.Input)
		}
		r.pc++
		r.logf("press %s", s.Input)
		return true

	case KindRelease:
		if !r.host.Input(s.Input, false) {
			return stepErr("unknown input %q", s.Input)
		}
		r.pc++
		r.logf("release %s", s.Input)
		return true

	case KindButton:
		if !r.host.Input(s.Input, true) {
			return stepErr("unknown input %q", s.Input)
		}
		r.pc++
		r.act = &activeState{kind: activeInputRelease, end: now + durationCycles(s.Hold), id: s.Input}
		r.logf("button %s for %s", s.Input, FormatDuration(s.Hold))
		return false

	case KindSwitch:
		if !r.host.Input(s.Input, s.On) {
			return stepErr("unknown input %q", s.Input)
		}
		r.pc++
		r.logf("switch %s=%v", s.Input, s.On)
		return true

	case KindEncoder:
		r.pc++
		if s.Steps == 0 {
			return true
		}
		delta := 1
		left := s.Steps
		if s.Steps < 0 {
			delta = -1
			left = -left
		}
		r.act = &activeState{
			kind: activeEncoder, id: s.Input, delta: delta, left: left,
			next: now, interval: max(uint64(1), durationCycles(s.Interval)),
		}
		r.logf("encoder %s %+d steps", s.Input, s.Steps)
		return true

	case KindADC:
		if !r.host.ADC(s.Input, s.Volts) {
			return stepErr("unknown input %q", s.Input)
		}
		r.pc++
		r.logf("adc %s=%.2fV", s.Input, s.Volts)
		return true

	case KindBootsel:
		if s.Hold > 0 {
			if !r.host.Input("bootsel", true) {
				return stepErr("board has no BOOTSEL input")
			}
			r.pc++
			r.act = &activeState{kind: activeInputRelease, end: now + durationCycles(s.Hold), id: "bootsel"}
			r.logf("bootsel held for %s", FormatDuration(s.Hold))
			return false
		}
		if !r.host.Input("bootsel", s.On) {
			return stepErr("board has no BOOTSEL input")
		}
		r.pc++
		r.logf("bootsel %s", levelName(s.On))
		return true

	case KindConsole:
		r.host.SendConsole(s.Text)
		r.pc++
		r.logf("console %q", s.Text)
		return true

	case KindScreenshot:
		if err := r.host.Screenshot(s.Path); err != nil {
			return stepErr("screenshot: %v", err)
		}
		r.pc++
		r.logf("screenshot %s", s.Path)
		return true

	case KindAssertConsole:
		if !bytes.Contains(r.console, []byte(s.Text)) {
			return stepErr("console does not contain %q", s.Text)
		}
		r.pc++
		r.logf("assert console %q", s.Text)
		return true

	case KindAssertPixel:
		rp, gp, bp, ok := r.host.Pixel(s.Pixel.X, s.Pixel.Y)
		if !ok {
			return stepErr("no LCD pixel")
		}
		if !pixelMatch(s.Pixel, rp, gp, bp) {
			return stepErr("pixel %d,%d is #%02x%02x%02x, want #%02x%02x%02x (±%d)",
				s.Pixel.X, s.Pixel.Y, rp, gp, bp, s.Pixel.R, s.Pixel.G, s.Pixel.B, s.Pixel.Tolerance)
		}
		r.pc++
		r.logf("assert pixel %d,%d", s.Pixel.X, s.Pixel.Y)
		return true

	case KindAssertPin:
		level, ok := r.host.PinLevel(s.Pin)
		if !ok {
			return stepErr("GP%d is unavailable", s.Pin)
		}
		if level != s.Level {
			return stepErr("GP%d is %s, want %s", s.Pin, levelName(level), levelName(s.Level))
		}
		r.pc++
		r.logf("assert GP%d %s", s.Pin, levelName(level))
		return true

	case KindNRF24:
		switch s.Op {
		case "rx":
			if !r.host.NRF24Inject(s.Pipe, s.Data) {
				return stepErr("board has no nRF24 radio")
			}
			r.pc++
			r.logf("nrf24 rx pipe %d: % X", s.Pipe, s.Data)
		case "ack":
			if !r.host.NRF24ACK(s.Enabled, s.Data) {
				return stepErr("board has no nRF24 radio")
			}
			r.pc++
			if len(s.Data) > 0 {
				r.logf("nrf24 ack on with payload % X", s.Data)
			} else if s.Enabled {
				r.logf("nrf24 ack on")
			} else {
				r.logf("nrf24 ack off")
			}
		default:
			return stepErr("unknown nrf24 op %q", s.Op)
		}
		return true

	case KindWaitNRF24:
		r.gate = &gateState{
			kind:       s.Kind,
			deadline:   deadline(now, s.Timeout),
			nrfTX:      s.TXCount,
			nrfRX:      s.RXCount,
			nrfFail:    s.FailCount,
			nrfTXSet:   s.TXSet,
			nrfRXSet:   s.RXSet,
			nrfFailSet: s.FailSet,
		}
		return true

	case KindAssertNRF24:
		st := r.host.NRF24Status()
		if !st.Present {
			return stepErr("board has no nRF24 radio")
		}
		if s.TXSet && st.TX != s.TXCount {
			return stepErr("tx=%d, want %d", st.TX, s.TXCount)
		}
		if s.RXSet && st.RX != s.RXCount {
			return stepErr("rx=%d, want %d", st.RX, s.RXCount)
		}
		if s.FailSet && st.Failed != s.FailCount {
			return stepErr("failed=%d, want %d", st.Failed, s.FailCount)
		}
		if len(s.TXPayload) > 0 && !bytes.Equal(st.LastTX, s.TXPayload) {
			return stepErr("last TX payload is % X, want % X", st.LastTX, s.TXPayload)
		}
		if len(s.RXPayload) > 0 && !bytes.Equal(st.LastRX, s.RXPayload) {
			return stepErr("last RX payload is % X, want % X", st.LastRX, s.RXPayload)
		}
		r.pc++
		r.logf("assert nrf24 tx=%d rx=%d failed=%d", st.TX, st.RX, st.Failed)
		return true

	case KindFault:
		if err := r.host.InjectFault(s.Fault); err != nil {
			return stepErr("fault: %v", err)
		}
		r.pc++
		r.logf("fault %s", s.Fault.KV())
		return true

	case KindTrap:
		if err := r.host.ArmTrap(s.Trap); err != nil {
			return stepErr("trap: %v", err)
		}
		r.pc++
		r.logf("trap %s", s.Trap.KV())
		return true

	case KindLog:
		r.logf("%s", s.Text)
		r.pc++
		return true
	}
	return stepErr("unhandled action")
}

func (r *Runner) tickActive(now uint64) bool {
	a := r.act
	switch a.kind {
	case activeRelease:
		if now < a.end {
			return false
		}
		r.host.Touch(a.x, a.y, false)
		r.act = nil
		r.nextAt = a.end
		return true

	case activeInputRelease:
		if now < a.end {
			return false
		}
		r.host.Input(a.id, false)
		r.act = nil
		r.nextAt = a.end
		return true

	case activeDrag:
		if now >= a.end {
			r.host.Touch(a.toX, a.toY, true)
			r.host.Touch(a.toX, a.toY, false)
			r.act = nil
			r.nextAt = a.end
			return true
		}
		if now >= a.next {
			x, y := interpolate(a.fromX, a.fromY, a.toX, a.toY, a.start, a.dur, now)
			r.host.Touch(x, y, true)
			a.next = now + a.interval
		}
		return false

	case activeEncoder:
		for a.left != 0 && now >= a.next {
			r.host.Encoder(a.id, a.delta)
			if a.left > 0 {
				a.left--
			} else {
				a.left++
			}
			a.next += a.interval
		}
		if a.left == 0 {
			r.act = nil
			r.nextAt = a.next
			return true
		}
		return false
	}
	r.act = nil
	return true
}

func (r *Runner) checkGate(now uint64) bool {
	g := r.gate
	if g.deadline > 0 && now >= g.deadline {
		r.failf("%s timed out", g.kind)
		return false
	}
	switch g.kind {
	case KindWaitConsole:
		from := min(g.from, len(r.console))
		needle := []byte(g.text)
		if bytes.Contains(r.console[from:], needle) {
			return true
		}
		// Nothing matched after from. The next byte that can start a match is
		// one after the current tail minus the needle, so every byte is
		// scanned at most once while the gate stays open.
		if len(needle) > 0 && len(r.console)-len(needle)+1 > g.from {
			r.gate.from = len(r.console) - len(needle) + 1
		}
	case KindWaitFrame:
		if n, ok := r.host.Draws(); ok && n >= g.frameBase+uint64(r.steps[r.pc].Count) {
			return true
		}
	case KindWaitPixels:
		if n, ok := r.host.PixelsWritten(); ok && n >= g.pixelBase+r.steps[r.pc].Count {
			return true
		}
	case KindWaitPixel:
		if rp, gp, bp, ok := r.host.Pixel(g.pixel.X, g.pixel.Y); ok && pixelMatch(g.pixel, rp, gp, bp) {
			return true
		}
	case KindWaitNRF24:
		st := r.host.NRF24Status()
		if !st.Present {
			r.failf("board has no nRF24 radio")
			return false
		}
		ok := true
		if g.nrfTXSet && st.TX < g.nrfTX {
			ok = false
		}
		if g.nrfRXSet && st.RX < g.nrfRX {
			ok = false
		}
		if g.nrfFailSet && st.Failed < g.nrfFail {
			ok = false
		}
		if ok {
			return true
		}
	}
	return false
}

func (r *Runner) native(p Point) (int, int) {
	if p.Native {
		return p.X, p.Y
	}
	return r.geom.Native(p.X, p.Y)
}

func (r *Runner) logf(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	stamp := "0.0ms"
	if r.started {
		stamp = fmt.Sprintf("%.1fms", float64(r.host.Cycles()-r.start)/CyclesPerMillisecond)
	}
	r.logs = append(r.logs, stamp+" "+line)
	if len(r.logs) > 200 {
		r.logs = r.logs[len(r.logs)-200:]
	}
	r.host.Logf("%s", line)
}

func (r *Runner) failf(format string, args ...any) {
	r.failed = fmt.Sprintf(format, args...)
	r.logf("FAILED: %s", r.failed)
}

func pixelMatch(p PixelCheck, r, g, b uint8) bool {
	t := p.Tolerance
	return absDiff(r, p.R) <= t && absDiff(g, p.G) <= t && absDiff(b, p.B) <= t
}

func absDiff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

func durationCycles(d time.Duration) uint64 {
	if d <= 0 {
		return 0
	}
	return uint64(d * CyclesPerMillisecond / time.Millisecond)
}

func deadline(now uint64, d time.Duration) uint64 {
	if d <= 0 {
		return 0
	}
	return now + durationCycles(d)
}

func levelName(high bool) string {
	if high {
		return "high"
	}
	return "low"
}

func interpolate(x0, y0, x1, y1 int, start, dur, now uint64) (int, int) {
	if dur == 0 {
		return x1, y1
	}
	t := float64(now-start) / float64(dur)
	if t < 0 {
		t = 0
	}
	if t > 1 {
		t = 1
	}
	return x0 + int(t*float64(x1-x0)), y0 + int(t*float64(y1-y0))
}
