package devices

import (
	"image"
	"image/color"
	"math"
)

// TracePalette assigns one colour per scope/logic channel. The UI and the MCP
// screenshot tools share it so an offscreen capture matches the window.
var TracePalette = []color.RGBA{
	{R: 0x3e, G: 0xff, B: 0x88, A: 0xff}, // green
	{R: 0x4f, G: 0xd6, B: 0xff, A: 0xff}, // cyan
	{R: 0xff, G: 0xd7, B: 0x4f, A: 0xff}, // yellow
	{R: 0xff, G: 0x6f, B: 0xd0, A: 0xff}, // magenta
	{R: 0xff, G: 0x9f, B: 0x43, A: 0xff}, // orange
	{R: 0x8f, G: 0xa8, B: 0xff, A: 0xff}, // blue
	{R: 0xff, G: 0x5f, B: 0x6f, A: 0xff}, // red
	{R: 0xe8, G: 0xe8, B: 0xe8, A: 0xff}, // white
}

var (
	PlotBackground = color.RGBA{R: 0x0d, G: 0x11, B: 0x18, A: 0xff}
	PlotGrid       = color.RGBA{R: 0x1d, G: 0x26, B: 0x33, A: 0xff}
	triggerColor   = color.RGBA{R: 0xff, G: 0x9f, B: 0x43, A: 0xff}
)

// FillRect, DrawV and DrawH are the shared raster helpers used by the scope,
// FFT and audio views.
func FillRect(img *image.RGBA, x0, y0, x1, y1 int, c color.RGBA) { fillRect(img, x0, y0, x1, y1, c) }
func DrawV(img *image.RGBA, x, y0, y1 int, c color.RGBA)         { drawV(img, x, y0, y1, c) }
func DrawH(img *image.RGBA, x0, x1, y int, c color.RGBA)         { drawH(img, x0, x1, y, c) }

// PaletteAt returns the channel colour at index i.
func PaletteAt(i int) color.RGBA { return TracePalette[i%len(TracePalette)] }

// LogicLine is one digital signal drawn in a logic-analyser lane.
type LogicLine struct {
	Pin   int
	Label string
	Color color.RGBA
}

// RenderScopeImage renders voltage-versus-time traces. Each pixel column spans
// the min/max voltage of its sample range, so square waves stay solid and
// analog waveforms keep their shape without aliasing.
func RenderScopeImage(pins []int, samples []TraceSample, width, height int, vmax float32, marker int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	fillRect(img, 0, 0, width, height, PlotBackground)
	for i := 1; i < 10; i++ {
		drawV(img, i*width/10, 0, height-1, PlotGrid)
	}
	for i := 1; i < 8; i++ {
		drawH(img, 0, width-1, i*height/8, PlotGrid)
	}
	n := len(samples)
	if n < 2 || len(pins) == 0 {
		return img
	}
	for x := range width {
		i0 := x * n / width
		i1 := (x + 1) * n / width
		if i1 <= i0 {
			i1 = i0 + 1
		}
		if i1 > n {
			i1 = n
		}
		for ch := 0; ch < len(pins) && ch < MaxTraceChannels; ch++ {
			lo, hi := samples[i0].V[ch], samples[i0].V[ch]
			for i := i0 + 1; i < i1; i++ {
				v := samples[i].V[ch]
				if v < lo {
					lo = v
				}
				if v > hi {
					hi = v
				}
			}
			ytop := height - 1 - int(float64(clampV(hi, vmax))/float64(vmax)*float64(height-1))
			ybot := height - 1 - int(float64(clampV(lo, vmax))/float64(vmax)*float64(height-1))
			drawV(img, x, ytop, ybot, PaletteAt(ch))
		}
	}
	if marker >= 0 && marker < n {
		x := marker * (width - 1) / max(n-1, 1)
		for y := 0; y < height; y += 8 {
			drawV(img, x, y, min(y+4, height-1), triggerColor)
		}
	}
	return img
}

// RenderLogicImage renders digital lanes for the given signals.
func RenderLogicImage(pins []int, samples []TraceSample, lines []LogicLine, width, height int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	fillRect(img, 0, 0, width, height, PlotBackground)
	n := len(samples)
	if n < 2 || len(lines) == 0 {
		return img
	}
	lane := height / len(lines)
	for li, line := range lines {
		ch := ChannelOf(pins, line.Pin)
		if ch < 0 {
			continue
		}
		top := li*lane + 4
		bottom := (li+1)*lane - 4
		if bottom <= top {
			bottom = top + 1
		}
		drawH(img, 0, width-1, li*lane, PlotGrid)
		prevHigh := samples[0].Bit(ch)
		for x := range width {
			i := x * n / width
			high := samples[i].Bit(ch)
			if high != prevHigh {
				drawV(img, x, top, bottom, line.Color)
				prevHigh = high
			}
			y := bottom
			if high {
				y = top
			}
			drawH(img, x, x+1, y, line.Color)
		}
	}
	return img
}

// ChannelOf maps a pin to its trace channel, or -1.
func ChannelOf(pins []int, pin int) int {
	for i, p := range pins {
		if p == pin {
			return i
		}
	}
	return -1
}

// I2CPhase is the protocol-neutral view of one tapped I2C phase.
type I2CPhase struct {
	Bus  int
	Kind string // addr, data, read, stop
	Addr byte
	Data byte
	Ack  bool
}

// SPITransfer is one tapped SPI byte pair.
type SPITransfer struct {
	Bus int
	TX  byte
	RX  byte
}

// SynthesizeUARTWave builds a TX waveform from captured bytes so the analyzer
// can show the wire even though the UART model drives the console directly.
func SynthesizeUARTWave(data []byte, baud, txPin int) ([]int, []TraceSample) {
	const interval = 75 // 2 MHz, matching the logic trace
	bit := max(int(math.Round(150e6/float64(interval)/float64(baud))), 1)
	var samples []TraceSample
	add := func(volts float32, n int) {
		for range n {
			var s TraceSample
			s.T = uint64(len(samples)) * interval
			s.V[0] = volts
			samples = append(samples, s)
		}
	}
	add(3.3, bit) // idle
	for _, b := range data {
		add(0, bit) // start
		for bitN := range 8 {
			if b&(1<<uint(bitN)) != 0 {
				add(3.3, bit)
			} else {
				add(0, bit)
			}
		}
		add(3.3, bit)     // stop
		add(3.3, bit/2+1) // idle between bytes
	}
	return []int{txPin}, samples
}

// SynthesizeI2CWave synthesises the SDA/SCL waveform from tapped I2C phases.
func SynthesizeI2CWave(events []I2CPhase, bus int, lines []LogicLine) ([]int, []TraceSample) {
	const half = 25
	var samples []TraceSample
	pins := []int{lines[0].Pin, lines[1].Pin}
	add := func(n int, sda, scl bool) {
		for range n {
			var s TraceSample
			s.T = uint64(len(samples)) * 75
			if sda {
				s.V[0] = 3.3
			}
			if scl {
				s.V[1] = 3.3
			}
			samples = append(samples, s)
		}
	}
	phase := func(b byte, nack bool) {
		for bit := 7; bit >= 0; bit-- {
			sda := b&(1<<uint(bit)) != 0
			add(half, sda, false)
			add(half, sda, true)
		}
		add(half, nack, false)
		add(half, nack, true)
	}
	add(half*2, true, true) // idle
	for _, e := range events {
		if e.Bus != bus {
			continue
		}
		switch e.Kind {
		case "addr":
			add(half, false, true) // START: SDA falls while SCL high
			phase(e.Addr<<1, false)
		case "data":
			phase(e.Data, !e.Ack)
		case "read":
			phase(e.Data, false)
		case "stop":
			add(half, false, false)
			add(half, false, true)
			add(half, true, true) // STOP
		}
	}
	add(half*2, true, true)
	return pins, samples
}

// SynthesizeSPIWave synthesises a mode-0 SPI transfer for the captured bytes.
func SynthesizeSPIWave(events []SPITransfer, lines []LogicLine) ([]int, []TraceSample) {
	const interval = 75
	var samples []TraceSample
	ch := map[string]int{}
	pins := make([]int, len(lines))
	for i, line := range lines {
		ch[line.Label] = i
		pins[i] = line.Pin
	}
	add := func(n int, f func(s *TraceSample)) {
		for range n {
			var s TraceSample
			s.T = uint64(len(samples)) * interval
			f(&s)
			samples = append(samples, s)
		}
	}
	if c, ok := ch["CS"]; ok {
		add(30, func(s *TraceSample) { s.V[c] = 3.3 })
	}
	for _, ev := range events {
		if c, ok := ch["CS"]; ok {
			add(30, func(s *TraceSample) { s.V[c] = 0 })
		}
		for bit := 7; bit >= 0; bit-- {
			mo := ev.TX&(1<<uint(bit)) != 0
			mi := ev.RX&(1<<uint(bit)) != 0
			add(30, func(s *TraceSample) {
				if v, ok := ch["MOSI"]; ok && mo {
					s.V[v] = 3.3
				}
				if v, ok := ch["MISO"]; ok && mi {
					s.V[v] = 3.3
				}
			})
			add(30, func(s *TraceSample) {
				if v, ok := ch["SCK"]; ok {
					s.V[v] = 3.3
				}
				if v, ok := ch["MOSI"]; ok && mo {
					s.V[v] = 3.3
				}
				if v, ok := ch["MISO"]; ok && mi {
					s.V[v] = 3.3
				}
			})
		}
		if c, ok := ch["CS"]; ok {
			add(30, func(s *TraceSample) { s.V[c] = 3.3 })
		}
	}
	return pins, samples
}

func clampV(v, vmax float32) float32 {
	if v < 0 {
		return 0
	}
	if v > vmax {
		return vmax
	}
	return v
}

func fillRect(img *image.RGBA, x0, y0, x1, y1 int, c color.RGBA) {
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			img.SetRGBA(x, y, c)
		}
	}
}

func drawV(img *image.RGBA, x, y0, y1 int, c color.RGBA) {
	if x < 0 || x >= img.Bounds().Dx() {
		return
	}
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	for y := y0; y <= y1; y++ {
		if y >= 0 && y < img.Bounds().Dy() {
			img.SetRGBA(x, y, c)
		}
	}
}

func drawH(img *image.RGBA, x0, x1, y int, c color.RGBA) {
	if y < 0 || y >= img.Bounds().Dy() {
		return
	}
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	for x := x0; x <= x1; x++ {
		if x >= 0 && x < img.Bounds().Dx() {
			img.SetRGBA(x, y, c)
		}
	}
}
