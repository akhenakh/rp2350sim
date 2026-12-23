// Package trap parses and resolves sentinel/trap addresses shared by the CLI,
// board YAML and scenario steps.
package trap

import (
	"fmt"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/akhenakh/rp2350sim/internal/debug"
	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

// Spec describes one sentinel address. PC is a hex address or ELF symbol;
// Core nil means both cores.
type Spec struct {
	PC    string `yaml:"pc"`
	Core  *int   `yaml:"core,omitempty"`
	Label string `yaml:"label,omitempty"`
}

func (s Spec) normalized() (Spec, error) {
	s.PC = strings.TrimSpace(s.PC)
	s.Label = strings.TrimSpace(s.Label)
	if s.PC == "" {
		return s, fmt.Errorf("missing pc=ADDRESS|SYMBOL")
	}
	if len(s.PC) >= 2 && s.PC[0] == '0' && (s.PC[1] == 'x' || s.PC[1] == 'X') {
		if addr, ok := parseHexPC(s.PC); ok {
			s.PC = fmt.Sprintf("0x%08x", addr)
		}
	}
	if s.Core != nil && *s.Core != 0 && *s.Core != 1 {
		return s, fmt.Errorf("core must be 0, 1 or omitted for both, got %d", *s.Core)
	}
	if addr, ok := parseHexPC(s.PC); ok {
		if addr&1 != 0 {
			return s, fmt.Errorf("pc %#x is not halfword-aligned", addr)
		}
	}
	return s, nil
}

// Validate checks the spec's structure without resolving symbols.
func (s Spec) Validate() error {
	_, err := s.normalized()
	return err
}

// Resolve converts the spec to a chip sentinel trap.
func (s Spec) Resolve(info *debug.Info) (rp2350.Trap, error) {
	norm, err := s.normalized()
	if err != nil {
		return rp2350.Trap{}, err
	}
	addr, err := resolvePC(norm.PC, info)
	if err != nil {
		return rp2350.Trap{}, err
	}
	if addr&1 != 0 {
		return rp2350.Trap{}, fmt.Errorf("pc %#x is not halfword-aligned", addr)
	}
	core := -1
	if norm.Core != nil {
		core = *norm.Core
	}
	label := norm.Label
	if label == "" {
		label = norm.PC
	}
	return rp2350.Trap{PC: addr, Core: core, Label: label}, nil
}

// ParseKV parses either a bare ADDR|SYMBOL or
// pc=ADDR|SYMBOL[,core=0|1][,label=NAME].
func ParseKV(text string) (Spec, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return Spec{}, fmt.Errorf("missing pc=ADDRESS|SYMBOL")
	}
	if !strings.ContainsAny(text, "=,") {
		norm, err := Spec{PC: text}.normalized()
		if err != nil {
			return Spec{}, err
		}
		return norm, nil
	}
	s := Spec{}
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
		case "core":
			core, err := parseCore(val)
			if err != nil {
				return Spec{}, err
			}
			s.Core = core
		case "label":
			s.Label = val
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

func parseCore(s string) (*int, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "any", "all", "both", "*":
		return nil, nil
	case "0":
		v := 0
		return &v, nil
	case "1":
		v := 1
		return &v, nil
	}
	return nil, fmt.Errorf("core must be 0, 1 or any, got %q", s)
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

// UnmarshalYAML decodes either a scalar PC shorthand or a mapping:
//
//	{ pc: nop_sled_end, core: 0, label: sled_guard }
func (s *Spec) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		out := Spec{}
		if node.Tag == "!!int" {
			var v uint64
			if err := node.Decode(&v); err != nil || v > 0xFFFFFFFF {
				return fmt.Errorf("pc integer %q is outside 32-bit address space", node.Value)
			}
			out.PC = fmt.Sprintf("0x%08x", v)
		} else {
			out.PC = strings.TrimSpace(node.Value)
		}
		norm, err := out.normalized()
		if err != nil {
			return err
		}
		*s = norm
		return nil
	}
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("trap must be a pc string or a mapping of pc/core/label fields")
	}
	out := Spec{}
	seen := map[string]bool{}
	for i := 0; i+1 < len(node.Content); i += 2 {
		key := strings.ToLower(strings.TrimSpace(node.Content[i].Value))
		val := node.Content[i+1]
		if seen[key] {
			return fmt.Errorf("duplicate trap field %q", key)
		}
		seen[key] = true
		if val.Kind != yaml.ScalarNode {
			return fmt.Errorf("trap field %q must be a scalar", key)
		}
		text := strings.TrimSpace(val.Value)
		switch key {
		case "pc":
			if val.Tag == "!!int" {
				var v uint64
				if err := val.Decode(&v); err != nil || v > 0xFFFFFFFF {
					return fmt.Errorf("pc integer %q is outside 32-bit address space", val.Value)
				}
				out.PC = fmt.Sprintf("0x%08x", v)
			} else {
				out.PC = text
			}
		case "core":
			core, err := parseCore(text)
			if err != nil {
				return err
			}
			out.Core = core
		case "label":
			out.Label = text
		default:
			return fmt.Errorf("unknown trap field %q", key)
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
	addString("pc", norm.PC)
	if norm.Core != nil {
		node.Content = append(node.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "core"},
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(*norm.Core)})
	}
	if norm.Label != "" {
		addString("label", norm.Label)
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
	parts := []string{"pc=" + norm.PC}
	if norm.Core != nil {
		parts = append(parts, fmt.Sprintf("core=%d", *norm.Core))
	}
	if norm.Label != "" {
		parts = append(parts, "label="+norm.Label)
	}
	return strings.Join(parts, ",")
}

func coreConflict(a, b *int) bool {
	return a == nil || b == nil || *a == *b
}

// ValidateList structurally validates board traps and rejects duplicate
// literal triggers.
func ValidateList(specs []Spec) error {
	type normalized struct {
		pc   string
		core *int
	}
	seen := make([]normalized, 0, len(specs))
	for i, spec := range specs {
		norm, err := spec.normalized()
		if err != nil {
			return fmt.Errorf("trap %d: %w", i+1, err)
		}
		for j, prev := range seen {
			if prev.pc == norm.PC && coreConflict(prev.core, norm.Core) {
				return fmt.Errorf("trap %d: duplicate trap with trap %d (pc=%s)", i+1, j+1, norm.PC)
			}
		}
		seen = append(seen, normalized{pc: norm.PC, core: norm.Core})
	}
	return nil
}

// ValidateResolved rejects overlapping duplicate sentinel addresses after
// symbol resolution.
func ValidateResolved(traps []rp2350.Trap) error {
	for i := range traps {
		if traps[i].Core != -1 && traps[i].Core != 0 && traps[i].Core != 1 {
			return fmt.Errorf("trap %d: core must be 0, 1 or any, got %d", i+1, traps[i].Core)
		}
		if traps[i].PC&1 != 0 {
			return fmt.Errorf("trap %d: pc %#x is not halfword-aligned", i+1, traps[i].PC)
		}
		for j := range i {
			a, b := traps[i], traps[j]
			sameCore := a.Core < 0 || b.Core < 0 || a.Core == b.Core
			if a.PC == b.PC && sameCore {
				return fmt.Errorf("trap %d: duplicate trap pc=%#x with trap %d", i+1, a.PC, j+1)
			}
		}
	}
	return nil
}

// ResolveList resolves a list of specs and rejects duplicate addresses.
func ResolveList(specs []Spec, info *debug.Info) ([]rp2350.Trap, error) {
	out := make([]rp2350.Trap, 0, len(specs))
	for i, spec := range specs {
		tr, err := spec.Resolve(info)
		if err != nil {
			return nil, fmt.Errorf("trap %d: %w", i+1, err)
		}
		out = append(out, tr)
	}
	if err := ValidateResolved(out); err != nil {
		return nil, err
	}
	return out, nil
}

// Install replaces the chip's trap list with resolved board-level sentinels.
func Install(c *rp2350.Chip, specs []Spec, info *debug.Info) error {
	if c == nil {
		return nil
	}
	resolved, err := ResolveList(specs, info)
	if err != nil {
		return err
	}
	c.SetTraps(resolved)
	return nil
}

// Add resolves one trap and appends it to the chip's current sentinel list.
func Add(c *rp2350.Chip, spec Spec, info *debug.Info) (rp2350.Trap, error) {
	if c == nil {
		return rp2350.Trap{}, fmt.Errorf("no machine")
	}
	tr, err := spec.Resolve(info)
	if err != nil {
		return rp2350.Trap{}, err
	}
	if err := c.AddTraps(tr); err != nil {
		return rp2350.Trap{}, err
	}
	return tr, nil
}
