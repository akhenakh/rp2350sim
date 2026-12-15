package sim

import (
	"errors"
	"fmt"
	"net"
	"os"
	"sync"

	"github.com/akhenakh/rp2350sim/internal/gdb"
	"github.com/akhenakh/rp2350sim/internal/m33"
	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

// GDBDefaultAddr is the address used by the toolbar button and --gdb.
const GDBDefaultAddr = "127.0.0.1:3333"

// gdbState owns one machine's RSP listener. It lives here so a Machine can be
// used by the UI and the CLI MCP server at the same time without a package
// global.
type gdbState struct {
	mu   sync.Mutex
	srv  *gdb.Server
	addr string
}

// StartGDB starts the RSP listener and returns the bound address. It is safe to
// call more than once; an existing listener keeps its address.
func (e *Machine) StartGDB(addr string) (string, error) {
	e.gdb.mu.Lock()
	defer e.gdb.mu.Unlock()
	if e.gdb.srv != nil {
		return e.gdb.addr, nil
	}
	if addr == "" {
		addr = GDBDefaultAddr
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return "", err
	}
	srv := gdb.NewServer(&gdbTarget{m: e}, func(string, ...any) {})
	e.gdb.srv = srv
	e.gdb.addr = ln.Addr().String()
	go func() {
		if err := srv.Serve(ln); err != nil {
			fmt.Fprintln(os.Stderr, "gdb server:", err)
		}
	}()
	return e.gdb.addr, nil
}

// StopGDB closes the RSP listener.
func (e *Machine) StopGDB() {
	e.gdb.mu.Lock()
	defer e.gdb.mu.Unlock()
	if e.gdb.srv == nil {
		return
	}
	_ = e.gdb.srv.Close()
	e.gdb.srv = nil
	e.gdb.addr = ""
}

// GDBRunning reports whether the RSP listener is active.
func (e *Machine) GDBRunning() bool {
	e.gdb.mu.Lock()
	defer e.gdb.mu.Unlock()
	return e.gdb.srv != nil
}

// GDBListenAddr returns the bound RSP address, or "".
func (e *Machine) GDBListenAddr() string {
	e.gdb.mu.Lock()
	defer e.gdb.mu.Unlock()
	return e.gdb.addr
}

// gdbTarget adapts a Machine to the RSP server. Every method takes the machine
// mutex, which is also held while the host steps a chunk.
type gdbTarget struct {
	m *Machine
}

func (t *gdbTarget) cpu(core int) (*m33.CPU, error) {
	if t.m.chip == nil {
		return nil, errors.New("no machine")
	}
	switch core {
	case 0:
		return t.m.chip.CPU0, nil
	case 1:
		return t.m.chip.CPU1, nil
	}
	return nil, errors.New("22")
}

func (t *gdbTarget) ReadMemory(addr uint32, size int) ([]byte, error) {
	t.m.mu.Lock()
	defer t.m.mu.Unlock()
	if t.m.chip == nil {
		return nil, errors.New("no machine")
	}
	if size <= 0 {
		return []byte{}, nil
	}
	if data, ok := t.m.chip.PeekBytes(addr, size); ok {
		return data, nil
	}
	if !mmioAddr(addr) || !mmioAddr(addr+uint32(size)-1) {
		return nil, errors.New("unmapped address")
	}
	data := make([]byte, size)
	for i := range data {
		data[i] = t.m.chip.Read8(addr + uint32(i))
	}
	return data, nil
}

func mmioAddr(addr uint32) bool {
	return (addr >= rp2350.PeriphBase && addr < 0x60000000) ||
		(addr >= rp2350.SIOBase && addr < rp2350.SIOBase+0x1000) ||
		(addr >= 0xE0000000 && addr < 0xE0100000)
}

func (t *gdbTarget) WriteMemory(addr uint32, data []byte) error {
	t.m.mu.Lock()
	defer t.m.mu.Unlock()
	if t.m.chip == nil {
		return errors.New("no machine")
	}
	for i, b := range data {
		a := addr + uint32(i)
		if a >= rp2350.FlashBase && a < rp2350.FlashBase+t.m.chip.FlashSize() {
			t.m.chip.PokeFlash(a, b)
			continue
		}
		t.m.chip.Write8(a, b)
	}
	return nil
}

func (t *gdbTarget) ReadRegisters(core int) ([]uint32, error) {
	t.m.mu.Lock()
	defer t.m.mu.Unlock()
	cpu, err := t.cpu(core)
	if err != nil {
		return nil, err
	}
	regs := make([]uint32, gdb.RegisterCount)
	for i := range 13 {
		regs[i] = cpu.R[i]
	}
	regs[13] = cpu.R[13]
	regs[14] = cpu.R[14]
	regs[15] = cpu.R[15]
	regs[16] = cpu.APSR | 1<<24 | cpu.IPSR&0x1FF
	return regs, nil
}

func (t *gdbTarget) WriteRegister(core int, reg int, value uint32) error {
	t.m.mu.Lock()
	defer t.m.mu.Unlock()
	cpu, err := t.cpu(core)
	if err != nil {
		return err
	}
	switch {
	case reg >= 0 && reg <= 12:
		cpu.R[reg] = value
	case reg == 13:
		cpu.R[13] = value
		if cpu.IPSR == 0 && cpu.CONTROL&2 != 0 {
			cpu.PSP = value
		} else {
			cpu.MSP = value
		}
	case reg == 14:
		cpu.R[14] = value
	case reg == 15:
		cpu.R[15] = value &^ 1
	case reg == 16:
		cpu.APSR = value & 0xF8000000
	default:
		return errors.New("22")
	}
	return nil
}

func (t *gdbTarget) NumCores() int { return 2 }

func (t *gdbTarget) Stopped() (core int, pc uint32, reason string, addr uint32, ok bool) {
	t.m.mu.Lock()
	defer t.m.mu.Unlock()
	if t.m.chip == nil || t.m.chip.Debug == nil || !t.m.chip.Debug.Stopped {
		return 0, 0, "", 0, false
	}
	d := t.m.chip.Debug
	return d.StopCore, d.StopPC, d.StopReason, d.StopAddr, true
}

func (t *gdbTarget) Continue() {
	t.m.mu.Lock()
	defer t.m.mu.Unlock()
	if t.m.chip != nil && t.m.chip.Debug != nil {
		t.m.chip.Debug.Resume()
	}
	t.m.running = true
}

func (t *gdbTarget) Step(core int) error {
	t.m.mu.Lock()
	defer t.m.mu.Unlock()
	if t.m.chip == nil || t.m.chip.Debug == nil {
		return errors.New("no debugger")
	}
	t.m.chip.StepDebug(core)
	t.m.running = false
	return nil
}

func (t *gdbTarget) Halt(core int) error {
	t.m.mu.Lock()
	defer t.m.mu.Unlock()
	cpu, err := t.cpu(core)
	if err != nil {
		return err
	}
	if t.m.chip.Debug == nil {
		t.m.chip.Debug = rp2350.NewDebugger()
	}
	t.m.chip.Debug.Pause(core, cpu.R[15], t.m.chip.Cycles)
	t.m.chip.Debug.StopReason = "interrupt"
	t.m.running = false
	return nil
}

func (t *gdbTarget) AddBreakpoint(addr uint32) error {
	t.m.mu.Lock()
	defer t.m.mu.Unlock()
	if err := t.m.ensureDebuggerLocked(); err != nil {
		return err
	}
	t.m.chip.Debug.AddBreakpoint(addr)
	return nil
}

// ensureDebuggerLocked arms the machine for debugger control. It creates the
// canonical Emu debugger when none exists so a live reload, which attaches
// e.debugger to every fresh chip, keeps breakpoints and watches. Callers hold
// e.mu.
func (e *Machine) ensureDebuggerLocked() error {
	if e.chip == nil {
		return errors.New("no machine")
	}
	if e.chip.Debug == nil {
		if e.debugger == nil {
			e.debugger = rp2350.NewDebugger()
		}
		e.chip.Debug = e.debugger
	}
	return nil
}

func (t *gdbTarget) RemoveBreakpoint(addr uint32) error {
	t.m.mu.Lock()
	defer t.m.mu.Unlock()
	if t.m.chip != nil && t.m.chip.Debug != nil {
		t.m.chip.Debug.RemoveBreakpoint(addr)
	}
	return nil
}

func (t *gdbTarget) AddWatchpoint(addr uint32, size int) error {
	t.m.mu.Lock()
	defer t.m.mu.Unlock()
	if t.m.chip != nil && t.m.chip.Debug != nil {
		t.m.chip.Debug.AddWriteWatch(addr, size)
	}
	return nil
}

func (t *gdbTarget) RemoveWatchpoint(addr uint32) error {
	t.m.mu.Lock()
	defer t.m.mu.Unlock()
	if t.m.chip != nil && t.m.chip.Debug != nil {
		t.m.chip.Debug.RemoveWatch(addr)
	}
	return nil
}

func (t *gdbTarget) Reset() error {
	t.m.mu.Lock()
	defer t.m.mu.Unlock()
	t.m.rebootLocked()
	t.m.running = false
	if t.m.chip != nil && t.m.chip.Debug != nil {
		t.m.chip.Debug.Pause(0, t.m.chip.CPU0.R[15], t.m.chip.Cycles)
		t.m.chip.Debug.StopReason = "reset"
	}
	return nil
}
