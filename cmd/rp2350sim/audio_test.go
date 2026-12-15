package main

import (
	"testing"

	"github.com/akhenakh/rp2350sim/internal/devices"
	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

func TestNewAudioDecoderSources(t *testing.T) {
	c := rp2350.New()
	cases := []struct {
		name string
		i2s  string
		pdm  string
		pwm  int
		ok   bool
	}{
		{"i2s", "4,5,6", "", -1, true},
		{"i2s 24-bit", "4,5,6,24", "", -1, true},
		{"pdm", "", "6,7", -1, true},
		{"pdm decimation", "", "6,7,32", -1, true},
		{"pwm", "", "", 0, true},
		{"pwm 47", "", "", 47, true},
		{"none", "", "", -1, false},
		{"two sources", "4,5,6", "", 0, false},
		{"i2s fields", "4,5", "", -1, false},
		{"i2s pin", "4,5,48", "", -1, false},
		{"pdm fields", "", "6", -1, false},
		{"pwm pin", "", "", 48, false},
	}
	for _, tc := range cases {
		dec, err := newAudioDecoder(c, tc.i2s, tc.pdm, tc.pwm, 48000)
		if tc.ok && err != nil {
			t.Errorf("%s: %v", tc.name, err)
		}
		if !tc.ok && err == nil {
			t.Errorf("%s: expected an error", tc.name)
		}
		if tc.ok && dec == nil {
			t.Errorf("%s: nil decoder", tc.name)
		}
	}
}

func TestNewAudioDecoderDefaults(t *testing.T) {
	c := rp2350.New()
	if _, err := newAudioDecoder(c, "4,5,6", "", -1, -1); err == nil {
		t.Fatal("negative rate should be rejected")
	}
	dec, err := newAudioDecoder(c, "4,5,6", "", -1, 0)
	if err != nil {
		t.Fatal(err)
	}
	cfg := dec.Config()
	if cfg.Kind != devices.AudioI2S || cfg.Bits != 0 || cfg.Channels != 2 ||
		cfg.Delay != 1 || cfg.LeftHigh || cfg.Rate != 0 {
		t.Fatalf("auto config = %+v", cfg)
	}
	dec, err = newAudioDecoder(c, "4,5,6,24", "", -1, 44100)
	if err != nil {
		t.Fatal(err)
	}
	cfg = dec.Config()
	if cfg.Kind != devices.AudioI2S || cfg.Bits != 24 || cfg.Channels != 2 || cfg.Delay != 1 || cfg.Rate != 44100 {
		t.Fatalf("config = %+v", cfg)
	}
}

func TestNewAudioDecoderPCM5102A(t *testing.T) {
	c := rp2350.New()
	// Left-justified, auto slot width and rate: the PCM5102A FMT pin high
	// and a piolib-style transmitter.
	dec, err := newAudioDecoder(c, "3,4,2,format=left,bits=auto", "", -1, 0)
	if err != nil {
		t.Fatal(err)
	}
	cfg := dec.Config()
	if cfg.Delay != 0 || !cfg.LeftHigh || cfg.Bits != 0 || cfg.Rate != 0 {
		t.Fatalf("left-justified config = %+v", cfg)
	}
	// Explicit options and the legacy numeric bit count still parse.
	dec, err = newAudioDecoder(c, "3,4,2,24,format=left", "", -1, 44100)
	if err != nil {
		t.Fatal(err)
	}
	cfg = dec.Config()
	if cfg.Bits != 24 || cfg.Delay != 0 || !cfg.LeftHigh || cfg.Rate != 44100 {
		t.Fatalf("explicit config = %+v", cfg)
	}
	dec, err = newAudioDecoder(c, "3,4,2,delay=0,left=high", "", -1, 48000)
	if err != nil {
		t.Fatal(err)
	}
	cfg = dec.Config()
	if cfg.Delay != 0 || !cfg.LeftHigh {
		t.Fatalf("manual left config = %+v", cfg)
	}
	for _, spec := range []string{
		"3,4,2,format=right",
		"3,4,2,bits=40",
		"3,4,2,left=maybe",
		"3,4,2,unknown=1",
	} {
		if _, err := newAudioDecoder(c, spec, "", -1, 48000); err == nil {
			t.Fatalf("%q was accepted", spec)
		}
	}
}
