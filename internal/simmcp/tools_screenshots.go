package simmcp

import (
	"context"
	"image"
	"strconv"

	"github.com/akhenakh/rp2350sim/internal/devices"
	"github.com/akhenakh/rp2350sim/internal/sim"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

func (c *Controller) addScreenshotTools(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("screenshot_lcd",
		mcp.WithDescription("Return the ST7789 framebuffer as a PNG image, with optional touch target boxes and the live contact ring."),
		mcp.WithBoolean("show_targets", mcp.DefaultBool(false)),
		mcp.WithString("save_path", mcp.Description("Also write the PNG to this path.")),
	), c.screenshotLCD)

	s.AddTool(mcp.NewTool("screenshot_dvi",
		mcp.WithDescription("Return the last HSTX/DVI frame as a PNG image."),
		mcp.WithString("save_path"),
	), c.screenshotDVI)

	s.AddTool(mcp.NewTool("screenshot_scope",
		mcp.WithDescription("Render the scope traces to a PNG image and include per-channel measurements."),
		mcp.WithNumber("width", mcp.DefaultNumber(800), mcp.Min(64), mcp.Max(4096)),
		mcp.WithNumber("height", mcp.DefaultNumber(320), mcp.Min(64), mcp.Max(4096)),
		mcp.WithNumber("zoom", mcp.DefaultNumber(1.0), mcp.Min(0.01)),
		mcp.WithNumber("vmax", mcp.DefaultNumber(3.3), mcp.Min(0.01)),
		mcp.WithBoolean("measure", mcp.DefaultBool(true)),
		mcp.WithString("save_path"),
	), c.screenshotScope)

	s.AddTool(mcp.NewTool("screenshot_logic",
		mcp.WithDescription("Render the logic-analyzer lanes (synthesized from tapped protocols or raw pin samples) to a PNG image. protocol selects one tapped bus when several have traffic."),
		mcp.WithNumber("width", mcp.DefaultNumber(1000), mcp.Min(64), mcp.Max(4096)),
		mcp.WithNumber("height", mcp.DefaultNumber(320), mcp.Min(64), mcp.Max(4096)),
		mcp.WithString("source", mcp.Enum("auto", "taps", "pins"), mcp.DefaultString("auto")),
		mcp.WithString("protocol", mcp.Enum("auto", "uart", "i2c", "spi", "pins"), mcp.DefaultString("auto"), mcp.Description("Tapped protocol to render; auto picks the first with traffic.")),
		mcp.WithString("save_path"),
	), c.screenshotLogic)
}

func (c *Controller) screenshotLCD(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	s := c.Mach.Snapshot()
	if s.LCD == nil {
		return failf("board has no LCD or the panel has not been drawn yet"), nil
	}
	img := s.LCD
	if req.GetBool("show_targets", false) {
		img = overlayTargets(img, c, s)
	}
	meta := map[string]any{
		"width": img.Bounds().Dx(), "height": img.Bounds().Dy(),
		"on": s.LCD != nil, "touch": s.Touch, "status": c.status(),
	}
	if s.Backlight != nil {
		meta["backlight"] = s.Backlight.Duty
	}
	if b := c.Mach.Board(); b != nil && b.Touch != nil {
		meta["targets"] = b.Touch.Targets
	}
	return imageResult(meta, img, req.GetString("save_path", ""))
}

func (c *Controller) screenshotDVI(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	s := c.Mach.Snapshot()
	if s.DVI == nil {
		return failf("no DVI/HSTX frame captured (board needs hstx: true)"), nil
	}
	return imageResult(map[string]any{
		"width": s.DVI.Bounds().Dx(), "height": s.DVI.Bounds().Dy(), "status": c.status(),
	}, s.DVI, req.GetString("save_path", ""))
}

func (c *Controller) screenshotScope(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	pins, samples, interval := c.Mach.ScopeData()
	if len(pins) == 0 || len(samples) == 0 {
		return failf("scope has no samples (select pins with configure_scope)"), nil
	}
	width, height := req.GetInt("width", 800), req.GetInt("height", 320)
	vmax := float32(req.GetFloat("vmax", 3.3))
	zoom := req.GetFloat("zoom", 1.0)
	start := 0
	if zoom > 1 {
		n := int(float64(len(samples)) / zoom)
		if n >= 2 {
			start = len(samples) - n
			samples = samples[start:]
		}
	}
	marker := -1
	if ok, _ := c.Mach.ScopeTriggered(); ok {
		// ScopeTriggerIndex is relative to the full ring; the zoomed window
		// starts at start.
		if idx := c.Mach.ScopeTriggerIndex() - start; idx >= 0 {
			marker = idx
		}
	}
	img := devices.RenderScopeImage(pins, samples, width, height, vmax, marker)
	type channel struct {
		Pin     int                    `json:"pin"`
		Measure devices.DigitalMeasure `json:"measure"`
	}
	chs := make([]channel, 0, len(pins))
	if req.GetBool("measure", true) {
		for i, p := range pins {
			chs = append(chs, channel{Pin: p, Measure: devices.MeasureDigital(samples, i, interval)})
		}
	}
	ok, info := c.Mach.ScopeTriggered()
	meta := map[string]any{
		"width": width, "height": height, "pins": pins, "samples": len(samples),
		"interval_cycles": interval, "triggered": ok, "trigger": info,
		"channels": chs,
	}
	return imageResult(meta, img, req.GetString("save_path", ""))
}

func (c *Controller) screenshotLogic(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	pins, samples, interval := c.Mach.LogicData()
	source := req.GetString("source", "auto")
	protocol := req.GetString("protocol", "auto")
	width, height := req.GetInt("width", 1000), req.GetInt("height", 320)
	lines := c.logicLines(source)
	var wavePins []int
	var waveSamples []devices.TraceSample
	if source != "pins" {
		wavePins, waveSamples = c.tappedWaveFor(protocol)
	}
	if len(waveSamples) == 0 {
		if protocol != "auto" && protocol != "pins" && source != "pins" {
			return failf("no %s traffic captured (enable configure_logic and let the firmware run)", protocol), nil
		}
		wavePins, waveSamples = pins, samples
	}
	if len(wavePins) == 0 || len(waveSamples) == 0 {
		return failf("logic analyzer has no samples"), nil
	}
	if len(lines) == 0 {
		for i, p := range wavePins {
			lines = append(lines, devices.LogicLine{Pin: p, Label: itoa(p), Color: devices.PaletteAt(i)})
		}
	}
	// Trim lanes that are not in the sample set.
	kept := lines[:0]
	for _, l := range lines {
		if devices.ChannelOf(wavePins, l.Pin) >= 0 {
			kept = append(kept, l)
		}
	}
	lines = kept
	img := devices.RenderLogicImage(wavePins, waveSamples, lines, width, height)
	ok, info := c.Mach.LogicTriggered()
	return imageResult(map[string]any{
		"width": width, "height": height, "pins": wavePins, "samples": len(waveSamples),
		"interval_cycles": interval, "lines": lines, "triggered": ok, "trigger": info,
	}, img, req.GetString("save_path", ""))
}

// logicLines builds lanes from the board's logic hints.
func (c *Controller) logicLines(source string) []devices.LogicLine {
	b := c.Mach.Board()
	if b == nil || b.Logic == nil || source == "pins" {
		return nil
	}
	var out []devices.LogicLine
	if d := b.Logic.UART; d != nil {
		out = append(out,
			devices.LogicLine{Pin: d.TX, Label: "TX", Color: devices.PaletteAt(0)})
		if d.RX != d.TX {
			out = append(out, devices.LogicLine{Pin: d.RX, Label: "RX", Color: devices.PaletteAt(1)})
		}
	}
	if d := b.Logic.I2C; d != nil {
		out = append(out,
			devices.LogicLine{Pin: d.SDA, Label: "SDA", Color: devices.PaletteAt(0)},
			devices.LogicLine{Pin: d.SCL, Label: "SCL", Color: devices.PaletteAt(1)})
	}
	if d := b.Logic.SPI; d != nil {
		out = append(out,
			devices.LogicLine{Pin: d.SCK, Label: "SCK", Color: devices.PaletteAt(0)},
			devices.LogicLine{Pin: d.MOSI, Label: "MOSI", Color: devices.PaletteAt(1)})
		if miso := d.MISOPin(); miso >= 0 {
			out = append(out, devices.LogicLine{Pin: miso, Label: "MISO", Color: devices.PaletteAt(2)})
		}
		if cs := d.CSPin(); cs >= 0 {
			out = append(out, devices.LogicLine{Pin: cs, Label: "CS", Color: devices.PaletteAt(3)})
		}
	}
	return out
}

// tappedWaveFor returns the synthesized wave for one protocol. "auto" keeps
// the historical order (UART, I2C, SPI); an explicit protocol lets a board
// with several buses ask for the one it wants instead of losing the others.
func (c *Controller) tappedWaveFor(protocol string) ([]int, []devices.TraceSample) {
	b := c.Mach.Board()
	if b == nil || b.Logic == nil {
		return nil, nil
	}
	want := func(name string) bool { return protocol == "auto" || protocol == name }
	if d := b.Logic.UART; d != nil && want("uart") {
		var data []byte
		for _, ev := range c.Mach.UARTEvents() {
			if ev.Bus == d.Bus && !ev.In {
				data = append(data, ev.Data)
			}
		}
		if len(data) > 0 {
			return devices.SynthesizeUARTWave(data, d.Baud, d.TX)
		}
	}
	if d := b.Logic.I2C; d != nil && want("i2c") {
		ev := c.Mach.I2CEvents()
		if len(ev) > 0 {
			phases := make([]devices.I2CPhase, 0, len(ev))
			for _, e := range ev {
				phases = append(phases, devices.I2CPhase{Bus: e.Bus, Kind: e.Kind, Addr: e.Addr, Data: e.Data, Ack: e.Ack})
			}
			lines := []devices.LogicLine{
				{Pin: d.SDA, Label: "SDA", Color: devices.PaletteAt(0)},
				{Pin: d.SCL, Label: "SCL", Color: devices.PaletteAt(1)},
			}
			return devices.SynthesizeI2CWave(phases, d.Bus, lines)
		}
	}
	if d := b.Logic.SPI; d != nil && want("spi") {
		ev := c.Mach.SPIEvents()
		if len(ev) > 0 {
			lines := []devices.LogicLine{
				{Pin: d.SCK, Label: "SCK", Color: devices.PaletteAt(0)},
				{Pin: d.MOSI, Label: "MOSI", Color: devices.PaletteAt(1)},
			}
			if miso := d.MISOPin(); miso >= 0 {
				lines = append(lines, devices.LogicLine{Pin: miso, Label: "MISO", Color: devices.PaletteAt(2)})
			}
			if cs := d.CSPin(); cs >= 0 {
				lines = append(lines, devices.LogicLine{Pin: cs, Label: "CS", Color: devices.PaletteAt(3)})
			}
			tr := make([]devices.SPITransfer, 0, len(ev))
			for _, e := range ev {
				tr = append(tr, devices.SPITransfer{Bus: e.Bus, TX: e.TX, RX: e.RX})
			}
			return devices.SynthesizeSPIWave(tr, lines)
		}
	}
	return nil, nil
}

func overlayTargets(img *image.RGBA, c *Controller, s sim.MachineState) *image.RGBA {
	dst := image.NewRGBA(img.Bounds())
	copy(dst.Pix, img.Pix)
	b := c.Mach.Board()
	if b == nil || b.Touch == nil {
		return dst
	}
	for i, t := range b.Touch.Targets {
		rc := devices.PaletteAt(i)
		col := [4]uint8{rc.R, rc.G, rc.B, 255}
		drawBox(dst, t.X, t.Y, t.X+t.W-1, t.Y+t.H-1, col)
		cx, cy := t.Centre()
		fillBox(dst, cx-2, cy-2, cx+2, cy+2, col)
	}
	if s.Touch != nil && s.Touch.Pressed {
		dx, dy := b.TouchGeometry().Display(s.Touch.X, s.Touch.Y)
		drawRing(dst, dx, dy, 8)
	}
	return dst
}

func setPixel(img *image.RGBA, x, y int, c [4]uint8) {
	if x < 0 || y < 0 || x >= img.Bounds().Dx() || y >= img.Bounds().Dy() {
		return
	}
	o := img.PixOffset(x, y)
	img.Pix[o], img.Pix[o+1], img.Pix[o+2], img.Pix[o+3] = c[0], c[1], c[2], 255
}

func fillBox(img *image.RGBA, x0, y0, x1, y1 int, c [4]uint8) {
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			setPixel(img, x, y, c)
		}
	}
}

func drawBox(img *image.RGBA, x0, y0, x1, y1 int, c [4]uint8) {
	for x := x0; x <= x1; x++ {
		setPixel(img, x, y0, c)
		setPixel(img, x, y1, c)
	}
	for y := y0; y <= y1; y++ {
		setPixel(img, x0, y, c)
		setPixel(img, x1, y, c)
	}
}

func drawRing(img *image.RGBA, cx, cy, r int) {
	col := [4]uint8{255, 80, 60, 255}
	for y := -r; y <= r; y++ {
		for x := -r; x <= r; x++ {
			d := x*x + y*y
			if d >= (r-1)*(r-1) && d <= r*r {
				setPixel(img, cx+x, cy+y, col)
			}
		}
	}
}

func itoa(v int) string { return strconv.Itoa(v) }
