package m33

import (
	"fmt"
	"strings"
)

// FaultKind selects one deterministic instruction-boundary fault.
type FaultKind uint8

const (
	// FaultSkip suppresses the instruction's side effects and advances PC by
	// its original width (2 or 4 bytes).
	FaultSkip FaultKind = iota + 1
	// FaultRegZero replaces a general-purpose register with 0x00000000.
	FaultRegZero
	// FaultRegOnes replaces a general-purpose register with 0xFFFFFFFF.
	FaultRegOnes
	// FaultRegBitFlip XORs one bit of a general-purpose register.
	FaultRegBitFlip
	// FaultOpcodeBitFlip XORs one bit of the fetched opcode for one execution
	// only; the predecode cache and backing memory stay intact.
	FaultOpcodeBitFlip
)

// String returns the canonical CLI name.
func (k FaultKind) String() string {
	switch k {
	case FaultSkip:
		return "skip"
	case FaultRegZero:
		return "reg-zero"
	case FaultRegOnes:
		return "reg-ones"
	case FaultRegBitFlip:
		return "reg-bitflip"
	case FaultOpcodeBitFlip:
		return "opcode-bitflip"
	default:
		return fmt.Sprintf("fault-kind(%d)", k)
	}
}

// ParseFaultKind parses a canonical fault kind. Underscores are accepted as
// aliases for hyphens.
func ParseFaultKind(s string) (FaultKind, error) {
	s = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s)), "_", "-")
	switch s {
	case "skip":
		return FaultSkip, nil
	case "reg-zero":
		return FaultRegZero, nil
	case "reg-ones":
		return FaultRegOnes, nil
	case "reg-bitflip":
		return FaultRegBitFlip, nil
	case "opcode-bitflip":
		return FaultOpcodeBitFlip, nil
	default:
		return 0, fmt.Errorf("unknown fault kind %q", s)
	}
}

// IsRegister reports whether the fault corrupts a general-purpose register.
func (k FaultKind) IsRegister() bool {
	return k == FaultRegZero || k == FaultRegOnes || k == FaultRegBitFlip
}

// FaultWhen selects whether a register corruption replaces the register
// before the instruction executes (the value it consumes) or after it retires
// (the value it produced).
type FaultWhen uint8

const (
	FaultBefore FaultWhen = iota
	FaultAfter
)

// String returns the canonical name.
func (w FaultWhen) String() string {
	switch w {
	case FaultBefore:
		return "before"
	case FaultAfter:
		return "after"
	default:
		return fmt.Sprintf("fault-when(%d)", w)
	}
}

// FaultSpec describes one deterministic fault trigger. PC is the even
// instruction address, Nth is the 1-based execution occurrence of that PC
// (counting only instructions that pass their IT condition), Reg is r0..r14
// for register faults, and Bit is 0..31 for bit flips (0..15 is the first
// halfword, 16..31 the second halfword of a 32-bit instruction).
type FaultSpec struct {
	PC   uint32
	Nth  uint64
	Kind FaultKind
	Reg  uint8
	Bit  uint8
	When FaultWhen
}

// Validate checks a fault specification.
func (s FaultSpec) Validate() error {
	if s.PC&1 != 0 {
		return fmt.Errorf("pc %#x is not halfword-aligned", s.PC)
	}
	if s.Nth == 0 {
		return fmt.Errorf("nth must be at least 1")
	}
	switch s.Kind {
	case FaultSkip, FaultRegZero, FaultRegOnes, FaultRegBitFlip, FaultOpcodeBitFlip:
	default:
		return fmt.Errorf("invalid fault kind %d", s.Kind)
	}
	if s.When != FaultBefore && s.When != FaultAfter {
		return fmt.Errorf("invalid fault timing %d", s.When)
	}
	switch s.Kind {
	case FaultSkip:
		if s.When != FaultBefore {
			return fmt.Errorf("%s cannot use when=%s", s.Kind, s.When)
		}
		if s.Reg != 0 || s.Bit != 0 {
			return fmt.Errorf("%s does not take a register or bit", s.Kind)
		}
	case FaultOpcodeBitFlip:
		if s.When != FaultBefore {
			return fmt.Errorf("%s cannot use when=%s", s.Kind, s.When)
		}
		if s.Reg != 0 {
			return fmt.Errorf("%s does not take a register", s.Kind)
		}
		if s.Bit > 31 {
			return fmt.Errorf("%s bit %d is outside 0..31", s.Kind, s.Bit)
		}
	case FaultRegZero, FaultRegOnes:
		if s.Reg > 14 {
			return fmt.Errorf("%s register r%d is outside r0..r14", s.Kind, s.Reg)
		}
		if s.Bit != 0 {
			return fmt.Errorf("%s does not take a bit", s.Kind)
		}
	case FaultRegBitFlip:
		if s.Reg > 14 {
			return fmt.Errorf("%s register r%d is outside r0..r14", s.Kind, s.Reg)
		}
		if s.Bit > 31 {
			return fmt.Errorf("%s bit %d is outside 0..31", s.Kind, s.Bit)
		}
	}
	return nil
}

type faultEntry struct {
	spec  FaultSpec
	seen  uint64
	fired bool
	event FaultEvent
}

// FaultPlan is a deterministic per-core list of pending faults. It is nil on
// CPUs without injection, so the interpreter only pays one pointer check per
// instruction in the disabled case.
type FaultPlan struct {
	entries []faultEntry
	byPC    map[uint32][]int
}

// NewFaultPlan validates and compiles a fault list. Two faults may not share
// the same (PC, Nth) trigger.
func NewFaultPlan(specs []FaultSpec) (*FaultPlan, error) {
	p := &FaultPlan{
		entries: make([]faultEntry, 0, len(specs)),
		byPC:    make(map[uint32][]int, len(specs)),
	}
	if err := p.Add(specs); err != nil {
		return nil, err
	}
	return p, nil
}

// Add appends triggers to an existing plan, preserving the runtime Seen/Fired
// state of entries already installed. It validates the whole batch before
// mutating the plan and rejects duplicate (PC, Nth) triggers.
func (p *FaultPlan) Add(specs []FaultSpec) error {
	if len(specs) == 0 {
		return nil
	}
	if p.byPC == nil {
		p.byPC = make(map[uint32][]int)
	}
	type trigger struct {
		pc  uint32
		nth uint64
	}
	seen := make(map[trigger]struct{}, len(p.entries)+len(specs))
	for _, e := range p.entries {
		seen[trigger{pc: e.spec.PC, nth: e.spec.Nth}] = struct{}{}
	}
	next := make([]faultEntry, 0, len(specs))
	for i, spec := range specs {
		if err := spec.Validate(); err != nil {
			return fmt.Errorf("fault %d: %w", i+1, err)
		}
		key := trigger{pc: spec.PC, nth: spec.Nth}
		if _, dup := seen[key]; dup {
			return fmt.Errorf("fault %d: duplicate trigger pc=%#x nth=%d", i+1, spec.PC, spec.Nth)
		}
		seen[key] = struct{}{}
		next = append(next, faultEntry{spec: spec})
	}
	for _, e := range next {
		idx := len(p.entries)
		p.entries = append(p.entries, e)
		p.byPC[e.spec.PC] = append(p.byPC[e.spec.PC], idx)
	}
	return nil
}

// AddFaults appends triggers to the CPU's plan, creating a plan if none is
// installed. Existing triggers and their Seen/Fired counters are preserved.
func (c *CPU) AddFaults(specs ...FaultSpec) error {
	if len(specs) == 0 {
		return nil
	}
	if c.faults == nil {
		p, err := NewFaultPlan(specs)
		if err != nil {
			return err
		}
		c.faults = p
		return nil
	}
	return c.faults.Add(specs)
}

// FaultStatus reports a configured fault's trigger and final state.
type FaultStatus struct {
	FaultSpec
	Seen  uint64
	Fired bool
}

// Status returns a copy of every entry's current state, in configuration
// order. It is nil for a nil plan.
func (p *FaultPlan) Status() []FaultStatus {
	if p == nil {
		return nil
	}
	out := make([]FaultStatus, len(p.entries))
	for i, e := range p.entries {
		out[i] = FaultStatus{FaultSpec: e.spec, Seen: e.seen, Fired: e.fired}
	}
	return out
}

// trigger advances the occurrence counters for pc and returns the fault that
// fires on this execution, if any.
func (p *FaultPlan) trigger(pc uint32) *faultEntry {
	idxs := p.byPC[pc]
	if len(idxs) == 0 {
		return nil
	}
	var fired *faultEntry
	for _, idx := range idxs {
		e := &p.entries[idx]
		if e.fired {
			continue
		}
		e.seen++
		if e.seen == e.spec.Nth {
			e.fired = true
			fired = e
		}
	}
	return fired
}

// FaultEvent is reported to CPU.OnFault when a fault fires.
type FaultEvent struct {
	PC   uint32
	Nth  uint64
	Kind FaultKind
	Reg  uint8
	Bit  uint8
	When FaultWhen

	// RegBefore and RegAfter hold the register value directly before and
	// after a register fault.
	RegBefore uint32
	RegAfter  uint32

	// OpcodeBefore and OpcodeAfter hold the packed opcode word (first
	// halfword in the low 16 bits, second halfword in the high 16 bits for a
	// 32-bit instruction). WideBefore/WideAfter record each width.
	OpcodeBefore uint32
	OpcodeAfter  uint32
	WideBefore   bool
	WideAfter    bool
}

// FaultState is the serializable snapshot form of a CPU's fault plan.
type FaultState struct {
	Active  bool
	Entries []FaultStatus
}

// SetFaults installs p on the CPU; nil disables injection. OnFault is kept.
func (c *CPU) SetFaults(p *FaultPlan) { c.faults = p }

// Faults returns the active plan, or nil.
func (c *CPU) Faults() *FaultPlan { return c.faults }

func (c *CPU) faultState() FaultState {
	if c.faults == nil {
		return FaultState{}
	}
	status := c.faults.Status()
	return FaultState{Active: true, Entries: status}
}

func (c *CPU) restoreFaults(s FaultState) {
	c.faultCur = nil
	if !s.Active {
		c.faults = nil
		return
	}
	p := &FaultPlan{
		entries: make([]faultEntry, len(s.Entries)),
		byPC:    make(map[uint32][]int, len(s.Entries)),
	}
	for i, st := range s.Entries {
		p.entries[i] = faultEntry{spec: st.FaultSpec, seen: st.Seen, fired: st.Fired}
		p.byPC[st.PC] = append(p.byPC[st.PC], i)
	}
	c.faults = p
}

func (c *CPU) applyRegisterFault(spec FaultSpec) {
	switch spec.Kind {
	case FaultRegZero:
		c.R[spec.Reg] = 0
	case FaultRegOnes:
		c.R[spec.Reg] = 0xFFFFFFFF
	case FaultRegBitFlip:
		c.R[spec.Reg] ^= uint32(1) << spec.Bit
	}
	if spec.Reg == 13 {
		c.syncSP()
	}
}

func packFaultOpcode(hw1, hw2 uint16, wide bool) uint32 {
	if !wide {
		return uint32(hw1)
	}
	return uint32(hw1) | uint32(hw2)<<16
}

// fetchFaultSecondHalf reads the second halfword after an opcode fault turns
// a 16-bit instruction into a 32-bit one. It does not consult the predecode
// cache, which holds the original short instruction's entry.
func (c *CPU) fetchFaultSecondHalf(pc uint32) uint16 {
	if c.CodeFetch != nil {
		c.CodeFetch(pc + 2)
	}
	c.FetchingSecondHalf = true
	hw2 := c.Bus.Read16(pc + 2)
	c.FetchingSecondHalf = false
	return hw2
}

func (c *CPU) emitFault(ev FaultEvent) {
	if c.OnFault != nil {
		c.OnFault(ev)
	}
}

type faultResult struct {
	hw1, hw2 uint16
	wide     bool
	done     bool
}

// faultBefore triggers a matching fault, applies skip or before-timing
// changes, and arms faultAfter for faults whose effects complete after the
// instruction executes. Step calls it only when a plan is installed.
func (c *CPU) faultBefore(pc uint32, itBefore uint8, hw1, hw2 uint16, wide bool) faultResult {
	res := faultResult{hw1: hw1, hw2: hw2, wide: wide}
	c.faultCur = nil
	fault := c.faults.trigger(pc)
	if fault == nil {
		return res
	}
	spec := fault.spec
	ev := FaultEvent{
		PC: pc, Nth: spec.Nth, Kind: spec.Kind,
		Reg: spec.Reg, Bit: spec.Bit, When: spec.When,
	}
	switch spec.Kind {
	case FaultSkip:
		c.Cycles++
		if wide {
			c.R[15] = pc + 4
		} else {
			c.R[15] = pc + 2
		}
		if itBefore != 0 {
			c.advanceIT()
		}
		c.emitFault(ev)
		res.done = true
		return res
	case FaultRegZero, FaultRegOnes, FaultRegBitFlip:
		if spec.When == FaultBefore {
			ev.RegBefore = c.R[spec.Reg]
			c.applyRegisterFault(spec)
			ev.RegAfter = c.R[spec.Reg]
		}
	case FaultOpcodeBitFlip:
		oldWide := wide
		ev.OpcodeBefore = packFaultOpcode(hw1, hw2, wide)
		ev.WideBefore = wide
		if spec.Bit < 16 {
			hw1 ^= uint16(1) << spec.Bit
		} else if wide {
			hw2 ^= uint16(1) << (spec.Bit - 16)
		}
		wide = hw1 >= 0xE800
		if wide && !oldWide {
			hw2 = c.fetchFaultSecondHalf(pc)
		}
		if !wide {
			hw2 = 0
		}
		ev.OpcodeAfter = packFaultOpcode(hw1, hw2, wide)
		ev.WideAfter = wide
		res.hw1, res.hw2, res.wide = hw1, hw2, wide
		fault.event = ev
		c.faultCur = fault
		if wide && !oldWide && c.MPUActive && c.execCheck != nil && !c.execCheck.CheckExec(pc, 4) {
			c.faultCur = nil
			c.emitFault(ev)
			res.done = true
			return res
		}
		return res
	}
	fault.event = ev
	c.faultCur = fault
	return res
}

// faultAfter completes an armed fault after the instruction retires: applies
// post-instruction register corruption and reports the event.
func (c *CPU) faultAfter() {
	fault := c.faultCur
	c.faultCur = nil
	if fault == nil {
		return
	}
	ev := fault.event
	spec := fault.spec
	if spec.Kind.IsRegister() && spec.When == FaultAfter {
		ev.RegBefore = c.R[spec.Reg]
		c.applyRegisterFault(spec)
		ev.RegAfter = c.R[spec.Reg]
	}
	c.emitFault(ev)
}
