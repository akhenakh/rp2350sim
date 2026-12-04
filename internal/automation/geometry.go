// Package automation runs scripted touch, board-control and console actions
// against a virtual machine on its own clock. The same engine drives the
// headless runner and the desktop UI, so a scenario recorded in the UI replays
// deterministically from the CLI.
package automation

// Target is a named rectangle on the logical (rotated) display. Scripts tap
// its centre instead of hard-coding panel pixels.
type Target struct {
	ID    string `yaml:"id"`
	Label string `yaml:"label"`
	X     int    `yaml:"x"`
	Y     int    `yaml:"y"`
	W     int    `yaml:"w"`
	H     int    `yaml:"h"`
}

// Centre returns the target's centre in display coordinates.
func (t Target) Centre() (int, int) {
	return t.X + t.W/2, t.Y + t.H/2
}

// Geometry maps the firmware's logical display frame onto the touch
// controller's native panel frame. DisplayW/DisplayH are the post-rotation
// panel size (boards.yaml lcd width/height); PanelW/PanelH are the touch
// controller's own frame (boards.yaml touch width/height).
type Geometry struct {
	DisplayW, DisplayH int
	PanelW, PanelH     int
	Rotation           int
	// HasLCD reports that DisplayW/DisplayH come from a declared lcd block
	// rather than the touch panel fallback. Steps that read pixels or draw
	// counters need a real display; taps only need the touch panel.
	HasLCD bool
}

// Valid reports whether both frames are usable.
func (g Geometry) Valid() bool {
	return g.DisplayW > 0 && g.DisplayH > 0 && g.PanelW > 0 && g.PanelH > 0
}

// HasDisplay reports whether the board has an LCD to sample.
func (g Geometry) HasDisplay() bool {
	return g.HasLCD && g.DisplayW > 0 && g.DisplayH > 0
}

// Native converts a display pixel to the controller's native coordinates using
// the same rotation mapping as the UI's pointer-to-touch path.
func (g Geometry) Native(x, y int) (int, int) {
	if !g.Valid() {
		return x, y
	}
	fx := (float64(x) + 0.5) / float64(g.DisplayW)
	fy := (float64(y) + 0.5) / float64(g.DisplayH)
	var nx, ny int
	switch g.Rotation {
	case 90:
		nx = g.PanelW - 1 - int(fy*float64(g.PanelW))
		ny = int(fx * float64(g.PanelH))
	case 180:
		nx = g.PanelW - 1 - int(fx*float64(g.PanelW))
		ny = g.PanelH - 1 - int(fy*float64(g.PanelH))
	case 270:
		nx = int(fy * float64(g.PanelW))
		ny = g.PanelH - 1 - int(fx*float64(g.PanelH))
	default:
		nx = int(fx * float64(g.PanelW))
		ny = int(fy * float64(g.PanelH))
	}
	return clampInt(nx, 0, g.PanelW-1), clampInt(ny, 0, g.PanelH-1)
}

// Display converts a native touch point back to a display pixel. The UI draws
// the contact ring and target boxes with it.
func (g Geometry) Display(nx, ny int) (int, int) {
	if !g.Valid() {
		return nx, ny
	}
	var fx, fy float64
	// Invert Native from the native pixel centre, so a display coordinate
	// maps back to the same pixel on flipped axes instead of shifting by one.
	nfx := (float64(nx) + 0.5) / float64(g.PanelW)
	nfy := (float64(ny) + 0.5) / float64(g.PanelH)
	switch g.Rotation {
	case 90:
		fx = nfy
		fy = 1 - nfx
	case 180:
		fx = 1 - nfx
		fy = 1 - nfy
	case 270:
		fx = 1 - nfy
		fy = nfx
	default:
		fx = nfx
		fy = nfy
	}
	x := int(fx * float64(g.DisplayW))
	y := int(fy * float64(g.DisplayH))
	return clampInt(x, 0, g.DisplayW-1), clampInt(y, 0, g.DisplayH-1)
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
