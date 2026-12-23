// Package faultinj parses, validates and installs deterministic CPU fault
// triggers shared by the CLI, board YAML and scenario steps.
package faultinj

import (
	"fmt"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/akhenakh/rp2350sim/internal/debug"
	"github.com/akhenakh/rp2350sim/internal/m33"
	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

// Spec is one declarative fault trigger. PC may be a hex address or an ELF
// symbol resolved at runtime; Core defaults to 0, Nth to 1 and When to before.
type Spec struct {
	Core   int    `yaml:"core,omitempty"`
	PC     string `yaml:"pc"`
	Kind   string `yaml:"kind"`
	Nth    uint64 `yaml:"nth,omitempty"`
	Reg    string `yaml:"reg,omitempty"`
	Bit    *int   `yaml:"bit,omitempty"`
	When   string `yaml:"when,omitempty"`
	Skew   int32  `yaml:"skew,omitempty"`
	Window uint32 `yaml:"window,omitempty"`
}

// normalized canonicalizes defaults and validates every field that does not
// require resolving a symbol against an ELF image.
func (s Spec) normalized() (Spec, error) {
	s.PC = strings.TrimSpace(s.PC)
	s.Kind = strings.TrimSpace(s.Kind)
	s.Reg = strings.TrimSpace(s.Reg)
	s.When = strings.TrimSpace(s.When)
	if s.PC == "" {
		return s, fmt.Errorf("missing pc=ADDRESS|SYMBOL")
	}
	if len(s.PC) >= 2 && s.PC[0] == '0' && (s.PC[1] == 'x' || s.PC[1] == 'X') {
		if addr, ok := parseHexPC(s.PC); ok {
			s.PC = fmt.Sprintf("0x%08x", addr)
		}
	}
	if s.Window == 0 {
		s.Window = 1
	}
	if s.Core != 0 && s.Core != 1 {
		return s, fmt.Errorf("core must be 0 or 1, got %d", s.Core)
	}
	if s.Nth == 0 {
		return s, fmt.Errorf("nth must be at least 1")
	}
	kind, err := m33.ParseFaultKind(s.Kind)
	if err != nil {
		return s, err
	}
	s.Kind = kind.String()
	when := m33.FaultBefore
	switch strings.ToLower(s.When) {
	case "", "before":
		when = m33.FaultBefore
	case "after":
		when = m33.FaultAfter
	default:
		return s, fmt.Errorf("when must be before or after, got %q", s.When)
	}
	s.When = when.String()

	var reg uint8
	switch {
	case kind.IsRegister():
		if s.Reg == "" {
			return s, fmt.Errorf("%s needs reg=r0..r14", kind)
		}
		reg, err = parseReg(s.Reg)
		if err != nil {
			return s, err
		}
		s.Reg = fmt.Sprintf("r%d", reg)
	case s.Reg != "":
		return s, fmt.Errorf("reg is only valid for register faults")
	}

	var bit uint8
	switch kind {
	case m33.FaultRegBitFlip, m33.FaultOpcodeBitFlip:
		if s.Bit == nil {
			return s, fmt.Errorf("%s needs bit=0..31", kind)
		}
		if *s.Bit < 0 || *s.Bit > 31 {
			return s, fmt.Errorf("bit must be 0..31, got %d", *s.Bit)
		}
		bit = uint8(*s.Bit)
	case m33.FaultSkip, m33.FaultRegZero, m33.FaultRegOnes, m33.FaultPCSkew, m33.FaultFetchSkew:
		if s.Bit != nil {
			return s, fmt.Errorf("bit is only valid for bitflip faults")
		}
	}

	check := m33.FaultSpec{
		PC: 0, Nth: s.Nth, Kind: kind, Reg: reg, Bit: bit, When: when,
		Skew: s.Skew, Window: s.Window,
	}
	if addr, ok := parseHexPC(s.PC); ok {
		check.PC = addr
	}
	if err := check.Validate(); err != nil {
		return s, err
	}
	return s, nil
}

// Validate checks the spec's structure without resolving PC symbols.
func (s Spec) Validate() error {
	_, err := s.normalized()
	return err
}

// Resolve converts the spec to an m33 fault, resolving a symbol through info
// when PC is not a hex address.
func (s Spec) Resolve(info *debug.Info) (m33.FaultSpec, error) {
	norm, err := s.normalized()
	if err != nil {
		return m33.FaultSpec{}, err
	}
	addr, err := resolvePC(norm.PC, info)
	if err != nil {
		return m33.FaultSpec{}, err
	}
	kind, _ := m33.ParseFaultKind(norm.Kind)
	when := m33.FaultBefore
	if norm.When == "after" {
		when = m33.FaultAfter
	}
	var reg, bit uint8
	if kind.IsRegister() {
		reg, _ = parseReg(norm.Reg)
	}
	if norm.Bit != nil {
		bit = uint8(*norm.Bit)
	}
	spec := m33.FaultSpec{
		PC: addr, Nth: norm.Nth, Kind: kind, Reg: reg, Bit: bit, When: when,
		Skew: norm.Skew, Window: norm.Window,
	}
	if err := spec.Validate(); err != nil {
		return m33.FaultSpec{}, err
	}
	return spec, nil
}

// ParseKV parses the CLI key=value form:
// pc=ADDR|SYMBOL,kind=skip|reg-zero|reg-ones|reg-bitflip|opcode-bitflip...
func ParseKV(text string) (Spec, error) {
	s := Spec{Nth: 1, When: "before", Window: 1}
	fields := map[string]bool{}
	for part := range strings.SplitSeq(text, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return Spec{}, fmt.Errorf("empty field")
		}
		key, val, ok := strings.Cut(part, "=")
		if !ok {
			return Spec{}, fmt.Errorf("field %q is not key=value", part)
		}
		key = strings.ToLower(strings.TrimSpace(key))
		val = strings.TrimSpace(val)
		if key == "" || val == "" {
			return Spec{}, fmt.Errorf("field %q is not key=value", part)
		}
		if fields[key] {
			return Spec{}, fmt.Errorf("duplicate field %q", key)
		}
		fields[key] = true
		switch key {
		case "pc":
			s.PC = val
		case "kind":
			s.Kind = val
		case "core":
			n, err := strconv.Atoi(val)
			if err != nil {
				return Spec{}, fmt.Errorf("core must be 0 or 1, got %q", val)
			}
			s.Core = n
		case "nth":
			n, err := strconv.ParseUint(val, 10, 64)
			if err != nil {
				return Spec{}, fmt.Errorf("nth must be a positive integer, got %q", val)
			}
			s.Nth = n
		case "reg":
			s.Reg = val
		case "bit":
			n, err := strconv.ParseUint(val, 10, 8)
			if err != nil || n > 31 {
				return Spec{}, fmt.Errorf("bit must be 0..31, got %q", val)
			}
			v := int(n)
			s.Bit = &v
		case "when":
			s.When = val
		case "skew":
			n, err := strconv.ParseInt(val, 10, 32)
			if err != nil {
				return Spec{}, fmt.Errorf("skew must be an even byte offset in -4096..4096, got %q", val)
			}
			s.Skew = int32(n)
		case "window":
			n, err := strconv.ParseUint(val, 10, 32)
			if err != nil || n == 0 {
				return Spec{}, fmt.Errorf("window must be a positive integer, got %q", val)
			}
			s.Window = uint32(n)
		default:
			return Spec{}, fmt.Errorf("unknown field %q", key)
		}
	}
	norm, err := s.normalized()
	if err != nil {
		return Spec{}, err
	}
	return norm, nil
}

func parseReg(s string) (uint8, error) {
	raw := s
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimPrefix(s, "r")
	n, err := strconv.ParseUint(s, 10, 8)
	if err != nil || n > 14 {
		return 0, fmt.Errorf("reg must be r0..r14, got %q", raw)
	}
	return uint8(n), nil
}

func parseHexPC(s string) (uint32, bool) {
	raw := strings.TrimSpace(s)
	raw = strings.TrimPrefix(strings.TrimPrefix(raw, "0x"), "0X")
	if raw == "" {
		return 0, false
	}
	v, err := strconv.ParseUint(raw, 16, 32)
	if err != nil {
		return 0, false
	}
	return uint32(v), true
}

func resolvePC(pc string, info *debug.Info) (uint32, error) {
	pc = strings.TrimSpace(pc)
	if info != nil {
		if addr, ok := info.Resolve(pc); ok {
			return addr, nil
		}
	}
	if addr, ok := parseHexPC(pc); ok {
		return addr, nil
	}
	if info == nil {
		return 0, fmt.Errorf("%q is neither a hex address nor a resolvable ELF symbol (no debug info)", pc)
	}
	return 0, fmt.Errorf("%q is neither a hex address nor a known symbol", pc)
}

// UnmarshalYAML decodes a mapping such as
//
//	{ pc: main.worker, kind: reg-bitflip, reg: r3, bit: 7, when: after }
func (s *Spec) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("fault must be a mapping of pc/kind/... fields")
	}
	out := Spec{Nth: 1, When: "before", Window: 1}
	seen := map[string]bool{}
	for i := 0; i+1 < len(node.Content); i += 2 {
		key := strings.ToLower(strings.TrimSpace(node.Content[i].Value))
		val := node.Content[i+1]
		if seen[key] {
			return fmt.Errorf("duplicate fault field %q", key)
		}
		seen[key] = true
		scalar := func() (string, error) {
			if val.Kind != yaml.ScalarNode {
				return "", fmt.Errorf("fault field %q must be a scalar", key)
			}
			return strings.TrimSpace(val.Value), nil
		}
		var text string
		var err error
		switch key {
		case "pc":
			if val.Kind != yaml.ScalarNode {
				return fmt.Errorf("fault field %q must be a scalar", key)
			}
			if val.Tag == "!!int" {
				var v uint64
				if err := val.Decode(&v); err != nil || v > 0xFFFFFFFF {
					return fmt.Errorf("pc integer %q is outside 32-bit address space", val.Value)
				}
				out.PC = fmt.Sprintf("0x%08x", v)
			} else {
				out.PC = strings.TrimSpace(val.Value)
			}
		case "kind":
			text, err = scalar()
			out.Kind = text
		case "core":
			if text, err = scalar(); err == nil {
				out.Core, err = strconv.Atoi(text)
				if err != nil {
					err = fmt.Errorf("core must be 0 or 1, got %q", text)
				}
			}
		case "nth":
			if text, err = scalar(); err == nil {
				out.Nth, err = strconv.ParseUint(text, 10, 64)
				if err != nil {
					err = fmt.Errorf("nth must be a positive integer, got %q", text)
				}
			}
		case "reg":
			text, err = scalar()
			out.Reg = text
		case "bit":
			if text, err = scalar(); err == nil {
				var n int
				n, err = strconv.Atoi(text)
				if err != nil {
					err = fmt.Errorf("bit must be 0..31, got %q", text)
				} else {
					out.Bit = &n
				}
			}
		case "when":
			text, err = scalar()
			out.When = text
		case "skew":
			if text, err = scalar(); err == nil {
				var n int64
				n, err = strconv.ParseInt(text, 10, 32)
				if err != nil {
					err = fmt.Errorf("skew must be an even byte offset in -4096..4096, got %q", text)
				} else {
					out.Skew = int32(n)
				}
			}
		case "window":
			if text, err = scalar(); err == nil {
				var n uint64
				n, err = strconv.ParseUint(text, 10, 32)
				if err != nil || n == 0 {
					err = fmt.Errorf("window must be a positive integer, got %q", text)
				} else {
					out.Window = uint32(n)
				}
			}
		default:
			return fmt.Errorf("unknown fault field %q", key)
		}
		if err != nil {
			return err
		}
	}
	norm, err := out.normalized()
	if err != nil {
		return err
	}
	*s = norm
	return nil
}

// YAMLNode renders the canonical mapping node for Step formatting.
func (s Spec) YAMLNode() *yaml.Node {
	norm, err := s.normalized()
	if err != nil {
		norm = s
	}
	node := &yaml.Node{Kind: yaml.MappingNode}
	addString := func(k, v string) {
		node.Content = append(node.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k},
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v})
	}
	addInt := func(k string, v int64) {
		node.Content = append(node.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k},
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.FormatInt(v, 10)})
	}
	addString("pc", norm.PC)
	addString("kind", norm.Kind)
	if norm.Core != 0 {
		addInt("core", int64(norm.Core))
	}
	if norm.Nth != 1 {
		addInt("nth", int64(norm.Nth))
	}
	if norm.Reg != "" {
		addString("reg", norm.Reg)
	}
	if norm.Bit != nil {
		addInt("bit", int64(*norm.Bit))
	}
	if norm.When != "" && norm.When != "before" {
		addString("when", norm.When)
	}
	if norm.Skew != 0 {
		addInt("skew", int64(norm.Skew))
	}
	if norm.Window != 1 {
		addInt("window", int64(norm.Window))
	}
	return node
}

// MarshalYAML emits the canonical mapping.
func (s Spec) MarshalYAML() (any, error) {
	return s.YAMLNode(), nil
}

// KV renders the compact key=value form used by DSL and logs.
func (s Spec) KV() string {
	norm, err := s.normalized()
	if err != nil {
		norm = s
	}
	parts := []string{"pc=" + norm.PC, "kind=" + norm.Kind}
	if norm.Core != 0 {
		parts = append(parts, fmt.Sprintf("core=%d", norm.Core))
	}
	if norm.Nth != 1 {
		parts = append(parts, fmt.Sprintf("nth=%d", norm.Nth))
	}
	if norm.Reg != "" {
		parts = append(parts, "reg="+norm.Reg)
	}
	if norm.Bit != nil {
		parts = append(parts, fmt.Sprintf("bit=%d", *norm.Bit))
	}
	if norm.When != "" && norm.When != "before" {
		parts = append(parts, "when="+norm.When)
	}
	if norm.Skew != 0 {
		parts = append(parts, fmt.Sprintf("skew=%d", norm.Skew))
	}
	if norm.Window != 1 {
		parts = append(parts, fmt.Sprintf("window=%d", norm.Window))
	}
	return strings.Join(parts, ",")
}

// ValidateList structurally validates a list of declared faults and rejects
// duplicate literal triggers on one core.
func ValidateList(specs []Spec) error {
	type key struct {
		core int
		pc   string
		nth  uint64
	}
	seen := make(map[key]struct{}, len(specs))
	for i, spec := range specs {
		norm, err := spec.normalized()
		if err != nil {
			return fmt.Errorf("fault %d: %w", i+1, err)
		}
		k := key{core: norm.Core, pc: norm.PC, nth: norm.Nth}
		if _, dup := seen[k]; dup {
			return fmt.Errorf("fault %d: duplicate trigger core=%d pc=%s nth=%d", i+1, norm.Core, norm.PC, norm.Nth)
		}
		seen[k] = struct{}{}
	}
	return nil
}

// ResolveAll resolves specs into per-core m33 fault lists.
func ResolveAll(specs []Spec, info *debug.Info) ([2][]m33.FaultSpec, error) {
	var out [2][]m33.FaultSpec
	for i, spec := range specs {
		norm, err := spec.normalized()
		if err != nil {
			return out, fmt.Errorf("fault %d: %w", i+1, err)
		}
		resolved, err := norm.Resolve(info)
		if err != nil {
			return out, fmt.Errorf("fault %d: %w", i+1, err)
		}
		out[norm.Core] = append(out[norm.Core], resolved)
	}
	return out, nil
}

// Install replaces both cores' plans with the resolved board-level triggers.
// A core with no triggers gets a nil plan.
func Install(c *rp2350.Chip, specs []Spec, info *debug.Info) error {
	if c == nil {
		return nil
	}
	resolved, err := ResolveAll(specs, info)
	if err != nil {
		return err
	}
	for core := range 2 {
		var plan *m33.FaultPlan
		if len(resolved[core]) > 0 {
			plan, err = m33.NewFaultPlan(resolved[core])
			if err != nil {
				return fmt.Errorf("core %d: %w", core, err)
			}
		}
		cpu := c.CPU0
		if core == 1 {
			cpu = c.CPU1
		}
		cpu.SetFaults(plan)
	}
	return nil
}

// Inject resolves one trigger and appends it to the core's running plan.
func Inject(c *rp2350.Chip, spec Spec, info *debug.Info) (m33.FaultSpec, error) {
	if c == nil {
		return m33.FaultSpec{}, fmt.Errorf("no machine")
	}
	norm, err := spec.normalized()
	if err != nil {
		return m33.FaultSpec{}, err
	}
	resolved, err := norm.Resolve(info)
	if err != nil {
		return m33.FaultSpec{}, err
	}
	cpu := c.CPU0
	if norm.Core == 1 {
		cpu = c.CPU1
	}
	if err := cpu.AddFaults(resolved); err != nil {
		return m33.FaultSpec{}, fmt.Errorf("core %d: %w", norm.Core, err)
	}
	return resolved, nil
}
