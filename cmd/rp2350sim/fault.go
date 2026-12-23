package main

import (
	"fmt"
	"log/slog"

	"github.com/akhenakh/rp2350sim/internal/board"
	"github.com/akhenakh/rp2350sim/internal/debug"
	"github.com/akhenakh/rp2350sim/internal/faultinj"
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
	parsed, err := faultinj.ParseKV(s)
	if err != nil {
		return cliFault{}, err
	}
	spec, err := parsed.Resolve(info)
	if err != nil {
		return cliFault{}, err
	}
	return cliFault{core: parsed.Core, spec: spec}, nil
}

// resolveBoardFaults resolves the selected board's declarative triggers
// against the loaded firmware so they can join the CLI plan at startup.
func resolveBoardFaults(b *board.BoardDef, info *debug.Info) ([]cliFault, error) {
	if b == nil || len(b.Faults) == 0 {
		return nil, nil
	}
	out := make([]cliFault, 0, len(b.Faults))
	for i, fs := range b.Faults {
		spec, err := fs.Resolve(info)
		if err != nil {
			return nil, fmt.Errorf("fault %d: %w", i+1, err)
		}
		out = append(out, cliFault{core: fs.Core, spec: spec})
	}
	return out, nil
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

// addFaultPlans appends CLI plans to the plans restored from a snapshot,
// preserving the restored triggers' Seen/Fired progress and active bursts.
func addFaultPlans(c *rp2350.Chip, plans [2]*m33.FaultPlan) error {
	for core, plan := range plans {
		if plan == nil {
			continue
		}
		st := plan.Status()
		specs := make([]m33.FaultSpec, len(st))
		for i := range st {
			specs[i] = st[i].FaultSpec
		}
		cpu := c.CPU0
		if core == 1 {
			cpu = c.CPU1
		}
		if err := cpu.AddFaults(specs...); err != nil {
			return fmt.Errorf("core %d: %w", core, err)
		}
	}
	return nil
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
	if spec.Skew != 0 {
		attrs = append(attrs, slog.Int("skew", int(spec.Skew)))
	}
	if spec.Window > 1 {
		attrs = append(attrs, slog.Uint64("window", uint64(spec.Window)))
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
			if ev.Kind == m33.FaultPCSkew || ev.Kind == m33.FaultFetchSkew {
				attrs = append(attrs,
					slog.Int("skew", int(ev.Skew)),
					slog.String("exec_pc", hex(ev.ExecPC)))
			}
			if ev.Kind == m33.FaultOpcodeBitFlip || ev.Kind == m33.FaultFetchSkew {
				attrs = append(attrs,
					slog.String("old_opcode", formatFaultOpcode(ev.OpcodeBefore, ev.WideBefore)),
					slog.String("new_opcode", formatFaultOpcode(ev.OpcodeAfter, ev.WideAfter)))
			}
			if ev.Window > 1 {
				attrs = append(attrs,
					slog.Uint64("window", uint64(ev.Window)),
					slog.Uint64("window_index", uint64(ev.WindowIndex)))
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
	Core   int    `json:"core"`
	PC     uint32 `json:"pc"`
	Kind   string `json:"kind"`
	Nth    uint64 `json:"nth"`
	Seen   uint64 `json:"seen"`
	Fired  bool   `json:"fired"`
	Reg    *int   `json:"reg,omitempty"`
	Bit    *int   `json:"bit,omitempty"`
	When   string `json:"when,omitempty"`
	Skew   int32  `json:"skew,omitempty"`
	Window uint32 `json:"window,omitempty"`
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
			if st.Skew != 0 {
				fs.Skew = st.Skew
			}
			if st.Window > 1 {
				fs.Window = st.Window
			}
			out = append(out, fs)
		}
	}
	return out
}
