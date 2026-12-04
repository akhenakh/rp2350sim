package main

import (
	"fmt"
	"image"
	"math"
	"strings"
	"time"

	"github.com/akhenakh/rp2350sim/internal/automation"

	. "go.hasen.dev/shirei"
	. "go.hasen.dev/shirei/widgets"
)

var (
	// lcdShowTargets draws the named tap targets over the panel image.
	lcdShowTargets bool
	// recorder captures manual touch and board-control input as automation
	// steps with virtual-time gaps.
	recorder uiRecorder
	// clipMsg is the last copy confirmation shown under the LCD.
	clipMsg string
)

type uiRecorder struct {
	on     bool
	steps  []automation.Step
	last   uint64
	pressX int
	pressY int
	pressC uint64
	drag   bool
	moveX  int
	moveY  int
	clock  func() uint64
}

func (r *uiRecorder) now() uint64 {
	if r.clock != nil {
		return r.clock()
	}
	return emu.Cycles()
}

type lcdTouchPos struct{ x, y int }

type lcdHoverInfo struct {
	ok      bool
	dx, dy  int
	nx, ny  int
	r, g, b uint8
}

var lcdHover lcdHoverInfo

// cyclesToDuration converts emulated cycles to wall-style duration used in
// scripts (150 MHz).
func cyclesToDuration(cycles uint64) time.Duration {
	return time.Duration(cycles * uint64(time.Millisecond) / automation.CyclesPerMillisecond)
}

func (r *uiRecorder) start() {
	r.on = true
	r.steps = nil
	r.last = r.now()
	r.drag = false
	r.pressC = r.last
	clipMsg = ""
}

func (r *uiRecorder) stop() {
	r.on = false
}

func (r *uiRecorder) clear() {
	r.steps = nil
	r.on = false
}

// appendAt inserts a wait for the gap since the previous action, then the step.
// start/end bound the action in virtual time; end becomes the new cursor so a
// held tap or drag is not followed by a duplicate wait.
func (r *uiRecorder) appendAt(step automation.Step, start, end uint64) {
	if start > r.last {
		r.steps = append(r.steps, automation.Step{Kind: automation.KindWait, Wait: cyclesToDuration(start - r.last)})
	}
	r.steps = append(r.steps, step)
	r.last = end
}

func (r *uiRecorder) touchStart(x, y int) {
	r.pressX, r.pressY = x, y
	r.pressC = r.now()
	r.moveX, r.moveY = x, y
	r.drag = false
}

func (r *uiRecorder) touchMove(x, y int) {
	if absInt(x-r.pressX) > 3 || absInt(y-r.pressY) > 3 {
		r.drag = true
	}
	r.moveX, r.moveY = x, y
}

func (r *uiRecorder) touchEnd(x, y int) {
	now := r.now()
	if r.drag {
		dur := max(cyclesToDuration(now-r.pressC), 20*time.Millisecond)
		r.appendAt(automation.Step{
			Kind:     automation.KindDrag,
			Point:    automation.Point{X: r.pressX, Y: r.pressY},
			To:       automation.Point{X: x, Y: y},
			Duration: dur,
		}, r.pressC, now)
		return
	}
	hold := max(cyclesToDuration(now-r.pressC), 20*time.Millisecond)
	r.appendAt(automation.Step{
		Kind:  automation.KindTap,
		Point: automation.Point{X: r.pressX, Y: r.pressY},
		Hold:  hold,
	}, r.pressC, now)
}

// recordInput appends a board-control step when the recorder is armed.
func recordInput(step automation.Step) {
	if !recorder.on {
		return
	}
	now := recorder.now()
	recorder.appendAt(step, now, now)
}

func replayRecording(reset bool) {
	steps := append([]automation.Step(nil), recorder.steps...)
	if len(steps) == 0 {
		clipMsg = "nothing recorded — record a touch or board input first"
		return
	}
	recorder.on = false
	if reset {
		emu.Reset()
	}
	emu.SetRunning(true)
	if err := emu.ScriptStart("recording", steps); err != nil {
		clipMsg = err.Error()
	} else {
		clipMsg = fmt.Sprintf("playing %d recorded steps", len(steps))
	}
	RequestNextFrame()
}

func copyRecordingCLI() {
	if len(recorder.steps) == 0 {
		clipMsg = "nothing recorded — record a touch or board input first"
		return
	}
	board := "board"
	if selectedBoard != nil {
		board = selectedBoard.ID
	}
	var b strings.Builder
	fmt.Fprintf(&b, "rp2350sim -board %s <firmware>", board)
	for _, s := range recorder.steps {
		b.WriteString(" \\\n")
		fmt.Fprintf(&b, "  -do %q", automation.FormatDSL(s))
	}
	b.WriteByte('\n')
	RequestTextCopy(b.String())
	clipMsg = fmt.Sprintf("copied %d CLI steps", len(recorder.steps))
}

func copyRecordingYAML() {
	if len(recorder.steps) == 0 {
		clipMsg = "nothing recorded — record a touch or board input first"
		return
	}
	var b strings.Builder
	b.WriteString("scenarios:\n")
	b.WriteString("  - name: recorded\n")
	b.WriteString("    steps:\n")
	b.WriteString(automation.FormatYAMLSteps(recorder.steps, "      "))
	RequestTextCopy(b.String())
	clipMsg = fmt.Sprintf("copied %d YAML steps", len(recorder.steps))
}

// boardDisplaySize is the logical (post-rotation) panel size for script
// coordinates.
func boardDisplaySize() (int, int) {
	if selectedBoard != nil {
		if selectedBoard.LCD != nil {
			return selectedBoard.LCD.Width, selectedBoard.LCD.Height
		}
		if selectedBoard.Touch != nil {
			return selectedBoard.Touch.Width, selectedBoard.Touch.Height
		}
	}
	return 320, 240
}

func runSteps(steps []automation.Step) bool {
	if err := emu.RunSteps(steps); err != nil {
		clipMsg = err.Error()
		RequestNextFrame()
		return false
	}
	RequestNextFrame()
	return true
}

func runGesture(name string, gesture byte) {
	w, h := boardDisplaySize()
	x0, x1 := w/5, w*4/5
	y0, y1 := h/5, h*4/5
	var from, to automation.Point
	switch name {
	case "left":
		from, to = automation.Point{X: x1, Y: h / 2}, automation.Point{X: x0, Y: h / 2}
	case "right":
		from, to = automation.Point{X: x0, Y: h / 2}, automation.Point{X: x1, Y: h / 2}
	case "up":
		from, to = automation.Point{X: w / 2, Y: y1}, automation.Point{X: w / 2, Y: y0}
	case "down":
		from, to = automation.Point{X: w / 2, Y: y0}, automation.Point{X: w / 2, Y: y1}
	}
	emu.SetRunning(true)
	if runSteps([]automation.Step{{
		Kind: automation.KindDrag, Point: from, To: to,
		Duration: 150 * time.Millisecond, Gesture: gesture,
	}}) {
		clipMsg = "sent " + name + " swipe"
	}
}

func runDoubleTap() {
	w, h := boardDisplaySize()
	p := automation.Point{X: w / 2, Y: h / 2}
	emu.SetRunning(true)
	if runSteps([]automation.Step{
		{Kind: automation.KindTap, Point: p, Hold: 60 * time.Millisecond},
		{Kind: automation.KindWait, Wait: 80 * time.Millisecond},
		{Kind: automation.KindTap, Point: p, Hold: 60 * time.Millisecond, Gesture: automation.GestureDouble},
	}) {
		clipMsg = "sent double tap"
	}
}

func runLongPress() {
	w, h := boardDisplaySize()
	emu.SetRunning(true)
	if runSteps([]automation.Step{{
		Kind:  automation.KindTap,
		Point: automation.Point{X: w / 2, Y: h / 2},
		Hold:  700 * time.Millisecond, Gesture: automation.GestureLong,
	}}) {
		clipMsg = "sent long press"
	}
}

func runTargetTap(t automation.Target) {
	cx, cy := t.Centre()
	emu.SetRunning(true)
	if runSteps([]automation.Step{{
		Kind:  automation.KindTap,
		Point: automation.Point{X: cx, Y: cy, Target: t.ID},
		Hold:  150 * time.Millisecond,
	}}) {
		clipMsg = "tapped " + t.Label
	}
}

// lcdOverlay copies the framebuffer and draws target boxes and the live touch
// contact. It allocates a fresh image so UseImage always refreshes.
func lcdOverlay(img *image.RGBA, snap MachineState) *image.RGBA {
	dst := image.NewRGBA(img.Bounds())
	copy(dst.Pix, img.Pix)
	if lcdShowTargets && selectedBoard != nil && selectedBoard.Touch != nil {
		for i, t := range selectedBoard.Touch.Targets {
			c := targetColor(i)
			drawBox(dst, t.X, t.Y, t.X+t.W-1, t.Y+t.H-1, c)
			cx, cy := t.Centre()
			fillBox(dst, cx-2, cy-2, cx+2, cy+2, c)
		}
	}
	if snap.Touch != nil && snap.Touch.Pressed && selectedBoard != nil {
		g := selectedBoard.TouchGeometry()
		dx, dy := g.Display(snap.Touch.X, snap.Touch.Y)
		drawRing(dst, dx, dy, 8, rgba{255, 80, 60, 255})
		fillBox(dst, dx-1, dy-1, dx+1, dy+1, rgba{255, 220, 210, 255})
	}
	return dst
}

type rgba struct{ r, g, b, a uint8 }

func targetColor(i int) rgba {
	palette := []rgba{
		{80, 220, 140, 255}, {80, 170, 255, 255}, {255, 190, 80, 255},
		{230, 120, 255, 255}, {255, 120, 150, 255}, {120, 255, 230, 255},
	}
	return palette[i%len(palette)]
}

func setPixel(img *image.RGBA, x, y int, c rgba) {
	if x < 0 || y < 0 {
		return
	}
	b := img.Bounds()
	if x >= b.Dx() || y >= b.Dy() {
		return
	}
	o := img.PixOffset(x, y)
	img.Pix[o] = c.r
	img.Pix[o+1] = c.g
	img.Pix[o+2] = c.b
	img.Pix[o+3] = 255
}

func fillBox(img *image.RGBA, x0, y0, x1, y1 int, c rgba) {
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			setPixel(img, x, y, c)
		}
	}
}

func drawBox(img *image.RGBA, x0, y0, x1, y1 int, c rgba) {
	for x := x0; x <= x1; x++ {
		setPixel(img, x, y0, c)
		setPixel(img, x, y1, c)
	}
	for y := y0; y <= y1; y++ {
		setPixel(img, x0, y, c)
		setPixel(img, x1, y, c)
	}
}

func drawRing(img *image.RGBA, cx, cy, r int, c rgba) {
	for a := 0; a < 360; a += 6 {
		rad := float64(a) * math.Pi / 180
		x := cx + int(float64(r)*math.Cos(rad))
		y := cy + int(float64(r)*math.Sin(rad))
		setPixel(img, x, y, c)
	}
}

// touchTools renders the taps, gestures and recorder under the LCD image.
func touchTools(snap MachineState) {
	Container(Attrs(Gap(5), Pad(8), Corners(6), Background(220, 10, 16, 1)), func() {
		if snap.Touch == nil {
			Label("This board has no touch controller — record board controls from the Board tab.",
				FontSize(11), TextColor(140, 45, 65, 1))
		} else {
			var targets []automation.Target
			if selectedBoard != nil && selectedBoard.Touch != nil {
				targets = selectedBoard.Touch.Targets
			}
			Container(Attrs(Row, Gap(5), Wrap, CrossMid), func() {
				if len(targets) > 0 {
					label := "Targets"
					if lcdShowTargets {
						label = "Hide targets"
					}
					if Button(NoIcon, label) {
						lcdShowTargets = !lcdShowTargets
						RequestNextFrame()
					}
					for _, t := range targets {
						if Button(NoIcon, t.Label) {
							runTargetTap(t)
						}
					}
				}
				for _, g := range []struct {
					icon IconGlyph
					name string
					code byte
				}{
					{SymArrowLeft, "left", automation.GestureLeft},
					{SymArrowRight, "right", automation.GestureRight},
					{SymArrowUp, "up", automation.GestureUp},
					{SymArrowDown, "down", automation.GestureDown},
				} {
					// The wasm build's text font has no arrow glyphs; use the
					// bundled Microns icon font and keep the name for access.
					NextAccessName(g.name)
					NextAccessLabel(g.name)
					if Button(g.icon, "") {
						runGesture(g.name, g.code)
					}
				}
				if Button(NoIcon, "Double") {
					runDoubleTap()
				}
				if Button(NoIcon, "Long") {
					runLongPress()
				}
			})
		}
		recorderControls(snap)
	})
}

// recorderControls renders the record/play/copy row and the running script's
// progress. It also appears under the Board tab's inputs.
func recorderControls(snap MachineState) {
	Container(Attrs(Gap(4)), func() {
		Container(Attrs(Row, Gap(5), Wrap, CrossMid), func() {
			rec := "Record"
			if recorder.on {
				rec = "Stop recording"
			}
			if Button(NoIcon, rec) {
				if recorder.on {
					recorder.stop()
				} else {
					recorder.start()
				}
				RequestNextFrame()
			}
			if Button(NoIcon, "Play") {
				replayRecording(false)
			}
			if Button(NoIcon, "Reset & Play") {
				replayRecording(true)
			}
			if Button(NoIcon, "Copy CLI") {
				copyRecordingCLI()
			}
			if Button(NoIcon, "Copy YAML") {
				copyRecordingYAML()
			}
			if Button(NoIcon, "Clear") {
				recorder.clear()
				clipMsg = ""
				RequestNextFrame()
			}
			Filler(1)
			if recorder.on {
				Label(fmt.Sprintf("recording · %d steps", len(recorder.steps)),
					FontSize(11), FontWeight(600), TextColor(0, 65, 55, 1))
			} else if len(recorder.steps) > 0 {
				Label(fmt.Sprintf("recorded · %d steps", len(recorder.steps)),
					FontSize(11), TextColor(140, 45, 65, 1))
			}
		})
		if name, st, ok := emu.ScriptState(); ok {
			status := fmt.Sprintf("%s · step %d/%d", name, st.Position, st.Steps)
			color := TextColor(140, 45, 70, 1)
			switch {
			case st.Failed != "":
				status = fmt.Sprintf("%s · failed at step %d/%d", name, st.Position, st.Steps)
				color = TextColor(0, 65, 62, 1)
			case st.Done:
				status = fmt.Sprintf("%s · complete (%d steps)", name, st.Steps)
				color = TextColor(140, 55, 60, 1)
			}
			Container(Attrs(Row, CrossMid, Gap(8)), func() {
				Label(status, FontSize(11), FontWeight(600), color)
				if !st.Done && st.Failed == "" && Button(NoIcon, "Stop") {
					emu.ScriptStop()
					RequestNextFrame()
				}
			})
			if st.Failed != "" {
				Label(st.Failed, FontSize(10), TextColor(0, 65, 60, 1))
			}
			if len(st.Logs) > 0 {
				start := max(len(st.Logs)-3, 0)
				for _, line := range st.Logs[start:] {
					Label(line, Fonts(Monospace...), FontSize(9), TextColor(220, 6, 66, 1))
				}
			}
		}
		if clipMsg != "" {
			Label(clipMsg, FontSize(10), TextColor(140, 50, 65, 1))
		}
	})
}

// displayPixel converts a pointer position inside the image box to a logical
// display pixel.
func displayPixel(local Vec2, size Vec2, dispW, dispH int) (int, int) {
	if size[0] <= 0 || size[1] <= 0 {
		return 0, 0
	}
	fx := clampFloat(local[0]/size[0], 0, 1)
	fy := clampFloat(local[1]/size[1], 0, 1)
	x := min(int(fx*float32(dispW)), dispW-1)
	y := min(int(fy*float32(dispH)), dispH-1)
	return x, y
}

// recordTouchPoint updates the hover inspector for this frame.
func recordTouchPoint(st ButtonState, size Vec2, snap MachineState) {
	lcdHover.ok = false
	if !st.Hovered || snap.LCD == nil || size[0] <= 0 || size[1] <= 0 {
		return
	}
	dispW, dispH := lcdAspect(snap)
	fx := clampFloat(st.Local[0]/size[0], 0, 1)
	fy := clampFloat(st.Local[1]/size[1], 0, 1)
	dx := min(int(fx*float32(dispW)), dispW-1)
	dy := min(int(fy*float32(dispH)), dispH-1)
	c := snap.LCD.RGBAAt(dx, dy)
	h := lcdHoverInfo{ok: true, dx: dx, dy: dy, r: c.R, g: c.G, b: c.B}
	if selectedBoard != nil && selectedBoard.Touch != nil {
		h.nx, h.ny = selectedBoard.TouchGeometry().Native(dx, dy)
	}
	lcdHover = h
}

func hoverLine() string {
	if !lcdHover.ok {
		return ""
	}
	base := fmt.Sprintf("display %d,%d · #%02x%02x%02x",
		lcdHover.dx, lcdHover.dy, lcdHover.r, lcdHover.g, lcdHover.b)
	if selectedBoard != nil && selectedBoard.Touch != nil {
		base += fmt.Sprintf(" · native %d,%d", lcdHover.nx, lcdHover.ny)
	}
	return base
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
