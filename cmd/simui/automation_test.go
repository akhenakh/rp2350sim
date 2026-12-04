package main

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/akhenakh/rp2350sim/internal/automation"
	"github.com/akhenakh/rp2350sim/internal/board"
	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

// writeLoopImage builds a tiny raw flash image that spins, so the UI machine
// can run without a toolchain.
func writeLoopImage(t *testing.T) string {
	t.Helper()
	data := make([]byte, 16)
	binary.LittleEndian.PutUint32(data[0:], rp2350.SRAMBase+0x70000)
	binary.LittleEndian.PutUint32(data[4:], rp2350.FlashBase+8+1)
	binary.LittleEndian.PutUint16(data[8:], 0xe7fe)
	path := filepath.Join(t.TempDir(), "loop.bin")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func withTouchBoard(t *testing.T) *board.BoardDef {
	t.Helper()
	bs, err := board.Load()
	if err != nil {
		t.Fatalf("board.Load: %v", err)
	}
	b, err := board.Find(bs, "pico2-lcd-lab")
	if err != nil {
		t.Fatal(err)
	}
	oldBoard := selectedBoard
	selectedBoard = b
	t.Cleanup(func() {
		emu.SetRunning(false)
		selectedBoard = oldBoard
	})
	emu.SetBoard(b)
	if err := emu.Load(writeLoopImage(t)); err != nil {
		t.Fatalf("Load: %v", err)
	}
	emu.SetRunning(false)
	return b
}

// TestGestureButtonInjectsTouch covers the LCD tab arrow buttons: the handler
// must compile against the board and drive the CST816D.
func TestGestureButtonInjectsTouch(t *testing.T) {
	b := withTouchBoard(t)
	runGesture("right", automation.GestureRight)
	emu.SetRunning(false)
	emu.RunFor(50_000_000) // 333 ms of virtual time

	snap := emu.Snapshot()
	if snap.Touch == nil {
		t.Fatal("gesture produced no touch state")
	}
	w := b.LCD.Width
	h := b.LCD.Height
	wantX, wantY := b.TouchGeometry().Native(w*4/5, h/2)
	if snap.Touch.X != wantX || snap.Touch.Y != wantY {
		t.Fatalf("gesture touch = %d,%d, want %d,%d", snap.Touch.X, snap.Touch.Y, wantX, wantY)
	}
	if snap.Touch.Gesture != automation.GestureRight {
		t.Fatalf("gesture register = %#x, want right", snap.Touch.Gesture)
	}
	if clipMsg != "sent right swipe" {
		t.Fatalf("gesture feedback = %q", clipMsg)
	}
}

// TestTargetButtonInjectsCentre covers the per-target chips.
func TestTargetButtonInjectsCentre(t *testing.T) {
	b := withTouchBoard(t)
	var target automation.Target
	for _, tgt := range b.Touch.Targets {
		if tgt.ID == "centre" {
			target = tgt
		}
	}
	if target.ID == "" {
		t.Fatal("pico2-lcd-lab has no centre target")
	}
	runTargetTap(target)
	emu.SetRunning(false)
	emu.RunFor(30_000_000) // 200 ms

	snap := emu.Snapshot()
	if snap.Touch == nil {
		t.Fatal("target tap produced no touch state")
	}
	cx, cy := target.Centre()
	wantX, wantY := b.TouchGeometry().Native(cx, cy)
	if snap.Touch.X != wantX || snap.Touch.Y != wantY {
		t.Fatalf("target touch = %d,%d, want %d,%d", snap.Touch.X, snap.Touch.Y, wantX, wantY)
	}
	if clipMsg != "tapped Centre" {
		t.Fatalf("target feedback = %q", clipMsg)
	}
}

// TestRecorderCapturesTouchAndReplays covers Record then Play on the LCD
// pointer path.
func TestRecorderCapturesTouchAndReplays(t *testing.T) {
	withTouchBoard(t)
	recorder.clear()
	recorder.start()
	recorder.touchStart(50, 50)
	recorder.touchMove(160, 120)
	recorder.touchEnd(160, 120)
	if len(recorder.steps) == 0 {
		t.Fatal("recorder captured no steps")
	}
	found := false
	for _, s := range recorder.steps {
		if s.Kind == automation.KindDrag {
			found = true
		}
	}
	if !found {
		t.Fatalf("recorder did not capture the drag: %+v", recorder.steps)
	}
	clipMsg = ""
	replayRecording(false)
	if clipMsg == "nothing recorded — record a touch or board input first" {
		t.Fatalf("replay rejected %d recorded steps", len(recorder.steps))
	}
	if _, _, ok := emu.ScriptState(); !ok {
		t.Fatalf("replay did not start: %s", clipMsg)
	}
}

// TestGestureOnTouchlessBoardReportsError checks the silent-failure path: a
// board with no touch must surface a message instead of doing nothing.
func TestGestureOnTouchlessBoardReportsError(t *testing.T) {
	bs, err := board.Load()
	if err != nil {
		t.Fatal(err)
	}
	b, err := board.Find(bs, "pico2")
	if err != nil {
		t.Fatal(err)
	}
	oldBoard := selectedBoard
	selectedBoard = b
	emu.SetBoard(b)
	t.Cleanup(func() {
		emu.SetRunning(false)
		selectedBoard = oldBoard
	})
	if err := emu.Load(writeLoopImage(t)); err != nil {
		t.Fatal(err)
	}
	emu.SetRunning(false)
	clipMsg = ""
	runGesture("left", automation.GestureLeft)
	if clipMsg == "" {
		t.Fatal("touchless gesture reported no error")
	}
	if err := emu.RunSteps([]automation.Step{{Kind: automation.KindTap}}); err == nil {
		t.Fatal("RunSteps accepted a tap on a touchless board")
	}
}
