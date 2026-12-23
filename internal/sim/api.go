package sim

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/akhenakh/rp2350sim/internal/coverage"
	"github.com/akhenakh/rp2350sim/internal/m33"
	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

// Board returns the selected board definition (nil before selection).
func (e *Machine) Board() *BoardDef {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.board
}

// FirmwarePath returns the loaded firmware path.
func (e *Machine) FirmwarePath() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.fwPath
}

// FlashPath returns the raw flash backing path.
func (e *Machine) FlashPath() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.flashPath
}

// ErrText returns the last load/run error shown in the UI.
func (e *Machine) ErrText() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.errText
}

// HangText returns the current hang explanation, or "".
func (e *Machine) HangText() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.hangText
}

// Unhandled reports unmapped peripheral accesses collected by the chip.
func (e *Machine) Unhandled() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.chip == nil {
		return ""
	}
	return e.chip.DescribeUnhandled()
}

// USBInfo reports the USB host enumeration and MSC/network class probes.
func (e *Machine) USBInfo() rp2350.USBInfo {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.chip == nil {
		return rp2350.USBInfo{}
	}
	return e.chip.USBInfo()
}

// PowerInfo reports the chip's low-power mode and wake deadlines.
func (e *Machine) PowerInfo() rp2350.PowerInfo {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.chip == nil {
		return rp2350.PowerInfo{Mode: "active"}
	}
	return e.chip.PowerState()
}

// BootType reports the current boot type (0 normal, 4 flash update, ...).
func (e *Machine) BootType() uint8 {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.chip == nil {
		return 0
	}
	return e.chip.BootType()
}

// BootTBYBPending reports whether the current boot is an unbought TBYB image.
func (e *Machine) BootTBYBPending() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.chip != nil && e.chip.BootTBYBPending()
}

// LoadFlashImage installs a raw flash image without booting it. It is used by
// the MCP board tooling before a firmware image is loaded.
func (e *Machine) LoadFlashImage(data []byte) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.chip != nil {
		e.chip.LoadFlashImage(data)
	}
}

// SendUART delivers host bytes to a hardware UART.
func (e *Machine) SendUART(bus int, data []byte) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.chip == nil {
		return
	}
	e.chip.SendUART(bus, data)
}

// WriteMemory stores bytes through the live bus (MMIO side effects apply).
func (e *Machine) WriteMemory(addr uint32, data []byte) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.chip == nil {
		return fmt.Errorf("no machine")
	}
	for i, b := range data {
		e.chip.Write8(addr+uint32(i), b)
	}
	return nil
}

// SetProfileConfig starts a profile with the given sampling period.
func (e *Machine) SetProfileConfig(sampleCycles uint64, withCoverage bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.profWanted = true
	e.profileCache = nil
	e.profileCacheAt = 0
	e.profileCacheEnd = false
	if e.chip == nil {
		return
	}
	e.chip.StartProfile(rp2350.ProfileConfig{SampleCycles: sampleCycles, Coverage: withCoverage})
}

// ExportProfile writes the current report as LCOV and/or JSON.
func (e *Machine) ExportProfile(lcovPath, jsonPath string) error {
	rep := e.ProfileReport()
	if rep == nil {
		return fmt.Errorf("no profile data")
	}
	if lcovPath != "" {
		f, err := os.Create(lcovPath)
		if err != nil {
			return err
		}
		if err := coverage.WriteLCOV(f, rep); err != nil {
			_ = f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
	}
	if jsonPath != "" {
		data, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(jsonPath, append(data, '\n'), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// ClearProfile discards the collected profile.
func (e *Machine) ClearProfile() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.profWanted = false
	e.profileCache = nil
	e.profileCacheAt = 0
	e.profileCacheEnd = false
	if e.chip != nil {
		e.chip.StopProfile()
	}
}

// ClearConsole drops the assembled console buffer and resets the UI's delta
// cursor.
func (e *Machine) ClearConsole() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.resetConsoleLocked()
}

// ConsolePos returns the total number of console bytes ever appended. It is
// the absolute cursor used with ConsoleSince.
func (e *Machine) ConsolePos() int64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.consolePos
}

// ConsoleSince returns the console bytes appended after the absolute position
// pos and the current position. A position older than the retained buffer is
// clamped to the oldest byte still held.
func (e *Machine) ConsoleSince(pos int64) (string, int64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	start := e.consolePos - int64(len(e.console))
	if pos < start {
		pos = start
	}
	if pos < 0 {
		pos = 0
	}
	if pos > e.consolePos {
		// A cursor past the end (cleared or reloaded console) returns the
		// whole retained buffer instead of slicing out of range.
		pos = start
	}
	return string(e.console[int(pos-start):]), e.consolePos
}

// PendingEncoderSteps reports the quadrature phases still queued for an
// encoder, so a client can wait for the whole detent instead of comparing the
// modulo-4 phase (a multiple of 4 leaves it unchanged).
func (e *Machine) PendingEncoderSteps(id string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.encQueue[id]
}

// QuickRunning reports whether a one-shot tap/swipe from the LCD chips is
// still playing on the automation clock.
func (e *Machine) QuickRunning() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.quick != nil
}

// RunState reports the execution state without building a full Snapshot.
func (e *Machine) RunState() (cycles uint64, running, halted, stopped bool, hang string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.chip == nil {
		return 0, false, false, false, ""
	}
	stopped = e.chip.Debug != nil && e.chip.Debug.Stopped
	running = e.running && e.runnableLocked() && e.chip.Hang == nil && !stopped
	return e.chip.Cycles, running, e.chip.Halted, stopped, e.hangText
}

// PinVoltage returns the analog voltage the ADC/scope sees on one GPIO.
func (e *Machine) PinVoltage(pin int) float32 {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.chip == nil || pin < 0 || pin >= e.chip.GPIOs() {
		return 0
	}
	return e.chip.Pins.Voltage(pin)
}

// ClearI2CEvents drops the I2C tap ring.
func (e *Machine) ClearI2CEvents() {
	e.mu.Lock()
	e.i2cEvents = e.i2cEvents[:0]
	e.mu.Unlock()
}

// ClearSPIEvents drops the SPI tap ring.
func (e *Machine) ClearSPIEvents() {
	e.mu.Lock()
	e.spiEvents = e.spiEvents[:0]
	e.mu.Unlock()
}

// ClearUSBEvents drops the USB transfer ring.
func (e *Machine) ClearUSBEvents() {
	e.mu.Lock()
	e.usbEvents = e.usbEvents[:0]
	e.mu.Unlock()
}

// Resolve turns an ELF symbol or hex address into an address.
func (e *Machine) Resolve(spec string) (uint32, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.resolveLocked(spec)
}

// DeviceLogs returns the timed-device transaction log.
func (e *Machine) DeviceLogs() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.deviceLog...)
}

// TrapHit returns the first sentinel reached on the current timeline.
func (e *Machine) TrapHit() (rp2350.TrapHit, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.chip == nil {
		return rp2350.TrapHit{}, false
	}
	return e.chip.TrapHit()
}

// FaultState is the MCP/UI view of one configured fault trigger.
type FaultState struct {
	Core   int    `json:"core"`
	PC     uint32 `json:"pc"`
	Kind   string `json:"kind"`
	Nth    uint64 `json:"nth"`
	Seen   uint64 `json:"seen"`
	Fired  bool   `json:"fired"`
	Reg    *int   `json:"reg,omitempty"`
	Bit    *int   `json:"bit,omitempty"`
	When   string `json:"when,omitempty"`
	Skew   int32  `json:"skew,omitempty"`
	Window uint32 `json:"window,omitempty"`
}

// FaultStates returns every configured fault trigger and its occurrence state.
func (e *Machine) FaultStates() []FaultState {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.chip == nil {
		return nil
	}
	var out []FaultState
	for core := range 2 {
		cpu := e.chip.CPU0
		if core == 1 {
			cpu = e.chip.CPU1
		}
		if cpu == nil {
			continue
		}
		for _, st := range cpu.Faults().Status() {
			fs := FaultState{
				Core: core, PC: st.PC, Kind: st.Kind.String(),
				Nth: st.Nth, Seen: st.Seen, Fired: st.Fired,
			}
			if st.Kind.IsRegister() {
				reg := int(st.Reg)
				fs.Reg = &reg
				fs.When = st.When.String()
			}
			if st.Kind == m33.FaultRegBitFlip || st.Kind == m33.FaultOpcodeBitFlip {
				bit := int(st.Bit)
				fs.Bit = &bit
			}
			if st.Skew != 0 {
				fs.Skew = st.Skew
			}
			if st.Window > 1 {
				fs.Window = st.Window
			}
			out = append(out, fs)
		}
	}
	return out
}
