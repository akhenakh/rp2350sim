package main

import (
	"image"
	"image/color"

	"github.com/akhenakh/rp2350sim/internal/devices"
)

// The rasterisers live in internal/devices so the CLI MCP server can render
// the same scope and logic images without the UI module.
type logicLine = devices.LogicLine

var (
	plotBackground = devices.PlotBackground
	plotGrid       = devices.PlotGrid
)

func paletteAt(i int) color.RGBA { return devices.PaletteAt(i) }

func scopeImage(pins []int, samples []devices.TraceSample, width, height int, vmax float32, marker int) *image.RGBA {
	return devices.RenderScopeImage(pins, samples, width, height, vmax, marker)
}

func logicImage(pins []int, samples []devices.TraceSample, lines []logicLine, width, height int) *image.RGBA {
	return devices.RenderLogicImage(pins, samples, lines, width, height)
}

func channelOf(pins []int, pin int) int { return devices.ChannelOf(pins, pin) }

func fillRect(img *image.RGBA, x0, y0, x1, y1 int, c color.RGBA) {
	devices.FillRect(img, x0, y0, x1, y1, c)
}

func drawV(img *image.RGBA, x, y0, y1 int, c color.RGBA) {
	devices.DrawV(img, x, y0, y1, c)
}

func drawH(img *image.RGBA, x0, x1, y int, c color.RGBA) {
	devices.DrawH(img, x0, x1, y, c)
}
