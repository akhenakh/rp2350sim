package m33

import (
	"strings"
	"testing"
)

func installFaults(t *testing.T, c *CPU, specs ...FaultSpec) *FaultPlan {
	t.Helper()
	p, err := NewFaultPlan(specs)
	if err != nil {
		t.Fatal(err)
	}
	c.SetFaults(p)
	return p
}

func TestFaultSpecValidation(t *testing.T) {
	valid := []FaultSpec{
		{PC: 0x20000000, Nth: 1, Kind: FaultSkip},
		{PC: 0x20000000, Nth: 2, Kind: FaultRegZero, Reg: 14, When: FaultAfter},
		{PC: 0x20000000, Nth: 1, Kind: FaultRegOnes, Reg: 0},
		{PC: 0x20000000, Nth: 1, Kind: FaultRegBitFlip, Reg: 7, Bit: 31},
		{PC: 0x20000000, Nth: 3, Kind: FaultOpcodeBitFlip, Bit: 16},
		{PC: 0x20000000, Nth: 1, Kind: FaultPCSkew, Skew: -2},
		{PC: 0x20000000, Nth: 1, Kind: FaultFetchSkew, Skew: 4, Window: 1},
		{PC: 0x20000000, Nth: 1, Kind: FaultSkip, Window: 3},
		{PC: 0x20000000, Nth: 1, Kind: FaultOpcodeBitFlip, Bit: 4, Window: 2},
	}
	for i, s := range valid {
		if err := s.Validate(); err != nil {
			t.Errorf("valid[%d]: %v", i, err)
		}
	}
	invalid := []FaultSpec{
		{PC: 0x20000001, Nth: 1, Kind: FaultSkip},
		{PC: 0x20000000, Nth: 0, Kind: FaultSkip},
		{PC: 0x20000000, Nth: 1, Kind: FaultKind(0)},
		{PC: 0x20000000, Nth: 1, Kind: FaultKind(99)},
		{PC: 0x20000000, Nth: 1, Kind: FaultSkip, When: FaultAfter},
		{PC: 0x20000000, Nth: 1, Kind: FaultSkip, Reg: 1},
		{PC: 0x20000000, Nth: 1, Kind: FaultSkip, Bit: 1},
		{PC: 0x20000000, Nth: 1, Kind: FaultOpcodeBitFlip, When: FaultAfter},
		{PC: 0x20000000, Nth: 1, Kind: FaultOpcodeBitFlip, Reg: 1},
		{PC: 0x20000000, Nth: 1, Kind: FaultOpcodeBitFlip, Bit: 32},
		{PC: 0x20000000, Nth: 1, Kind: FaultRegZero, Reg: 15},
		{PC: 0x20000000, Nth: 1, Kind: FaultRegZero, Bit: 1},
		{PC: 0x20000000, Nth: 1, Kind: FaultRegOnes, Reg: 15},
		{PC: 0x20000000, Nth: 1, Kind: FaultRegBitFlip, Reg: 15, Bit: 1},
		{PC: 0x20000000, Nth: 1, Kind: FaultRegBitFlip, Reg: 1, Bit: 32},
		{PC: 0x20000000, Nth: 1, Kind: FaultPCSkew},
		{PC: 0x20000000, Nth: 1, Kind: FaultPCSkew, Skew: 1},
		{PC: 0x20000000, Nth: 1, Kind: FaultFetchSkew, Skew: 4098},
		{PC: 0x20000000, Nth: 1, Kind: FaultFetchSkew, Skew: -2, Window: 2},
		{PC: 0x20000000, Nth: 1, Kind: FaultSkip, Skew: 2},
		{PC: 0x20000000, Nth: 1, Kind: FaultPCSkew, Skew: 2, Reg: 1},
		{PC: 0x20000000, Nth: 1, Kind: FaultFetchSkew, Skew: 2, Bit: 1},
		{PC: 0x20000000, Nth: 1, Kind: FaultOpcodeBitFlip, Bit: 1, Skew: 2},
		{PC: 0x20000000, Nth: 1, Kind: FaultRegZero, Reg: 1, Window: 2},
		{PC: 0x20000000, Nth: 1, Kind: FaultPCSkew, Skew: 2, When: FaultAfter},
	}
	for i, s := range invalid {
		if err := s.Validate(); err == nil {
			t.Errorf("invalid[%d] accepted: %+v", i, s)
		}
	}
	for in, want := range map[string]FaultKind{
		"skip": FaultSkip, "reg_zero": FaultRegZero, "reg-ones": FaultRegOnes,
		"REG_BITFLIP": FaultRegBitFlip, "opcode-bitflip": FaultOpcodeBitFlip,
		"pc_skew": FaultPCSkew, "fetch-skew": FaultFetchSkew,
	} {
		got, err := ParseFaultKind(in)
		if err != nil || got != want {
			t.Errorf("ParseFaultKind(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	if _, err := ParseFaultKind("bogus"); err == nil {
		t.Fatal("bad fault kind accepted")
	}
	if FaultKind(0).String() == "" || FaultKind(250).String() == "" || FaultWhen(9).String() == "" {
		t.Fatal("unknown enum string is empty")
	}
	if !FaultRegBitFlip.IsRegister() || FaultSkip.IsRegister() || FaultOpcodeBitFlip.IsRegister() {
		t.Fatal("IsRegister wrong")
	}
}

func TestNewFaultPlanRejectsDuplicateTrigger(t *testing.T) {
	_, err := NewFaultPlan([]FaultSpec{
		{PC: 0x20000000, Nth: 1, Kind: FaultSkip},
		{PC: 0x20000000, Nth: 1, Kind: FaultRegZero, Reg: 0},
	})
	if err == nil || !strings.Contains(err.Error(), "duplicate trigger") {
		t.Fatalf("duplicate trigger error = %v", err)
	}
	if _, err := NewFaultPlan([]FaultSpec{{PC: 0x20000001, Nth: 1, Kind: FaultSkip}}); err == nil {
		t.Fatal("odd PC accepted")
	}
	if p, err := NewFaultPlan(nil); err != nil || len(p.Status()) != 0 {
		t.Fatalf("empty plan = %v, %v", p, err)
	}
	if (*FaultPlan)(nil).Status() != nil {
		t.Fatal("nil plan status is non-nil")
	}
}

func TestFaultSkip16And32Bit(t *testing.T) {
	bus := newExecBus()
	const base = 0x20000000
	bus.Write16(base, 0x3001)   // adds r0, #1
	bus.Write16(base+2, 0x3002) // adds r0, #2
	c := New(bus)
	c.R[15] = base
	var events []FaultEvent
	c.OnFault = func(ev FaultEvent) { events = append(events, ev) }
	p := installFaults(t, c, FaultSpec{PC: base, Nth: 1, Kind: FaultSkip})

	c.Step()
	if c.R[0] != 0 || c.R[15] != base+2 || c.Cycles != 1 {
		t.Fatalf("skip16: r0=%#x pc=%#x cycles=%d", c.R[0], c.R[15], c.Cycles)
	}
	st := p.Status()[0]
	if !st.Fired || st.Seen != 1 {
		t.Fatalf("skip16 status = %+v", st)
	}
	c.Step()
	if c.R[0] != 2 || c.R[15] != base+4 || c.Cycles != 2 {
		t.Fatalf("after skip16: r0=%#x pc=%#x cycles=%d", c.R[0], c.R[15], c.Cycles)
	}
	if len(events) != 1 || events[0].Kind != FaultSkip || events[0].PC != base || events[0].Nth != 1 {
		t.Fatalf("skip16 events = %+v", events)
	}

	bus2 := newExecBus()
	bus2.Write16(base, 0xEA4F)   // mov.w r0, r1
	bus2.Write16(base+2, 0x0001) // second halfword
	bus2.Write16(base+4, 0x3001) // adds r0, #1
	c2 := New(bus2)
	c2.R[15] = base
	c2.R[1] = 0x55
	installFaults(t, c2, FaultSpec{PC: base, Nth: 1, Kind: FaultSkip})
	c2.Step()
	if c2.R[0] != 0 || c2.R[15] != base+4 || c2.Cycles != 1 {
		t.Fatalf("skip32: r0=%#x pc=%#x cycles=%d", c2.R[0], c2.R[15], c2.Cycles)
	}
	c2.Step()
	if c2.R[0] != 1 || c2.R[15] != base+6 {
		t.Fatalf("after skip32: r0=%#x pc=%#x", c2.R[0], c2.R[15])
	}
}

func TestFaultSkipRespectsITCondition(t *testing.T) {
	const base = 0x20000020
	setup := func(z bool) (*CPU, *FaultPlan, *[]FaultEvent) {
		bus := newExecBus()
		bus.Write16(base, 0xBF08)   // it eq
		bus.Write16(base+2, 0x3001) // adds r0, #1 (condition EQ)
		bus.Write16(base+4, 0x3002) // adds r0, #2
		c := New(bus)
		c.R[15] = base
		if z {
			c.APSR = flagZ
		}
		var events []FaultEvent
		c.OnFault = func(ev FaultEvent) { events = append(events, ev) }
		p := installFaults(t, c, FaultSpec{PC: base + 2, Nth: 1, Kind: FaultSkip})
		return c, p, &events
	}

	c, p, events := setup(true)
	c.Step() // IT EQ
	c.Step() // fault skips adds r0,#1
	if c.R[0] != 0 || c.R[15] != base+4 || c.itstate != 0 {
		t.Fatalf("true IT skip: r0=%#x pc=%#x it=%#x", c.R[0], c.R[15], c.itstate)
	}
	st := p.Status()[0]
	if !st.Fired || st.Seen != 1 || len(*events) != 1 {
		t.Fatalf("true IT skip status=%+v events=%v", st, *events)
	}
	c.Step() // adds r0,#2 outside the IT block
	if c.R[0] != 2 || c.R[15] != base+6 {
		t.Fatalf("after true IT skip: r0=%#x pc=%#x", c.R[0], c.R[15])
	}

	c, p, events = setup(false)
	c.Step() // IT EQ
	c.Step() // condition false: instruction skipped, fault must not count
	st = p.Status()[0]
	if st.Fired || st.Seen != 0 || len(*events) != 0 {
		t.Fatalf("condition-false IT counted fault: status=%+v events=%v", st, *events)
	}
	if c.R[0] != 0 || c.R[15] != base+4 {
		t.Fatalf("condition-false IT state: r0=%#x pc=%#x", c.R[0], c.R[15])
	}
	c.Step() // adds r0,#2
	if c.R[0] != 2 {
		t.Fatalf("after condition-false IT: r0=%#x", c.R[0])
	}
}

func TestFaultSkipAdvancesITState(t *testing.T) {
	const base = 0x20000040
	bus := newExecBus()
	bus.Write16(base, 0xBF0C)   // ite eq
	bus.Write16(base+2, 0x4608) // moveq r0, r1
	bus.Write16(base+4, 0x461A) // movne r2, r3
	c := New(bus)
	c.R[15] = base
	c.R[1] = 0xAA
	c.R[3] = 0xBB
	c.APSR = flagZ
	installFaults(t, c, FaultSpec{PC: base + 2, Nth: 1, Kind: FaultSkip})
	c.Step() // ITE EQ: mask sets second condition NE
	c.Step() // skipped by the fault
	if c.R[0] != 0 || c.itstate == 0 {
		t.Fatalf("after ITE skip: r0=%#x it=%#x", c.R[0], c.itstate)
	}
	c.Step() // NE is false when Z is set, unless the IT state failed to advance
	if c.R[2] != 0 || c.itstate != 0 {
		t.Fatalf("ITE second slot: r2=%#x it=%#x, want r2=0 it=0", c.R[2], c.itstate)
	}
}

func TestFaultRegisterCorruption(t *testing.T) {
	const base = 0x20000060
	cases := []struct {
		name   string
		kind   FaultKind
		when   FaultWhen
		bit    uint8
		wantR0 uint32
		old    uint32
		new    uint32
	}{
		{"before-zero", FaultRegZero, FaultBefore, 0, 3, 0x10, 0},
		{"after-zero", FaultRegZero, FaultAfter, 0, 0, 0x13, 0},
		{"before-ones", FaultRegOnes, FaultBefore, 0, 2, 0x10, 0xFFFFFFFF},
		{"after-ones", FaultRegOnes, FaultAfter, 0, 0xFFFFFFFF, 0x13, 0xFFFFFFFF},
		{"before-bitflip", FaultRegBitFlip, FaultBefore, 4, 3, 0x10, 0},
		{"after-bitflip", FaultRegBitFlip, FaultAfter, 4, 3, 0x13, 0x03},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bus := newExecBus()
			bus.Write16(base, 0x3003) // adds r0, #3
			c := New(bus)
			c.R[15] = base
			c.R[0] = 0x10
			var events []FaultEvent
			c.OnFault = func(ev FaultEvent) { events = append(events, ev) }
			installFaults(t, c, FaultSpec{
				PC: base, Nth: 1, Kind: tc.kind, Reg: 0, Bit: tc.bit, When: tc.when,
			})
			c.Step()
			if c.R[0] != tc.wantR0 {
				t.Fatalf("r0 = %#x, want %#x", c.R[0], tc.wantR0)
			}
			if len(events) != 1 {
				t.Fatalf("events = %v", events)
			}
			ev := events[0]
			if ev.Kind != tc.kind || ev.When != tc.when || ev.Reg != 0 ||
				ev.RegBefore != tc.old || ev.RegAfter != tc.new {
				t.Fatalf("event = %+v, want before=%#x after=%#x", ev, tc.old, tc.new)
			}
		})
	}
}

func TestFaultRegisterSPBankSync(t *testing.T) {
	const base = 0x20000080
	bus := newExecBus()
	bus.Write16(base, 0xBF00) // nop
	c := New(bus)
	c.R[15] = base
	c.R[13] = 0x20002000
	c.MSP = 0x20001000
	c.PSP = 0x20002000
	c.CONTROL = 2 // thread uses PSP
	installFaults(t, c, FaultSpec{
		PC: base, Nth: 1, Kind: FaultRegOnes, Reg: 13, When: FaultAfter,
	})
	c.Step()
	if c.R[13] != 0xFFFFFFFF || c.PSP != 0xFFFFFFFF {
		t.Fatalf("after SP fault: r13=%#x psp=%#x", c.R[13], c.PSP)
	}
	if c.MSP != 0x20001000 {
		t.Fatalf("MSP changed: %#x", c.MSP)
	}

	c2 := New(bus)
	c2.R[15] = base
	c2.R[13] = 0x20001000
	c2.MSP = 0x20001000
	installFaults(t, c2, FaultSpec{
		PC: base, Nth: 1, Kind: FaultRegZero, Reg: 13, When: FaultBefore,
	})
	c2.Step()
	if c2.R[13] != 0 || c2.MSP != 0 {
		t.Fatalf("before SP fault: r13=%#x msp=%#x", c2.R[13], c2.MSP)
	}
}

func TestFaultOpcodeBitFlipTransient(t *testing.T) {
	const base = 0x200000A0
	bus := newExecBus()
	bus.Write16(base, 0x3001)   // adds r0, #1
	bus.Write16(base+2, 0xE7FD) // b base
	c := New(bus)
	c.R[15] = base
	var events []FaultEvent
	c.OnFault = func(ev FaultEvent) { events = append(events, ev) }
	installFaults(t, c, FaultSpec{
		PC: base, Nth: 1, Kind: FaultOpcodeBitFlip, Bit: 0,
	})
	c.Step() // 0x3001 -> 0x3000 (adds r0, #0)
	if c.R[0] != 0 {
		t.Fatalf("corrupted adds r0 = %#x", c.R[0])
	}
	if len(events) != 1 || events[0].OpcodeBefore != 0x3001 || events[0].OpcodeAfter != 0x3000 ||
		events[0].WideBefore || events[0].WideAfter {
		t.Fatalf("16-bit opcode event = %+v", events)
	}
	c.Step() // branch back to base
	c.Step() // cached instruction must still be the intact adds r0,#1
	if c.R[0] != 1 {
		t.Fatalf("transient flip corrupted cached opcode: r0=%#x", c.R[0])
	}

	bus2 := newExecBus()
	bus2.Write16(base, 0xEA4F)   // mov.w r0, r1
	bus2.Write16(base+2, 0x0001) // rn = r1
	c2 := New(bus2)
	c2.R[15] = base
	c2.R[0] = 7
	c2.R[1] = 9
	var ev2 []FaultEvent
	c2.OnFault = func(ev FaultEvent) { ev2 = append(ev2, ev) }
	installFaults(t, c2, FaultSpec{
		PC: base, Nth: 1, Kind: FaultOpcodeBitFlip, Bit: 16,
	})
	c2.Step() // second halfword bit 0: mov.w r0, r0
	if c2.R[0] != 7 {
		t.Fatalf("corrupted 32-bit mov.w r0 = %#x, want 7", c2.R[0])
	}
	if len(ev2) != 1 || ev2[0].OpcodeBefore != 0x0001EA4F || ev2[0].OpcodeAfter != 0x0000EA4F ||
		!ev2[0].WideBefore || !ev2[0].WideAfter {
		t.Fatalf("32-bit opcode event = %+v", ev2)
	}
}

func TestFaultOpcodeBitFlipIgnoresMissingSecondHalfword(t *testing.T) {
	const base = 0x200000C0
	bus := newExecBus()
	bus.Write16(base, 0x3001)
	c := New(bus)
	c.R[15] = base
	var events []FaultEvent
	c.OnFault = func(ev FaultEvent) { events = append(events, ev) }
	installFaults(t, c, FaultSpec{
		PC: base, Nth: 1, Kind: FaultOpcodeBitFlip, Bit: 16,
	})
	c.Step()
	if c.R[0] != 1 || len(events) != 1 ||
		events[0].OpcodeBefore != 0x3001 || events[0].OpcodeAfter != 0x3001 {
		t.Fatalf("16-bit second-halfword flip: r0=%#x events=%+v", c.R[0], events)
	}
}

// faultCoprocBus records the CP0 coprocessor dispatch so a corrupted
// short->wide opcode can be observed without interrupting on an unimplemented
// instruction.
type faultCoprocBus struct {
	*testBus
	called   bool
	hw1, hw2 uint16
}

func (b *faultCoprocBus) ExecGPIOCoproc(c *CPU, hw1, hw2 uint16) {
	b.called = true
	b.hw1, b.hw2 = hw1, hw2
	c.R[0] = 0xC0DE
}

func TestFaultOpcodeFlipShortToWide(t *testing.T) {
	const base = 0x200000D0
	bus := &faultCoprocBus{testBus: newExecBus()}
	bus.Write16(base, 0xE7FD)   // b base (16-bit)
	bus.Write16(base+2, 0x0034) // second halfword fetched only after the flip
	c := New(bus)
	c.R[15] = base
	var codeFetch []uint32
	c.CodeFetch = func(addr uint32) { codeFetch = append(codeFetch, addr) }
	var events []FaultEvent
	c.OnFault = func(ev FaultEvent) { events = append(events, ev) }
	installFaults(t, c, FaultSpec{
		PC: base, Nth: 1, Kind: FaultOpcodeBitFlip, Bit: 11,
	})
	c.Step() // 0xE7FD ^ 0x0800 = 0xEFFD, a 32-bit encoding
	if !bus.called || bus.hw1 != 0xEFFD || bus.hw2 != 0x0034 {
		t.Fatalf("coproc fetch: called=%v hw1=%#x hw2=%#x", bus.called, bus.hw1, bus.hw2)
	}
	if c.R[0] != 0xC0DE || c.R[15] != base+4 {
		t.Fatalf("short->wide: r0=%#x pc=%#x", c.R[0], c.R[15])
	}
	if len(events) != 1 || events[0].WideBefore || !events[0].WideAfter ||
		events[0].OpcodeBefore != 0xE7FD || events[0].OpcodeAfter != 0x0034EFFD {
		t.Fatalf("short->wide event = %+v", events)
	}
	found := false
	for _, addr := range codeFetch {
		if addr == base+2 {
			found = true
		}
	}
	if !found {
		t.Fatalf("CodeFetch did not observe second halfword: %v", codeFetch)
	}
}

func TestFaultOpcodeFlipWideToShort(t *testing.T) {
	const base = 0x200000E0
	bus := newExecBus()
	bus.Write16(base, 0xEA4F)   // mov.w r0, r1
	bus.Write16(base+2, 0x0001) // ignored after the flip
	bus.Write16(base+4, 0xBF00) // nop
	c := New(bus)
	c.R[15] = base
	c.R[1] = 0x20001000
	var events []FaultEvent
	c.OnFault = func(ev FaultEvent) { events = append(events, ev) }
	installFaults(t, c, FaultSpec{
		PC: base, Nth: 1, Kind: FaultOpcodeBitFlip, Bit: 15,
	})
	c.Step() // 0xEA4F ^ 0x8000 = 0x6A4F, a 16-bit load
	if c.Halted {
		t.Fatalf("wide->short halted: %s", c.HaltReason)
	}
	if c.R[15] != base+2 {
		t.Fatalf("wide->short pc = %#x, want %#x", c.R[15], base+2)
	}
	if len(events) != 1 || !events[0].WideBefore || events[0].WideAfter ||
		events[0].OpcodeBefore != 0x0001EA4F || events[0].OpcodeAfter != 0x6A4F {
		t.Fatalf("wide->short event = %+v", events)
	}
}

func TestFaultOpcodeFlipCanHalt(t *testing.T) {
	const base = 0x20000100
	bus := newExecBus()
	bus.Write16(base, 0xBF00) // nop
	c := New(bus)
	c.R[15] = base
	installFaults(t, c, FaultSpec{
		PC: base, Nth: 1, Kind: FaultOpcodeBitFlip, Bit: 8,
	})
	c.Step() // 0xBF00 ^ 0x0100 = 0xBE00 (BKPT)
	if !c.Halted || !strings.Contains(c.HaltReason, "BKPT") {
		t.Fatalf("corrupted BKPT: halted=%v reason=%q", c.Halted, c.HaltReason)
	}
	if c.R[15] != base+2 {
		t.Fatalf("corrupted BKPT pc = %#x", c.R[15])
	}
}

func TestFaultNthAndMultipleTriggers(t *testing.T) {
	const base = 0x20000120
	bus := newExecBus()
	bus.Write16(base, 0x3001)   // adds r0, #1
	bus.Write16(base+2, 0xE7FD) // b base
	c := New(bus)
	c.R[15] = base
	var events []FaultEvent
	c.OnFault = func(ev FaultEvent) { events = append(events, ev) }
	p := installFaults(t, c,
		FaultSpec{PC: base, Nth: 1, Kind: FaultRegZero, Reg: 0, When: FaultAfter},
		FaultSpec{PC: base, Nth: 2, Kind: FaultRegOnes, Reg: 0, When: FaultAfter},
	)
	c.Step() // occurrence 1: 1 -> 0
	c.Step() // branch
	if c.R[0] != 0 || len(events) != 1 || events[0].Nth != 1 ||
		events[0].RegBefore != 1 || events[0].RegAfter != 0 {
		t.Fatalf("first trigger: r0=%#x events=%+v", c.R[0], events)
	}
	st := p.Status()
	if !st[0].Fired || st[0].Seen != 1 || st[1].Fired || st[1].Seen != 1 {
		t.Fatalf("status after first trigger = %+v", st)
	}
	c.Step() // occurrence 2: 1 -> 0xffffffff
	if c.R[0] != 0xFFFFFFFF || len(events) != 2 || events[1].Nth != 2 {
		t.Fatalf("second trigger: r0=%#x events=%+v", c.R[0], events)
	}
	st = p.Status()
	if !st[0].Fired || st[0].Seen != 1 || !st[1].Fired || st[1].Seen != 2 {
		t.Fatalf("final status = %+v", st)
	}
}

func TestFaultPlanSnapshotProgress(t *testing.T) {
	const base = 0x20000140
	bus := newExecBus()
	bus.Write16(base, 0x3001)   // adds r0, #1
	bus.Write16(base+2, 0xE7FD) // b base
	c := New(bus)
	c.R[15] = base
	installFaults(t, c, FaultSpec{
		PC: base, Nth: 2, Kind: FaultRegZero, Reg: 0, When: FaultAfter,
	})
	c.Step() // occurrence 1: r0=1, not fired
	c.Step() // branch back
	if c.R[15] != base {
		t.Fatalf("pre-snapshot pc = %#x", c.R[15])
	}
	s := c.Snapshot()
	if !s.Faults.Active || len(s.Faults.Entries) != 1 || s.Faults.Entries[0].Seen != 1 || s.Faults.Entries[0].Fired {
		t.Fatalf("snapshot faults = %+v", s.Faults)
	}

	bus2 := newExecBus()
	bus2.Write16(base, 0x3001)
	bus2.Write16(base+2, 0xE7FD)
	c2 := New(bus2)
	var events []FaultEvent
	c2.OnFault = func(ev FaultEvent) { events = append(events, ev) }
	c2.Restore(s)
	if c2.R[0] != 1 || c2.R[15] != base {
		t.Fatalf("restored state: r0=%#x pc=%#x", c2.R[0], c2.R[15])
	}
	c2.Step() // occurrence 2 triggers after the instruction
	if c2.R[0] != 0 || len(events) != 1 || events[0].Nth != 2 {
		t.Fatalf("post-restore trigger: r0=%#x events=%+v", c2.R[0], events)
	}
	st := c2.Faults().Status()[0]
	if !st.Fired || st.Seen != 2 {
		t.Fatalf("post-restore status = %+v", st)
	}

	noFaults := c2.Snapshot()
	noFaults.Faults = FaultState{}
	c3 := New(bus2)
	c3.SetFaults(mustPlan(t, FaultSpec{PC: base, Nth: 1, Kind: FaultSkip}))
	c3.Restore(noFaults)
	if c3.Faults() != nil {
		t.Fatal("restoring a faultless snapshot kept the old plan")
	}
	kept := make(chan struct{}, 1)
	c3.OnFault = func(FaultEvent) { kept <- struct{}{} }
	c3.SetFaults(mustPlan(t, FaultSpec{PC: base, Nth: 1, Kind: FaultSkip}))
	c3.Restore(c3.Snapshot())
	if c3.OnFault == nil {
		t.Fatal("Restore dropped OnFault")
	}
}

func TestFaultPCSkew(t *testing.T) {
	const base = 0x20000200
	// A relative branch with its offset untouched lands two bytes earlier.
	bus := newExecBus()
	bus.Write16(base, 0xE7FE) // b .
	c := New(bus)
	c.R[15] = base
	var events []FaultEvent
	c.OnFault = func(ev FaultEvent) { events = append(events, ev) }
	installFaults(t, c, FaultSpec{PC: base, Nth: 1, Kind: FaultPCSkew, Skew: -2})
	c.Step()
	if c.R[15] != base-2 {
		t.Fatalf("pc-skew branch target = %#x, want %#x", c.R[15], base-2)
	}
	if len(events) != 1 || events[0].Kind != FaultPCSkew || events[0].PC != base ||
		events[0].ExecPC != base-2 || events[0].Skew != -2 {
		t.Fatalf("pc-skew branch event = %+v", events)
	}

	// Non-branch fallthrough still resumes at the real next instruction.
	bus2 := newExecBus()
	bus2.Write16(base, 0x3001) // adds r0, #1
	c2 := New(bus2)
	c2.R[15] = base
	installFaults(t, c2, FaultSpec{PC: base, Nth: 1, Kind: FaultPCSkew, Skew: 2})
	c2.Step()
	if c2.R[0] != 1 || c2.R[15] != base+2 {
		t.Fatalf("pc-skew fallthrough: r0=%d pc=%#x", c2.R[0], c2.R[15])
	}

	// A PC-relative literal load uses the skewed PC+4 base, then falls through.
	bus3 := newExecBus()
	bus3.Write16(base, 0x4800) // ldr r0, [pc, #0]
	bus3.Write32(base+4, 0xAAAAAAAA)
	bus3.Write32(base+8, 0x12345678)
	c3 := New(bus3)
	c3.R[15] = base
	installFaults(t, c3, FaultSpec{PC: base, Nth: 1, Kind: FaultPCSkew, Skew: 4})
	c3.Step()
	if c3.R[0] != 0x12345678 || c3.R[15] != base+2 {
		t.Fatalf("pc-skew literal: r0=%#x pc=%#x", c3.R[0], c3.R[15])
	}

	// 32-bit instructions keep their width and fall through to the real next PC.
	bus4 := newExecBus()
	bus4.Write16(base, 0xEA4F)   // mov.w r0, r1
	bus4.Write16(base+2, 0x0001) // rn = r1
	c4 := New(bus4)
	c4.R[15] = base
	c4.R[1] = 7
	installFaults(t, c4, FaultSpec{PC: base, Nth: 1, Kind: FaultPCSkew, Skew: -2})
	c4.Step()
	if c4.R[0] != 7 || c4.R[15] != base+4 {
		t.Fatalf("pc-skew wide fallthrough: r0=%d pc=%#x", c4.R[0], c4.R[15])
	}
}

func TestFaultFetchSkew(t *testing.T) {
	const base = 0x20000240
	bus := newExecBus()
	bus.Write16(base, 0x3001)   // adds r0, #1 (intended)
	bus.Write16(base+2, 0x3002) // adds r0, #2 (skewed fetch target)
	c := New(bus)
	c.R[15] = base
	var events []FaultEvent
	c.OnFault = func(ev FaultEvent) { events = append(events, ev) }
	installFaults(t, c, FaultSpec{PC: base, Nth: 1, Kind: FaultFetchSkew, Skew: 2})
	c.Step()
	if c.R[0] != 2 || c.R[15] != base+4 {
		t.Fatalf("fetch-skew: r0=%d pc=%#x, want 2/%#x", c.R[0], c.R[15], base+4)
	}
	if len(events) != 1 || events[0].PC != base || events[0].ExecPC != base+2 ||
		events[0].Skew != 2 || events[0].OpcodeBefore != 0x3001 ||
		events[0].OpcodeAfter != 0x3002 || events[0].WideAfter {
		t.Fatalf("fetch-skew event = %+v", events)
	}

	// A negative skew executes the preceding instruction, then resumes in order.
	bus2 := newExecBus()
	bus2.Write16(base-2, 0x3005) // adds r0, #5
	bus2.Write16(base, 0x3001)   // adds r0, #1
	c2 := New(bus2)
	c2.R[15] = base
	installFaults(t, c2, FaultSpec{PC: base, Nth: 1, Kind: FaultFetchSkew, Skew: -2})
	c2.Step() // executes adds r0,#5 at base-2, PC becomes base
	if c2.R[0] != 5 || c2.R[15] != base {
		t.Fatalf("negative fetch-skew first step: r0=%d pc=%#x", c2.R[0], c2.R[15])
	}
	c2.Step() // normal adds r0,#1 at base
	if c2.R[0] != 6 || c2.R[15] != base+2 {
		t.Fatalf("negative fetch-skew resume: r0=%d pc=%#x", c2.R[0], c2.R[15])
	}

	// Skewing onto a 32-bit instruction adopts its width and stream.
	bus3 := newExecBus()
	bus3.Write16(base, 0x3001)   // short instruction
	bus3.Write16(base+2, 0xEA4F) // mov.w r0, r1
	bus3.Write16(base+4, 0x0001)
	c3 := New(bus3)
	c3.R[15] = base
	c3.R[1] = 9
	var ev3 []FaultEvent
	c3.OnFault = func(ev FaultEvent) { ev3 = append(ev3, ev) }
	installFaults(t, c3, FaultSpec{PC: base, Nth: 1, Kind: FaultFetchSkew, Skew: 2})
	c3.Step()
	if c3.R[0] != 9 || c3.R[15] != base+6 ||
		len(ev3) != 1 || !ev3[0].WideAfter || ev3[0].OpcodeAfter != 0x0001EA4F {
		t.Fatalf("wide fetch-skew: r0=%d pc=%#x events=%+v", c3.R[0], c3.R[15], ev3)
	}
}

func TestFaultWindow(t *testing.T) {
	const base = 0x20000280
	newBus := func() *testBus {
		bus := newExecBus()
		bus.Write16(base, 0x3001)   // adds r0, #1
		bus.Write16(base+2, 0x3002) // adds r0, #2
		bus.Write16(base+4, 0x3003) // adds r0, #3
		bus.Write16(base+6, 0x3004) // adds r0, #4
		bus.Write16(base+8, 0x3001) // adds r0, #1
		return bus
	}

	// Skip three consecutive executed instructions.
	c := New(newBus())
	c.R[15] = base
	var events []FaultEvent
	c.OnFault = func(ev FaultEvent) { events = append(events, ev) }
	installFaults(t, c, FaultSpec{PC: base, Nth: 1, Kind: FaultSkip, Window: 3})
	for range 3 {
		c.Step()
	}
	if c.R[0] != 0 || c.R[15] != base+6 {
		t.Fatalf("skip window first 3: r0=%d pc=%#x", c.R[0], c.R[15])
	}
	if len(events) != 3 || events[0].WindowIndex != 1 || events[1].WindowIndex != 2 ||
		events[2].WindowIndex != 3 || events[2].Window != 3 || events[2].PC != base+4 {
		t.Fatalf("skip window events = %+v", events)
	}
	if snap := c.Snapshot(); snap.FaultBurst.Active {
		t.Fatalf("burst remained active after window: %+v", snap.FaultBurst)
	}
	c.Step() // normal adds r0,#4
	if c.R[0] != 4 || c.R[15] != base+8 {
		t.Fatalf("after skip window: r0=%d pc=%#x", c.R[0], c.R[15])
	}
	if st := c.Faults().Status()[0]; !st.Fired || st.Seen != 1 {
		t.Fatalf("skip window status = %+v", st)
	}

	// Opcode bit-flip window applies to the trigger and the next instruction,
	// and survives snapshot/restore mid-burst.
	c2 := New(newBus())
	c2.R[15] = base
	var ev2 []FaultEvent
	c2.OnFault = func(ev FaultEvent) { ev2 = append(ev2, ev) }
	installFaults(t, c2, FaultSpec{PC: base, Nth: 1, Kind: FaultOpcodeBitFlip, Bit: 0, Window: 2})
	c2.Step() // 0x3001 ^ 1 = 0x3000 adds #0
	if c2.R[0] != 0 || c2.R[15] != base+2 {
		t.Fatalf("opcode window step1: r0=%d pc=%#x", c2.R[0], c2.R[15])
	}
	snap := c2.Snapshot()
	if !snap.FaultBurst.Active || snap.FaultBurst.Remaining != 1 ||
		snap.FaultBurst.NextIndex != 2 || snap.FaultBurst.Total != 2 {
		t.Fatalf("mid-burst snapshot = %+v", snap.FaultBurst)
	}
	c3 := New(newBus())
	c3.Restore(snap)
	var ev3 []FaultEvent
	c3.OnFault = func(ev FaultEvent) { ev3 = append(ev3, ev) }
	c3.Step() // 0x3002 ^ 1 = 0x3003 adds #3
	if c3.R[0] != 3 || c3.R[15] != base+4 {
		t.Fatalf("restored opcode window step2: r0=%d pc=%#x", c3.R[0], c3.R[15])
	}
	if len(ev3) != 1 || ev3[0].WindowIndex != 2 || ev3[0].Window != 2 ||
		ev3[0].OpcodeBefore != 0x3002 || ev3[0].OpcodeAfter != 0x3003 {
		t.Fatalf("restored window event = %+v", ev3)
	}
	c3.Step() // intact 0x3003 adds #3
	if c3.R[0] != 6 || c3.R[15] != base+6 {
		t.Fatalf("after opcode window: r0=%d pc=%#x", c3.R[0], c3.R[15])
	}
	if len(ev2) != 1 || ev2[0].OpcodeBefore != 0x3001 || ev2[0].OpcodeAfter != 0x3000 ||
		ev2[0].WindowIndex != 1 || ev2[0].Window != 2 {
		t.Fatalf("opcode window event1 = %+v", ev2)
	}
	snapStatus := c3.Snapshot()
	if snapStatus.FaultBurst.Active {
		t.Fatalf("opcode burst still active: %+v", snapStatus.FaultBurst)
	}
}

func TestFaultPCSkewBranchToSequentialAddress(t *testing.T) {
	const base = 0x200002A0
	bus := newExecBus()
	// At execPC=base+2, imm=-1 targets base+4 == execPC+2, the sequential
	// address; it is still a taken branch and must not be rewritten to base+2.
	bus.Write16(base, 0xE7FF)
	c := New(bus)
	c.R[15] = base
	installFaults(t, c, FaultSpec{PC: base, Nth: 1, Kind: FaultPCSkew, Skew: 2})
	c.Step()
	if c.R[15] != base+4 {
		t.Fatalf("pc-skew branch-to-sequential PC = %#x, want %#x", c.R[15], base+4)
	}
}

func TestFaultPCSkewCallLinkAndTarget(t *testing.T) {
	const base = 0x20000300
	bus := newExecBus()
	// bl +0x10 from the real instruction; the skewed copy targets base+0x16.
	bus.Write16(base, 0xF000)
	bus.Write16(base+2, 0xF808)
	c := New(bus)
	c.R[15] = base
	installFaults(t, c, FaultSpec{PC: base, Nth: 1, Kind: FaultPCSkew, Skew: 2})
	c.Step()
	if c.R[14] != (base+4)|1 {
		t.Fatalf("pc-skew BL LR = %#x, want %#x", c.R[14], (base+4)|1)
	}
	if c.R[15] != base+0x16 {
		t.Fatalf("pc-skew BL target = %#x, want %#x", c.R[15], base+0x16)
	}
}

func TestFaultPCSkewSVCStacksRealReturn(t *testing.T) {
	bus := codeBus()
	const (
		base    = 0x1000
		vtor    = 0x8000
		handler = 0x9000
		msp     = 0x7000
	)
	vectorAt(bus, vtor, 11, handler)
	put16(t, bus, base, 0xDF00) // svc #0
	c := New(bus)
	c.Interrupts = &fakeIRQ{allow: true}
	c.VTOR = vtor
	c.MSP = msp
	c.R[13] = msp
	c.R[15] = base
	installFaults(t, c, FaultSpec{PC: base, Nth: 1, Kind: FaultPCSkew, Skew: 2})
	c.Step()
	if c.IPSR != 11 || c.R[15] != handler {
		t.Fatalf("pc-skew SVC entry: IPSR=%d PC=%#x", c.IPSR, c.R[15])
	}
	if got := bus.Read32(msp - 32 + 24); got != base+2 {
		t.Fatalf("pc-skew SVC stacked PC = %#x, want %#x", got, base+2)
	}
}

func TestFaultPCSkewStackFaultUsesRealPC(t *testing.T) {
	const (
		base  = 0x20000400
		limit = 0x20008000
	)
	bus := newExecBus()
	bus.Write16(base, 0xB401) // push {r0}
	c := New(bus)
	c.SetStackLimits(limit, 0)
	c.R[13] = limit
	c.MSP = limit
	c.R[15] = base
	var got uint32
	c.StackFault = func(cpu *CPU) bool {
		got = cpu.R[15]
		cpu.R[15] = 0x20009000
		cpu.faultPCWritten = true
		return true
	}
	installFaults(t, c, FaultSpec{PC: base, Nth: 1, Kind: FaultPCSkew, Skew: 2})
	c.Step()
	if got != base {
		t.Fatalf("pc-skew StackFault PC = %#x, want %#x", got, base)
	}
	if c.R[15] != 0x20009000 {
		t.Fatalf("pc-skew StackFault handler PC = %#x", c.R[15])
	}
}

func TestFaultFetchSkewTracesExecutedTarget(t *testing.T) {
	const base = 0x20000440
	bus := newExecBus()
	bus.Write16(base, 0x3001)   // adds r0, #1 (trigger)
	bus.Write16(base+2, 0x3002) // adds r0, #2 (skewed target)
	c := New(bus)
	c.R[15] = base
	type trace struct {
		pc uint32
		hw uint16
	}
	var got []trace
	c.TracePC = func(_ *CPU, pc uint32, hw1 uint16) {
		got = append(got, trace{pc: pc, hw: hw1})
	}
	installFaults(t, c, FaultSpec{PC: base, Nth: 1, Kind: FaultFetchSkew, Skew: 2})
	c.Step()
	if len(got) != 1 || got[0].pc != base+2 || got[0].hw != 0x3002 {
		t.Fatalf("fetch-skew trace = %+v, want target {%#x 0x3002}", got, base+2)
	}
}

func TestFaultBurstCancelledByInterrupt(t *testing.T) {
	bus := codeBus()
	const (
		base    = 0x1000
		vtor    = 0x8000
		handler = 0x9000
		msp     = 0x7000
	)
	put16(t, bus, base, 0x3001, 0x3201) // adds r0,#1 ; adds r2,#1
	vectorAt(bus, vtor, 16, handler)
	put16(t, bus, handler, 0x3301) // adds r3,#1
	irq := &fakeIRQ{allow: true, next: 16}
	c := New(bus)
	c.Interrupts = irq
	c.VTOR = vtor
	c.MSP = msp
	c.R[13] = msp
	c.R[15] = base
	installFaults(t, c, FaultSpec{PC: base, Nth: 1, Kind: FaultSkip, Window: 3})
	c.Step() // skip base: burst active with two remaining
	if snap := c.Snapshot(); !snap.FaultBurst.Active || snap.FaultBurst.Remaining != 2 {
		t.Fatalf("burst after trigger = %+v", snap.FaultBurst)
	}
	c.IRQPending = true
	c.Step() // interrupt entry cancels the remaining burst
	if snap := c.Snapshot(); snap.FaultBurst.Active {
		t.Fatalf("burst survived interrupt entry: %+v", snap.FaultBurst)
	}
	c.Step() // handler instruction is not skipped
	if c.R[2] != 0 || c.R[3] != 1 {
		t.Fatalf("after interrupt: r2=%d r3=%d", c.R[2], c.R[3])
	}
}

func TestFaultBurstCancelledBySVC(t *testing.T) {
	bus := codeBus()
	const (
		base    = 0x1000
		vtor    = 0x8000
		handler = 0x9000
		msp     = 0x7000
	)
	vectorAt(bus, vtor, 11, handler)
	put16(t, bus, base, 0xDF00) // svc #0 (bit 0 flip only changes imm)
	put16(t, bus, handler, 0x3301)
	c := New(bus)
	c.Interrupts = &fakeIRQ{allow: true}
	c.VTOR = vtor
	c.MSP = msp
	c.R[13] = msp
	c.R[15] = base
	var events []FaultEvent
	c.OnFault = func(ev FaultEvent) { events = append(events, ev) }
	installFaults(t, c, FaultSpec{PC: base, Nth: 1, Kind: FaultOpcodeBitFlip, Bit: 0, Window: 2})
	c.Step()
	if c.IPSR != 11 || c.R[15] != handler {
		t.Fatalf("SVC burst entry: IPSR=%d PC=%#x", c.IPSR, c.R[15])
	}
	if snap := c.Snapshot(); snap.FaultBurst.Active {
		t.Fatalf("burst survived SVC entry: %+v", snap.FaultBurst)
	}
	c.Step()
	if c.R[3] != 1 {
		t.Fatalf("handler instruction was affected by burst: r3=%d", c.R[3])
	}
	if len(events) != 1 || events[0].WindowIndex != 1 {
		t.Fatalf("burst events = %+v", events)
	}
}

func TestAddFaultsPreservesProgress(t *testing.T) {
	const base = 0x20000160
	bus := newExecBus()
	bus.Write16(base, 0x3001)   // adds r0, #1
	bus.Write16(base+2, 0x3002) // adds r0, #2
	c := New(bus)
	c.R[15] = base
	if err := c.AddFaults(FaultSpec{PC: base, Nth: 2, Kind: FaultSkip}); err != nil {
		t.Fatal(err)
	}
	c.Step() // first occurrence: seen=1, not fired
	st := c.Faults().Status()
	if len(st) != 1 || st[0].Seen != 1 || st[0].Fired {
		t.Fatalf("initial progress = %+v", st)
	}
	// A failed batch must not append anything.
	if err := c.AddFaults(
		FaultSpec{PC: base + 2, Nth: 1, Kind: FaultRegZero, Reg: 0, When: FaultAfter},
		FaultSpec{PC: base, Nth: 2, Kind: FaultSkip},
	); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("duplicate batch error = %v", err)
	}
	if st := c.Faults().Status(); len(st) != 1 || st[0].Seen != 1 {
		t.Fatalf("failed batch changed plan: %+v", st)
	}
	if err := c.AddFaults(FaultSpec{PC: base + 2, Nth: 1, Kind: FaultRegZero, Reg: 0, When: FaultAfter}); err != nil {
		t.Fatal(err)
	}
	st = c.Faults().Status()
	if len(st) != 2 || st[0].Seen != 1 || st[0].Fired || st[1].Seen != 0 || st[1].Fired {
		t.Fatalf("merged progress = %+v", st)
	}
	c.Step() // base+2 adds r0,#2 then register fault clears r0
	if c.R[0] != 0 {
		t.Fatalf("new trigger did not fire: r0=%#x", c.R[0])
	}
	st = c.Faults().Status()
	if st[0].Seen != 1 || st[0].Fired || !st[1].Fired {
		t.Fatalf("after merged step = %+v", st)
	}
	// No plan + AddFaults creates a fresh plan.
	c2 := New(bus)
	if err := c2.AddFaults(FaultSpec{PC: base, Nth: 1, Kind: FaultSkip}); err != nil {
		t.Fatal(err)
	}
	if c2.Faults() == nil || len(c2.Faults().Status()) != 1 {
		t.Fatalf("AddFaults on empty CPU = %+v", c2.Faults())
	}
}

func TestAddFaultsRejectsFutureCollision(t *testing.T) {
	const base = 0x20000180
	bus := newExecBus()
	bus.Write16(base, 0x3001)   // adds r0, #1
	bus.Write16(base+2, 0xE7FD) // b base
	c := New(bus)
	c.R[15] = base
	if err := c.AddFaults(FaultSpec{PC: base, Nth: 2, Kind: FaultSkip}); err != nil {
		t.Fatal(err)
	}
	c.Step() // first occurrence: old trigger seen=1, one more to fire
	if err := c.AddFaults(FaultSpec{PC: base, Nth: 1, Kind: FaultRegZero, Reg: 0, When: FaultAfter}); err == nil ||
		!strings.Contains(err.Error(), "collides") {
		t.Fatalf("future collision error = %v", err)
	}
	if st := c.Faults().Status(); len(st) != 1 || st[0].Seen != 1 || st[0].Fired {
		t.Fatalf("rejected collision changed plan: %+v", st)
	}
	// A trigger that fires on a different future occurrence is accepted.
	if err := c.AddFaults(FaultSpec{PC: base, Nth: 3, Kind: FaultRegZero, Reg: 0, When: FaultAfter}); err != nil {
		t.Fatal(err)
	}
	if st := c.Faults().Status(); len(st) != 2 || st[1].Seen != 0 || st[1].Fired {
		t.Fatalf("accepted trigger status = %+v", st)
	}
}

func TestFaultTriggerDefersLegacyCollision(t *testing.T) {
	p := &FaultPlan{
		entries: []faultEntry{
			{spec: FaultSpec{PC: 0x20000000, Nth: 2, Kind: FaultSkip}, seen: 1},
			{spec: FaultSpec{PC: 0x20000000, Nth: 1, Kind: FaultSkip}},
		},
		byPC: map[uint32][]int{0x20000000: {0, 1}},
	}
	first := p.trigger(0x20000000)
	if first == nil || first.spec.Nth != 2 {
		t.Fatalf("first fired = %+v", first)
	}
	st := p.Status()
	if !st[0].Fired || st[0].Seen != 2 || st[1].Fired || st[1].Seen != 0 {
		t.Fatalf("after first collision status = %+v", st)
	}
	second := p.trigger(0x20000000)
	if second == nil || second.spec.Nth != 1 {
		t.Fatalf("deferred trigger = %+v", second)
	}
	if st := p.Status(); !st[1].Fired || st[1].Seen != 1 {
		t.Fatalf("after deferred trigger status = %+v", st)
	}
}

func mustPlan(t *testing.T, specs ...FaultSpec) *FaultPlan {
	t.Helper()
	p, err := NewFaultPlan(specs)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
