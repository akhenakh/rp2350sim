package sim

import (
	"fmt"
	"log/slog"

	"github.com/akhenakh/rp2350sim/internal/faultinj"
	"github.com/akhenakh/rp2350sim/internal/m33"
	"github.com/akhenakh/rp2350sim/internal/rp2350"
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

func installFaultLogger(c *rp2350.Chip) {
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
			slog.Info("fault injected", attrs...)
		}
	}
}

func (e *Machine) injectFaultLocked(spec faultinj.Spec) error {
	if e.chip == nil {
		return fmt.Errorf("no machine")
	}
	_, err := faultinj.Inject(e.chip, spec, e.debugInfo)
	return err
}
