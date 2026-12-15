package main

import (
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"

	"github.com/akhenakh/rp2350sim/internal/devices"
	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

// newAudioDecoder builds the decoder selected by the three audio source flags.
// Exactly one source must be set.
func newAudioDecoder(c *rp2350.Chip, i2s, pdm string, pwmPin, rate int) (*devices.AudioDecoder, error) {
	set := 0
	if i2s != "" {
		set++
	}
	if pdm != "" {
		set++
	}
	if pwmPin >= 0 {
		set++
	}
	if set != 1 {
		return nil, fmt.Errorf("select exactly one of -audio-i2s, -audio-pdm or -audio-pwm")
	}
	if rate < 0 || rate > 384000 {
		return nil, fmt.Errorf("-audio-rate must be 0 (auto) or 1000..384000")
	}
	cfg := devices.AudioConfig{Rate: rate}
	if i2s != "" {
		if err := parseI2SSpec(i2s, &cfg); err != nil {
			return nil, err
		}
	}
	if pdm != "" {
		parts := strings.Split(pdm, ",")
		if len(parts) < 2 || len(parts) > 3 {
			return nil, fmt.Errorf("-audio-pdm expects data,clock[,decimation]")
		}
		nums, err := parseInts(parts)
		if err != nil {
			return nil, fmt.Errorf("-audio-pdm: %w", err)
		}
		cfg.Kind = devices.AudioPDM
		cfg.Data, cfg.Clock = nums[0], nums[1]
		if len(nums) == 3 {
			cfg.Decimation = nums[2]
		}
		cfg.Channels = 1
		for _, pin := range []int{cfg.Data, cfg.Clock} {
			if pin < 0 || pin > 47 {
				return nil, fmt.Errorf("audio pin %d is not a GPIO", pin)
			}
		}
	}
	if pwmPin >= 0 {
		if pwmPin > 47 {
			return nil, fmt.Errorf("-audio-pwm must be a GPIO")
		}
		cfg.Kind = devices.AudioPWM
		cfg.Pin = pwmPin
		cfg.Channels = 1
	}
	return devices.NewAudio(c, cfg), nil
}

// parseI2SSpec parses bclk,lrclk,data followed by optional bits and
// key=value options. Accepted options are bits=auto|1..32, format=i2s|left,
// delay=0|1 and left=high|low. A bare fourth number is the legacy fixed slot
// width.
func parseI2SSpec(spec string, cfg *devices.AudioConfig) error {
	parts := strings.Split(spec, ",")
	if len(parts) < 3 {
		return fmt.Errorf("-audio-i2s expects bclk,lrclk,data[,bits][,format=i2s|left]")
	}
	pins := make([]int, 3)
	for i := range 3 {
		n, err := strconv.Atoi(strings.TrimSpace(parts[i]))
		if err != nil {
			return fmt.Errorf("-audio-i2s: %w", err)
		}
		if n < 0 || n > 47 {
			return fmt.Errorf("audio pin %d is not a GPIO", n)
		}
		pins[i] = n
	}
	cfg.Kind = devices.AudioI2S
	cfg.BCLK, cfg.LRCLK, cfg.Data = pins[0], pins[1], pins[2]
	cfg.Channels = 2
	cfg.Delay = 1 // Philips I2S default
	for _, tok := range parts[3:] {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			continue
		}
		key, val, hasValue := strings.Cut(tok, "=")
		if !hasValue {
			n, err := strconv.Atoi(tok)
			if err != nil {
				return fmt.Errorf("-audio-i2s: unknown option %q", tok)
			}
			if n < 1 || n > 32 {
				return fmt.Errorf("-audio-i2s bits must be 1..32")
			}
			cfg.Bits = n
			continue
		}
		switch strings.ToLower(key) {
		case "bits":
			if strings.EqualFold(val, "auto") {
				cfg.Bits = 0
				continue
			}
			n, err := strconv.Atoi(val)
			if err != nil || n < 1 || n > 32 {
				return fmt.Errorf("-audio-i2s bits must be auto or 1..32")
			}
			cfg.Bits = n
		case "format":
			switch strings.ToLower(val) {
			case "i2s", "philips":
				cfg.Delay, cfg.LeftHigh = 1, false
			case "left", "lj", "left-justified", "leftjustified":
				cfg.Delay, cfg.LeftHigh = 0, true
			default:
				return fmt.Errorf("-audio-i2s format must be i2s or left")
			}
		case "delay":
			n, err := strconv.Atoi(val)
			if err != nil || (n != 0 && n != 1) {
				return fmt.Errorf("-audio-i2s delay must be 0 or 1")
			}
			cfg.Delay = n
		case "left":
			switch strings.ToLower(val) {
			case "high":
				cfg.LeftHigh = true
			case "low":
				cfg.LeftHigh = false
			default:
				return fmt.Errorf("-audio-i2s left must be high or low")
			}
		default:
			return fmt.Errorf("-audio-i2s: unknown option %q", key)
		}
	}
	return nil
}

func parseInts(parts []string) ([]int, error) {
	out := make([]int, len(parts))
	for i, p := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil {
			return nil, err
		}
		out[i] = n
	}
	return out, nil
}

// playAudioCapture writes a playback copy of the capture (DC-blocked and
// attenuated) to a temporary WAV and plays it through a host player. It
// blocks until the player exits so the temporary file can be removed.
func playAudioCapture(dec *devices.AudioDecoder, log *slog.Logger) error {
	if dec.Len() == 0 {
		return fmt.Errorf("no audio captured")
	}
	wav := devices.PlaybackWAV(dec.WAV(), devices.PlaybackGain)
	f, err := os.CreateTemp("", "rp2350sim-*.wav")
	if err != nil {
		return err
	}
	name := f.Name()
	if _, err := f.Write(wav); err != nil {
		_ = f.Close()
		_ = os.Remove(name)
		return err
	}
	_ = f.Close()
	cmd, err := devices.StartHostPlayer(name)
	if err != nil {
		_ = os.Remove(name)
		return err
	}
	if log != nil {
		log.Info("audio playing", slog.String("player", cmd.Path), slog.Int("samples", dec.Len()))
	}
	err = cmd.Wait()
	_ = os.Remove(name)
	return err
}
