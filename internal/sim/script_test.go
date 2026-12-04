package sim

import (
	"testing"
	"time"

	"github.com/akhenakh/rp2350sim/internal/automation"
	"github.com/akhenakh/rp2350sim/internal/board"
	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

// TestScriptRunsOnRunForVirtualGrid checks that script steps advance from the
// chip's 1 ms periodic hook, so a synchronous RunFor drives them regardless of
// its chunk size.
func TestScriptRunsOnRunForVirtualGrid(t *testing.T) {
	bs, err := board.Load()
	if err != nil {
		t.Fatalf("board.Load: %v", err)
	}
	b, err := board.Find(bs, "pico2-inputs")
	if err != nil {
		t.Fatal(err)
	}
	e := &Machine{debugger: rp2350.NewDebugger(), chip: rp2350.New(), board: b}
	if err := e.Load(writeLoopFirmware(t)); err != nil {
		t.Fatalf("Load: %v", err)
	}
	e.SetRunning(false)
	steps := []automation.Step{
		{Kind: automation.KindWait, Wait: 10 * time.Millisecond},
		{Kind: automation.KindLog, Text: "done"},
	}
	if err := e.ScriptStart("grid", steps); err != nil {
		t.Fatalf("ScriptStart: %v", err)
	}
	e.RunFor(2_000_000)
	if _, st, ok := e.ScriptState(); !ok || !st.Done {
		t.Fatalf("script did not finish during RunFor: ok=%v state=%+v", ok, st)
	}
}
