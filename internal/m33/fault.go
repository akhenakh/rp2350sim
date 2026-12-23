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
	// FaultPCSkew executes the fetched instruction with its architectural PC
	// value shifted by Skew bytes for PC-relative operands and branch targets.
	// Sequential fallthrough still returns to the actual next instruction.
	FaultPCSkew
	// FaultFetchSkew fetches and executes from pc+Skew, so the instruction
	// stream continues from that fetched address (wrong fetch address).
	FaultFetchSkew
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
	case FaultPCSkew:
		return "pc-skew"
	case FaultFetchSkew:
		return "fetch-skew"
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
	case "pc-skew":
		return FaultPCSkew, nil
	case "fetch-skew":
		return FaultFetchSkew, nil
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
// for register faults, Bit is 0..31 for bit flips (0..15 is the first
// halfword, 16..31 the second halfword of a 32-bit instruction), Skew is an
// even signed byte offset for pc-skew/fetch-skew, and Window is the number of
// consecutive executed instructions affected by skip/opcode-bitflip bursts
// (0 means the default 1).
type FaultSpec struct {
	PC     uint32
	Nth    uint64
	Kind   FaultKind
	Reg    uint8
	Bit    uint8
	When   FaultWhen
	Skew   int32
	Window uint32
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
	case FaultSkip, FaultRegZero, FaultRegOnes, FaultRegBitFlip, FaultOpcodeBitFlip, FaultPCSkew, FaultFetchSkew:
	default:
		return fmt.Errorf("invalid fault kind %d", s.Kind)
	}
	if s.When != FaultBefore && s.When != FaultAfter {
		return fmt.Errorf("invalid fault timing %d", s.When)
	}
	window := s.Window
	if window == 0 {
		window = 1
	}
	if window != 1 && s.Kind != FaultSkip && s.Kind != FaultOpcodeBitFlip {
		return fmt.Errorf("window is only supported for skip and opcode-bitflip")
	}
	switch s.Kind {
	case FaultSkip:
		if s.When != FaultBefore {
			return fmt.Errorf("%s cannot use when=%s", s.Kind, s.When)
		}
		if s.Reg != 0 || s.Bit != 0 || s.Skew != 0 {
			return fmt.Errorf("%s takes only pc, kind, nth and optional window", s.Kind)
		}
	case FaultOpcodeBitFlip:
		if s.When != FaultBefore {
			return fmt.Errorf("%s cannot use when=%s", s.Kind, s.When)
		}
		if s.Reg != 0 || s.Skew != 0 {
			return fmt.Errorf("%s does not take a register or skew", s.Kind)
		}
		if s.Bit > 31 {
			return fmt.Errorf("%s bit %d is outside 0..31", s.Kind, s.Bit)
		}
	case FaultPCSkew, FaultFetchSkew:
		if s.When != FaultBefore {
			return fmt.Errorf("%s cannot use when=%s", s.Kind, s.When)
		}
		if s.Reg != 0 || s.Bit != 0 {
			return fmt.Errorf("%s does not take a register or bit", s.Kind)
		}
		if s.Skew == 0 || s.Skew&1 != 0 || s.Skew < -4096 || s.Skew > 4096 {
			return fmt.Errorf("%s skew %d must be an even nonzero byte offset in -4096..4096", s.Kind, s.Skew)
		}
	case FaultRegZero, FaultRegOnes:
		if window != 1 {
			return fmt.Errorf("window is only supported for skip and opcode-bitflip")
		}
		if s.Reg > 14 {
			return fmt.Errorf("%s register r%d is outside r0..r14", s.Kind, s.Reg)
		}
		if s.Bit != 0 || s.Skew != 0 {
			return fmt.Errorf("%s does not take a bit or skew", s.Kind)
		}
	case FaultRegBitFlip:
		if window != 1 {
			return fmt.Errorf("window is only supported for skip and opcode-bitflip")
		}
		if s.Reg > 14 {
			return fmt.Errorf("%s register r%d is outside r0..r14", s.Kind, s.Reg)
		}
		if s.Bit > 31 {
			return fmt.Errorf("%s bit %d is outside 0..31", s.Kind, s.Bit)
		}
		if s.Skew != 0 {
			return fmt.Errorf("%s does not take a skew", s.Kind)
		}
	}
	if s.Kind != FaultPCSkew && s.Kind != FaultFetchSkew && s.Skew != 0 {
		return fmt.Errorf("skew is only supported for pc-skew and fetch-skew")
	}
	return nil
}

type faultEntry struct {
	spec  FaultSpec
	seen  uint64
	fired bool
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
	due := make(map[trigger]struct{}, len(p.entries))
	for _, e := range p.entries {
		seen[trigger{pc: e.spec.PC, nth: e.spec.Nth}] = struct{}{}
		if !e.fired && e.seen < e.spec.Nth {
			due[trigger{pc: e.spec.PC, nth: e.spec.Nth - e.seen}] = struct{}{}
		}
	}
	next := make([]faultEntry, 0, len(specs))
	for i, spec := range specs {
		if err := spec.Validate(); err != nil {
			return fmt.Errorf("fault %d: %w", i+1, err)
		}
		if spec.Window == 0 {
			spec.Window = 1
		}
		key := trigger{pc: spec.PC, nth: spec.Nth}
		if _, dup := seen[key]; dup {
			return fmt.Errorf("fault %d: duplicate trigger pc=%#x nth=%d", i+1, spec.PC, spec.Nth)
		}
		if _, collide := due[key]; collide {
			return fmt.Errorf("fault %d: trigger pc=%#x nth=%d collides with an existing pending trigger", i+1, spec.PC, spec.Nth)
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
			if fired == nil {
				e.fired = true
				fired = e
			} else {
				// Add rejects future collisions. If a restored or hand-built
				// plan still has two triggers due here, defer the second to
				// the next occurrence instead of marking it fired unapplied.
				e.seen--
			}
		}
	}
	return fired
}

// nextKind reports the kind of the trigger that would fire at pc on the next
// execution, without advancing any counters.
func (p *FaultPlan) nextKind(pc uint32) (FaultKind, bool) {
	for _, idx := range p.byPC[pc] {
		e := &p.entries[idx]
		if !e.fired && e.seen+1 == e.spec.Nth {
			return e.spec.Kind, true
		}
	}
	return 0, false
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

	// ExecPC is the effective instruction address for pc-skew/fetch-skew
	// (otherwise equal to PC). Skew is the configured signed byte offset.
	ExecPC uint32
	Skew   int32

	// Window is the burst length for skip/opcode-bitflip (1 normally), and
	// WindowIndex is this instruction's 1-based position inside the burst.
	Window      uint32
	WindowIndex uint32
}

// FaultBurstState is the serializable snapshot form of an active skip/opcode
// fault window.
type FaultBurstState struct {
	Active    bool
	Spec      FaultSpec
	Remaining uint32
	Total     uint32
	NextIndex uint32
	Nth       uint64
}

type faultBurst struct {
	spec      FaultSpec
	remaining uint32
	total     uint32
	nextIndex uint32
	nth       uint64
}

// FaultState is the serializable snapshot form of a CPU's fault plan.
type FaultState struct {
	Active  bool
	Entries []FaultStatus
}

// SetFaults installs p on the CPU; nil disables injection. OnFault is kept.
// Replacing the plan clears transient fault/burst state.
func (c *CPU) SetFaults(p *FaultPlan) {
	c.faults = p
	c.faultCurActive = false
	c.faultBurst = nil
}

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
	c.faultCurActive = false
	if !s.Active {
		c.faults = nil
		return
	}
	p := &FaultPlan{
		entries: make([]faultEntry, len(s.Entries)),
		byPC:    make(map[uint32][]int, len(s.Entries)),
	}
	for i, st := range s.Entries {
		spec := st.FaultSpec
		if spec.Window == 0 {
			spec.Window = 1
		}
		p.entries[i] = faultEntry{spec: spec, seen: st.Seen, fired: st.Fired}
		p.byPC[st.PC] = append(p.byPC[st.PC], i)
	}
	c.faults = p
}

func (c *CPU) burstState() FaultBurstState {
	if c.faultBurst == nil {
		return FaultBurstState{}
	}
	b := c.faultBurst
	return FaultBurstState{
		Active: true, Spec: b.spec, Remaining: b.remaining,
		Total: b.total, NextIndex: b.nextIndex, Nth: b.nth,
	}
}

func (c *CPU) restoreBurst(s FaultBurstState) {
	if !s.Active {
		c.faultBurst = nil
		return
	}
	spec := s.Spec
	if spec.Window == 0 {
		spec.Window = 1
	}
	c.faultBurst = &faultBurst{
		spec: spec, remaining: s.Remaining, total: s.Total,
		nextIndex: s.NextIndex, nth: s.Nth,
	}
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
	execPC   uint32
	pcSkew   bool
}

func (c *CPU) armFaultAfter(spec FaultSpec, ev FaultEvent) {
	c.faultCurSpec = spec
	c.faultCurEvent = ev
	c.faultCurActive = true
}

func (c *CPU) faultSkip(_ FaultSpec, ev FaultEvent, pc uint32, wide bool, itBefore uint8, res faultResult) faultResult {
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
}

func (c *CPU) faultOpcodeFlip(spec FaultSpec, ev FaultEvent, pc uint32, hw1, hw2 uint16, wide bool, res faultResult) faultResult {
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
	if wide && !oldWide && c.MPUActive && c.execCheck != nil && !c.execCheck.CheckExec(pc, 4) {
		c.emitFault(ev)
		res.done = true
		return res
	}
	c.armFaultAfter(spec, ev)
	return res
}

// faultBefore triggers a matching fault or consumes the next instruction of
// an active skip/opcode burst. It applies immediate effects and arms
// faultAfter for effects that complete after execution. stepFault calls it
// only when a plan is installed.
func (c *CPU) faultBefore(pc uint32, itBefore uint8, hw1, hw2 uint16, wide bool) faultResult {
	res := faultResult{hw1: hw1, hw2: hw2, wide: wide, execPC: pc}
	c.faultCurActive = false

	if b := c.faultBurst; b != nil {
		spec := b.spec
		total, idx, nth := b.total, b.nextIndex, b.nth
		b.remaining--
		b.nextIndex++
		if b.remaining == 0 {
			c.faultBurst = nil
		}
		ev := FaultEvent{
			PC: pc, Nth: nth, Kind: spec.Kind, Reg: spec.Reg, Bit: spec.Bit,
			When: spec.When, Skew: spec.Skew, ExecPC: pc,
			Window: total, WindowIndex: idx,
		}
		switch spec.Kind {
		case FaultSkip:
			return c.faultSkip(spec, ev, pc, wide, itBefore, res)
		case FaultOpcodeBitFlip:
			return c.faultOpcodeFlip(spec, ev, pc, hw1, hw2, wide, res)
		}
		return res
	}
	if c.faults == nil {
		return res
	}
	fault := c.faults.trigger(pc)
	if fault == nil {
		return res
	}
	spec := fault.spec
	window := spec.Window
	if window == 0 {
		window = 1
	}
	ev := FaultEvent{
		PC: pc, Nth: spec.Nth, Kind: spec.Kind, Reg: spec.Reg, Bit: spec.Bit,
		When: spec.When, Skew: spec.Skew, ExecPC: pc,
		Window: window, WindowIndex: 1,
	}
	if window > 1 && (spec.Kind == FaultSkip || spec.Kind == FaultOpcodeBitFlip) {
		c.faultBurst = &faultBurst{
			spec: spec, remaining: window - 1, total: window,
			nextIndex: 2, nth: spec.Nth,
		}
	}
	switch spec.Kind {
	case FaultSkip:
		return c.faultSkip(spec, ev, pc, wide, itBefore, res)
	case FaultOpcodeBitFlip:
		return c.faultOpcodeFlip(spec, ev, pc, hw1, hw2, wide, res)
	case FaultRegZero, FaultRegOnes, FaultRegBitFlip:
		if spec.When == FaultBefore {
			ev.RegBefore = c.R[spec.Reg]
			c.applyRegisterFault(spec)
			ev.RegAfter = c.R[spec.Reg]
		}
		c.armFaultAfter(spec, ev)
		return res
	case FaultPCSkew:
		target := uint32(int64(pc) + int64(spec.Skew))
		ev.ExecPC = target
		res.execPC = target
		res.pcSkew = true
		c.armFaultAfter(spec, ev)
		return res
	case FaultFetchSkew:
		target := uint32(int64(pc) + int64(spec.Skew))
		ev.ExecPC = target
		ev.OpcodeBefore = packFaultOpcode(hw1, hw2, wide)
		ev.WideBefore = wide
		res.execPC = target
		// Validate execute permission before reading the skewed target so a
		// denied fetch is reported as IACCVIOL rather than as a data-read
		// DACCVIOL from the halfword read.
		if c.MPUActive && c.execCheck != nil && !c.execCheck.CheckExec(target, 2) {
			c.emitFault(ev)
			res.done = true
			return res
		}
		nh1, nh2, nwide := c.fetch(target)
		ev.OpcodeAfter = packFaultOpcode(nh1, nh2, nwide)
		ev.WideAfter = nwide
		res.hw1, res.hw2, res.wide = nh1, nh2, nwide
		if c.TracePC != nil {
			c.TracePC(c, target, nh1)
		}
		if nwide && c.MPUActive && c.execCheck != nil && !c.execCheck.CheckExec(target, 4) {
			c.emitFault(ev)
			res.done = true
			return res
		}
		c.armFaultAfter(spec, ev)
		return res
	}
	return res
}

// faultAfter completes an armed fault after the instruction retires: applies
// post-instruction register corruption and reports the event.
func (c *CPU) faultAfter() {
	if !c.faultCurActive {
		return
	}
	c.faultCurActive = false
	ev := c.faultCurEvent
	spec := c.faultCurSpec
	if spec.Kind.IsRegister() && spec.When == FaultAfter {
		ev.RegBefore = c.R[spec.Reg]
		c.applyRegisterFault(spec)
		ev.RegAfter = c.R[spec.Reg]
	}
	c.emitFault(ev)
}
