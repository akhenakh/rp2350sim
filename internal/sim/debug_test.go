package sim

import (
	"os"
	"testing"

	"github.com/akhenakh/rp2350sim/internal/debug"
	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

func TestBreakpointResolutionPrefersExactSymbol(t *testing.T) {
	e := &Machine{debugInfo: &debug.Info{Functions: []debug.Function{{Name: "face", Addr: 0x2000}}}}
	addr, err := e.resolveLocked("face")
	if err != nil {
		t.Fatal(err)
	}
	if addr != 0x2000 {
		t.Fatalf("face resolved to %#x, want symbol address 0x2000", addr)
	}
}

func TestStartupBreakpointStopsBeforeFirstInstruction(t *testing.T) {
	path := writeLoopFirmware(t)
	e := &Machine{debugger: rp2350.NewDebugger(), chip: rp2350.New()}
	if err := e.LoadPaused(path); err != nil {
		t.Fatal(err)
	}
	const reset = rp2350.FlashBase + 8
	if addr, err := e.AddBreakpoint("0x10000008"); err != nil || addr != reset {
		t.Fatalf("AddBreakpoint = %#x, %v", addr, err)
	}
	e.RunFor(100)
	if !e.debugger.Stopped || e.debugger.StopPC != reset {
		t.Fatalf("startup breakpoint: stopped=%v pc=%#x", e.debugger.Stopped, e.debugger.StopPC)
	}
	if e.chip.Cycles > 1 {
		t.Fatalf("execution advanced before startup breakpoint: cycles=%d", e.chip.Cycles)
	}
}

func TestDebugPanelSnapshot(t *testing.T) {
	const path = "../../firmware/c/build/debug.elf"
	if _, err := os.Stat(path); err != nil {
		t.Skipf("%s is not built", path)
	}
	e := New(Options{})
	e.SetBoard(&BoardDef{ID: "pico2", Name: "Pico 2"})
	if err := e.Load(path); err != nil {
		t.Fatal(err)
	}
	e.SetRunning(false)
	if _, err := e.AddBreakpoint("debug_marker"); err != nil {
		t.Fatal(err)
	}
	e.RunFor(105_000_000) // 0.7 s virtual: startup plus the 100 ms sleep
	s := e.DebugSnapshot()
	if !s.Stopped || s.Function != "debug_marker" {
		t.Fatalf("stopped=%v reason=%q function=%q pc=%#x", s.Stopped, s.StopReason, s.Function, s.PC)
	}
	found := false
	for _, v := range s.Globals {
		if v.Name == "g_magic" {
			found = true
			if v.Value != "0x12345678" {
				t.Fatalf("g_magic = %q", v.Value)
			}
		}
	}
	if !found {
		t.Fatal("g_magic missing from DebugSnapshot globals")
	}
	for range 6 {
		e.StepDebug(0)
	}
	s = e.DebugSnapshot()
	for _, v := range s.Locals {
		if v.Name == "local" {
			if v.Value != "0xaaaaaaaa" {
				t.Fatalf("local = %q", v.Value)
			}
			return
		}
	}
	t.Fatalf("local missing after stepping; locals=%+v", s.Locals)
}
