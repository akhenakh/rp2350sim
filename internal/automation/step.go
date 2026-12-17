package automation

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/akhenakh/rp2350sim/internal/faultinj"
	"github.com/akhenakh/rp2350sim/internal/trap"
)

// Kind is one scripted action.
type Kind int

const (
	KindWait Kind = iota
	KindWaitConsole
	KindWaitFrame
	KindWaitPixels
	KindWaitPixel
	KindTap
	KindDrag
	KindPress
	KindRelease
	KindButton
	KindSwitch
	KindEncoder
	KindADC
	KindBootsel
	KindConsole
	KindScreenshot
	KindAssertConsole
	KindAssertPixel
	KindAssertPin
	KindLog
	KindNRF24
	KindWaitNRF24
	KindAssertNRF24
	KindFault
	KindTrap
)

var kindNames = map[Kind]string{
	KindWait:          "wait",
	KindWaitConsole:   "wait_console",
	KindWaitFrame:     "wait_frame",
	KindWaitPixels:    "wait_pixels",
	KindWaitPixel:     "wait_pixel",
	KindTap:           "tap",
	KindDrag:          "drag",
	KindPress:         "press",
	KindRelease:       "release",
	KindButton:        "button",
	KindSwitch:        "switch",
	KindEncoder:       "encoder",
	KindADC:           "adc",
	KindBootsel:       "bootsel",
	KindConsole:       "console",
	KindScreenshot:    "screenshot",
	KindAssertConsole: "assert_console",
	KindAssertPixel:   "assert_pixel",
	KindAssertPin:     "assert_pin",
	KindLog:           "log",
	KindNRF24:         "nrf24",
	KindWaitNRF24:     "wait_nrf24",
	KindAssertNRF24:   "assert_nrf24",
	KindFault:         "fault",
	KindTrap:          "trap",
}

// String returns the YAML key for the action.
func (k Kind) String() string {
	if s, ok := kindNames[k]; ok {
		return s
	}
	return "unknown"
}

// Point is a touch position: a target id, an "x,y" pair, or a native panel
// coordinate when Native is set.
type Point struct {
	Target string
	X, Y   int
	Native bool
}

// PixelCheck compares one logical display pixel against an RGB colour.
type PixelCheck struct {
	X, Y      int
	R, G, B   uint8
	Tolerance int
	Timeout   time.Duration
}

// Step is one scripted action. Only the fields for its Kind are used.
type Step struct {
	Kind Kind

	// Timing and gates.
	Wait    time.Duration
	Timeout time.Duration
	Text    string
	Count   uint64
	Pixel   PixelCheck
	Pin     int
	Level   bool

	// Touch.
	Point    Point
	To       Point
	Hold     time.Duration
	Duration time.Duration
	Gesture  byte

	// Board controls.
	Input    string
	On       bool
	Volts    float64
	Steps    int
	Interval time.Duration

	// Files and output.
	Path string

	// Scripted radio. Op selects "rx" (inject a packet) or "ack" (configure
	// the peer); Pipe is 0..5. The counters gate the waiting/assertion forms.
	Op        string
	Pipe      int
	Data      []byte
	Enabled   bool
	TXCount   uint64
	RXCount   uint64
	FailCount uint64
	TXSet     bool
	RXSet     bool
	FailSet   bool
	TXPayload []byte
	RXPayload []byte

	// Fault is the CPU trigger armed by a KindFault step.
	Fault faultinj.Spec
	// Trap is the sentinel address armed by a KindTrap step.
	Trap trap.Spec
}

// Verb returns a compact label used by the UI progress line.
func (s Step) Verb() string {
	switch s.Kind {
	case KindTap:
		if s.Point.Target != "" {
			return "tap " + s.Point.Target
		}
		return fmt.Sprintf("tap %d,%d", s.Point.X, s.Point.Y)
	case KindDrag:
		return "drag"
	case KindWaitConsole, KindAssertConsole:
		return s.Kind.String() + " " + strconv.Quote(s.Text)
	case KindWait, KindWaitFrame, KindWaitPixels, KindWaitPixel:
		return s.Kind.String()
	case KindPress, KindRelease, KindSwitch, KindButton, KindBootsel:
		return s.Kind.String() + " " + s.Input
	case KindNRF24:
		if s.Op == "ack" {
			if len(s.Data) > 0 {
				return "nrf24 ack payload"
			}
			if s.Enabled {
				return "nrf24 ack on"
			}
			return "nrf24 ack off"
		}
		return fmt.Sprintf("nrf24 rx pipe %d % X", s.Pipe, s.Data)
	case KindFault:
		return "fault " + s.Fault.KV()
	case KindTrap:
		return "trap " + s.Trap.KV()
	default:
		return s.Kind.String()
	}
}

// Gesture identifiers reported by the CST816D gesture register.
const (
	GestureNone   byte = 0x00
	GestureUp     byte = 0x01
	GestureDown   byte = 0x02
	GestureLeft   byte = 0x03
	GestureRight  byte = 0x04
	GestureClick  byte = 0x05
	GestureDouble byte = 0x0b
	GestureLong   byte = 0x0c
)

// ParseGesture maps a script gesture name to its controller code.
func ParseGesture(name string) (byte, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "none", "off":
		return GestureNone, nil
	case "up":
		return GestureUp, nil
	case "down":
		return GestureDown, nil
	case "left":
		return GestureLeft, nil
	case "right":
		return GestureRight, nil
	case "click", "tap", "single":
		return GestureClick, nil
	case "double", "double-click", "dblclick":
		return GestureDouble, nil
	case "long", "long-press", "hold":
		return GestureLong, nil
	}
	return 0, fmt.Errorf("unknown gesture %q", name)
}

// ParseDuration accepts a Go duration ("150ms", "1.5s") or a bare number of
// milliseconds, which is what short scripts usually write.
func ParseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return time.Duration(n) * time.Millisecond, nil
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, fmt.Errorf("invalid duration %q", s)
		}
		return time.Duration(f * float64(time.Millisecond)), nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q", s)
	}
	return d, nil
}

// FormatDuration is the canonical compact form used by recordings.
func FormatDuration(d time.Duration) string {
	if d == 0 {
		return "0ms"
	}
	if d%time.Millisecond == 0 {
		return fmt.Sprintf("%dms", d/time.Millisecond)
	}
	return d.String()
}

// parseFiniteFloat parses a scripted number and rejects NaN/Inf, which
// strconv accepts but which cannot be clamped or scheduled meaningfully.
func parseFiniteFloat(s string) (float64, error) {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, fmt.Errorf("not a finite number")
	}
	return v, nil
}

// UnmarshalYAML decodes one step mapping. A step contains exactly one action
// key; its value may be a scalar shorthand or a mapping with options.
func (s *Step) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("step must be a mapping such as '- wait: 100ms'")
	}
	if len(node.Content) != 2 {
		return fmt.Errorf("step must contain exactly one action")
	}
	key := strings.ToLower(strings.TrimSpace(node.Content[0].Value))
	value := node.Content[1]
	var err error
	switch key {
	case "wait", "delay", "sleep":
		s.Kind = KindWait
		s.Wait, err = scalarDuration(value)
	case "wait_console", "wait-console", "expect":
		s.Kind = KindWaitConsole
		err = s.decodeTextGate(value)
	case "wait_frame", "wait_frames", "wait-draws":
		s.Kind = KindWaitFrame
		s.Count, err = scalarUint(value)
	case "wait_pixels":
		s.Kind = KindWaitPixels
		s.Count, err = scalarUint(value)
	case "wait_pixel", "wait-pixel":
		s.Kind = KindWaitPixel
		err = s.decodePixel(value, true)
	case "tap", "click", "touch":
		s.Kind = KindTap
		err = s.decodeTap(value)
	case "drag", "swipe":
		s.Kind = KindDrag
		err = s.decodeDrag(value)
	case "press", "down":
		s.Kind = KindPress
		err = s.decodeInput(value)
	case "release", "up":
		s.Kind = KindRelease
		err = s.decodeInput(value)
	case "button":
		s.Kind = KindButton
		err = s.decodeInput(value)
	case "switch", "toggle":
		s.Kind = KindSwitch
		err = s.decodeSwitch(value)
	case "encoder", "turn":
		s.Kind = KindEncoder
		err = s.decodeEncoder(value)
	case "adc", "pot":
		s.Kind = KindADC
		err = s.decodeADC(value)
	case "bootsel", "boot":
		s.Kind = KindBootsel
		err = s.decodeBootsel(value)
	case "console", "type", "send":
		s.Kind = KindConsole
		s.Text, err = scalarText(value)
	case "screenshot", "snapshot", "png":
		s.Kind = KindScreenshot
		s.Path, err = scalarText(value)
	case "assert_console", "assert-console":
		s.Kind = KindAssertConsole
		err = s.decodeTextGate(value)
	case "assert_pixel", "assert-pixel":
		s.Kind = KindAssertPixel
		err = s.decodePixel(value, false)
	case "assert_pin", "assert-pin":
		s.Kind = KindAssertPin
		err = s.decodePin(value)
	case "log", "note":
		s.Kind = KindLog
		s.Text, err = scalarText(value)
	case "nrf24", "radio":
		s.Kind = KindNRF24
		err = s.decodeNRF24(value)
	case "wait_nrf24", "wait-nrf24":
		s.Kind = KindWaitNRF24
		err = s.decodeNRF24Gate(value, false)
	case "assert_nrf24", "assert-nrf24":
		s.Kind = KindAssertNRF24
		err = s.decodeNRF24Gate(value, true)
	case "fault":
		s.Kind = KindFault
		err = s.decodeFault(value)
	case "trap", "arm_trap", "arm-trap":
		s.Kind = KindTrap
		err = s.decodeTrap(value)
	default:
		return fmt.Errorf("unknown step %q", key)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", key, err)
	}
	return nil
}

func (s *Step) decodeFault(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		f, err := faultinj.ParseKV(node.Value)
		if err != nil {
			return err
		}
		s.Fault = f
		return nil
	}
	var f faultinj.Spec
	if err := node.Decode(&f); err != nil {
		return err
	}
	s.Fault = f
	return nil
}

func (s *Step) decodeTrap(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		t, err := trap.ParseKV(node.Value)
		if err != nil {
			return err
		}
		s.Trap = t
		return nil
	}
	var t trap.Spec
	if err := node.Decode(&t); err != nil {
		return err
	}
	s.Trap = t
	return nil
}

func (s *Step) decodeTextGate(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		s.Text = node.Value
		return nil
	}
	fields, err := mappingFields(node)
	if err != nil {
		return err
	}
	if n := firstField(fields, "text", "value", "console"); n != nil {
		s.Text = n.Value
	} else {
		return fmt.Errorf("missing text")
	}
	if n := fields["timeout"]; n != nil {
		if s.Timeout, err = parseDurationValue(n.Value); err != nil {
			return err
		}
	}
	return nil
}

func (s *Step) decodePixel(node *yaml.Node, timed bool) error {
	fields, err := mappingFields(node)
	if err != nil {
		return err
	}
	x, err := fieldInt(fields, "x")
	if err != nil {
		return err
	}
	y, err := fieldInt(fields, "y")
	if err != nil {
		return err
	}
	if x == nil || y == nil {
		return fmt.Errorf("pixel needs x and y")
	}
	p := PixelCheck{X: *x, Y: *y, Tolerance: 8}
	if n := firstField(fields, "color", "colour"); n != nil {
		p.R, p.G, p.B, err = parseColor(n.Value)
		if err != nil {
			return err
		}
	} else {
		return fmt.Errorf("pixel needs a color")
	}
	if n := fields["tolerance"]; n != nil {
		v, convErr := strconv.Atoi(strings.TrimSpace(n.Value))
		if convErr != nil || v < 0 || v > 255 {
			return fmt.Errorf("tolerance must be 0..255")
		}
		p.Tolerance = v
	}
	if timed {
		if n := firstField(fields, "timeout", "wait"); n != nil {
			if p.Timeout, err = parseDurationValue(n.Value); err != nil {
				return err
			}
		}
	}
	s.Pixel = p
	return nil
}

func (s *Step) decodeTap(node *yaml.Node) error {
	s.Hold = 80 * time.Millisecond
	if node.Kind == yaml.ScalarNode {
		p, err := ParsePoint(node.Value)
		if err != nil {
			return err
		}
		s.Point = p
		return nil
	}
	fields, err := mappingFields(node)
	if err != nil {
		return err
	}
	p, err := pointFromFields(fields)
	if err != nil {
		return err
	}
	s.Point = p
	if n := fields["hold"]; n != nil {
		if s.Hold, err = parseDurationValue(n.Value); err != nil {
			return err
		}
	}
	if n := fields["gesture"]; n != nil {
		if s.Gesture, err = ParseGesture(n.Value); err != nil {
			return err
		}
	}
	return nil
}

func (s *Step) decodeDrag(node *yaml.Node) error {
	s.Duration = 200 * time.Millisecond
	fields, err := mappingFields(node)
	if err != nil {
		return err
	}
	fromNode := firstField(fields, "from", "start", "a")
	toNode := firstField(fields, "to", "end", "b")
	if fromNode == nil || toNode == nil {
		return fmt.Errorf("drag needs from and to")
	}
	if s.Point, err = ParsePoint(fromNode.Value); err != nil {
		return err
	}
	if s.To, err = ParsePoint(toNode.Value); err != nil {
		return err
	}
	if n := firstField(fields, "duration", "dur"); n != nil {
		if s.Duration, err = parseDurationValue(n.Value); err != nil {
			return err
		}
	}
	if n := firstField(fields, "interval", "step", "every"); n != nil {
		if s.Interval, err = parseDurationValue(n.Value); err != nil {
			return err
		}
	}
	if n := fields["gesture"]; n != nil {
		if s.Gesture, err = ParseGesture(n.Value); err != nil {
			return err
		}
	}
	return nil
}

// decodeInput handles press/release/button values: "id" or
// {id: id, hold: 100ms}.
func (s *Step) decodeInput(node *yaml.Node) error {
	s.Hold = 80 * time.Millisecond
	if node.Kind == yaml.ScalarNode {
		s.Input = strings.TrimSpace(node.Value)
		return requireInput(s.Input)
	}
	fields, err := mappingFields(node)
	if err != nil {
		return err
	}
	n := firstField(fields, "id", "input", "name")
	if n == nil {
		return fmt.Errorf("missing id")
	}
	s.Input = strings.TrimSpace(n.Value)
	if n := fields["hold"]; n != nil {
		if s.Hold, err = parseDurationValue(n.Value); err != nil {
			return err
		}
	}
	return requireInput(s.Input)
}

func (s *Step) decodeSwitch(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		id, val, ok := strings.Cut(node.Value, "=")
		if !ok {
			return fmt.Errorf("expected id=on|off")
		}
		on, err := parseOnOff(val)
		if err != nil {
			return err
		}
		s.Input, s.On = strings.TrimSpace(id), on
		return requireInput(s.Input)
	}
	fields, err := mappingFields(node)
	if err != nil {
		return err
	}
	n := firstField(fields, "id", "input", "name")
	if n == nil {
		return fmt.Errorf("missing id")
	}
	s.Input = strings.TrimSpace(n.Value)
	on := firstField(fields, "on", "closed", "value")
	if on == nil {
		return fmt.Errorf("missing on")
	}
	if s.On, err = parseOnOff(on.Value); err != nil {
		return err
	}
	return requireInput(s.Input)
}

func (s *Step) decodeEncoder(node *yaml.Node) error {
	s.Interval = 5 * time.Millisecond
	if node.Kind == yaml.ScalarNode {
		id, val, ok := strings.Cut(node.Value, "=")
		if !ok {
			return fmt.Errorf("expected id=steps")
		}
		n, err := strconv.Atoi(strings.TrimSpace(val))
		if err != nil {
			return fmt.Errorf("steps must be an integer")
		}
		s.Input, s.Steps = strings.TrimSpace(id), n
		return requireInput(s.Input)
	}
	fields, err := mappingFields(node)
	if err != nil {
		return err
	}
	n := firstField(fields, "id", "input", "name")
	if n == nil {
		return fmt.Errorf("missing id")
	}
	s.Input = strings.TrimSpace(n.Value)
	steps, err := fieldInt(fields, "steps", "detents", "count", "n")
	if err != nil {
		return err
	}
	if steps == nil {
		return fmt.Errorf("missing steps")
	}
	s.Steps = *steps
	if n := firstField(fields, "interval", "step", "every"); n != nil {
		if s.Interval, err = parseDurationValue(n.Value); err != nil {
			return err
		}
	}
	return requireInput(s.Input)
}

func (s *Step) decodeADC(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		id, val, ok := strings.Cut(node.Value, "=")
		if !ok {
			return fmt.Errorf("expected id=volts")
		}
		v, err := parseFiniteFloat(val)
		if err != nil {
			return fmt.Errorf("volts must be a finite number")
		}
		s.Input, s.Volts = strings.TrimSpace(id), v
		return requireInput(s.Input)
	}
	fields, err := mappingFields(node)
	if err != nil {
		return err
	}
	n := firstField(fields, "id", "input", "name")
	if n == nil {
		return fmt.Errorf("missing id")
	}
	s.Input = strings.TrimSpace(n.Value)
	if n := firstField(fields, "volts", "voltage", "value"); n == nil {
		return fmt.Errorf("missing volts")
	} else {
		v, convErr := parseFiniteFloat(n.Value)
		if convErr != nil {
			return fmt.Errorf("volts must be a finite number")
		}
		s.Volts = v
	}
	return requireInput(s.Input)
}

func (s *Step) decodeNRF24(node *yaml.Node) error {
	fields, err := mappingFields(node)
	if err != nil {
		return err
	}
	opNode := firstField(fields, "op", "action")
	if opNode == nil {
		return fmt.Errorf("missing op (rx or ack)")
	}
	s.Op = strings.ToLower(strings.TrimSpace(opNode.Value))
	if p := firstField(fields, "pipe"); p != nil {
		s.Pipe, err = strconv.Atoi(strings.TrimSpace(p.Value))
		if err != nil {
			return fmt.Errorf("pipe must be an integer")
		}
	}
	switch s.Op {
	case "rx", "inject":
		s.Op = "rx"
		data := firstField(fields, "data", "payload")
		if data == nil {
			return fmt.Errorf("rx needs data")
		}
		if s.Data, err = parseHexBytes(data.Value); err != nil {
			return err
		}
		if len(s.Data) == 0 || len(s.Data) > 32 {
			return fmt.Errorf("rx data must be 1..32 bytes")
		}
		if s.Pipe < 0 || s.Pipe > 5 {
			return fmt.Errorf("pipe must be 0..5")
		}
	case "ack":
		s.Enabled = true
		if en := firstField(fields, "enabled", "on"); en != nil {
			if s.Enabled, err = parseOnOff(en.Value); err != nil {
				return err
			}
		}
		if data := firstField(fields, "data", "payload"); data != nil {
			if s.Data, err = parseHexBytes(data.Value); err != nil {
				return err
			}
			if len(s.Data) > 32 {
				return fmt.Errorf("ack payload must be at most 32 bytes")
			}
		}
	default:
		return fmt.Errorf("unknown op %q (want rx or ack)", s.Op)
	}
	return nil
}

func (s *Step) decodeNRF24Gate(node *yaml.Node, assertion bool) error {
	fields, err := mappingFields(node)
	if err != nil {
		return err
	}
	tx := firstField(fields, "tx", "tx_count")
	rx := firstField(fields, "rx", "rx_count")
	failed := firstField(fields, "failed", "max_rt", "fail_count")
	s.TXSet, s.RXSet, s.FailSet = tx != nil, rx != nil, failed != nil
	s.TXCount, err = fieldUint(fields, "tx", "tx_count")
	if err != nil {
		return err
	}
	s.RXCount, err = fieldUint(fields, "rx", "rx_count")
	if err != nil {
		return err
	}
	s.FailCount, err = fieldUint(fields, "failed", "max_rt", "fail_count")
	if err != nil {
		return err
	}
	if data := firstField(fields, "tx_payload", "last_tx"); data != nil {
		if s.TXPayload, err = parseHexBytes(data.Value); err != nil {
			return err
		}
	}
	if data := firstField(fields, "rx_payload", "last_rx"); data != nil {
		if s.RXPayload, err = parseHexBytes(data.Value); err != nil {
			return err
		}
	}
	if t := firstField(fields, "timeout", "wait"); t != nil {
		if s.Timeout, err = parseDurationValue(t.Value); err != nil {
			return err
		}
	}
	if !s.TXSet && !s.RXSet && !s.FailSet &&
		len(s.TXPayload) == 0 && len(s.RXPayload) == 0 {
		if assertion {
			return fmt.Errorf("assertion needs a counter or payload")
		}
		return fmt.Errorf("gate needs a counter")
	}
	if !assertion && (len(s.TXPayload) > 0 || len(s.RXPayload) > 0) {
		return fmt.Errorf("payload checks only apply to assert_nrf24")
	}
	return nil
}

func fieldUint(fields map[string]*yaml.Node, names ...string) (uint64, error) {
	n := firstField(fields, names...)
	if n == nil {
		return 0, nil
	}
	v, err := strconv.ParseUint(strings.TrimSpace(n.Value), 0, 64)
	if err != nil {
		return 0, fmt.Errorf("%s must be an unsigned integer", names[0])
	}
	return v, nil
}

func parseHexBytes(s string) ([]byte, error) {
	clean := strings.NewReplacer(
		"0x", "", "0X", "", " ", "", "\t", "", ",", "", ":", "", "_", "", "-", "",
	).Replace(strings.TrimSpace(s))
	if clean == "" {
		return nil, nil
	}
	if len(clean)%2 != 0 {
		return nil, fmt.Errorf("hex payload needs an even number of digits")
	}
	out := make([]byte, len(clean)/2)
	for i := range out {
		v, err := strconv.ParseUint(clean[i*2:i*2+2], 16, 8)
		if err != nil {
			return nil, fmt.Errorf("hex payload has an invalid byte")
		}
		out[i] = byte(v)
	}
	return out, nil
}

func (s *Step) decodeBootsel(node *yaml.Node) error {
	s.Input = "bootsel"
	s.Hold = 200 * time.Millisecond
	if node.Kind == yaml.ScalarNode {
		v := strings.TrimSpace(node.Value)
		if strings.Contains(v, "=") {
			_, val, _ := strings.Cut(v, "=")
			v = val
		}
		switch strings.ToLower(v) {
		case "on", "down", "press", "pressed", "held", "true", "1":
			s.On, s.Hold = true, 0
			return nil
		case "off", "up", "release", "released", "false", "0":
			s.On, s.Hold = false, 0
			return nil
		}
		d, err := ParseDuration(v)
		if err != nil {
			return err
		}
		s.On, s.Hold = true, d
		return nil
	}
	fields, err := mappingFields(node)
	if err != nil {
		return err
	}
	if on := firstField(fields, "on", "down", "value"); on != nil {
		if s.On, err = parseOnOff(on.Value); err != nil {
			return err
		}
		if s.On {
			s.Hold = 0
		}
	} else {
		s.On = true
	}
	if n := fields["hold"]; n != nil {
		if s.Hold, err = parseDurationValue(n.Value); err != nil {
			return err
		}
		if s.Hold > 0 {
			s.On = true
		}
	}
	return nil
}

func (s *Step) decodePin(node *yaml.Node) error {
	fields, err := mappingFields(node)
	if err != nil {
		return err
	}
	pin, err := fieldInt(fields, "pin", "gpio")
	if err != nil {
		return err
	}
	if pin == nil {
		return fmt.Errorf("missing pin")
	}
	s.Pin = *pin
	lvl := firstField(fields, "level", "value")
	if lvl == nil {
		return fmt.Errorf("missing level")
	}
	s.Level, err = parseLevel(lvl.Value)
	return err
}

func requireInput(id string) error {
	if id == "" {
		return fmt.Errorf("missing input id")
	}
	return nil
}

func parseOnOff(v string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "on", "1", "true", "press", "pressed", "down", "closed", "high":
		return true, nil
	case "off", "0", "false", "release", "released", "up", "open", "low":
		return false, nil
	}
	return false, fmt.Errorf("expected on or off, got %q", v)
}

func parseLevel(v string) (bool, error) {
	return parseOnOff(v)
}

// ParsePoint parses "target-id", "x,y" or "native:x,y".
func ParsePoint(s string) (Point, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Point{}, fmt.Errorf("empty point")
	}
	p := Point{Native: false}
	if rest, ok := strings.CutPrefix(s, "native:"); ok {
		p.Native = true
		s = strings.TrimSpace(rest)
	}
	xStr, yStr, ok := strings.Cut(s, ",")
	if !ok {
		if _, err := strconv.Atoi(s); err == nil {
			return Point{}, fmt.Errorf("point %q needs x,y", s)
		}
		p.Target = s
		return p, nil
	}
	x, err := strconv.Atoi(strings.TrimSpace(xStr))
	if err != nil {
		return Point{}, fmt.Errorf("point x %q is not an integer", xStr)
	}
	y, err := strconv.Atoi(strings.TrimSpace(yStr))
	if err != nil {
		return Point{}, fmt.Errorf("point y %q is not an integer", yStr)
	}
	p.X, p.Y = x, y
	return p, nil
}

func parseColor(s string) (r, g, b uint8, err error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "#")
	s = strings.TrimPrefix(s, "0x")
	s = strings.TrimPrefix(s, "0X")
	switch len(s) {
	case 3:
		s = string([]byte{s[0], s[0], s[1], s[1], s[2], s[2]})
	case 6:
	default:
		return 0, 0, 0, fmt.Errorf("color %q must be #rgb or #rrggbb", s)
	}
	v, convErr := strconv.ParseUint(s, 16, 32)
	if convErr != nil {
		return 0, 0, 0, fmt.Errorf("color %q is not hexadecimal", s)
	}
	return uint8(v >> 16), uint8(v >> 8), uint8(v), nil
}

func mappingFields(node *yaml.Node) (map[string]*yaml.Node, error) {
	if node.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("expected a mapping")
	}
	out := make(map[string]*yaml.Node, len(node.Content)/2)
	for i := 0; i+1 < len(node.Content); i += 2 {
		out[strings.ToLower(node.Content[i].Value)] = node.Content[i+1]
	}
	return out, nil
}

func firstField(fields map[string]*yaml.Node, names ...string) *yaml.Node {
	for _, name := range names {
		if n := fields[name]; n != nil {
			return n
		}
	}
	return nil
}

func fieldInt(fields map[string]*yaml.Node, names ...string) (*int, error) {
	n := firstField(fields, names...)
	if n == nil {
		return nil, nil
	}
	v, err := strconv.Atoi(strings.TrimSpace(n.Value))
	if err != nil {
		return nil, fmt.Errorf("%s must be an integer", names[0])
	}
	return &v, nil
}

func pointFromFields(fields map[string]*yaml.Node) (Point, error) {
	if n := firstField(fields, "target", "id"); n != nil {
		return Point{Target: strings.TrimSpace(n.Value)}, nil
	}
	if n := firstField(fields, "at", "point"); n != nil {
		return ParsePoint(n.Value)
	}
	xn := fields["x"]
	yn := fields["y"]
	if xn == nil || yn == nil {
		return Point{}, fmt.Errorf("tap needs a target or x and y")
	}
	x, err := strconv.Atoi(strings.TrimSpace(xn.Value))
	if err != nil {
		return Point{}, fmt.Errorf("x must be an integer")
	}
	y, err := strconv.Atoi(strings.TrimSpace(yn.Value))
	if err != nil {
		return Point{}, fmt.Errorf("y must be an integer")
	}
	p := Point{X: x, Y: y}
	if n := fields["native"]; n != nil {
		p.Native, _ = parseOnOff(n.Value)
	}
	return p, nil
}

func scalarText(node *yaml.Node) (string, error) {
	if node.Kind != yaml.ScalarNode {
		return "", fmt.Errorf("expected a string")
	}
	return node.Value, nil
}

func scalarDuration(node *yaml.Node) (time.Duration, error) {
	if node.Kind == yaml.SequenceNode {
		return 0, fmt.Errorf("expected a duration")
	}
	return parseDurationValue(node.Value)
}

func scalarUint(node *yaml.Node) (uint64, error) {
	v, err := strconv.ParseUint(strings.TrimSpace(node.Value), 0, 64)
	if err != nil {
		return 0, fmt.Errorf("expected an integer")
	}
	return v, nil
}

func parseDurationValue(s string) (time.Duration, error) {
	return ParseDuration(s)
}

// MarshalYAML emits the canonical one-key mapping, which round-trips through
// UnmarshalYAML.
func (s Step) MarshalYAML() (any, error) {
	return mappingNode(s.Kind.String(), s.yamlValue()), nil
}

func (s Step) yamlValue() any {
	switch s.Kind {
	case KindWait:
		return FormatDuration(s.Wait)
	case KindWaitConsole, KindAssertConsole:
		if s.Timeout > 0 {
			return mappingNode("text", s.Text, "timeout", FormatDuration(s.Timeout))
		}
		return s.Text
	case KindWaitFrame, KindWaitPixels:
		return s.Count
	case KindWaitPixel, KindAssertPixel:
		kv := []any{"x", s.Pixel.X, "y", s.Pixel.Y,
			"color", fmt.Sprintf("#%02x%02x%02x", s.Pixel.R, s.Pixel.G, s.Pixel.B)}
		if s.Pixel.Tolerance != 8 {
			kv = append(kv, "tolerance", s.Pixel.Tolerance)
		}
		if s.Kind == KindWaitPixel && s.Pixel.Timeout > 0 {
			kv = append(kv, "timeout", FormatDuration(s.Pixel.Timeout))
		}
		return mappingNode(kv...)
	case KindTap:
		kv := []any{}
		if s.Point.Target != "" {
			kv = append(kv, "target", s.Point.Target)
		} else if s.Point.Native {
			kv = append(kv, "x", s.Point.X, "y", s.Point.Y, "native", true)
		} else {
			kv = append(kv, "x", s.Point.X, "y", s.Point.Y)
		}
		if s.Hold != 80*time.Millisecond {
			kv = append(kv, "hold", FormatDuration(s.Hold))
		}
		if s.Gesture != GestureNone {
			kv = append(kv, "gesture", gestureName(s.Gesture))
		}
		return mappingNode(kv...)
	case KindDrag:
		kv := []any{"from", pointText(s.Point), "to", pointText(s.To)}
		if s.Duration != 200*time.Millisecond {
			kv = append(kv, "duration", FormatDuration(s.Duration))
		}
		if s.Interval > 0 {
			kv = append(kv, "interval", FormatDuration(s.Interval))
		}
		if s.Gesture != GestureNone {
			kv = append(kv, "gesture", gestureName(s.Gesture))
		}
		return mappingNode(kv...)
	case KindPress, KindRelease:
		return s.Input
	case KindButton:
		kv := []any{"id", s.Input}
		if s.Hold != 80*time.Millisecond {
			kv = append(kv, "hold", FormatDuration(s.Hold))
		}
		return mappingNode(kv...)
	case KindSwitch:
		return mappingNode("id", s.Input, "on", s.On)
	case KindEncoder:
		kv := []any{"id", s.Input, "steps", s.Steps}
		if s.Interval != 5*time.Millisecond {
			kv = append(kv, "interval", FormatDuration(s.Interval))
		}
		return mappingNode(kv...)
	case KindADC:
		return mappingNode("id", s.Input, "volts", s.Volts)
	case KindBootsel:
		if s.Hold > 0 {
			return mappingNode("hold", FormatDuration(s.Hold))
		}
		return s.On
	case KindNRF24:
		kv := []any{"op", s.Op}
		if s.Op == "rx" {
			kv = append(kv, "pipe", s.Pipe, "data", fmt.Sprintf("% x", s.Data))
			return mappingNode(kv...)
		}
		kv = append(kv, "enabled", s.Enabled)
		if len(s.Data) > 0 {
			kv = append(kv, "data", fmt.Sprintf("% x", s.Data))
		}
		return mappingNode(kv...)
	case KindWaitNRF24, KindAssertNRF24:
		kv := []any{}
		if s.TXSet {
			kv = append(kv, "tx", s.TXCount)
		}
		if s.RXSet {
			kv = append(kv, "rx", s.RXCount)
		}
		if s.FailSet {
			kv = append(kv, "failed", s.FailCount)
		}
		if len(s.TXPayload) > 0 {
			kv = append(kv, "tx_payload", fmt.Sprintf("% x", s.TXPayload))
		}
		if len(s.RXPayload) > 0 {
			kv = append(kv, "rx_payload", fmt.Sprintf("% x", s.RXPayload))
		}
		if s.Kind == KindWaitNRF24 && s.Timeout > 0 {
			kv = append(kv, "timeout", FormatDuration(s.Timeout))
		}
		return mappingNode(kv...)
	case KindFault:
		return s.Fault.YAMLNode()
	case KindTrap:
		return s.Trap.YAMLNode()
	case KindConsole, KindLog, KindScreenshot, KindAssertPin:
		if s.Kind == KindAssertPin {
			level := "low"
			if s.Level {
				level = "high"
			}
			return mappingNode("pin", s.Pin, "level", level)
		}
		if s.Kind == KindScreenshot {
			return s.Path
		}
		return s.Text
	}
	return s.Text
}

func gestureName(g byte) string {
	switch g {
	case GestureUp:
		return "up"
	case GestureDown:
		return "down"
	case GestureLeft:
		return "left"
	case GestureRight:
		return "right"
	case GestureClick:
		return "click"
	case GestureDouble:
		return "double"
	case GestureLong:
		return "long"
	}
	return "none"
}

func pointText(p Point) string {
	if p.Target != "" {
		return p.Target
	}
	prefix := ""
	if p.Native {
		prefix = "native:"
	}
	return fmt.Sprintf("%s%d,%d", prefix, p.X, p.Y)
}

func mappingNode(kv ...any) *yaml.Node {
	node := &yaml.Node{Kind: yaml.MappingNode}
	for i := 0; i+1 < len(kv); i += 2 {
		key := &yaml.Node{Kind: yaml.ScalarNode, Value: fmt.Sprint(kv[i])}
		value := &yaml.Node{Kind: yaml.ScalarNode}
		switch v := kv[i+1].(type) {
		case *yaml.Node:
			value = v
		case bool:
			value.Tag = "!!bool"
			value.Value = strconv.FormatBool(v)
		case int:
			value.Tag = "!!int"
			value.Value = strconv.Itoa(v)
		case int64:
			value.Tag = "!!int"
			value.Value = strconv.FormatInt(v, 10)
		case uint64:
			value.Tag = "!!int"
			value.Value = strconv.FormatUint(v, 10)
		case float64:
			value.Tag = "!!float"
			value.Value = strconv.FormatFloat(v, 'g', -1, 64)
		default:
			value.Tag = "!!str"
			value.Value = fmt.Sprint(v)
		}
		node.Content = append(node.Content, key, value)
	}
	return node
}
