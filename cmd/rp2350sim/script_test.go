package main

import (
	"math"
	"testing"
	"time"

	"github.com/akhenakh/rp2350sim/internal/automation"
	"github.com/akhenakh/rp2350sim/internal/board"
	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

func TestCompileScriptFromBoard(t *testing.T) {
	bs, err := board.Load()
	if err != nil {
		t.Fatalf("board.Load: %v", err)
	}
	b, err := board.Find(bs, "touch-lcd2")
	if err != nil {
		t.Fatal(err)
	}
	steps, name, err := compileScript(b, "tap-centre", []string{"swipe:260,120->60,120,dur=150ms"}, b.TouchGeometry(), inputKinds(b))
	if err != nil {
		t.Fatalf("compileScript: %v", err)
	}
	if name != "tap-centre" {
		t.Fatalf("name = %q", name)
	}
	if len(steps) != 5 {
		t.Fatalf("steps = %d, want 5", len(steps))
	}
	var taps, drags int
	for _, s := range steps {
		switch s.Kind {
		case automation.KindTap:
			taps++
			if s.Point.X != 160 || s.Point.Y != 120 {
				t.Fatalf("tap target resolved to %d,%d", s.Point.X, s.Point.Y)
			}
		case automation.KindDrag:
			drags++
			if s.Duration != 150*time.Millisecond {
				t.Fatalf("drag duration = %v", s.Duration)
			}
		}
	}
	if taps != 1 || drags != 1 {
		t.Fatalf("taps=%d drags=%d", taps, drags)
	}
	if _, _, err := compileScript(b, "nope", nil, b.TouchGeometry(), inputKinds(b)); err == nil {
		t.Fatal("unknown scenario accepted")
	}
	if _, _, err := compileScript(b, "", []string{"tap:f3"}, b.TouchGeometry(), inputKinds(b)); err == nil {
		t.Fatal("unknown target accepted")
	}
}

func TestBoardControlsDriveAndSurviveReset(t *testing.T) {
	c := rp2350.New()
	activeLow := true
	b := &board.BoardDef{
		Inputs: []board.InputDef{
			{Kind: "button", ID: "btn", Pin: 15, ActiveLow: &activeLow},
			{Kind: "switch", ID: "sw", Pin: 14, ActiveLow: &activeLow},
			{Kind: "encoder", ID: "enc", PinA: 12, PinB: 13, ActiveLow: &activeLow},
			{Kind: "adc", ID: "pot", Pin: 26, Min: 0, Max: 3.3},
			{Kind: "bootsel", ID: "bootsel"},
		},
	}
	bc := newBoardControls(c, b, false)
	if !c.Pins.Level(15) {
		t.Fatal("idle active-low button is low")
	}
	if !bc.SetInput("btn", true) {
		t.Fatal("SetInput(btn) failed")
	}
	if c.Pins.Level(15) {
		t.Fatal("pressed button is high")
	}
	if !bc.SetInput("sw", true) || c.Pins.Level(14) {
		t.Fatal("closed switch did not go low")
	}
	if !bc.SetADC("pot", 9) {
		t.Fatal("SetADC failed")
	}
	if v := c.Pins.Voltage(26); math.Abs(float64(v)-3.3) > 0.01 {
		t.Fatalf("clamped pot = %v", v)
	}
	if !bc.StepEncoder("enc", 1) {
		t.Fatal("StepEncoder failed")
	}
	if c.Pins.Level(12) || !c.Pins.Level(13) {
		t.Fatal("encoder phase 1 levels are wrong")
	}
	if bc.SetInput("pot", true) {
		t.Fatal("SetInput accepted an ADC input")
	}
	if !bc.SetInput("bootsel", true) {
		t.Fatal("SetInput(bootsel) failed")
	}
	if !c.BootselHeld() {
		t.Fatal("BOOTSEL was not held")
	}

	c.Reset()
	if c.Pins.Level(15) || c.Pins.Level(14) || c.Pins.Level(12) || !c.Pins.Level(13) {
		t.Fatal("board controls were lost across reset")
	}
	if v := c.Pins.Voltage(26); math.Abs(float64(v)-3.3) > 0.01 {
		t.Fatalf("pot lost across reset: %v", v)
	}
	if !c.BootselHeld() {
		t.Fatal("BOOTSEL lost across reset")
	}
}

func TestCompileScriptLegacyGeometry(t *testing.T) {
	geom := automation.Geometry{DisplayW: 320, DisplayH: 240, PanelW: 240, PanelH: 320, Rotation: 90}
	steps, name, err := compileScript(nil, "", []string{"tap:160,120", "wait:100ms"}, geom, nil)
	if err != nil {
		t.Fatalf("compileScript: %v", err)
	}
	if name != "inline" || len(steps) != 2 {
		t.Fatalf("name=%q steps=%d", name, len(steps))
	}
	nx, ny := geom.Native(160, 120)
	if nx != 119 || ny != 160 {
		t.Fatalf("native point = %d,%d", nx, ny)
	}
}
