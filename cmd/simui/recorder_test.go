package main

import (
	"testing"
	"time"

	"github.com/akhenakh/rp2350sim/internal/automation"
)

func testRecorder(now *uint64) uiRecorder {
	return uiRecorder{clock: func() uint64 { return *now }}
}

func TestRecorderTap(t *testing.T) {
	var now uint64
	r := testRecorder(&now)
	r.start()
	now = uint64(100 * automation.CyclesPerMillisecond)
	r.touchStart(10, 20)
	now = uint64(250 * automation.CyclesPerMillisecond)
	r.touchEnd(10, 20)

	if len(r.steps) != 2 {
		t.Fatalf("steps = %+v", r.steps)
	}
	if r.steps[0].Kind != automation.KindWait || r.steps[0].Wait != 100*time.Millisecond {
		t.Fatalf("leading wait = %+v", r.steps[0])
	}
	if r.steps[1].Kind != automation.KindTap || r.steps[1].Hold != 150*time.Millisecond {
		t.Fatalf("tap = %+v", r.steps[1])
	}
	if r.steps[1].Point.X != 10 || r.steps[1].Point.Y != 20 {
		t.Fatalf("tap point = %+v", r.steps[1].Point)
	}
}

func TestRecorderDrag(t *testing.T) {
	var now uint64
	r := testRecorder(&now)
	r.start()
	now = 20 * automation.CyclesPerMillisecond
	r.touchStart(10, 20)
	now = 70 * automation.CyclesPerMillisecond
	r.touchMove(200, 210)
	now = 200 * automation.CyclesPerMillisecond
	r.touchEnd(200, 210)

	if len(r.steps) != 2 {
		t.Fatalf("steps = %+v", r.steps)
	}
	d := r.steps[1]
	if d.Kind != automation.KindDrag || d.Point.X != 10 || d.To.X != 200 || d.To.Y != 210 {
		t.Fatalf("drag = %+v", d)
	}
	if d.Duration != 180*time.Millisecond {
		t.Fatalf("drag duration = %v", d.Duration)
	}
}

func TestRecorderIgnoresTinyMove(t *testing.T) {
	var now uint64
	r := testRecorder(&now)
	r.start()
	r.touchStart(10, 20)
	r.touchMove(12, 21)
	now = 50 * automation.CyclesPerMillisecond
	r.touchEnd(12, 21)
	if r.steps[len(r.steps)-1].Kind != automation.KindTap {
		t.Fatalf("small move became %v", r.steps[len(r.steps)-1].Kind)
	}
}
