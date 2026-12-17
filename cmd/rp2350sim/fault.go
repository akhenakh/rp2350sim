package main

import (
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	"github.com/akhenakh/rp2350sim/internal/debug"
	"github.com/akhenakh/rp2350sim/internal/m33"
	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

// cliFault is one parsed -fault flag: a core plus its validated trigger.
type cliFault struct {
	core int
	spec m33.FaultSpec
}

// parseFaultFlags parses repeatable -fault specs and resolves their PC/symbol
// fields against the loaded ELF, if any.
func parseFaultFlags(raw []string, info *debug.Info) ([]cliFault, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make([]cliFault, 0, len(raw))
	for _, s := range raw {
		f, err := parseFaultFlag(s, info)
		if err != nil {
			return nil, fmt.Errorf("-fault %q: %w", s, err)
		}
		out = append(out, f)
	}
	return out, nil
}

func parseFaultFlag(s string, info *debug.Info) (cliFault, error) {
	fields := map[string]string{}
	for part := range strings.SplitSeq(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return cliFault{}, fmt.Errorf("empty field")
		}
		key, val, ok := strings.Cut(part, "=")
		if !ok {
			return cliFault{}, fmt.Errorf("field %q is not key=value", part)
		}
		key = strings.ToLower(strings.TrimSpace(key))
		val = strings.TrimSpace(val)
		if key == "" || val == "" {
			return cliFault{}, fmt.Errorf("field %q is not key=value", part)
		}
		switch key {
		case "pc", "kind", "core", "nth", "reg", "bit", "when":
		default:
			return cliFault{}, fmt.Errorf("unknown field %q", key)
		}
		if _, dup := fields[key]; dup {
			return cliFault{}, fmt.Errorf("duplicate field %q", key)
		}
		fields[key] = val
	}

	var out cliFault
	if v, ok := fields["core"]; ok {
		core, err := strconv.Atoi(v)
		if err != nil || (core != 0 && core != 1) {
			return cliFault{}, fmt.Errorf("core must be 0 or 1, got %q", v)
		}
		out.core = core
	}

	nth := uint64(1)
	if v, ok := fields["nth"]; ok {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil || n == 0 {
			return cliFault{}, fmt.Errorf("nth must be a positive integer, got %q", v)
		}
		nth = n
	}

	pcStr, ok := fields["pc"]
	if !ok {
		return cliFault{}, fmt.Errorf("missing pc=ADDRESS|SYMBOL")
	}
	pc, err := resolveAddress(pcStr, info)
	if err != nil {
		return cliFault{}, err
	}

	kindStr, ok := fields["kind"]
	if !ok {
		return cliFault{}, fmt.Errorf("missing kind=skip|reg-zero|reg-ones|reg-bitflip|opcode-bitflip")
	}
	kind, err := m33.ParseFaultKind(kindStr)
	if err != nil {
		return cliFault{}, err
	}

	when := m33.FaultBefore
	if v, ok := fields["when"]; ok {
		switch strings.ToLower(v) {
		case "before":
			when = m33.FaultBefore
		case "after":
			when = m33.FaultAfter
		default:
			return cliFault{}, fmt.Errorf("when must be before or after, got %q", v)
		}
	}

	spec := m33.FaultSpec{
		PC: pc, Nth: nth, Kind: kind, When: when,
	}

	regStr, regSet := fields["reg"]
	switch {
	case kind.IsRegister():
		if !regSet {
			return cliFault{}, fmt.Errorf("%s needs reg=r0..r14", kind)
		}
		reg, err := parseFaultReg(regStr)
		if err != nil {
			return cliFault{}, err
		}
		spec.Reg = reg
	case regSet:
		return cliFault{}, fmt.Errorf("reg is only valid for register faults")
	}

	bitStr, bitSet := fields["bit"]
	switch kind {
	case m33.FaultRegBitFlip, m33.FaultOpcodeBitFlip:
		if !bitSet {
			return cliFault{}, fmt.Errorf("%s needs bit=0..31", kind)
		}
		bit, err := parseFaultBit(bitStr)
		if err != nil {
			return cliFault{}, err
		}
		spec.Bit = bit
	case m33.FaultSkip, m33.FaultRegZero, m33.FaultRegOnes:
		if bitSet {
			return cliFault{}, fmt.Errorf("bit is only valid for bitflip faults")
		}
	}

	if err := spec.Validate(); err != nil {
		return cliFault{}, err
	}
	return cliFault{core: out.core, spec: spec}, nil
}

func parseFaultReg(s string) (uint8, error) {
	raw := s
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimPrefix(s, "r")
	n, err := strconv.ParseUint(s, 10, 8)
	if err != nil || n > 14 {
		return 0, fmt.Errorf("reg must be r0..r14, got %q", raw)
	}
	return uint8(n), nil
}

func parseFaultBit(s string) (uint8, error) {
	n, err := strconv.ParseUint(strings.TrimSpace(s), 10, 8)
	if err != nil || n > 31 {
		return 0, fmt.Errorf("bit must be 0..31, got %q", s)
	}
	return uint8(n), nil
}

// buildFaultPlans groups the parsed specs by core and validates each plan.
func buildFaultPlans(faults []cliFault) ([2]*m33.FaultPlan, error) {
	var byCore [2][]m33.FaultSpec
	for _, f := range faults {
		byCore[f.core] = append(byCore[f.core], f.spec)
	}
	var plans [2]*m33.FaultPlan
	for core, specs := range byCore {
		if len(specs) == 0 {
			continue
		}
		plan, err := m33.NewFaultPlan(specs)
		if err != nil {
			return [2]*m33.FaultPlan{}, fmt.Errorf("core %d: %w", core, err)
		}
		plans[core] = plan
	}
	return plans, nil
}

func installFaultPlans(c *rp2350.Chip, plans [2]*m33.FaultPlan) {
	for core, plan := range plans {
		if plan == nil {
			continue
		}
		cpu := c.CPU0
		if core == 1 {
			cpu = c.CPU1
		}
		cpu.SetFaults(plan)
	}
}

func logFaultConfigs(log *slog.Logger, faults []cliFault) {
	for _, f := range faults {
		log.Info("fault configured", faultSpecAttrs(f.core, f.spec)...)
	}
}

func faultSpecAttrs(core int, spec m33.FaultSpec) []any {
	attrs := []any{
		slog.Int("core", core),
		slog.String("pc", hex(spec.PC)),
		slog.String("kind", spec.Kind.String()),
		slog.Uint64("nth", spec.Nth),
	}
	if spec.Kind.IsRegister() {
		attrs = append(attrs,
			slog.String("reg", fmt.Sprintf("r%d", spec.Reg)),
			slog.String("when", spec.When.String()))
	}
	if spec.Kind == m33.FaultRegBitFlip || spec.Kind == m33.FaultOpcodeBitFlip {
		attrs = append(attrs, slog.Int("bit", int(spec.Bit)))
	}
	return attrs
}

func installFaultLogger(c *rp2350.Chip, log *slog.Logger) {
	for core, cpu := range []*m33.CPU{c.CPU0, c.CPU1} {
		cpu.OnFault = func(ev m33.FaultEvent) {
			attrs := []any{
				slog.Int("core", core),
				slog.String("pc", hex(ev.PC)),
				slog.String("kind", ev.Kind.String()),
				slog.Uint64("nth", ev.Nth),
				slog.Uint64("cycle", c.Cycles),
			}
			if ev.Kind.IsRegister() {
				attrs = append(attrs,
					slog.String("reg", fmt.Sprintf("r%d", ev.Reg)),
					slog.String("when", ev.When.String()),
					slog.String("from", hex(ev.RegBefore)),
					slog.String("to", hex(ev.RegAfter)))
			}
			if ev.Kind == m33.FaultRegBitFlip || ev.Kind == m33.FaultOpcodeBitFlip {
				attrs = append(attrs, slog.Int("bit", int(ev.Bit)))
			}
			if ev.Kind == m33.FaultOpcodeBitFlip {
				attrs = append(attrs,
					slog.String("old_opcode", formatFaultOpcode(ev.OpcodeBefore, ev.WideBefore)),
					slog.String("new_opcode", formatFaultOpcode(ev.OpcodeAfter, ev.WideAfter)))
			}
			log.Info("fault injected", attrs...)
		}
	}
}

func formatFaultOpcode(v uint32, wide bool) string {
	if wide {
		return fmt.Sprintf("%08x", v)
	}
	return fmt.Sprintf("%04x", v&0xFFFF)
}

type faultSummary struct {
	Core  int    `json:"core"`
	PC    uint32 `json:"pc"`
	Kind  string `json:"kind"`
	Nth   uint64 `json:"nth"`
	Seen  uint64 `json:"seen"`
	Fired bool   `json:"fired"`
	Reg   *int   `json:"reg,omitempty"`
	Bit   *int   `json:"bit,omitempty"`
	When  string `json:"when,omitempty"`
}

func faultSummaries(c *rp2350.Chip) []faultSummary {
	var out []faultSummary
	for core, cpu := range []*m33.CPU{c.CPU0, c.CPU1} {
		for _, st := range cpu.Faults().Status() {
			fs := faultSummary{
				Core: core, PC: st.PC, Kind: st.Kind.String(),
				Nth: st.Nth, Seen: st.Seen, Fired: st.Fired,
			}
			if st.Kind.IsRegister() {
				reg := int(st.Reg)
				fs.Reg = &reg
				fs.When = st.When.String()
			}
			if st.Kind == m33.FaultRegBitFlip || st.Kind == m33.FaultOpcodeBitFlip {
				bit := int(st.Bit)
				fs.Bit = &bit
			}
			out = append(out, fs)
		}
	}
	return out
}
