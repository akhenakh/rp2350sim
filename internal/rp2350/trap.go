package rp2350

import (
	"fmt"
	"slices"
)

// Trap is a sentinel PC that should never be reached in normal execution. Core
// is 0 or 1 for a single core, or -1 for both cores.
type Trap struct {
	PC    uint32
	Core  int
	Label string
}

// TrapHit describes the first sentinel reached during a run.
type TrapHit struct {
	Core  int    `json:"core"`
	PC    uint32 `json:"pc"`
	Cycle uint64 `json:"cycle"`
	Label string `json:"label"`
}

type trapSet struct {
	all    []Trap
	byCore [2][]Trap
}

func newTrapSet(traps []Trap) *trapSet {
	if len(traps) == 0 {
		return nil
	}
	s := &trapSet{all: append([]Trap(nil), traps...)}
	for _, tr := range s.all {
		switch tr.Core {
		case -1:
			s.byCore[0] = append(s.byCore[0], tr)
			s.byCore[1] = append(s.byCore[1], tr)
		case 0, 1:
			s.byCore[tr.Core] = append(s.byCore[tr.Core], tr)
		}
	}
	for i := range s.byCore {
		slices.SortFunc(s.byCore[i], func(a, b Trap) int {
			switch {
			case a.PC < b.PC:
				return -1
			case a.PC > b.PC:
				return 1
			default:
				return 0
			}
		})
	}
	return s
}

func (s *trapSet) match(core int, pc uint32) (Trap, bool) {
	entries := s.byCore[core]
	if len(entries) == 0 {
		return Trap{}, false
	}
	if entries[0].PC == pc {
		return entries[0], true
	}
	if len(entries) <= 8 {
		for _, tr := range entries {
			if tr.PC == pc {
				return tr, true
			}
			if tr.PC > pc {
				break
			}
		}
		return Trap{}, false
	}
	idx, ok := slices.BinarySearchFunc(entries, pc, func(tr Trap, target uint32) int {
		switch {
		case tr.PC < target:
			return -1
		case tr.PC > target:
			return 1
		default:
			return 0
		}
	})
	if !ok {
		return Trap{}, false
	}
	return entries[idx], true
}

func trapConflict(a, b Trap) bool {
	if a.PC != b.PC {
		return false
	}
	return a.Core < 0 || b.Core < 0 || a.Core == b.Core
}

// SetTraps replaces the chip's sentinel addresses. Passing an empty slice
// removes them. A pending trap hit is cleared.
func (c *Chip) SetTraps(traps []Trap) {
	c.trapHit = nil
	if len(traps) == 0 {
		c.traps = nil
		return
	}
	c.traps = newTrapSet(traps)
}

// AddTraps appends sentinels, preserving hit state and rejecting overlapping
// duplicate addresses.
func (c *Chip) AddTraps(traps ...Trap) error {
	if len(traps) == 0 {
		return nil
	}
	for _, tr := range traps {
		if tr.Core != -1 && tr.Core != 0 && tr.Core != 1 {
			return fmt.Errorf("trap core must be 0, 1 or any, got %d", tr.Core)
		}
		if tr.PC&1 != 0 {
			return fmt.Errorf("trap pc %#x is not halfword-aligned", tr.PC)
		}
	}
	existing := c.Traps()
	for i := range traps {
		for j := range existing {
			if trapConflict(traps[i], existing[j]) {
				return fmt.Errorf("duplicate trap pc=%#x core=%d", traps[i].PC, traps[i].Core)
			}
		}
		for j := range i {
			if trapConflict(traps[i], traps[j]) {
				return fmt.Errorf("duplicate trap pc=%#x core=%d", traps[i].PC, traps[i].Core)
			}
		}
	}
	all := append(existing, traps...)
	c.traps = newTrapSet(all)
	return nil
}

// Traps returns the configured sentinel list in configuration order.
func (c *Chip) Traps() []Trap {
	if c.traps == nil {
		return nil
	}
	return append([]Trap(nil), c.traps.all...)
}

// TrapHit returns the first sentinel reached on the current timeline, if any.
func (c *Chip) TrapHit() (TrapHit, bool) {
	if c.trapHit == nil {
		return TrapHit{}, false
	}
	return *c.trapHit, true
}

func (c *Chip) hitTrap(tr Trap) {
	if c.trapHit != nil {
		return
	}
	hit := &TrapHit{Core: c.core, PC: tr.PC, Cycle: c.Cycles, Label: tr.Label}
	c.trapHit = hit
	c.Halted = true
	c.ContinueAfterHalt = false
	if c.OnTrap != nil {
		c.OnTrap(*hit)
	}
}
