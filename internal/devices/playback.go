package devices

import (
	"encoding/binary"
	"fmt"
	"os/exec"
)

// PlaybackGain is applied only to host playback, never to a saved WAV. A
// decoded GPIO/PWM square wave is full scale (0 dBFS), and a pin parked high
// decodes as DC; either can be loud enough to damage speakers or hearing when
// played through a system mixer at normal volume.
const PlaybackGain = 0.2

// PlaybackWAV removes the DC offset per channel and applies gain to a PCM16
// WAV capture before it is handed to a host player. It returns a copy; the
// saved capture is never modified.
func PlaybackWAV(wav []byte, gain float64) []byte {
	out := append([]byte(nil), wav...)
	if len(out) <= 44 {
		return out
	}
	raw := out[44:]
	n := len(raw) / 2
	if n == 0 {
		return out
	}
	channels := int(binary.LittleEndian.Uint16(out[22:]))
	if channels < 1 || channels > 8 {
		channels = 1
	}
	// Remove the DC offset per channel: a stereo I2S capture can have a
	// different bias on each slot.
	sums := make([]float64, channels)
	counts := make([]float64, channels)
	for i := range n {
		ch := i % channels
		sums[ch] += float64(int16(binary.LittleEndian.Uint16(raw[i*2:])))
		counts[ch]++
	}
	means := make([]float64, channels)
	for ch := range channels {
		if counts[ch] > 0 {
			means[ch] = sums[ch] / counts[ch]
		}
	}
	for i := range n {
		ch := i % channels
		v := (float64(int16(binary.LittleEndian.Uint16(raw[i*2:]))) - means[ch]) * gain
		if v > 32767 {
			v = 32767
		} else if v < -32768 {
			v = -32768
		}
		binary.LittleEndian.PutUint16(raw[i*2:], uint16(int16(v)))
	}
	return out
}

// StartHostPlayer starts an ordinary host audio player on path. No cgo or
// audio library dependency is used. The caller owns the returned process and
// the file's lifetime.
func StartHostPlayer(path string) (*exec.Cmd, error) {
	candidates := [][]string{
		{"paplay", path},
		{"aplay", "-q", path},
		{"afplay", path},
		{"ffplay", "-nodisp", "-autoexit", "-loglevel", "quiet", path},
	}
	for _, c := range candidates {
		if _, err := exec.LookPath(c[0]); err != nil {
			continue
		}
		cmd := exec.Command(c[0], c[1:]...)
		if err := cmd.Start(); err != nil {
			continue
		}
		return cmd, nil
	}
	return nil, fmt.Errorf("no host audio player (paplay, aplay, afplay, ffplay)")
}
