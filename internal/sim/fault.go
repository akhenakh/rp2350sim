package sim

import (
	"fmt"
	"log/slog"

	"github.com/akhenakh/rp2350sim/internal/faultinj"
	"github.com/akhenakh/rp2350sim/internal/m33"
	"github.com/akhenakh/rp2350sim/internal/rp2350"
	"github.com/akhenakh/rp2350sim/internal/trap"
)

// installBoardFaultsLocked installs the selected board's declared faults on a
// freshly built chip. A board picked before firmware is loaded waits until a
// firmware image exists.
func (e *Machine) installBoardFaultsLocked(c *rp2350.Chip) error {
	if e.board == nil || len(e.board.Faults) == 0 || (e.img == nil && e.fwPath == "") {
		return nil
	}
	if err := faultinj.Install(c, e.board.Faults, e.debugInfo); err != nil {
		return fmt.Errorf("board faults: %w", err)
	}
	return nil
}

// installBoardTrapsLocked resolves and installs the selected board's sentinel
// addresses on a freshly built chip.
func (e *Machine) installBoardTrapsLocked(c *rp2350.Chip) error {
	if e.board == nil || len(e.board.Traps) == 0 || (e.img == nil && e.fwPath == "") {
		return nil
	}
	if err := trap.Install(c, e.board.Traps, e.debugInfo); err != nil {
		return fmt.Errorf("board traps: %w", err)
	}
	return nil
}

func installChipLoggers(c *rp2350.Chip) {
	logger := c.Logger
	if logger == nil {
		logger = slog.Default()
	}
	for core, cpu := range []*m33.CPU{c.CPU0, c.CPU1} {
		cpu.OnFault = func(ev m33.FaultEvent) {
			attrs := []any{
				slog.Int("core", core),
				slog.String("pc", fmt.Sprintf("%#08x", ev.PC)),
				slog.String("kind", ev.Kind.String()),
				slog.Uint64("nth", ev.Nth),
				slog.Uint64("cycle", c.Cycles),
			}
			if ev.Kind.IsRegister() {
				attrs = append(attrs,
					slog.String("reg", fmt.Sprintf("r%d", ev.Reg)),
					slog.String("when", ev.When.String()),
					slog.String("from", fmt.Sprintf("%#08x", ev.RegBefore)),
					slog.String("to", fmt.Sprintf("%#08x", ev.RegAfter)))
			}
			if ev.Kind == m33.FaultRegBitFlip || ev.Kind == m33.FaultOpcodeBitFlip {
				attrs = append(attrs, slog.Int("bit", int(ev.Bit)))
			}
			if ev.Kind == m33.FaultPCSkew || ev.Kind == m33.FaultFetchSkew {
				attrs = append(attrs,
					slog.Int("skew", int(ev.Skew)),
					slog.String("exec_pc", fmt.Sprintf("%#08x", ev.ExecPC)))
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
			logger.Info("fault injected", attrs...)
		}
	}
	c.OnTrap = func(hit rp2350.TrapHit) {
		logger.Info("trap hit",
			slog.Int("core", hit.Core),
			slog.String("pc", fmt.Sprintf("%#08x", hit.PC)),
			slog.String("label", hit.Label),
			slog.Uint64("cycle", hit.Cycle))
	}
}

func formatFaultOpcode(v uint32, wide bool) string {
	if wide {
		return fmt.Sprintf("%08x", v)
	}
	return fmt.Sprintf("%04x", v&0xFFFF)
}

func (e *Machine) injectFaultLocked(spec faultinj.Spec) error {
	if e.chip == nil {
		return fmt.Errorf("no machine")
	}
	_, err := faultinj.Inject(e.chip, spec, e.debugInfo)
	return err
}

func (e *Machine) armTrapLocked(spec trap.Spec) error {
	if e.chip == nil {
		return fmt.Errorf("no machine")
	}
	_, err := trap.Add(e.chip, spec, e.debugInfo)
	return err
}
