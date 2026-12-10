package pcf85063

import (
	"testing"
	"time"
)

// fakeBus serves the BCD time block from a register array and records the
// SetTime burst.
type fakeBus struct {
	regs   [0x12]byte
	writes []byte
}

func (b *fakeBus) Tx(addr uint16, w, r []byte) error {
	reg := w[0]
	if len(w) > 1 {
		b.writes = append(b.writes[:0], w...)
		for _, v := range w[1:] {
			b.regs[reg] = v
			reg++
		}
		return nil
	}
	for i := range r {
		r[i] = b.regs[reg]
		reg++
	}
	return nil
}

func TestSetAndReadTime(t *testing.T) {
	bus := &fakeBus{}
	d := New(bus)
	// Friday 2024-11-22 10:15:30.
	want := time.Date(2024, 11, 22, 10, 15, 30, 0, time.UTC)
	if err := d.SetTime(want); err != nil {
		t.Fatal(err)
	}
	wantBytes := []byte{0x04, 0x30, 0x15, 0x10, 0x22, 0x05, 0x11, 0x24}
	if string(bus.writes) != string(wantBytes) {
		t.Fatalf("writes = % x, want % x", bus.writes, wantBytes)
	}
	got, err := d.ReadTime()
	if err != nil {
		t.Fatal(err)
	}
	if !got.Equal(want) {
		t.Fatalf("ReadTime = %v, want %v", got, want)
	}
}

func TestOscillatorStopped(t *testing.T) {
	bus := &fakeBus{}
	bus.regs[RegSeconds] = 0x80
	d := New(bus)
	stopped, err := d.OscillatorStopped()
	if err != nil || !stopped {
		t.Fatalf("stopped = %v, %v", stopped, err)
	}
	bus.regs[RegSeconds] = 0x30
	stopped, _ = d.OscillatorStopped()
	if stopped {
		t.Fatal("OS flag reported after a normal seconds value")
	}
}
