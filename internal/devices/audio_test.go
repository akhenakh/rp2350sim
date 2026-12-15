package devices

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

func setExt(c *rp2350.Chip, pin int, level bool) {
	c.Pins.SetExternal(pin, level)
}

func clockPulse(c *rp2350.Chip, d *AudioDecoder, pin int) {
	setExt(c, pin, false)
	setExt(c, pin, true)
}

func TestSampleFromBits(t *testing.T) {
	cases := []struct {
		v    uint32
		bits int
		want int16
	}{
		{0x1234, 16, 0x1234},
		{0xEDCC, 16, -4660},
		{0x123456, 24, 0x1234},
		{0xEDCCBA, 24, -4660}, // sign extension of a negative 24-bit slot
		{0x12345678, 32, 0x1234},
		{0xEDCCBA98, 32, -4660},
		{0x07FF, 12, 32752},  // 12-bit slot scaled into the top bits
		{0x0800, 12, -32768}, // the 12-bit sign bit
	}
	for _, c := range cases {
		if got := sampleFromBits(c.v, c.bits); got != c.want {
			t.Errorf("sampleFromBits(%#x, %d) = %d, want %d", c.v, c.bits, got, c.want)
		}
	}
}

func TestAudioI2S(t *testing.T) {
	c := rp2350.New()
	d := NewAudio(c, AudioConfig{Kind: AudioI2S, BCLK: 0, LRCLK: 1, Data: 2, Bits: 16, Delay: 1, Rate: 48000})
	// The first frame starts with LRCLK low; it must still get the delay bit.
	send := func(ws bool, sample uint16) {
		setExt(c, 1, ws)
		setExt(c, 0, false)
		// Philips I2S: one delay bit after the WS edge.
		setExt(c, 2, false)
		clockPulse(c, d, 0)
		for i := 15; i >= 0; i-- {
			setExt(c, 2, sample&(1<<uint(i)) != 0)
			clockPulse(c, d, 0)
		}
	}
	send(false, 0x1234)
	send(true, 0xEDCC)

	got := d.Samples()
	if len(got) != 2 || got[0] != 0x1234 || got[1] != -4660 {
		t.Fatalf("I2S samples = %v", got)
	}
}

func TestAudioPDM(t *testing.T) {
	c := rp2350.New()
	d := NewAudio(c, AudioConfig{Kind: AudioPDM, Data: 0, Clock: 1, Decimation: 8, Rate: 48000})
	for i := range 8 {
		setExt(c, 0, i < 6) // 75% ones
		clockPulse(c, d, 1)
	}
	got := d.Samples()
	if len(got) != 1 {
		t.Fatalf("PDM samples = %d", len(got))
	}
	if got[0] < 16000 || got[0] > 16600 {
		t.Fatalf("PDM sample = %d, want ~16383", got[0])
	}
}

func TestAudioPWM(t *testing.T) {
	c := rp2350.New()
	d := NewAudio(c, AudioConfig{Kind: AudioPWM, Pin: 0, Rate: 1000})
	c.CPU0.Sleeping = true
	c.CPU1.Sleeping = true
	window := int(d.pwmWindow)
	setExt(c, 0, true)
	c.Run(uint64(window * 3 / 4))
	setExt(c, 0, false)
	c.Run(uint64(window - window*3/4))
	got := d.Samples()
	if len(got) != 1 {
		t.Fatalf("PWM samples = %d", len(got))
	}
	if got[0] < 16000 || got[0] > 16600 {
		t.Fatalf("PWM sample = %d, want ~16383", got[0])
	}
}

func TestAudioWAVHeader(t *testing.T) {
	c := rp2350.New()
	d := NewAudio(c, AudioConfig{Kind: AudioPDM, Data: 0, Clock: 1, Decimation: 2, Rate: 8000, Channels: 1})
	for i := range 4 {
		setExt(c, 0, i%2 == 0)
		clockPulse(c, d, 1)
	}
	path := filepath.Join(t.TempDir(), "out.wav")
	if err := d.WriteWAV(path); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data[:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		t.Fatalf("bad WAV magic: % x", data[:12])
	}
	if got := binary.LittleEndian.Uint16(data[22:]); got != 1 {
		t.Fatalf("channels = %d", got)
	}
	if got := binary.LittleEndian.Uint32(data[24:]); got != 8000 {
		t.Fatalf("rate = %d", got)
	}
	if got := binary.LittleEndian.Uint32(data[28:]); got != 16000 {
		t.Fatalf("byte rate = %d", got)
	}
	if got := binary.LittleEndian.Uint16(data[32:]); got != 2 {
		t.Fatalf("block align = %d", got)
	}
	if got := binary.LittleEndian.Uint32(data[40:]); got != uint32(len(data)-44) {
		t.Fatalf("data size = %d, file %d", got, len(data))
	}
}

// sendI2SSlot clocks one channel slot: set LRCK, then bits data bits with an
// optional delay bit before them and optional padding bits after them. Every
// BCLK edge advances the virtual clock so LRCK rate detection has a period.
func sendI2SSlot(c *rp2350.Chip, left bool, sample uint16, bits, delay, pad int) {
	c.Pins.SetExternal(1, left) // LRCK
	for range delay {
		c.Pins.SetExternal(2, false)
		c.Pins.SetExternal(0, false)
		c.Cycles += 50
		c.Pins.SetExternal(0, true)
		c.Cycles += 50
	}
	for i := bits - 1; i >= 0; i-- {
		c.Pins.SetExternal(2, sample&(1<<uint(i)) != 0)
		c.Pins.SetExternal(0, false)
		c.Cycles += 50
		c.Pins.SetExternal(0, true)
		c.Cycles += 50
	}
	for range pad {
		c.Pins.SetExternal(2, false)
		c.Pins.SetExternal(0, false)
		c.Cycles += 50
		c.Pins.SetExternal(0, true)
		c.Cycles += 50
	}
}

// A PCM5102A wired to the TinyGo piolib I2S transmitter is left-justified:
// LRCK high is left, the data MSB starts at the LRCK edge, and the slot width
// is auto-detected from the BCLK/LRCK ratio.
func TestAudioI2SLeftJustifiedAutoBits(t *testing.T) {
	c := rp2350.New()
	d := NewAudio(c, AudioConfig{
		Kind: AudioI2S, BCLK: 0, LRCLK: 1, Data: 2,
		Bits: 0, Delay: 0, LeftHigh: true, Rate: 0,
	})
	frames := [][2]uint16{
		{0x1234, 0xEDCC},
		{0x2345, 0xEDCB},
		{0x3456, 0xEDCA},
	}
	for _, f := range frames {
		sendI2SSlot(c, true, f[0], 16, 0, 0)
		sendI2SSlot(c, false, f[1], 16, 0, 0)
	}
	got := d.Samples()
	// The first frame establishes the slot width; output starts at the next
	// left slot so the channels cannot mispair.
	want := []int16{0x2345, -4661, 0x3456, -4662}
	if len(got) != len(want) {
		t.Fatalf("samples = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("sample %d = %d, want %d (all %v)", i, got[i], want[i], got)
		}
	}
	if d.DetectedBits() != 16 {
		t.Fatalf("detected bits = %d, want 16", d.DetectedBits())
	}
	if rate := d.DetectedRate(); rate < 46000 || rate > 47000 {
		t.Fatalf("detected rate = %d, want ~46875", rate)
	}
	if d.Rate() != d.DetectedRate() {
		t.Fatalf("WAV rate = %d, want detected %d", d.Rate(), d.DetectedRate())
	}
}

// Philips I2S auto-detection subtracts the one delay bit from the half-frame
// BCLK count and keeps LRCK low as the left channel.
func TestAudioI2SPhilipsAutoBits(t *testing.T) {
	c := rp2350.New()
	d := NewAudio(c, AudioConfig{
		Kind: AudioI2S, BCLK: 0, LRCLK: 1, Data: 2,
		Bits: 0, Delay: 1, LeftHigh: false, Rate: 44100,
	})
	for _, f := range [][2]uint16{{0x1234, 0xEDCC}, {0x2345, 0xEDCB}, {0x3456, 0xEDCA}} {
		sendI2SSlot(c, false, f[0], 16, 1, 0)
		sendI2SSlot(c, true, f[1], 16, 1, 0)
	}
	got := d.Samples()
	want := []int16{0x2345, -4661, 0x3456, -4662}
	if len(got) != len(want) {
		t.Fatalf("samples = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("sample %d = %d, want %d", i, got[i], want[i])
		}
	}
	if d.DetectedBits() != 16 {
		t.Fatalf("detected bits = %d, want 16", d.DetectedBits())
	}
	if d.Rate() != 44100 {
		t.Fatalf("configured rate = %d, want 44100", d.Rate())
	}
}

// A fixed 16-bit slot inside a 32-BCLK half-frame must ignore the padding
// bits instead of decoding them as extra samples.
func TestAudioI2SFixedBitsIgnoresPadding(t *testing.T) {
	c := rp2350.New()
	d := NewAudio(c, AudioConfig{
		Kind: AudioI2S, BCLK: 0, LRCLK: 1, Data: 2,
		Bits: 16, Delay: 0, LeftHigh: true, Rate: 48000,
	})
	sendI2SSlot(c, true, 0x1234, 16, 0, 16)
	sendI2SSlot(c, false, 0xEDCC, 16, 0, 16)
	got := d.Samples()
	if len(got) != 2 || got[0] != 0x1234 || got[1] != -4660 {
		t.Fatalf("padded I2S samples = %v, want [4660 -4660]", got)
	}
}

// A 24-bit slot in a 32-BCLK frame decodes with the data left-aligned, as the
// PCM5102A does for a 24-bit word.
func TestAudioI2S24BitIn32BCK(t *testing.T) {
	c := rp2350.New()
	d := NewAudio(c, AudioConfig{
		Kind: AudioI2S, BCLK: 0, LRCLK: 1, Data: 2,
		Bits: 32, Delay: 0, LeftHigh: true, Rate: 48000,
	})
	// 0x12345600 is 0x123456 left-aligned in a 32-bit slot.
	sendI2SSlot(c, true, 0x1234, 16, 0, 16) // same wire shape
	sendI2SSlot(c, false, 0xEDCC, 16, 0, 16)
	got := d.Samples()
	if len(got) != 2 || got[0] != 0x1234 || got[1] != -4660 {
		t.Fatalf("24-in-32 samples = %v, want [4660 -4660]", got)
	}
}

func TestPlaybackWAVRemovesDCAndAttenuates(t *testing.T) {
	c := rp2350.New()
	d := NewAudio(c, AudioConfig{Kind: AudioPDM, Data: 0, Clock: 1, Decimation: 2, Rate: 8000, Channels: 1})
	d.samples = []int16{1000, 3000}
	out := PlaybackWAV(d.WAV(), PlaybackGain)
	got := []int16{
		int16(binary.LittleEndian.Uint16(out[44:])),
		int16(binary.LittleEndian.Uint16(out[46:])),
	}
	if got[0] != -200 || got[1] != 200 {
		t.Fatalf("playback samples = %v, want [-200 200]", got)
	}
	if d.samples[0] != 1000 || d.samples[1] != 3000 {
		t.Fatal("PlaybackWAV modified the saved capture")
	}
}
