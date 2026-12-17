package automation

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/akhenakh/rp2350sim/internal/faultinj"
	"github.com/akhenakh/rp2350sim/internal/trap"
)

// ParseDSL parses the repeatable command-line form used by -do and the UI
// recorder: "tap:e2,hold=100ms", "swipe:240,120->40,120,dur=150ms".
func ParseDSL(specs []string) ([]Step, error) {
	out := make([]Step, 0, len(specs))
	for _, spec := range specs {
		spec = strings.TrimSpace(spec)
		if spec == "" {
			continue
		}
		step, err := parseDSLStep(spec)
		if err != nil {
			return nil, fmt.Errorf("%q: %w", spec, err)
		}
		out = append(out, step)
	}
	return out, nil
}

func parseDSLStep(spec string) (Step, error) {
	verb, arg, hasArg := strings.Cut(spec, ":")
	verb = strings.ToLower(strings.TrimSpace(verb))
	verb = strings.ReplaceAll(verb, "_", "-")
	if !hasArg {
		arg = ""
	}
	var s Step
	var err error
	switch verb {
	case "wait", "delay", "sleep":
		s.Kind = KindWait
		s.Wait, err = ParseDuration(arg)
	case "wait-console", "expect":
		s.Kind = KindWaitConsole
		if arg == "" {
			return s, fmt.Errorf("expected text")
		}
		s.Text = arg
	case "wait-frame", "wait-frames", "wait-draws":
		s.Kind = KindWaitFrame
		s.Count, err = strconv.ParseUint(strings.TrimSpace(arg), 0, 64)
	case "wait-pixels":
		s.Kind = KindWaitPixels
		s.Count, err = strconv.ParseUint(strings.TrimSpace(arg), 0, 64)
	case "wait-pixel":
		s.Kind = KindWaitPixel
		err = decodeDSLPixel(&s, arg, true)
	case "tap", "click", "touch":
		s.Kind = KindTap
		err = decodeDSLTap(&s, arg)
	case "swipe", "drag":
		s.Kind = KindDrag
		err = decodeDSLDrag(&s, arg)
	case "press", "down":
		s.Kind = KindPress
		s.Input = strings.TrimSpace(arg)
		err = requireInput(s.Input)
	case "release", "up":
		s.Kind = KindRelease
		s.Input = strings.TrimSpace(arg)
		err = requireInput(s.Input)
	case "button":
		s.Kind = KindButton
		err = decodeDSLInput(&s, arg)
	case "switch", "toggle":
		s.Kind = KindSwitch
		id, val, ok := strings.Cut(arg, "=")
		if !ok {
			return s, fmt.Errorf("expected id=on|off")
		}
		s.Input = strings.TrimSpace(id)
		s.On, err = parseOnOff(val)
	case "encoder", "turn":
		s.Kind = KindEncoder
		id, val, ok := strings.Cut(arg, "=")
		if !ok {
			return s, fmt.Errorf("expected id=steps")
		}
		s.Input = strings.TrimSpace(id)
		s.Steps, err = strconv.Atoi(strings.TrimSpace(val))
	case "adc", "pot":
		s.Kind = KindADC
		id, val, ok := strings.Cut(arg, "=")
		if !ok {
			return s, fmt.Errorf("expected id=volts")
		}
		s.Input = strings.TrimSpace(id)
		s.Volts, err = parseFiniteFloat(val)
		if err != nil {
			err = fmt.Errorf("volts must be a finite number")
		}
	case "bootsel", "boot":
		s.Kind = KindBootsel
		s.Input = "bootsel"
		s.Hold = 200 * time.Millisecond
		err = decodeDSLBootsel(&s, arg)
	case "console", "type", "send":
		s.Kind = KindConsole
		s.Text = Unescape(arg)
	case "screenshot", "snapshot", "png":
		s.Kind = KindScreenshot
		s.Path = arg
	case "assert-console":
		s.Kind = KindAssertConsole
		s.Text = arg
	case "assert-pixel":
		s.Kind = KindAssertPixel
		err = decodeDSLPixel(&s, arg, false)
	case "assert-pin":
		s.Kind = KindAssertPin
		s.Pin, s.Level, err = parseDSLPin(arg)
	case "log", "note":
		s.Kind = KindLog
		s.Text = Unescape(arg)
	case "nrf24", "radio":
		s.Kind = KindNRF24
		err = decodeDSLNRF24(&s, arg)
	case "wait-nrf24":
		s.Kind = KindWaitNRF24
		_, opts := splitArgs(arg)
		err = decodeDSLNRF24Gate(&s, opts, false)
	case "assert-nrf24":
		s.Kind = KindAssertNRF24
		_, opts := splitArgs(arg)
		err = decodeDSLNRF24Gate(&s, opts, true)
	case "fault":
		s.Kind = KindFault
		s.Fault, err = faultinj.ParseKV(arg)
	case "trap", "arm-trap":
		s.Kind = KindTrap
		s.Trap, err = trap.ParseKV(arg)
	default:
		err = fmt.Errorf("unknown action %q", verb)
	}
	if err != nil {
		return s, err
	}
	if s.Kind == KindConsole || s.Kind == KindLog || s.Kind == KindAssertConsole {
		if s.Text == "" {
			return s, fmt.Errorf("expected text")
		}
	}
	return s, nil
}

func decodeDSLNRF24(s *Step, arg string) error {
	pos, opts := splitArgs(arg)
	if len(pos) == 0 {
		return fmt.Errorf("expected rx or ack")
	}
	op := strings.ToLower(pos[0])
	switch op {
	case "rx", "inject":
		s.Op = "rx"
		if v := opts["pipe"]; v != "" {
			n, err := strconv.Atoi(v)
			if err != nil {
				return fmt.Errorf("pipe must be an integer")
			}
			s.Pipe = n
		}
		data := opts["data"]
		if data == "" {
			data = opts["payload"]
		}
		var err error
		if s.Data, err = parseHexBytes(data); err != nil {
			return err
		}
		if len(s.Data) == 0 || len(s.Data) > 32 {
			return fmt.Errorf("rx data must be 1..32 bytes")
		}
		if s.Pipe < 0 || s.Pipe > 5 {
			return fmt.Errorf("pipe must be 0..5")
		}
	case "ack":
		s.Op = "ack"
		s.Enabled = true
		if v := opts["on"]; v != "" {
			var err error
			if s.Enabled, err = parseOnOff(v); err != nil {
				return err
			}
		} else if v := opts["enabled"]; v != "" {
			var err error
			if s.Enabled, err = parseOnOff(v); err != nil {
				return err
			}
		}
		data := opts["data"]
		if data == "" {
			data = opts["payload"]
		}
		if data != "" {
			var err error
			if s.Data, err = parseHexBytes(data); err != nil {
				return err
			}
			if len(s.Data) > 32 {
				return fmt.Errorf("ack payload must be at most 32 bytes")
			}
		}
	default:
		return fmt.Errorf("unknown radio op %q (want rx or ack)", op)
	}
	return nil
}

func decodeDSLNRF24Gate(s *Step, opts map[string]string, assertion bool) error {
	var err error
	_, s.TXSet = opts["tx"]
	_, s.RXSet = opts["rx"]
	_, s.FailSet = opts["failed"]
	if s.TXCount, err = parseUintOption(opts, "tx"); err != nil {
		return err
	}
	if s.RXCount, err = parseUintOption(opts, "rx"); err != nil {
		return err
	}
	if s.FailCount, err = parseUintOption(opts, "failed"); err != nil {
		return err
	}
	if v := opts["timeout"]; v != "" {
		if s.Timeout, err = ParseDuration(v); err != nil {
			return err
		}
	}
	if data := opts["tx-payload"]; data != "" {
		if s.TXPayload, err = parseHexBytes(data); err != nil {
			return err
		}
	}
	if data := opts["rx-payload"]; data != "" {
		if s.RXPayload, err = parseHexBytes(data); err != nil {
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
		return fmt.Errorf("payload checks only apply to assert-nrf24")
	}
	return nil
}

func parseUintOption(opts map[string]string, name string) (uint64, error) {
	v := opts[name]
	if v == "" {
		return 0, nil
	}
	n, err := strconv.ParseUint(strings.TrimSpace(v), 0, 64)
	if err != nil {
		return 0, fmt.Errorf("%s must be an unsigned integer", name)
	}
	return n, nil
}

func decodeDSLTap(s *Step, arg string) error {
	s.Hold = 80 * time.Millisecond
	pos, opts := splitArgs(arg)
	if len(opts) == 0 {
		// A bare target id is the common case.
		p, err := ParsePoint(arg)
		if err != nil {
			return err
		}
		s.Point = p
		return nil
	}
	pointText := strings.Join(pos, ",")
	if pointText == "" {
		return fmt.Errorf("tap needs a target or x,y")
	}
	p, err := ParsePoint(pointText)
	if err != nil {
		return err
	}
	s.Point = p
	if v, ok := opts["native"]; ok {
		if s.Point.Native, err = parseOnOff(v); err != nil {
			return err
		}
	}
	if v := opts["hold"]; v != "" {
		if s.Hold, err = ParseDuration(v); err != nil {
			return err
		}
	}
	if v := opts["gesture"]; v != "" {
		if s.Gesture, err = ParseGesture(v); err != nil {
			return err
		}
	}
	return nil
}

func decodeDSLDrag(s *Step, arg string) error {
	s.Duration = 200 * time.Millisecond
	pos, opts := splitArgs(arg)
	joined := strings.Join(pos, ",")
	fromStr, toStr, ok := strings.Cut(joined, "->")
	if !ok {
		return fmt.Errorf("expected from->to")
	}
	var err error
	if s.Point, err = ParsePoint(fromStr); err != nil {
		return err
	}
	if s.To, err = ParsePoint(toStr); err != nil {
		return err
	}
	if v, ok := opts["native"]; ok {
		native, err := parseOnOff(v)
		if err != nil {
			return err
		}
		s.Point.Native, s.To.Native = native, native
	}
	if v := opts["dur"]; v != "" {
		if s.Duration, err = ParseDuration(v); err != nil {
			return err
		}
	}
	if v := opts["duration"]; v != "" {
		if s.Duration, err = ParseDuration(v); err != nil {
			return err
		}
	}
	if v := opts["interval"]; v != "" {
		if s.Interval, err = ParseDuration(v); err != nil {
			return err
		}
	}
	if v := opts["gesture"]; v != "" {
		if s.Gesture, err = ParseGesture(v); err != nil {
			return err
		}
	}
	return nil
}

func decodeDSLInput(s *Step, arg string) error {
	s.Hold = 80 * time.Millisecond
	pos, opts := splitArgs(arg)
	if len(pos) == 0 {
		return fmt.Errorf("missing input id")
	}
	s.Input = strings.TrimSpace(pos[0])
	if v := opts["hold"]; v != "" {
		d, err := ParseDuration(v)
		if err != nil {
			return err
		}
		s.Hold = d
	}
	return requireInput(s.Input)
}

func decodeDSLBootsel(s *Step, arg string) error {
	v := strings.TrimSpace(arg)
	if v == "" {
		return nil
	}
	if strings.Contains(v, "=") {
		_, val, _ := strings.Cut(v, "=")
		v = val
	}
	switch strings.ToLower(v) {
	case "on", "down", "press", "pressed":
		s.On, s.Hold = true, 0
		return nil
	case "off", "up", "release", "released":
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

func decodeDSLPixel(s *Step, arg string, timed bool) error {
	pos, opts := splitArgs(arg)
	if len(pos) < 3 {
		return fmt.Errorf("expected x,y,#rrggbb")
	}
	x, err := strconv.Atoi(strings.TrimSpace(pos[0]))
	if err != nil {
		return fmt.Errorf("x must be an integer")
	}
	y, err := strconv.Atoi(strings.TrimSpace(pos[1]))
	if err != nil {
		return fmt.Errorf("y must be an integer")
	}
	r, g, b, err := parseColor(pos[2])
	if err != nil {
		return err
	}
	p := PixelCheck{X: x, Y: y, R: r, G: g, B: b, Tolerance: 8}
	if v := opts["tol"]; v != "" {
		p.Tolerance, err = strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("tol must be an integer")
		}
	}
	if v := opts["tolerance"]; v != "" {
		p.Tolerance, err = strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("tolerance must be an integer")
		}
	}
	if timed {
		if v := opts["timeout"]; v != "" {
			if p.Timeout, err = ParseDuration(v); err != nil {
				return err
			}
		}
	}
	s.Pixel = p
	return nil
}

func parseDSLPin(arg string) (int, bool, error) {
	pinStr, levelStr, ok := strings.Cut(arg, "=")
	if !ok {
		return 0, false, fmt.Errorf("expected pin=high|low")
	}
	pin, err := strconv.Atoi(strings.TrimSpace(pinStr))
	if err != nil {
		return 0, false, fmt.Errorf("pin must be an integer")
	}
	level, err := parseLevel(levelStr)
	if err != nil {
		return 0, false, err
	}
	return pin, level, nil
}

// splitArgs separates comma tokens of the form key=value from positional
// tokens. A bare "native" token after a position is treated as native=true.
func splitArgs(arg string) (pos []string, opts map[string]string) {
	opts = map[string]string{}
	for tok := range strings.SplitSeq(arg, ",") {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			continue
		}
		if k, v, ok := strings.Cut(tok, "="); ok {
			opts[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
			continue
		}
		if len(pos) > 0 && strings.EqualFold(tok, "native") {
			opts["native"] = "true"
			continue
		}
		pos = append(pos, tok)
	}
	return pos, opts
}

// Unescape expands the \n, \r, \t, \\ and \xNN escapes accepted in console
// and log text.
func Unescape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		switch s[i] {
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case '\\':
			b.WriteByte('\\')
		case 'x':
			if i+2 < len(s) {
				if v, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
					b.WriteByte(byte(v))
					i += 2
					continue
				}
			}
			b.WriteByte('x')
		default:
			b.WriteByte('\\')
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// Escape is the inverse of Unescape for recorded command lines.
func Escape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\\':
			b.WriteString(`\\`)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// FormatDSL renders one step as a -do argument.
func FormatDSL(s Step) string {
	switch s.Kind {
	case KindTap:
		var b strings.Builder
		b.WriteString("tap:")
		b.WriteString(pointText(s.Point))
		if s.Hold != 80*time.Millisecond && s.Hold > 0 {
			fmt.Fprintf(&b, ",hold=%s", FormatDuration(s.Hold))
		}
		if s.Gesture != GestureNone {
			fmt.Fprintf(&b, ",gesture=%s", gestureName(s.Gesture))
		}
		return b.String()
	case KindDrag:
		var b strings.Builder
		fmt.Fprintf(&b, "swipe:%s->%s", pointText(s.Point), pointText(s.To))
		if s.Duration != 200*time.Millisecond {
			fmt.Fprintf(&b, ",dur=%s", FormatDuration(s.Duration))
		}
		if s.Gesture != GestureNone {
			fmt.Fprintf(&b, ",gesture=%s", gestureName(s.Gesture))
		}
		return b.String()
	case KindPress:
		return "press:" + s.Input
	case KindRelease:
		return "release:" + s.Input
	case KindButton:
		return fmt.Sprintf("button:%s,hold=%s", s.Input, FormatDuration(s.Hold))
	case KindSwitch:
		state := "off"
		if s.On {
			state = "on"
		}
		return fmt.Sprintf("switch:%s=%s", s.Input, state)
	case KindEncoder:
		return fmt.Sprintf("encoder:%s=%d", s.Input, s.Steps)
	case KindADC:
		return fmt.Sprintf("adc:%s=%g", s.Input, s.Volts)
	case KindBootsel:
		if s.Hold > 0 {
			return fmt.Sprintf("bootsel:hold=%s", FormatDuration(s.Hold))
		}
		if s.On {
			return "bootsel:on"
		}
		return "bootsel:off"
	case KindConsole:
		return "console:" + Escape(s.Text)
	case KindScreenshot:
		return "screenshot:" + s.Path
	case KindAssertConsole:
		return "assert-console:" + Escape(s.Text)
	case KindWait:
		return "wait:" + FormatDuration(s.Wait)
	case KindWaitConsole:
		return "wait-console:" + Escape(s.Text)
	case KindWaitFrame:
		return fmt.Sprintf("wait-frame:%d", s.Count)
	case KindWaitPixels:
		return fmt.Sprintf("wait-pixels:%d", s.Count)
	case KindWaitPixel:
		return fmt.Sprintf("wait-pixel:%d,%d,#%02x%02x%02x,tol=%d",
			s.Pixel.X, s.Pixel.Y, s.Pixel.R, s.Pixel.G, s.Pixel.B, s.Pixel.Tolerance)
	case KindAssertPixel:
		return fmt.Sprintf("assert-pixel:%d,%d,#%02x%02x%02x,tol=%d",
			s.Pixel.X, s.Pixel.Y, s.Pixel.R, s.Pixel.G, s.Pixel.B, s.Pixel.Tolerance)
	case KindAssertPin:
		level := "low"
		if s.Level {
			level = "high"
		}
		return fmt.Sprintf("assert-pin:%d=%s", s.Pin, level)
	case KindLog:
		return "log:" + Escape(s.Text)
	case KindNRF24:
		if s.Op == "ack" {
			arg := "ack,on=" + strconv.FormatBool(s.Enabled)
			if len(s.Data) > 0 {
				arg += ",data=" + fmt.Sprintf("% X", s.Data)
			}
			return "nrf24:" + arg
		}
		return fmt.Sprintf("nrf24:rx,pipe=%d,data=% X", s.Pipe, s.Data)
	case KindWaitNRF24, KindAssertNRF24:
		verb := "wait-nrf24:"
		if s.Kind == KindAssertNRF24 {
			verb = "assert-nrf24:"
		}
		var parts []string
		if s.TXSet {
			parts = append(parts, fmt.Sprintf("tx=%d", s.TXCount))
		}
		if s.RXSet {
			parts = append(parts, fmt.Sprintf("rx=%d", s.RXCount))
		}
		if s.FailSet {
			parts = append(parts, fmt.Sprintf("failed=%d", s.FailCount))
		}
		if len(s.TXPayload) > 0 {
			parts = append(parts, "tx-payload="+fmt.Sprintf("% X", s.TXPayload))
		}
		if len(s.RXPayload) > 0 {
			parts = append(parts, "rx-payload="+fmt.Sprintf("% X", s.RXPayload))
		}
		if s.Kind == KindWaitNRF24 && s.Timeout > 0 {
			parts = append(parts, "timeout="+FormatDuration(s.Timeout))
		}
		return verb + strings.Join(parts, ",")
	case KindFault:
		return "fault:" + s.Fault.KV()
	case KindTrap:
		return "trap:" + s.Trap.KV()
	}
	return ""
}

// FormatYAMLSteps renders steps as a boards.yaml "steps:" block, one compact
// line per action. indent is the prefix for each line (for example "  ").
func FormatYAMLSteps(steps []Step, indent string) string {
	var b strings.Builder
	for _, s := range steps {
		value := s.yamlValue()
		b.WriteString(indent)
		b.WriteString("- ")
		b.WriteString(s.Kind.String())
		b.WriteString(": ")
		b.WriteString(renderInline(value))
		b.WriteByte('\n')
	}
	return b.String()
}

func renderInline(v any) string {
	switch x := v.(type) {
	case *yaml.Node:
		if x.Kind != yaml.MappingNode {
			return renderScalar(x)
		}
		parts := make([]string, 0, len(x.Content)/2)
		for i := 0; i+1 < len(x.Content); i += 2 {
			parts = append(parts, x.Content[i].Value+": "+renderInline(x.Content[i+1]))
		}
		return "{ " + strings.Join(parts, ", ") + " }"
	case string:
		return strconv.Quote(x)
	case bool:
		return strconv.FormatBool(x)
	default:
		return fmt.Sprint(x)
	}
}

// renderScalar writes a tagged scalar plain so numbers and booleans keep their
// YAML type. Untagged (string) scalars are quoted.
func renderScalar(n *yaml.Node) string {
	switch n.Tag {
	case "!!int", "!!float", "!!bool", "!!null":
		return n.Value
	}
	return strconv.Quote(n.Value)
}
