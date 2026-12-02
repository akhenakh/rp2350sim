package rp2350

import (
	"encoding/gob"
	"os"

	"github.com/akhenakh/rp2350sim/internal/m33"
)

// ChipSnapshot is a serializable snapshot of the machine state.
type ChipSnapshot struct {
	Cycles            uint64
	Flash             []byte
	SRAM              []byte
	PSRAM             []byte
	PsramSize         uint32
	PsramLatency      uint32
	PsramWritable     bool
	PsramCS           int
	CPU0              m33.CPUState
	CPU1              m33.CPUState
	Pins              PinStateSnapshot
	RegBlocks         map[uint32][]uint32
	CyclesMicros      uint64
	LastMicros        uint64
	NextMicros        uint64
	BootselHeld       bool
	BootselAtBoot     bool
	PartOffset        uint32
	PartSize          uint32
	PreferredPart     int
	Unhandled         map[uint32]uint32
	PackageSel        uint32
	FlashWrites       uint64
	Boots             uint64
	ResetReason       string
	BootType          uint8
	BootEntry         uint32
	BootSP            uint32
}

// PinStateSnapshot serializes PinState.
type PinStateSnapshot struct {
	Out             uint64
	OE              uint64
	Func            [48]uint8
	PullUp          [48]bool
	PullDown        [48]bool
	ExtPullUp       uint64
	PadIE           uint64
	PadOD           uint64
	PadISO          uint64
	LatchedOut      uint64
	LatchedOE       uint64
	LatchedPullUp   uint64
	PullUpMask      uint64
	PwmPins         uint64
	ExtLevel        uint64
	ExtValid        uint64
	Analog          [48]float32
	AnalogValid     [48]bool
}

// Snapshot captures the current machine state.
func (c *Chip) Snapshot() ChipSnapshot {
	s := ChipSnapshot{
		Cycles:        c.Cycles,
		Flash:         append([]byte(nil), c.Flash...),
		SRAM:          append([]byte(nil), c.SRAM...),
		PSRAM:         append([]byte(nil), c.PSRAM...),
		PsramSize:     c.psramSize,
		PsramLatency:  c.psramLatency,
		PsramWritable: c.psramWritable,
		PsramCS:       c.psramCS,
		CPU0:          c.CPU0.Snapshot(),
		CPU1:          c.CPU1.Snapshot(),
		Pins:          c.Pins.snapshot(),
		RegBlocks:     map[uint32][]uint32{},
		LastMicros:    c.lastMicros,
		NextMicros:    c.nextMicros,
		BootselHeld:   c.bootselHeld,
		BootselAtBoot: c.bootselAtBoot,
		PartOffset:    c.partOffset,
		PartSize:      c.partSize,
		PreferredPart: c.preferredPartition,
		Unhandled:     map[uint32]uint32{},
		PackageSel:    c.packageSel,
		FlashWrites:   c.flashWrites,
		Boots:         c.boots,
		ResetReason:   c.resetReason,
		BootType:      c.bootType,
		BootEntry:     c.bootEntry,
		BootSP:        c.bootSP,
	}
	for k, v := range c.Unhandled {
		s.Unhandled[k] = v
	}
	for _, b := range c.regs {
		s.RegBlocks[b.base] = append([]uint32(nil), b.regs...)
	}
	return s
}

// Restore applies a snapshot to the chip.
func (c *Chip) Restore(s ChipSnapshot) {
	c.Cycles = s.Cycles
	copy(c.Flash, s.Flash)
	copy(c.SRAM, s.SRAM)
	if c.PSRAM != nil && s.PSRAM != nil {
		copy(c.PSRAM, s.PSRAM)
	} else if s.PSRAM != nil {
		c.PSRAM = append([]byte(nil), s.PSRAM...)
	}
	c.psramSize = s.PsramSize
	c.psramLatency = s.PsramLatency
	c.psramWritable = s.PsramWritable
	c.psramCS = s.PsramCS
	c.CPU0.Restore(s.CPU0)
	c.CPU1.Restore(s.CPU1)
	c.Pins.restore(s.Pins)
	c.lastMicros = s.LastMicros
	c.nextMicros = s.NextMicros
	c.bootselHeld = s.BootselHeld
	c.bootselAtBoot = s.BootselAtBoot
	c.partOffset = s.PartOffset
	c.partSize = s.PartSize
	c.preferredPartition = s.PreferredPart
	c.Unhandled = map[uint32]uint32{}
	for k, v := range s.Unhandled {
		c.Unhandled[k] = v
	}
	c.packageSel = s.PackageSel
	c.flashWrites = s.FlashWrites
	c.boots = s.Boots
	c.resetReason = s.ResetReason
	c.bootType = s.BootType
	c.bootEntry = s.BootEntry
	c.bootSP = s.BootSP
	for _, b := range c.regs {
		if regs, ok := s.RegBlocks[b.base]; ok {
			copy(b.regs, regs)
		}
	}
	c.memGen++
	if c.memGen == 0 {
		c.memGen = 1
	}
	c.CPU0.InvalidatePredecodeAll(c.memGen)
	c.CPU1.InvalidatePredecodeAll(c.memGen)
	// reset code-page bitmaps
	clear(c.psramCodePages[:])
	c.psramCodeAny = false
	clear(c.sramCodePages[:])
	c.sramCodeAny = false
}

// SaveSnapshot writes a snapshot to a file.
func (c *Chip) SaveSnapshot(path string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	enc := gob.NewEncoder(f)
	return enc.Encode(c.Snapshot())
}

// LoadSnapshot reads a snapshot from a file and applies it.
func (c *Chip) LoadSnapshot(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	var s ChipSnapshot
	dec := gob.NewDecoder(f)
	if err := dec.Decode(&s); err != nil {
		return err
	}
	c.Restore(s)
	return nil
}

func (p *PinState) snapshot() PinStateSnapshot {
	return PinStateSnapshot{
		Out:           p.Out,
		OE:            p.OE,
		Func:          p.Func,
		PullUp:        p.PullUp,
		PullDown:      p.PullDown,
		ExtPullUp:     p.ExtPullUp,
		PadIE:         p.padIE,
		PadOD:         p.padOD,
		PadISO:        p.padISO,
		LatchedOut:    p.latchedOut,
		LatchedOE:     p.latchedOE,
		LatchedPullUp: p.latchedPullUp,
		PullUpMask:    p.pullUpMask,
		PwmPins:       p.pwmPins,
		ExtLevel:      p.ExtLevel,
		ExtValid:      p.ExtValid,
		Analog:        p.Analog,
		AnalogValid:   p.AnalogValid,
	}
}

func (p *PinState) restore(s PinStateSnapshot) {
	p.Out = s.Out
	p.OE = s.OE
	p.Func = s.Func
	p.PullUp = s.PullUp
	p.PullDown = s.PullDown
	p.ExtPullUp = s.ExtPullUp
	p.padIE = s.PadIE
	p.padOD = s.PadOD
	p.padISO = s.PadISO
	p.latchedOut = s.LatchedOut
	p.latchedOE = s.LatchedOE
	p.latchedPullUp = s.LatchedPullUp
	p.pullUpMask = s.PullUpMask
	p.pwmPins = s.PwmPins
	p.ExtLevel = s.ExtLevel
	p.ExtValid = s.ExtValid
	p.Analog = s.Analog
	p.AnalogValid = s.AnalogValid
	// changeListeners and OnChange are not serialized (host-side).
}
