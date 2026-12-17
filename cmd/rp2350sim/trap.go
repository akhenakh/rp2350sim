package main

import (
	"fmt"
	"log/slog"

	"github.com/akhenakh/rp2350sim/internal/board"
	"github.com/akhenakh/rp2350sim/internal/debug"
	"github.com/akhenakh/rp2350sim/internal/rp2350"
	"github.com/akhenakh/rp2350sim/internal/trap"
)

// parseTrapFlags parses repeatable -trap specs and resolves symbols against
// the loaded ELF, if any.
func parseTrapFlags(raw []string, info *debug.Info) ([]rp2350.Trap, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make([]rp2350.Trap, 0, len(raw))
	for _, s := range raw {
		spec, err := trap.ParseKV(s)
		if err != nil {
			return nil, fmt.Errorf("-trap %q: %w", s, err)
		}
		tr, err := spec.Resolve(info)
		if err != nil {
			return nil, fmt.Errorf("-trap %q: %w", s, err)
		}
		out = append(out, tr)
	}
	return out, nil
}

func resolveBoardTraps(b *board.BoardDef, info *debug.Info) ([]rp2350.Trap, error) {
	if b == nil || len(b.Traps) == 0 {
		return nil, nil
	}
	return trap.ResolveList(b.Traps, info)
}

func validateTrapConfigs(traps []rp2350.Trap) error {
	return trap.ValidateResolved(traps)
}

func logTrapConfigs(log *slog.Logger, traps []rp2350.Trap) {
	for _, tr := range traps {
		log.Info("trap configured", trapAttrs(tr)...)
	}
}

func trapAttrs(tr rp2350.Trap) []any {
	core := "any"
	if tr.Core >= 0 {
		core = fmt.Sprintf("%d", tr.Core)
	}
	return []any{
		slog.String("pc", hex(tr.PC)),
		slog.String("core", core),
		slog.String("label", tr.Label),
	}
}

func installTrapLogger(c *rp2350.Chip, log *slog.Logger) {
	c.OnTrap = func(hit rp2350.TrapHit) {
		log.Info("trap hit",
			slog.Int("core", hit.Core),
			slog.String("pc", hex(hit.PC)),
			slog.String("label", hit.Label),
			slog.Uint64("cycle", hit.Cycle))
	}
}

type trapSummary struct {
	PC       uint32  `json:"pc"`
	Core     *int    `json:"core,omitempty"`
	Label    string  `json:"label"`
	Hit      bool    `json:"hit"`
	HitCore  *int    `json:"hit_core,omitempty"`
	HitCycle *uint64 `json:"hit_cycle,omitempty"`
}

func trapSummaries(c *rp2350.Chip) []trapSummary {
	traps := c.Traps()
	if len(traps) == 0 {
		return nil
	}
	hit, hitOK := c.TrapHit()
	out := make([]trapSummary, 0, len(traps))
	for _, tr := range traps {
		ts := trapSummary{PC: tr.PC, Label: tr.Label}
		if tr.Core >= 0 {
			core := tr.Core
			ts.Core = &core
		}
		if hitOK && hit.PC == tr.PC && (tr.Core < 0 || tr.Core == hit.Core) {
			ts.Hit = true
			core := hit.Core
			cycle := hit.Cycle
			ts.HitCore = &core
			ts.HitCycle = &cycle
		}
		out = append(out, ts)
	}
	return out
}
