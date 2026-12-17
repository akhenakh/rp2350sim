package main

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/akhenakh/rp2350sim/internal/board"
	"github.com/akhenakh/rp2350sim/internal/debug"
	"github.com/akhenakh/rp2350sim/internal/rp2350"
	"github.com/akhenakh/rp2350sim/internal/trap"
)

func TestParseTrapFlags(t *testing.T) {
	info := &debug.Info{Functions: []debug.Function{
		{Name: "main.nop_end", Linkage: "main.nop_end", Addr: 0x10000120},
	}}
	got, err := parseTrapFlags([]string{
		"main.nop_end",
		"pc=0x10000200,core=1,label=sled_guard",
	}, info)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("parsed %d traps, want 2", len(got))
	}
	if got[0].PC != 0x10000120 || got[0].Core != -1 || got[0].Label != "main.nop_end" {
		t.Fatalf("trap0 = %+v", got[0])
	}
	if got[1].PC != 0x10000200 || got[1].Core != 1 || got[1].Label != "sled_guard" {
		t.Fatalf("trap1 = %+v", got[1])
	}
	if none, err := parseTrapFlags(nil, info); err != nil || none != nil {
		t.Fatalf("empty = %+v, %v", none, err)
	}
	for _, s := range []string{"", "missing_symbol", "pc=0x10000001", "pc=main,bogus=1"} {
		if got, err := parseTrapFlags([]string{s}, info); err == nil {
			t.Errorf("-trap %q accepted: %+v", s, got)
		}
	}
}

func TestResolveAndValidateBoardTraps(t *testing.T) {
	info := &debug.Info{Functions: []debug.Function{
		{Name: "main.nop_end", Linkage: "main.nop_end", Addr: 0x10000120},
	}}
	core := 1
	b := &board.BoardDef{ID: "trap-lab", Traps: []trap.Spec{
		{PC: "main.nop_end", Label: "sled0"},
		{PC: "0x10000200", Core: &core, Label: "sled1"},
	}}
	got, err := resolveBoardTraps(b, info)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].PC != 0x10000120 || got[0].Core != -1 || got[0].Label != "sled0" ||
		got[1].PC != 0x10000200 || got[1].Core != 1 || got[1].Label != "sled1" {
		t.Fatalf("board traps = %+v", got)
	}
	if _, err := resolveBoardTraps(&board.BoardDef{Traps: []trap.Spec{{PC: "missing"}}}, info); err == nil {
		t.Fatal("unresolved board trap symbol accepted")
	}
	if none, err := resolveBoardTraps(nil, info); err != nil || none != nil {
		t.Fatalf("nil board traps = %+v, %v", none, err)
	}
	if err := validateTrapConfigs([]rp2350.Trap{
		{PC: 0x10000120, Core: -1, Label: "a"},
		{PC: 0x10000120, Core: 0, Label: "b"},
	}); err == nil || !strings.Contains(err.Error(), "duplicate trap") {
		t.Fatalf("duplicate trap validation = %v", err)
	}
}

func TestTrapSummaryAndLog(t *testing.T) {
	c := rp2350.New()
	core := 1
	c.SetTraps([]rp2350.Trap{
		{PC: rp2350.SRAMBase, Core: 0, Label: "hit_me"},
		{PC: rp2350.SRAMBase + 2, Core: core, Label: "other_core"},
	})
	c.Write16(rp2350.SRAMBase, 0xBF00) // nop (trap fires before it)
	c.CPU0.R[15] = rp2350.SRAMBase
	c.CPU0.R[13] = rp2350.SRAMBase + 0x10000
	c.CPU1.Parked = true
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	installTrapLogger(c, log)
	var configured bytes.Buffer
	logTrapConfigs(slog.New(slog.NewTextHandler(&configured, nil)), c.Traps())
	if !strings.Contains(configured.String(), "trap configured") ||
		!strings.Contains(configured.String(), "core=any") && !strings.Contains(configured.String(), "core=0") {
		t.Fatalf("configured log = %s", configured.String())
	}

	c.Run(10)
	if out := buf.String(); !strings.Contains(out, "msg=\"trap hit\"") ||
		!strings.Contains(out, "label=hit_me") || !strings.Contains(out, "core=0") {
		t.Fatalf("trap log = %s", out)
	}

	got := trapSummaries(c)
	if len(got) != 2 {
		t.Fatalf("summaries = %+v", got)
	}
	if got[0].PC != rp2350.SRAMBase || got[0].Label != "hit_me" || got[0].Core == nil || *got[0].Core != 0 ||
		!got[0].Hit || got[0].HitCore == nil || *got[0].HitCore != 0 ||
		got[0].HitCycle == nil || *got[0].HitCycle != 1 {
		t.Fatalf("summary0 = %+v", got[0])
	}
	if got[1].PC != rp2350.SRAMBase+2 || got[1].Core == nil || *got[1].Core != 1 ||
		got[1].Hit || got[1].HitCore != nil || got[1].HitCycle != nil {
		t.Fatalf("summary1 = %+v", got[1])
	}
}
