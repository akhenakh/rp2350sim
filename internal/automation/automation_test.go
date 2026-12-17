package automation

import (
	"fmt"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/akhenakh/rp2350sim/internal/faultinj"
	"github.com/akhenakh/rp2350sim/internal/trap"
)

type fakeHost struct {
	cycles  uint64
	events  []string
	console []string
	logs    []string
	pixels  map[[2]int][3]uint8
	draws   uint64
	written uint64
	nrf     NRF24Status
	faults  []faultinj.Spec
	traps   []trap.Spec
}

func newFakeHost() *fakeHost {
	return &fakeHost{pixels: map[[2]int][3]uint8{}}
}

func (h *fakeHost) Cycles() uint64 { return h.cycles }

func (h *fakeHost) Touch(x, y int, pressed bool) {
	h.events = append(h.events, fmt.Sprintf("%dms touch %d,%d %v", h.cycles/150_000, x, y, pressed))
}

func (h *fakeHost) Gesture(g byte) {
	h.events = append(h.events, fmt.Sprintf("%dms gesture %#x", h.cycles/150_000, g))
}

func (h *fakeHost) Input(id string, on bool) bool {
	if id == "missing" {
		return false
	}
	h.events = append(h.events, fmt.Sprintf("%dms input %s %v", h.cycles/150_000, id, on))
	return true
}

func (h *fakeHost) ADC(id string, volts float64) bool {
	h.events = append(h.events, fmt.Sprintf("%dms adc %s %.2f", h.cycles/150_000, id, volts))
	return true
}

func (h *fakeHost) Encoder(id string, delta int) bool {
	h.events = append(h.events, fmt.Sprintf("%dms enc %s %+d", h.cycles/150_000, id, delta))
	return true
}

func (h *fakeHost) SendConsole(text string) {
	h.console = append(h.console, text)
	h.events = append(h.events, fmt.Sprintf("%dms console %q", h.cycles/150_000, text))
}

func (h *fakeHost) PinLevel(pin int) (bool, bool) { return pin == 0, true }

func (h *fakeHost) Pixel(x, y int) (uint8, uint8, uint8, bool) {
	p, ok := h.pixels[[2]int{x, y}]
	return p[0], p[1], p[2], ok
}

func (h *fakeHost) PixelsWritten() (uint64, bool) { return h.written, true }
func (h *fakeHost) Draws() (uint64, bool)         { return h.draws, true }

func (h *fakeHost) NRF24Inject(pipe int, data []byte) bool {
	if !h.nrf.Present {
		return false
	}
	h.events = append(h.events, fmt.Sprintf("%dms nrf24 rx %d % X", h.cycles/150_000, pipe, data))
	return true
}

func (h *fakeHost) NRF24ACK(enabled bool, payload []byte) bool {
	if !h.nrf.Present {
		return false
	}
	h.nrf.ACK, h.nrf.ACKPayload = enabled, append([]byte(nil), payload...)
	h.events = append(h.events, fmt.Sprintf("%dms nrf24 ack %v % X", h.cycles/150_000, enabled, payload))
	return true
}

func (h *fakeHost) NRF24Status() NRF24Status { return h.nrf }
func (h *fakeHost) InjectFault(spec faultinj.Spec) error {
	if spec.PC == "missing" {
		return fmt.Errorf("unknown symbol")
	}
	h.faults = append(h.faults, spec)
	h.events = append(h.events, fmt.Sprintf("%dms fault %s", h.cycles/150_000, spec.KV()))
	return nil
}
func (h *fakeHost) ArmTrap(spec trap.Spec) error {
	if spec.PC == "missing" {
		return fmt.Errorf("unknown symbol")
	}
	h.traps = append(h.traps, spec)
	h.events = append(h.events, fmt.Sprintf("%dms trap %s", h.cycles/150_000, spec.KV()))
	return nil
}
func (h *fakeHost) Screenshot(path string) error {
	h.events = append(h.events, "screenshot "+path)
	return nil
}
func (h *fakeHost) Logf(format string, args ...any) {
	h.logs = append(h.logs, fmt.Sprintf(format, args...))
}

func testGeometry() Geometry {
	return Geometry{DisplayW: 320, DisplayH: 240, PanelW: 240, PanelH: 320, Rotation: 90, HasLCD: true}
}

func testInputs() map[string]string {
	return map[string]string{
		"btn1": "button", "sw1": "switch", "enc1": "encoder",
		"pot1": "adc", "bootsel": "bootsel",
	}
}

func parseStepsYAML(t *testing.T, body string) []Step {
	t.Helper()
	var doc struct {
		Steps []Step `yaml:"steps"`
	}
	if err := yaml.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatalf("parse steps: %v", err)
	}
	return doc.Steps
}

func TestParseYAMLSteps(t *testing.T) {
	steps := parseStepsYAML(t, `
steps:
  - wait_console: "lcd ready"
  - tap: e2
  - tap: { target: f3, hold: 150ms, gesture: long }
  - swipe: { from: "240,120", to: "40,120", duration: 150ms }
  - press: btn1
  - button: { id: btn1, hold: 100ms }
  - release: btn1
  - switch: { id: sw1, on: true }
  - encoder: { id: enc1, steps: 2 }
  - adc: { id: pot1, volts: 2.5 }
  - bootsel: { hold: 200ms }
  - console: "hello\n"
  - screenshot: /tmp/shot.png
  - wait_frame: 2
  - wait_pixel: { x: 10, y: 20, color: "#ff0000", tolerance: 4, timeout: 1s }
  - assert_pin: { pin: 0, level: high }
  - log: done
`)
	if len(steps) != 17 {
		t.Fatalf("parsed %d steps, want 17", len(steps))
	}
	if steps[0].Kind != KindWaitConsole || steps[0].Text != "lcd ready" {
		t.Fatalf("wait_console = %+v", steps[0])
	}
	if steps[1].Point.Target != "e2" || steps[1].Hold != 80_000_000 {
		t.Fatalf("tap = %+v", steps[1])
	}
	if steps[2].Gesture != GestureLong || steps[2].Hold != 150_000_000 {
		t.Fatalf("long tap = %+v", steps[2])
	}
	if steps[3].Point.X != 240 || steps[3].To.X != 40 || steps[3].Duration != 150_000_000 {
		t.Fatalf("swipe = %+v", steps[3])
	}
	if steps[8].Steps != 2 || steps[9].Volts != 2.5 {
		t.Fatalf("encoder/adc = %+v %+v", steps[8], steps[9])
	}
	if steps[10].Kind != KindBootsel || steps[10].Hold != 200_000_000 {
		t.Fatalf("bootsel = %+v", steps[10])
	}
	if steps[14].Pixel.R != 0xff || steps[14].Pixel.Timeout != 1_000_000_000 {
		t.Fatalf("wait_pixel = %+v", steps[14].Pixel)
	}
}

func TestParseDSLRoundTrip(t *testing.T) {
	specs := []string{
		"wait:150ms",
		"wait-console:lcd ready",
		"tap:e2,hold=100ms,gesture=click",
		"tap:160,120",
		"swipe:240,120->40,120,dur=150ms",
		"button:btn1,hold=100ms",
		"switch:sw1=on",
		"encoder:enc1=-2",
		"adc:pot1=2.5",
		"console:hello\\n",
		"assert-pin:0=high",
	}
	steps, err := ParseDSL(specs)
	if err != nil {
		t.Fatalf("ParseDSL: %v", err)
	}
	if len(steps) != len(specs) {
		t.Fatalf("got %d steps", len(steps))
	}
	if steps[2].Hold != 100_000_000 || steps[2].Gesture != GestureClick {
		t.Fatalf("tap = %+v", steps[2])
	}
	if steps[4].Duration != 150_000_000 {
		t.Fatalf("swipe = %+v", steps[4])
	}
	if steps[7].Steps != -2 {
		t.Fatalf("encoder = %+v", steps[7])
	}
	if steps[9].Text != "hello\n" {
		t.Fatalf("console = %q", steps[9].Text)
	}
	if got := FormatDSL(steps[4]); got != "swipe:240,120->40,120,dur=150ms" {
		t.Fatalf("FormatDSL = %q", got)
	}
	if got := FormatDSL(steps[2]); got != "tap:e2,hold=100ms,gesture=click" {
		t.Fatalf("FormatDSL tap = %q", got)
	}
}

func TestCompileResolvesTargets(t *testing.T) {
	steps := parseStepsYAML(t, "steps:\n  - tap: e2\n")
	targets := []Target{{ID: "e2", X: 100, Y: 60, W: 40, H: 40}}
	got, err := Compile(steps, targets, testGeometry(), testInputs())
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if got[0].Point.X != 120 || got[0].Point.Y != 80 {
		t.Fatalf("target centre = %d,%d", got[0].Point.X, got[0].Point.Y)
	}
	if _, err := Compile(steps, nil, testGeometry(), testInputs()); err == nil {
		t.Fatal("unknown target accepted")
	}
	bad := parseStepsYAML(t, "steps:\n  - tap: { x: 400, y: 20 }\n")
	if _, err := Compile(bad, nil, testGeometry(), testInputs()); err == nil {
		t.Fatal("out-of-range point accepted")
	}
	badInput := parseStepsYAML(t, "steps:\n  - switch: { id: btn1, on: true }\n")
	if _, err := Compile(badInput, nil, testGeometry(), testInputs()); err == nil {
		t.Fatal("switch on a button input accepted")
	}
}

func TestGeometryRoundTrip(t *testing.T) {
	cases := []Geometry{
		{DisplayW: 240, DisplayH: 320, PanelW: 240, PanelH: 320, Rotation: 0, HasLCD: true},
		{DisplayW: 320, DisplayH: 240, PanelW: 240, PanelH: 320, Rotation: 90, HasLCD: true},
		{DisplayW: 320, DisplayH: 240, PanelW: 320, PanelH: 240, Rotation: 180, HasLCD: true},
		{DisplayW: 320, DisplayH: 240, PanelW: 240, PanelH: 320, Rotation: 270, HasLCD: true},
	}
	for _, g := range cases {
		points := [][2]int{
			{0, 0}, {g.DisplayW - 1, 0}, {0, g.DisplayH - 1},
			{g.DisplayW - 1, g.DisplayH - 1}, {g.DisplayW / 2, g.DisplayH / 2},
		}
		for _, p := range points {
			nx, ny := g.Native(p[0], p[1])
			x, y := g.Display(nx, ny)
			if x != p[0] || y != p[1] {
				t.Errorf("rotation %d: %d,%d -> native %d,%d -> %d,%d",
					g.Rotation, p[0], p[1], nx, ny, x, y)
			}
		}
	}
}

func TestCompileCustomBootselID(t *testing.T) {
	inputs := map[string]string{"my_boot": "bootsel"}
	steps := parseStepsYAML(t, "steps:\n  - bootsel: on\n")
	got, err := Compile(steps, nil, testGeometry(), inputs)
	if err != nil {
		t.Fatalf("bootsel with custom id: %v", err)
	}
	if got[0].Input != "my_boot" {
		t.Fatalf("bootsel input = %q, want my_boot", got[0].Input)
	}
	press := parseStepsYAML(t, "steps:\n  - press: bootsel\n")
	got, err = Compile(press, nil, testGeometry(), inputs)
	if err != nil {
		t.Fatalf("press bootsel with custom id: %v", err)
	}
	if got[0].Input != "my_boot" {
		t.Fatalf("press input = %q, want my_boot", got[0].Input)
	}
}

func TestRunnerTapAndHold(t *testing.T) {
	steps := parseStepsYAML(t, "steps:\n  - tap: { x: 160, y: 120, hold: 100ms }\n  - press: btn1\n")
	steps, err := Compile(steps, nil, testGeometry(), testInputs())
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	h := newFakeHost()
	r := New(h, testGeometry(), steps)
	for i := range 201 {
		h.cycles = uint64(i) * 150_000
		r.Tick()
	}
	if len(h.events) != 3 {
		t.Fatalf("events = %v", h.events)
	}
	if h.events[0] != "0ms touch 119,160 true" {
		t.Fatalf("press = %q", h.events[0])
	}
	if h.events[1] != "100ms touch 119,160 false" {
		t.Fatalf("release = %q", h.events[1])
	}
	if h.events[2] != "100ms input btn1 true" {
		t.Fatalf("button = %q", h.events[2])
	}
	if !r.Done() {
		t.Fatalf("runner not done: %+v", r.State())
	}
}

func TestRunnerWaitConsole(t *testing.T) {
	steps := parseStepsYAML(t, "steps:\n  - wait_console: ready\n  - log: after\n")
	steps, err := Compile(steps, nil, testGeometry(), testInputs())
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	h := newFakeHost()
	r := New(h, testGeometry(), steps)
	h.cycles = 0
	r.Tick()
	if r.Done() {
		t.Fatal("runner passed an unsatisfied gate")
	}
	h.cycles = 5 * 150_000
	r.FeedConsole([]byte("firmware ready\n"))
	r.Tick()
	if !r.Done() {
		t.Fatalf("gate did not clear: %+v", r.State())
	}
	if len(h.logs) == 0 || !strings.Contains(h.logs[0], "after") {
		t.Fatalf("logs = %v", h.logs)
	}
}

func TestRunnerDragInterpolates(t *testing.T) {
	steps := parseStepsYAML(t, "steps:\n  - swipe: { from: \"0,0\", to: \"0,200\", duration: 100ms, interval: 10ms }\n")
	steps, err := Compile(steps, nil, testGeometry(), testInputs())
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	h := newFakeHost()
	r := New(h, testGeometry(), steps)
	for i := range 131 {
		h.cycles = uint64(i) * 150_000
		r.Tick()
	}
	if !r.Done() {
		t.Fatalf("runner not done: %+v", r.State())
	}
	seen := map[[2]int]bool{}
	for _, ev := range h.events {
		var ms, x, y int
		var pressed bool
		if _, err := fmt.Sscanf(ev, "%dms touch %d,%d %t", &ms, &x, &y, &pressed); err != nil || !pressed {
			continue
		}
		seen[[2]int{x, y}] = true
	}
	if len(seen) < 3 {
		t.Fatalf("drag committed %d distinct contacts, want an interpolated path: %v", len(seen), h.events)
	}
}

func TestRunnerEncoderSpacing(t *testing.T) {
	steps := parseStepsYAML(t, "steps:\n  - encoder: { id: enc1, steps: 2, interval: 5ms }\n")
	steps, err := Compile(steps, nil, testGeometry(), testInputs())
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	h := newFakeHost()
	r := New(h, testGeometry(), steps)
	for i := range 30 {
		h.cycles = uint64(i) * 150_000
		r.Tick()
	}
	if len(h.events) != 2 {
		t.Fatalf("encoder events = %v", h.events)
	}
	for i, want := range []string{"0ms enc enc1 +1", "5ms enc enc1 +1"} {
		if h.events[i] != want {
			t.Fatalf("event %d = %q, want %q", i, h.events[i], want)
		}
	}
}

func TestRunnerFailures(t *testing.T) {
	steps := parseStepsYAML(t, "steps:\n  - assert_console: never\n")
	steps, err := Compile(steps, nil, testGeometry(), testInputs())
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	h := newFakeHost()
	r := New(h, testGeometry(), steps)
	r.Tick()
	if r.Failed() == "" || !strings.Contains(r.Failed(), "never") {
		t.Fatalf("failed = %q", r.Failed())
	}

	steps = parseStepsYAML(t, "steps:\n  - wait_pixel: { x: 1, y: 1, color: \"#112233\", timeout: 10ms }\n")
	steps, _ = Compile(steps, nil, testGeometry(), testInputs())
	h = newFakeHost()
	r = New(h, testGeometry(), steps)
	for i := range 20 {
		h.cycles = uint64(i) * 150_000
		r.Tick()
	}
	if r.Failed() == "" || !strings.Contains(r.Failed(), "timed out") {
		t.Fatalf("wait_pixel failure = %q", r.Failed())
	}
}

func TestFaultStepYAMLAndDSL(t *testing.T) {
	steps := parseStepsYAML(t, `
steps:
  - fault: { pc: main.worker, kind: reg-bitflip, reg: r3, bit: 7, when: after, nth: 2 }
  - fault: "pc=0x10000200,kind=skip"
`)
	if len(steps) != 2 || steps[0].Kind != KindFault || steps[1].Kind != KindFault {
		t.Fatalf("steps = %+v", steps)
	}
	if f := steps[0].Fault; f.PC != "main.worker" || f.Kind != "reg-bitflip" ||
		f.Reg != "r3" || f.Bit == nil || *f.Bit != 7 || f.When != "after" || f.Nth != 2 {
		t.Fatalf("fault0 = %+v", f)
	}
	compiled, err := Compile(steps, nil, testGeometry(), testInputs())
	if err != nil {
		t.Fatalf("Compile fault steps: %v", err)
	}
	if got := FormatDSL(compiled[0]); got != "fault:pc=main.worker,kind=reg-bitflip,nth=2,reg=r3,bit=7,when=after" {
		t.Fatalf("FormatDSL fault = %q", got)
	}
	round, err := ParseDSL([]string{FormatDSL(compiled[0]), "fault:pc=0x10000200,kind=skip"})
	if err != nil {
		t.Fatalf("ParseDSL fault: %v", err)
	}
	if round[0].Kind != KindFault || round[0].Fault.KV() != compiled[0].Fault.KV() {
		t.Fatalf("DSL round trip = %+v", round[0])
	}
	formatted := FormatYAMLSteps(compiled[:1], "      ")
	if !strings.Contains(formatted, `pc: "main.worker"`) || !strings.Contains(formatted, `bit: 7`) {
		t.Fatalf("FormatYAMLSteps fault = %q", formatted)
	}
	var doc struct {
		Scenarios []Scenario `yaml:"scenarios"`
	}
	body := "scenarios:\n  - name: faulted\n    steps:\n" + formatted
	if err := yaml.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatalf("fault YAML round trip: %v\n%s", err, body)
	}
	if len(doc.Scenarios) != 1 || len(doc.Scenarios[0].Steps) != 1 ||
		doc.Scenarios[0].Steps[0].Fault.KV() != compiled[0].Fault.KV() {
		t.Fatalf("YAML round trip = %+v", doc.Scenarios)
	}

	var badDoc struct {
		Steps []Step `yaml:"steps"`
	}
	if err := yaml.Unmarshal([]byte("steps:\n  - fault: { pc: main, kind: reg-zero }\n"), &badDoc); err == nil {
		t.Fatal("invalid fault YAML accepted")
	}
	bad := []Step{{Kind: KindFault, Fault: faultinj.Spec{PC: "main", Kind: "reg-zero"}}}
	if _, err := Compile(bad, nil, testGeometry(), testInputs()); err == nil {
		t.Fatal("invalid fault spec compiled")
	}
}

func TestRunnerFaultStep(t *testing.T) {
	steps := parseStepsYAML(t, `
steps:
  - wait: 10ms
  - fault: { pc: main.worker, kind: reg-zero, reg: r0, nth: 2 }
  - log: armed
`)
	steps, err := Compile(steps, nil, testGeometry(), testInputs())
	if err != nil {
		t.Fatal(err)
	}
	h := newFakeHost()
	r := New(h, testGeometry(), steps)
	for i := range 20 {
		h.cycles = uint64(i) * 150_000
		r.Tick()
	}
	if !r.Done() || len(h.faults) != 1 {
		t.Fatalf("done=%v faults=%+v logs=%v", r.Done(), h.faults, h.logs)
	}
	if got := h.faults[0]; got.PC != "main.worker" || got.Kind != "reg-zero" || got.Reg != "r0" || got.Nth != 2 {
		t.Fatalf("fault = %+v", got)
	}
	if len(h.events) == 0 || !strings.Contains(h.events[0], "10ms fault pc=main.worker") {
		t.Fatalf("events = %v", h.events)
	}
	foundFaultLog := false
	for _, line := range h.logs {
		if strings.Contains(line, "fault pc=main.worker") {
			foundFaultLog = true
		}
	}
	if !foundFaultLog {
		t.Fatalf("logs = %v", h.logs)
	}

	badSteps := parseStepsYAML(t, "steps:\n  - fault: { pc: missing, kind: skip }\n")
	badSteps, _ = Compile(badSteps, nil, testGeometry(), testInputs())
	h2 := newFakeHost()
	r2 := New(h2, testGeometry(), badSteps)
	r2.Tick()
	if r2.Failed() == "" || !strings.Contains(r2.Failed(), "unknown symbol") {
		t.Fatalf("fault failure = %q", r2.Failed())
	}
}

func TestTrapStepYAMLAndDSL(t *testing.T) {
	steps := parseStepsYAML(t, `
steps:
  - trap: { pc: main.nop_end, core: 1, label: sled_guard }
  - trap: "pc=0x10000200,label=second"
`)
	if len(steps) != 2 || steps[0].Kind != KindTrap || steps[1].Kind != KindTrap {
		t.Fatalf("steps = %+v", steps)
	}
	if tr := steps[0].Trap; tr.PC != "main.nop_end" || tr.Core == nil || *tr.Core != 1 || tr.Label != "sled_guard" {
		t.Fatalf("trap0 = %+v", tr)
	}
	compiled, err := Compile(steps, nil, testGeometry(), testInputs())
	if err != nil {
		t.Fatalf("Compile trap steps: %v", err)
	}
	if got := FormatDSL(compiled[0]); got != "trap:pc=main.nop_end,core=1,label=sled_guard" {
		t.Fatalf("FormatDSL trap = %q", got)
	}
	round, err := ParseDSL([]string{FormatDSL(compiled[0]), "trap:pc=0x10000200,label=second"})
	if err != nil {
		t.Fatalf("ParseDSL trap: %v", err)
	}
	if round[0].Kind != KindTrap || round[0].Trap.KV() != compiled[0].Trap.KV() {
		t.Fatalf("DSL round trip = %+v", round[0])
	}
	formatted := FormatYAMLSteps(compiled[:1], "      ")
	if !strings.Contains(formatted, `pc: "main.nop_end"`) || !strings.Contains(formatted, `core: 1`) {
		t.Fatalf("FormatYAMLSteps trap = %q", formatted)
	}
	var doc struct {
		Scenarios []Scenario `yaml:"scenarios"`
	}
	body := "scenarios:\n  - name: trapped\n    steps:\n" + formatted
	if err := yaml.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatalf("trap YAML round trip: %v\n%s", err, body)
	}
	if len(doc.Scenarios) != 1 || len(doc.Scenarios[0].Steps) != 1 ||
		doc.Scenarios[0].Steps[0].Trap.KV() != compiled[0].Trap.KV() {
		t.Fatalf("YAML round trip = %+v", doc.Scenarios)
	}
	var badDoc struct {
		Steps []Step `yaml:"steps"`
	}
	if err := yaml.Unmarshal([]byte("steps:\n  - trap: { pc: 0x10000001 }\n"), &badDoc); err == nil {
		t.Fatal("invalid trap YAML accepted")
	}
	bad := []Step{{Kind: KindTrap, Trap: trap.Spec{PC: "0x10000001"}}}
	if _, err := Compile(bad, nil, testGeometry(), testInputs()); err == nil {
		t.Fatal("invalid trap spec compiled")
	}
}

func TestRunnerTrapStep(t *testing.T) {
	steps := parseStepsYAML(t, `
steps:
  - wait: 10ms
  - trap: { pc: main.nop_end, core: 0, label: guard }
  - log: armed
`)
	steps, err := Compile(steps, nil, testGeometry(), testInputs())
	if err != nil {
		t.Fatal(err)
	}
	h := newFakeHost()
	r := New(h, testGeometry(), steps)
	for i := range 20 {
		h.cycles = uint64(i) * 150_000
		r.Tick()
	}
	if !r.Done() || len(h.traps) != 1 {
		t.Fatalf("done=%v traps=%+v logs=%v", r.Done(), h.traps, h.logs)
	}
	if tr := h.traps[0]; tr.PC != "main.nop_end" || tr.Core == nil || *tr.Core != 0 || tr.Label != "guard" {
		t.Fatalf("trap = %+v", tr)
	}
	if len(h.events) == 0 || !strings.Contains(h.events[0], "10ms trap pc=main.nop_end") {
		t.Fatalf("events = %v", h.events)
	}
	foundLog := false
	for _, line := range h.logs {
		if strings.Contains(line, "trap pc=main.nop_end") {
			foundLog = true
		}
	}
	if !foundLog {
		t.Fatalf("logs = %v", h.logs)
	}

	badSteps := parseStepsYAML(t, "steps:\n  - trap: { pc: missing }\n")
	badSteps, _ = Compile(badSteps, nil, testGeometry(), testInputs())
	h2 := newFakeHost()
	r2 := New(h2, testGeometry(), badSteps)
	r2.Tick()
	if r2.Failed() == "" || !strings.Contains(r2.Failed(), "unknown symbol") {
		t.Fatalf("trap failure = %q", r2.Failed())
	}
}

func TestFormatYAMLSteps(t *testing.T) {
	steps, err := ParseDSL([]string{"tap:e2,hold=100ms", "wait:50ms", "console:hi\\n"})
	if err != nil {
		t.Fatal(err)
	}
	got := FormatYAMLSteps(steps, "  ")
	for _, want := range []string{`  - tap: { target: "e2", hold: "100ms" }`, `  - wait: "50ms"`, `  - console: "hi\n"`} {
		if !strings.Contains(got, want) {
			t.Fatalf("FormatYAMLSteps missing %q:\n%s", want, got)
		}
	}
	// The copied block must parse back into the same program.
	var doc struct {
		Scenarios []Scenario `yaml:"scenarios"`
	}
	body := "scenarios:\n  - name: recorded\n    steps:\n" + FormatYAMLSteps(steps, "      ")
	if err := yaml.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatalf("copied YAML does not parse: %v\n%s", err, body)
	}
	if len(doc.Scenarios) != 1 || len(doc.Scenarios[0].Steps) != len(steps) {
		t.Fatalf("round trip = %+v", doc.Scenarios)
	}
	if doc.Scenarios[0].Steps[2].Text != "hi\n" {
		t.Fatalf("console text = %q", doc.Scenarios[0].Steps[2].Text)
	}
}

func TestFormatYAMLStepsKeepsScalarTypes(t *testing.T) {
	steps, err := ParseDSL([]string{"tap:10,20", "switch:sw1=on", "adc:pot1=2.5"})
	if err != nil {
		t.Fatal(err)
	}
	got := FormatYAMLSteps(steps, "  ")
	for _, want := range []string{`x: 10, y: 20`, `on: true`, `volts: 2.5`} {
		if !strings.Contains(got, want) {
			t.Fatalf("FormatYAMLSteps missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, `x: "10"`) || strings.Contains(got, `on: "true"`) {
		t.Fatalf("scalars were quoted:\n%s", got)
	}
}

func TestParseDSLNativeToken(t *testing.T) {
	steps, err := ParseDSL([]string{"tap:10,20,native", "swipe:10,20->30,40,native"})
	if err != nil {
		t.Fatalf("ParseDSL: %v", err)
	}
	if !steps[0].Point.Native {
		t.Fatalf("bare native tap = %+v", steps[0].Point)
	}
	if !steps[1].Point.Native || !steps[1].To.Native {
		t.Fatalf("bare native swipe = %+v -> %+v", steps[1].Point, steps[1].To)
	}
}

func TestCompileFrameNeedsLCD(t *testing.T) {
	steps := parseStepsYAML(t, "steps:\n  - wait_frame: 1\n")
	lcdOnly := Geometry{DisplayW: 240, DisplayH: 320, HasLCD: true}
	if _, err := Compile(steps, nil, lcdOnly, testInputs()); err != nil {
		t.Fatalf("LCD-only board rejected wait_frame: %v", err)
	}
	touchOnly := Geometry{DisplayW: 240, DisplayH: 320, PanelW: 240, PanelH: 320}
	if _, err := Compile(steps, nil, touchOnly, testInputs()); err == nil {
		t.Fatal("touch-only geometry accepted wait_frame")
	}
}

func TestNRF24StepsParseAndRoundTrip(t *testing.T) {
	steps := parseStepsYAML(t, `steps:
  - nrf24: {op: rx, pipe: 2, data: "de ad be ef"}
  - nrf24: {op: ack, enabled: false}
  - nrf24: {op: ack, data: "aa bb"}
  - wait_nrf24: {tx: 1, timeout: 10ms}
  - assert_nrf24: {rx: 1, rx_payload: "de ad be ef"}
`)
	got, err := Compile(steps, nil, testGeometry(), testInputs())
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if got[0].Kind != KindNRF24 || got[0].Pipe != 2 || len(got[0].Data) != 4 {
		t.Fatalf("rx step = %+v", got[0])
	}
	if got[1].Enabled || got[2].Op != "ack" || len(got[2].Data) != 2 {
		t.Fatalf("ack steps = %+v / %+v", got[1], got[2])
	}
	if got[3].Kind != KindWaitNRF24 || got[3].TXCount != 1 || got[3].Timeout == 0 {
		t.Fatalf("wait step = %+v", got[3])
	}
	if got[4].RXCount != 1 || len(got[4].RXPayload) != 4 {
		t.Fatalf("assert step = %+v", got[4])
	}

	raw, err := yaml.Marshal(got)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back []Step
	if err := yaml.Unmarshal(raw, &back); err != nil {
		t.Fatalf("unmarshal: %v\n%s", err, raw)
	}
	if len(back) != len(got) || back[0].Pipe != 2 || len(back[2].Data) != 2 {
		t.Fatalf("round trip = %+v\n%s", back, raw)
	}
}

func TestNRF24CompileRejectsBadValues(t *testing.T) {
	for _, src := range []string{
		"steps:\n  - nrf24: {op: rx, pipe: 6, data: \"01\"}\n",
		"steps:\n  - nrf24: {op: rx, data: \"0\"}\n",
		"steps:\n  - nrf24: {op: beep}\n",
		"steps:\n  - wait_nrf24: {timeout: 10ms}\n",
	} {
		var doc struct {
			Steps []Step `yaml:"steps"`
		}
		err := yaml.Unmarshal([]byte(src), &doc)
		if err == nil {
			_, err = Compile(doc.Steps, nil, testGeometry(), testInputs())
		}
		if err == nil {
			t.Fatalf("accepted %q", src)
		}
	}
}

func TestRunnerNRF24(t *testing.T) {
	steps := parseStepsYAML(t, `steps:
  - nrf24: {op: rx, pipe: 0, data: "de ad"}
  - nrf24: {op: ack, enabled: false}
  - wait_nrf24: {tx: 1, timeout: 20ms}
  - assert_nrf24: {tx: 1, last_tx: "aa"}
`)
	steps, err := Compile(steps, nil, testGeometry(), testInputs())
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	h := newFakeHost()
	h.nrf.Present = true
	r := New(h, testGeometry(), steps)
	h.cycles = 0
	r.Tick()
	if r.Failed() != "" {
		t.Fatalf("failed: %s", r.Failed())
	}
	if !strings.Contains(strings.Join(h.events, "\n"), "nrf24 rx 0 DE AD") {
		t.Fatalf("events = %v", h.events)
	}
	h.cycles = 150_000
	h.nrf.TX = 1
	h.nrf.LastTX = []byte{0xAA}
	r.Tick()
	if !r.Done() {
		t.Fatalf("runner not done: %+v", r.State())
	}

	// Without a radio the step fails instead of silently doing nothing.
	h2 := newFakeHost()
	r2 := New(h2, testGeometry(), steps)
	r2.Tick()
	if !strings.Contains(r2.Failed(), "no nRF24") {
		t.Fatalf("failed = %q", r2.Failed())
	}
}

func TestNRF24DSL(t *testing.T) {
	specs := []string{
		"nrf24:rx,pipe=1,data=DE AD",
		"nrf24:ack,on=false",
		"nrf24:ack,on=true,data=AA BB",
		"wait-nrf24:tx=1,timeout=20ms",
		"assert-nrf24:rx=1,rx-payload=DE AD",
	}
	steps, err := ParseDSL(specs)
	if err != nil {
		t.Fatalf("ParseDSL: %v", err)
	}
	if steps[0].Kind != KindNRF24 || steps[0].Pipe != 1 || len(steps[0].Data) != 2 {
		t.Fatalf("rx = %+v", steps[0])
	}
	if steps[1].Enabled || !steps[2].Enabled || len(steps[2].Data) != 2 {
		t.Fatalf("ack = %+v / %+v", steps[1], steps[2])
	}
	if steps[3].TXCount != 1 || steps[3].Timeout == 0 || steps[4].RXCount != 1 {
		t.Fatalf("gate/assert = %+v / %+v", steps[3], steps[4])
	}
	round, err := ParseDSL([]string{
		FormatDSL(steps[0]), FormatDSL(steps[1]), FormatDSL(steps[3]), FormatDSL(steps[4]),
	})
	if err != nil {
		t.Fatalf("round trip: %v", err)
	}
	if len(round[0].Data) != 2 || round[3].RXPayload[0] != 0xDE {
		t.Fatalf("round trip = %+v", round)
	}
}

func TestRunnerNRF24AssertExact(t *testing.T) {
	steps := parseStepsYAML(t, "steps:\n  - assert_nrf24: { tx: 1, failed: 0 }\n")
	steps, err := Compile(steps, nil, testGeometry(), testInputs())
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	h := newFakeHost()
	h.nrf = NRF24Status{Present: true, TX: 1, Failed: 1}
	r := New(h, testGeometry(), steps)
	r.Tick()
	if r.Failed() == "" || !strings.Contains(r.Failed(), "failed=1, want 0") {
		t.Fatalf("failed = %q", r.Failed())
	}

	h2 := newFakeHost()
	h2.nrf = NRF24Status{Present: true, TX: 1}
	r2 := New(h2, testGeometry(), steps)
	r2.Tick()
	if r2.Failed() != "" {
		t.Fatalf("exact counts rejected: %s", r2.Failed())
	}
}
