package rp2350

import (
	"encoding/gob"
	"fmt"
	"maps"
	"os"

	"github.com/akhenakh/rp2350sim/internal/m33"
)

// snapshotVersion is stored in the file so a binary refuses a layout it does
// not understand instead of silently decoding partial state.
const snapshotVersion = 7

// ChipSnapshot is a serializable snapshot of the machine state.
type ChipSnapshot struct {
	Version uint32

	Cycles        uint64
	Flash         []byte
	SRAM          []byte
	PSRAM         []byte
	PsramSize     uint32
	PsramLatency  uint32
	PsramWritable bool
	PsramCS       int
	XipLatency    uint32
	XIP           XIPState
	CPU0          m33.CPUState
	CPU1          m33.CPUState
	NVIC0         NVICState
	NVIC1         NVICState
	Pins          PinStateSnapshot
	GPIOIntr      [6]uint32
	RegBlocks     map[uint32][]uint32

	LastMicros    uint64
	NextMicros    uint64
	BootselHeld   bool
	BootselAtBoot bool
	Dormant       bool
	DormantSource string
	RoscStable    bool
	RoscEnabled   bool
	XoscStable    bool
	PstateSleep   bool
	PstateWakeAt  uint64
	PartOffset    uint32
	PartSize      uint32
	PreferredPart int
	Unhandled     map[uint32]uint32
	PackageSel    uint32
	FlashWrites   uint64
	Boots         uint64
	ResetReason   string
	BootType      uint8
	BootTBYB      bool
	BootEntry     uint32
	BootSP        uint32
	Booted        bool
	IRQCount      uint64

	PendingReset       bool
	PendingResetAt     uint64
	PendingResetReason string
	RebootParams       [2]uint32
	PendingBootType    uint8
	PendingReboot      [2]uint32

	// Trace is the ITM/DWT register state (core-local arrays).
	Trace TraceState
	// PSM and boot-RAM state outside the register files.
	PSMForced        bool
	BootRAMUnclaimed uint8
	BootRAMWriteOnce [2]uint32

	DMA      DMAState
	Timers   [2]TimerState
	UART     [2]UARTState
	SPI      [2]SPIState
	I2C      [2]I2CState
	ADC      ADCState
	PWM      PWMState
	PIO      [3]PIOState
	USB      USBState
	HSTX     HSTXState
	OTP      OTPState
	SIO      SIOState
	TRNG     TRNGState
	SHA      SHAState
	Watchdog WatchdogState
	POWMAN   POWMANState
	QMI      QMIState
}

// TraceState is the per-core ITM and DWT register state.
type TraceState struct {
	ItmTER  [2]uint32
	ItmTPR  [2]uint32
	ItmTCR  [2]uint32
	DwtCTRL [2]uint32
	Demcr   [2]uint32

	DwtCYCBase [2]uint64
	DwtCYCVal  [2]uint32
	DwtCYCRun  [2]bool
}

// PinStateSnapshot serializes PinState.
type PinStateSnapshot struct {
	Out           uint64
	OE            uint64
	Func          [48]uint8
	PullUp        [48]bool
	PullDown      [48]bool
	ExtPullUp     uint64
	PadIE         uint64
	PadOD         uint64
	PadISO        uint64
	LatchedOut    uint64
	LatchedOE     uint64
	LatchedPullUp uint64
	PullUpMask    uint64
	PwmPins       uint64
	PioPinsMask   [3]uint64
	ExtLevel      uint64
	ExtValid      uint64
	Analog        [48]float32
	AnalogValid   [48]bool
}

// Snapshot captures the current machine state.
func (c *Chip) Snapshot() ChipSnapshot {
	s := ChipSnapshot{
		Version:       snapshotVersion,
		Cycles:        c.Cycles,
		Flash:         append([]byte(nil), c.Flash...),
		SRAM:          append([]byte(nil), c.SRAM...),
		PSRAM:         append([]byte(nil), c.PSRAM...),
		PsramSize:     c.psramSize,
		PsramLatency:  c.psramLatency,
		PsramWritable: c.psramWritable,
		PsramCS:       c.psramCS,
		XipLatency:    c.xipLatency,
		XIP:           c.xip.snapshot(),
		CPU0:          c.CPU0.Snapshot(),
		CPU1:          c.CPU1.Snapshot(),
		NVIC0:         c.ppb[0].snapshot(),
		NVIC1:         c.ppb[1].snapshot(),
		Pins:          c.Pins.snapshot(),
		GPIOIntr:      c.io.intr,
		RegBlocks:     map[uint32][]uint32{},
		LastMicros:    c.lastMicros,
		NextMicros:    c.nextMicros,
		BootselHeld:   c.bootselHeld,
		BootselAtBoot: c.bootselAtBoot,
		Dormant:       c.Dormant,
		DormantSource: c.dormantSource,
		RoscStable:    c.roscStable,
		RoscEnabled:   c.roscEnabled,
		XoscStable:    c.xoscStable,
		PstateSleep:   c.pstateSleep,
		PstateWakeAt:  c.pstateWakeAt,
		PartOffset:    c.partOffset,
		PartSize:      c.partSize,
		PreferredPart: c.preferredPartition,
		Unhandled:     map[uint32]uint32{},
		PackageSel:    c.packageSel,
		FlashWrites:   c.flashWrites,
		Boots:         c.boots,
		ResetReason:   c.resetReason,
		BootType:      c.bootType,
		BootTBYB:      c.bootTBYB,
		BootEntry:     c.bootEntry,
		BootSP:        c.bootSP,
		Booted:        c.booted,
		IRQCount:      c.IRQCount,

		PendingReset:       c.pendingReset,
		PendingResetAt:     c.pendingResetAt,
		PendingResetReason: c.pendingResetReason,
		RebootParams:       c.rebootParams,
		PendingBootType:    c.pendingBootType,
		PendingReboot:      c.pendingRebootParams,

		Trace: TraceState{
			ItmTER:     c.itmTER,
			ItmTPR:     c.itmTPR,
			ItmTCR:     c.itmTCR,
			DwtCTRL:    c.dwtCTRL,
			Demcr:      c.demcr,
			DwtCYCBase: c.dwtCYCBase,
			DwtCYCVal:  c.dwtCYCVal,
			DwtCYCRun:  c.dwtCYCRun,
		},
		PSMForced:        c.psmForced,
		BootRAMUnclaimed: c.bootramUnclaimed,
		BootRAMWriteOnce: c.bootramWriteOnce,

		DMA:      c.dma.snapshot(),
		UART:     [2]UARTState{c.uart[0].snapshot(), c.uart[1].snapshot()},
		SPI:      [2]SPIState{c.spi[0].snapshot(), c.spi[1].snapshot()},
		I2C:      [2]I2CState{c.i2c[0].snapshot(), c.i2c[1].snapshot()},
		ADC:      c.adc.snapshot(),
		PWM:      c.pwm.snapshot(),
		USB:      c.usb.snapshot(),
		HSTX:     c.hstx.snapshot(),
		OTP:      c.otp.snapshot(),
		SIO:      c.sio.snapshot(),
		TRNG:     c.trng.snapshot(),
		SHA:      c.sha.snapshot(),
		Watchdog: c.wd.snapshot(),
		POWMAN:   c.powman.snapshot(),
		QMI:      c.qmi.snapshot(),
	}
	for i := range c.tmr {
		s.Timers[i] = c.tmr[i].snapshot()
	}
	for i := range c.pio {
		s.PIO[i] = c.pio[i].snapshot()
	}
	maps.Copy(s.Unhandled, c.Unhandled)
	for _, b := range c.regs {
		s.RegBlocks[b.base] = append([]uint32(nil), b.regs...)
	}
	return s
}

// Validate reports whether a snapshot matches this chip's fixed memory sizes
// and was written by a compatible layout.
func (c *Chip) Validate(s ChipSnapshot) error {
	if s.Version != snapshotVersion {
		return fmt.Errorf("snapshot version %d, want %d", s.Version, snapshotVersion)
	}
	if len(s.Flash) != len(c.Flash) {
		return fmt.Errorf("snapshot flash is %d bytes, machine has %d", len(s.Flash), len(c.Flash))
	}
	if len(s.SRAM) != len(c.SRAM) {
		return fmt.Errorf("snapshot SRAM is %d bytes, machine has %d", len(s.SRAM), len(c.SRAM))
	}
	if uint64(s.PsramSize) > uint64(len(s.PSRAM)) {
		return fmt.Errorf("snapshot PSRAM is %d bytes, configured size is %d", len(s.PSRAM), s.PsramSize)
	}
	if s.PsramSize > PSRAMMaxSize {
		return fmt.Errorf("snapshot PSRAM size %d exceeds %d", s.PsramSize, PSRAMMaxSize)
	}
	if s.PsramSize != 0 && s.PsramSize&(s.PsramSize-1) != 0 {
		return fmt.Errorf("snapshot PSRAM size %d is not a power of two", s.PsramSize)
	}
	return nil
}

// Restore applies a snapshot to the chip. Use LoadSnapshot (which validates
// the layout) unless the snapshot came from Snapshot on a compatible machine.
func (c *Chip) Restore(s ChipSnapshot) {
	c.Cycles = s.Cycles
	copy(c.Flash, s.Flash)
	copy(c.SRAM, s.SRAM)
	if len(c.PSRAM) != len(s.PSRAM) {
		if s.PSRAM == nil {
			c.PSRAM = nil
		} else {
			c.PSRAM = append([]byte(nil), s.PSRAM...)
		}
	} else {
		copy(c.PSRAM, s.PSRAM)
	}
	c.psramSize = s.PsramSize
	c.psramLatency = s.PsramLatency
	c.psramWritable = s.PsramWritable
	c.psramCS = s.PsramCS
	c.xipLatency = s.XipLatency
	if c.xip == nil {
		c.xip = newXIPCache()
	}
	c.xip.restore(s.XIP)
	c.applyXIPEnabled()
	c.CPU0.Restore(s.CPU0)
	c.CPU1.Restore(s.CPU1)
	c.ppb[0].restore(s.NVIC0)
	c.ppb[1].restore(s.NVIC1)
	c.NVIC = c.ppb[0]
	c.updateMPUActive()
	c.Pins.restore(s.Pins)
	c.io.intr = s.GPIOIntr
	c.lastMicros = s.LastMicros
	c.nextMicros = s.NextMicros
	c.bootselHeld = s.BootselHeld
	c.bootselAtBoot = s.BootselAtBoot
	c.Dormant = s.Dormant
	c.dormantSource = s.DormantSource
	c.roscStable = s.RoscStable
	c.roscEnabled = s.RoscEnabled
	c.xoscStable = s.XoscStable
	c.pstateSleep = s.PstateSleep
	c.pstateWakeAt = s.PstateWakeAt
	c.partOffset = s.PartOffset
	c.partSize = s.PartSize
	c.preferredPartition = s.PreferredPart
	c.Unhandled = map[uint32]uint32{}
	maps.Copy(c.Unhandled, s.Unhandled)
	c.packageSel = s.PackageSel
	c.flashWrites = s.FlashWrites
	c.boots = s.Boots
	c.resetReason = s.ResetReason
	c.bootType = s.BootType
	c.bootTBYB = s.BootTBYB
	c.bootEntry = s.BootEntry
	c.bootSP = s.BootSP
	c.booted = s.Booted
	c.IRQCount = s.IRQCount
	c.pendingReset = s.PendingReset
	c.pendingResetAt = s.PendingResetAt
	c.pendingResetReason = s.PendingResetReason
	c.rebootParams = s.RebootParams
	c.pendingBootType = s.PendingBootType
	c.pendingRebootParams = s.PendingReboot

	c.itmTER = s.Trace.ItmTER
	c.itmTPR = s.Trace.ItmTPR
	c.itmTCR = s.Trace.ItmTCR
	c.dwtCTRL = s.Trace.DwtCTRL
	c.demcr = s.Trace.Demcr
	c.dwtCYCBase = s.Trace.DwtCYCBase
	c.dwtCYCVal = s.Trace.DwtCYCVal
	c.dwtCYCRun = s.Trace.DwtCYCRun
	c.psmForced = s.PSMForced
	c.bootramUnclaimed = s.BootRAMUnclaimed
	c.bootramWriteOnce = s.BootRAMWriteOnce

	c.dma.restore(s.DMA)
	for i := range c.tmr {
		c.tmr[i].restore(s.Timers[i])
	}
	for i := range c.uart {
		c.uart[i].restore(s.UART[i])
	}
	for i := range c.spi {
		c.spi[i].restore(s.SPI[i])
	}
	for i := range c.i2c {
		c.i2c[i].restore(s.I2C[i])
	}
	c.adc.restore(s.ADC)
	c.pwm.restore(s.PWM)
	for i := range c.pio {
		c.pio[i].restore(s.PIO[i])
	}
	c.usb.restore(s.USB)
	c.hstx.restore(s.HSTX)
	c.otp.restore(s.OTP)
	c.sio.restore(s.SIO)
	c.trng.restore(s.TRNG)
	c.sha.restore(s.SHA)
	c.wd.restore(s.Watchdog)
	c.powman.restore(s.POWMAN)
	c.qmi.restore(s.QMI)

	for _, b := range c.regs {
		if regs, ok := s.RegBlocks[b.base]; ok {
			copy(b.regs, regs)
		}
	}
	for _, p := range c.pio {
		if p != nil {
			p.gpioBaseVal = int(p.block.regs[0x168/4] & 0x10)
		}
	}
	c.io.restore(c)
	c.partTable = ParsePartitionTable(c.Flash)
	c.memGen++
	if c.memGen == 0 {
		c.memGen = 1
	}
	c.CPU0.InvalidatePredecodeAll(c.memGen)
	c.CPU1.InvalidatePredecodeAll(c.memGen)
	// reset code-page bitmaps and host-side caches
	clear(c.psramCodePages[:])
	c.psramCodeAny = false
	clear(c.sramCodePages[:])
	c.sramCodeAny = false
	c.pioInputValid = false
	c.clearRawLog()
	c.fused = nil
	c.fusedMatchCache = nil
	c.pollValid = false
	c.pollProbeNext = 0
	c.cfgGen++
	c.lastPage = 0
	c.lastBlock = nil
	c.aliasOK, c.aliasMissOK = false, false
	c.core = 0
	c.writeCore = -1
	c.inCPU = false
	c.remoteBus = 0
	c.inMPUFault = false
	c.pendingMPU = false
	c.execPC = 0
	c.usbPoll = 0
	c.pioLogN = 0
	c.hang = [2]hangTrack{}
	c.Hang = nil
	c.Paused = false
	c.trapHit = nil
	c.Halted = c.CPU0.Halted || c.CPU1.Halted
	// The host-side samplers and one-shot deadlines belong to the old
	// timeline: restart their grids at the restored cycle and disarm
	// deadlines so they do not fire for time that has been rewound.
	c.cancelDeadlines()
	c.rewindPeriodicHooks()
}

// SaveSnapshot writes a snapshot to a file.
func (c *Chip) SaveSnapshot(path string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	enc := gob.NewEncoder(f)
	return enc.Encode(c.Snapshot())
}

// LoadSnapshot reads a snapshot from a file and applies it.
func (c *Chip) LoadSnapshot(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	var s ChipSnapshot
	dec := gob.NewDecoder(f)
	if err := dec.Decode(&s); err != nil {
		return err
	}
	if err := c.Validate(s); err != nil {
		return fmt.Errorf("%s: %w", path, err)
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
		PioPinsMask:   p.pioPinsMask,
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
	p.pioPinsMask = s.PioPinsMask
	p.sioPinsMask = 0
	for pin := range p.Func {
		if p.Func[pin] == sioFuncSel {
			p.sioPinsMask |= uint64(1) << uint(pin)
		}
	}
	p.ExtLevel = s.ExtLevel
	p.ExtValid = s.ExtValid
	p.Analog = s.Analog
	p.AnalogValid = s.AnalogValid
	p.pinsGen++
	// changeListeners and OnChange are not serialized (host-side).
}
