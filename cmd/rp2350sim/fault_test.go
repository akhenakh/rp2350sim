package main

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/akhenakh/rp2350sim/internal/board"
	"github.com/akhenakh/rp2350sim/internal/debug"
	"github.com/akhenakh/rp2350sim/internal/faultinj"
	"github.com/akhenakh/rp2350sim/internal/m33"
	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

func TestParseFaultFlags(t *testing.T) {
	info := &debug.Info{Functions: []debug.Function{
		{Name: "target", Linkage: "target", Addr: 0x10000100},
	}}
	got, err := parseFaultFlags([]string{
		"core=1,nth=3,pc=0x10000200,kind=reg-bitflip,reg=r3,bit=31,when=after",
		"pc=target,kind=opcode_bitflip,bit=16",
		"pc=0x10000300,kind=reg-zero,reg=14",
	}, info)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("parsed %d faults, want 3", len(got))
	}
	f0 := got[0]
	if f0.core != 1 || f0.spec.PC != 0x10000200 || f0.spec.Nth != 3 ||
		f0.spec.Kind != m33.FaultRegBitFlip || f0.spec.Reg != 3 || f0.spec.Bit != 31 ||
		f0.spec.When != m33.FaultAfter {
		t.Fatalf("fault[0] = %+v", f0)
	}
	f1 := got[1]
	if f1.core != 0 || f1.spec.PC != 0x10000100 || f1.spec.Nth != 1 ||
		f1.spec.Kind != m33.FaultOpcodeBitFlip || f1.spec.Bit != 16 ||
		f1.spec.When != m33.FaultBefore {
		t.Fatalf("fault[1] = %+v", f1)
	}
	f2 := got[2]
	if f2.spec.Kind != m33.FaultRegZero || f2.spec.Reg != 14 || f2.spec.When != m33.FaultBefore {
		t.Fatalf("fault[2] = %+v", f2)
	}
	if none, err := parseFaultFlags(nil, info); err != nil || none != nil {
		t.Fatalf("empty flags = %v, %v", none, err)
	}
}

func TestParseFaultFlagErrors(t *testing.T) {
	info := &debug.Info{}
	bad := []string{
		"",
		"kind=skip",
		"pc=0x10000000",
		"pc=0x10000000,kind=skip,bogus=1",
		"pc=0x10000000,pc=0x10000000,kind=skip",
		"pc=0x10000000,kind=skip,core=2",
		"pc=0x10000000,kind=skip,nth=0",
		"pc=0x10000000,kind=skip,nth=-1",
		"pc=0x10000001,kind=skip",
		"pc=0x10000000,kind=bogus",
		"pc=0x10000000,kind=skip,when=after",
		"pc=0x10000000,kind=skip,when=sometimes",
		"pc=0x10000000,kind=reg-zero",
		"pc=0x10000000,kind=reg-zero,reg=r15",
		"pc=0x10000000,kind=reg-zero,reg=15",
		"pc=0x10000000,kind=reg-bitflip,reg=r1",
		"pc=0x10000000,kind=opcode-bitflip,bit=32",
		"pc=0x10000000,kind=skip,reg=r1",
		"pc=0x10000000,kind=skip,bit=1",
		"pc=0x10000000,kind=reg-zero,reg=r1,bit=1",
		"pc=0x10000000,kind=opcode-bitflip,bit=1,reg=r1",
		"pc=0x10000000,kind=opcode-bitflip,bit=1,when=after",
		"pc=0x10000000,kind=skip,reg",
		"pc=0x10000000,kind=skip,,when=before",
		"pc=0x10000000,kind=skip,=x",
		"pc=0x10000000,kind=skip,reg=",
		"pc=missing,kind=skip",
	}
	for _, s := range bad {
		if got, err := parseFaultFlags([]string{s}, info); err == nil {
			t.Errorf("-fault %q accepted as %+v", s, got)
		}
	}
}

func TestBuildAndInstallFaultPlans(t *testing.T) {
	info := &debug.Info{}
	faults, err := parseFaultFlags([]string{
		"pc=0x10000000,kind=skip",
		"core=1,pc=0x10000020,kind=reg-zero,reg=r2,nth=2,when=after",
		"pc=0x10000010,kind=opcode-bitflip,bit=3",
	}, info)
	if err != nil {
		t.Fatal(err)
	}
	plans, err := buildFaultPlans(faults)
	if err != nil {
		t.Fatal(err)
	}
	if plans[0] == nil || plans[1] == nil {
		t.Fatal("both cores should have plans")
	}
	st0 := plans[0].Status()
	if len(st0) != 2 || st0[0].PC != 0x10000000 || st0[1].PC != 0x10000010 {
		t.Fatalf("core 0 plan = %+v", st0)
	}
	st1 := plans[1].Status()
	if len(st1) != 1 || st1[0].PC != 0x10000020 || st1[0].Nth != 2 {
		t.Fatalf("core 1 plan = %+v", st1)
	}
	c := rp2350.New()
	installFaultPlans(c, plans)
	if c.CPU0.Faults() == nil || c.CPU1.Faults() == nil {
		t.Fatal("installFaultPlans did not attach both plans")
	}
	faults, _ = parseFaultFlags([]string{
		"pc=0x10000000,kind=skip",
		"pc=0x10000000,kind=reg-zero,reg=r0",
	}, info)
	if _, err := buildFaultPlans(faults); err == nil {
		t.Fatal("duplicate core-0 trigger accepted")
	}
	faults, _ = parseFaultFlags([]string{
		"pc=0x10000000,kind=skip,nth=1",
		"pc=0x10000000,kind=reg-zero,reg=r0,nth=2",
	}, info)
	if _, err := buildFaultPlans(faults); err != nil {
		t.Fatalf("same PC with different nth rejected: %v", err)
	}
}

func TestAddFaultPlansPreservesRestoredProgress(t *testing.T) {
	c := rp2350.New()
	c.Write16(rp2350.SRAMBase, 0x3001)   // adds r0, #1
	c.Write16(rp2350.SRAMBase+2, 0xE7FD) // b SRAMBase
	c.CPU0.R[15] = rp2350.SRAMBase
	c.CPU0.R[13] = rp2350.SRAMBase + 0x10000
	c.CPU1.Parked = true
	restored, err := m33.NewFaultPlan([]m33.FaultSpec{
		{PC: rp2350.SRAMBase, Nth: 2, Kind: m33.FaultSkip},
	})
	if err != nil {
		t.Fatal(err)
	}
	c.CPU0.SetFaults(restored)
	c.Run(1) // first occurrence: old trigger Seen=1, one more to fire

	faults, err := parseFaultFlags([]string{
		"pc=0x20000010,kind=skip,nth=1",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	plans, err := buildFaultPlans(faults)
	if err != nil {
		t.Fatal(err)
	}
	if err := addFaultPlans(c, plans); err != nil {
		t.Fatalf("addFaultPlans: %v", err)
	}
	st := c.CPU0.Faults().Status()
	if len(st) != 2 || st[0].Seen != 1 || st[0].Fired || st[1].Seen != 0 || st[1].Fired {
		t.Fatalf("appended plan status = %+v", st)
	}

	// The restored trigger has one occurrence left, so a new nth=1 trigger on
	// the same PC would fire on the same execution and must be rejected.
	collide, err := parseFaultFlags([]string{
		"pc=0x20000000,kind=skip,nth=1",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	plans, err = buildFaultPlans(collide)
	if err != nil {
		t.Fatal(err)
	}
	if err := addFaultPlans(c, plans); err == nil || !strings.Contains(err.Error(), "collides") {
		t.Fatalf("colliding snapshot append error = %v", err)
	}
	if got := c.CPU0.Faults().Status(); len(got) != 2 {
		t.Fatalf("failed append changed restored plan: %+v", got)
	}
}

func TestResolveBoardFaults(t *testing.T) {
	info := &debug.Info{Functions: []debug.Function{
		{Name: "main.worker", Linkage: "main.worker", Addr: 0x10000100},
	}}
	bit := 7
	b := &board.BoardDef{ID: "fault-lab", Faults: []faultinj.Spec{
		{PC: "main.worker", Kind: "reg-bitflip", Reg: "r3", Bit: &bit, When: "after", Nth: 2},
		{Core: 1, PC: "0x10000200", Kind: "skip", Nth: 1},
	}}
	got, err := resolveBoardFaults(b, info)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("resolved board faults = %+v", got)
	}
	if got[0].core != 0 || got[0].spec.PC != 0x10000100 || got[0].spec.Kind != m33.FaultRegBitFlip ||
		got[0].spec.Reg != 3 || got[0].spec.Bit != 7 || got[0].spec.When != m33.FaultAfter || got[0].spec.Nth != 2 {
		t.Fatalf("fault0 = %+v", got[0])
	}
	if got[1].core != 1 || got[1].spec.PC != 0x10000200 || got[1].spec.Kind != m33.FaultSkip {
		t.Fatalf("fault1 = %+v", got[1])
	}
	if _, err := resolveBoardFaults(&board.BoardDef{Faults: []faultinj.Spec{
		{PC: "missing_symbol", Kind: "skip", Nth: 1},
	}}, info); err == nil {
		t.Fatal("unresolved board fault symbol accepted")
	}
	if none, err := resolveBoardFaults(b, nil); err == nil || none != nil {
		t.Fatalf("nil info should reject symbol fault: %v %+v", err, none)
	}
}

func TestSkewWindowFlagsAndSummary(t *testing.T) {
	info := &debug.Info{}
	got, err := parseFaultFlags([]string{
		"pc=0x10000000,kind=pc-skew,skew=-2",
		"pc=0x10000010,kind=fetch-skew,skew=4",
		"pc=0x10000020,kind=skip,window=3",
	}, info)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].spec.Kind != m33.FaultPCSkew || got[0].spec.Skew != -2 ||
		got[1].spec.Kind != m33.FaultFetchSkew || got[1].spec.Skew != 4 ||
		got[2].spec.Window != 3 {
		t.Fatalf("parsed = %+v", got)
	}
	c := rp2350.New()
	p, err := m33.NewFaultPlan([]m33.FaultSpec{
		{PC: 0x10000000, Nth: 1, Kind: m33.FaultPCSkew, Skew: -2, Window: 1},
		{PC: 0x10000010, Nth: 1, Kind: m33.FaultSkip, Window: 3},
	})
	if err != nil {
		t.Fatal(err)
	}
	c.CPU0.SetFaults(p)
	sums := faultSummaries(c)
	if len(sums) != 2 {
		t.Fatalf("summaries = %+v", sums)
	}
	if sums[0].Kind != "pc-skew" || sums[0].Skew != -2 || sums[1].Kind != "skip" || sums[1].Window != 3 {
		t.Fatalf("summary = %+v", sums)
	}
}

func TestFaultSummaryAndLog(t *testing.T) {
	c := rp2350.New()
	c.Write16(rp2350.SRAMBase, 0x3001)   // adds r0, #1
	c.Write16(rp2350.SRAMBase+2, 0xE7FD) // b SRAMBase
	c.CPU0.R[15] = rp2350.SRAMBase
	c.CPU0.R[13] = rp2350.SRAMBase + 0x10000
	c.CPU1.Parked = true
	p0, err := m33.NewFaultPlan([]m33.FaultSpec{
		{PC: rp2350.SRAMBase, Nth: 1, Kind: m33.FaultRegBitFlip, Reg: 3, Bit: 7, When: m33.FaultAfter},
		{PC: rp2350.SRAMBase + 0x10, Nth: 2, Kind: m33.FaultSkip},
	})
	if err != nil {
		t.Fatal(err)
	}
	c.CPU0.SetFaults(p0)

	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	installFaultLogger(c, log)
	c.Run(1)
	if !strings.Contains(buf.String(), "fault injected") ||
		!strings.Contains(buf.String(), "kind=reg-bitflip") {
		t.Fatalf("fault log missing event: %s", buf.String())
	}
	if !strings.Contains(buf.String(), "bit=7") || !strings.Contains(buf.String(), "when=after") {
		t.Fatalf("fault log missing fields: %s", buf.String())
	}

	got := faultSummaries(c)
	if len(got) != 2 {
		t.Fatalf("summaries = %+v", got)
	}
	if got[0].Core != 0 || got[0].PC != rp2350.SRAMBase || got[0].Kind != "reg-bitflip" ||
		got[0].Nth != 1 || got[0].Seen != 1 || !got[0].Fired ||
		got[0].Reg == nil || *got[0].Reg != 3 || got[0].Bit == nil || *got[0].Bit != 7 ||
		got[0].When != "after" {
		t.Fatalf("summary[0] = %+v", got[0])
	}
	if got[1].Kind != "skip" || got[1].Reg != nil || got[1].Bit != nil || got[1].When != "" ||
		got[1].Seen != 0 || got[1].Fired {
		t.Fatalf("summary[1] = %+v", got[1])
	}
}
