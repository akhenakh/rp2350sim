package rp2350

import (
	"encoding/binary"
	"math/bits"
)

// PSRAM on the RP2350 QMI interface.
//
// Chip select 0 (window 0, 0x10000000) carries the boot flash (up to 16 MiB).
// Chip select 1 (window 1, 0x11000000) is either an optional PSRAM device with
// the same 16 MiB span or the upper 16 MiB of a 32 MiB flash part; the
// uncached windows mirror it like they mirror flash. PSRAM data is readable at
// reset but writable only after XIP_CTRL.WRITABLE_M1 is set, which is what the
// Pico SDK's hardware_psram does.
//
// The QMI register block is modelled enough for the SDK: direct mode accepts
// command bytes without stalling and answers the 0x9F JEDEC ID read with an
// APS6404-compatible 8 MiB response, while the M0/M1 window registers are
// plain storage.

const (
	// PSRAMBase is QMI window 1, immediately after the 16 MiB flash window.
	PSRAMBase        = 0x11000000
	PSRAMWindowSize  = 0x01000000
	PSRAMMaxSize     = 16 * 1024 * 1024
	PSRAMNoCacheBase = 0x15000000
	PSRAMMaintBase   = 0x19000000
	PSRAMNoXlateBase = 0x1d000000

	qmiBase           = 0x400d0000
	xipBase           = 0x400c8000
	xipCtrlWritableM1 = 1 << 11

	// PSRAM ID bytes expected by hardware_psram's detect path. The SDK reads
	// eight bytes and uses rxbuffer[5] (KGD) and [6] (EID); EID 0x26 maps to
	// 8 MiB for an APS6404.
	psramIDKGD = 0x5d
	psramIDEID = 0x26

	bootramFlashDevinfo = 0xc00
	bootromDevinfoPtr   = 0x7700
)

// flashJEDEC returns the JEDEC ID for a Winbond-compatible flash of size bytes.
// The capacity byte is log2(size) for the standard 25-series encoding.
func flashJEDEC(size uint32) []byte {
	if size == 0 {
		size = FlashSize
	}
	return []byte{0xEF, 0x40, byte(bits.Len32(size - 1))}
}

// qmiBlock holds the QMI direct-mode state in addition to the register file.
type qmiBlock struct {
	block   *regBlock
	enabled bool
	idMode  bool
	idIndex int
	// csBits is the manual ASSERT_CS0N/ASSERT_CS1N state from the last
	// DIRECT_CSR write. A change ends the current command.
	csBits uint32
	rx     []byte
}

func newQMI() *qmiBlock {
	q := &qmiBlock{block: newRegBlock(qmiBase, 0x1000)}
	q.resetRegisters()

	q.block.readFn = func(c *Chip, off uint32) (uint32, bool) {
		switch off {
		case 0x00: // DIRECT_CSR: never busy, TXEMPTY tracks the write FIFO.
			v := q.block.regs[0]
			v &^= 1 << 1 // BUSY
			v |= 1 << 11 // TXEMPTY: transfers complete instantly
			if len(q.rx) == 0 {
				v |= 1 << 16 // RXEMPTY
			}
			return v, true
		case 0x08: // DIRECT_RX
			if len(q.rx) == 0 {
				return 0, true
			}
			b := q.rx[0]
			q.rx = q.rx[1:]
			return uint32(b), true
		}
		return 0, false
	}
	q.block.writeFn = func(c *Chip, off, v uint32) {
		// ATRANS0..7: a translation change moves window contents under the
		// instruction predecode cache, which is virtual-address keyed.
		if off >= 0x34 && off <= 0x50 {
			c.invalidateCodeAll()
		}
		switch off {
		case 0x00:
			en := v&1 != 0
			cs := v & (1<<2 | 1<<3)
			switch {
			case en && !q.enabled:
				q.rx = q.rx[:0]
				q.idMode = false
				q.idIndex = 0
				q.csBits = cs
			case !en:
				q.idMode = false
				q.idIndex = 0
				q.csBits = 0
			case cs != q.csBits:
				// A CS transition is a transfer boundary. The next command
				// byte starts a fresh direct-mode sequence.
				q.idMode = false
				q.idIndex = 0
				q.csBits = cs
			}
			q.enabled = en
		case 0x04:
			if !q.enabled {
				return
			}
			// 0x9F is the JEDEC ID read. The firmware clocks seven more
			// bytes; positions 5 and 6 are KGD and EID.
			if !q.idMode && byte(v) == 0x9f {
				q.idMode = true
				q.idIndex = 0
			}
			if q.idMode {
				resp := byte(0)
				csr := q.block.regs[0]
				cs1 := csr&(1<<3|1<<7) != 0 // ASSERT_CS1N or AUTO_CS1N
				cs0 := csr&(1<<2|1<<6) != 0 // ASSERT_CS0N or AUTO_CS0N
				switch {
				case cs1 && c.cs1IsFlash():
					id := flashJEDEC(c.flashCS1Size())
					if q.idIndex < len(id) {
						resp = id[q.idIndex]
					}
				case cs1:
					switch q.idIndex {
					case 5:
						resp = psramIDKGD
					case 6:
						resp = psramIDEID
					}
				case cs0:
					// Direct mode also probes the boot flash. Return the
					// on-board flash JEDEC ID rather than the PSRAM one.
					id := flashJEDEC(c.flashCS0Size())
					if q.idIndex < len(id) {
						resp = id[q.idIndex]
					}
				}
				q.rx = append(q.rx, resp)
				q.idIndex++
				if q.idIndex >= 8 {
					// The JEDEC ID is eight bytes; end the sequence even when
					// the transfer uses AUTO_CS and has no explicit deassert.
					q.idMode = false
				}
			}
		}
	}
	q.block.resetFn = func(c *Chip) { q.reset() }
	return q
}

func (q *qmiBlock) resetRegisters() {
	q.block.regs[0] = 0x01800000      // DIRECT_CSR reset
	q.block.regs[0x0c/4] = 0x40000004 // M0_TIMING reset
	q.block.regs[0x10/4] = 0x00001000 // M0_RFMT reset
	q.block.regs[0x14/4] = 0x0000a003 // M0_RCMD reset
	q.block.regs[0x18/4] = 0x00001000 // M0_WFMT reset
	q.block.regs[0x1c/4] = 0x0000a002 // M0_WCMD reset
	q.block.regs[0x20/4] = 0x40000004 // M1_TIMING reset
	q.block.regs[0x24/4] = 0x00001000 // M1_RFMT reset
	q.block.regs[0x28/4] = 0x0000a003 // M1_RCMD reset
	q.block.regs[0x2c/4] = 0x00001000 // M1_WFMT reset
	q.block.regs[0x30/4] = 0x0000a002 // M1_WCMD reset
	for i := range 8 {
		// Identity mapping: each pane covers 4 MiB starting at its own base.
		q.block.regs[(0x34+uint32(i)*4)/4] = 0x04000000 + uint32(i%4)*0x400
	}
}

func (q *qmiBlock) reset() {
	q.enabled = false
	q.idMode = false
	q.idIndex = 0
	q.csBits = 0
	q.rx = q.rx[:0]
	q.block.regs[0x04/4] = 0
	q.block.regs[0x08/4] = 0
	q.resetRegisters()
}

// XIP_CTRL register offsets (RP2350 datasheet, XIP_CTRL_*).
const (
	xipStatOff       = 0x08
	xipCtrHitOff     = 0x0c
	xipCtrAccOff     = 0x10
	xipStreamAddrOff = 0x14
	xipStreamCtrOff  = 0x18
	xipStreamFifoOff = 0x1c
)

// newXIPCtrl models the XIP cache control registers and the streaming FIFO
// used by DMA DREQ_XIP_STREAM (49). The stream is modelled lazily: a
// STREAM_CTR write arms a word count, and each STREAM_FIFO read returns the
// next word from STREAM_ADDR.
func newXIPCtrl(c *Chip) *regBlock {
	b := newRegBlock(xipBase, 0x1000)
	b.regs[0] = 0x83
	b.readFn = func(c *Chip, off uint32) (uint32, bool) {
		switch off {
		case xipStatOff:
			// The streaming FIFO is two entries deep. This model is never
			// full because a STREAM_FIFO read completes immediately.
			if c.xipStreamCtr == 0 {
				return 1 << 1, true // FIFO_EMPTY
			}
			return 0, true
		case xipCtrHitOff:
			if c.xip != nil {
				return c.xip.hits, true
			}
			return 0, true
		case xipCtrAccOff:
			if c.xip != nil {
				return c.xip.accs, true
			}
			return 0, true
		case xipStreamAddrOff:
			return c.xipStreamAddr, true
		case xipStreamCtrOff:
			return c.xipStreamCtr, true
		case xipStreamFifoOff:
			if c.xipStreamCtr == 0 {
				return 0, true
			}
			v := c.readStreamWord(c.xipStreamAddr)
			c.xipStreamAddr += 4
			c.xipStreamCtr--
			return v, true
		}
		return 0, false
	}
	b.writeFn = func(c *Chip, off, v uint32) {
		switch off {
		case 0:
			// POWER_DOWN forces both enable bits low (datasheet §4.4.5).
			if v&(1<<3) != 0 {
				v &^= 1 | 1<<1
			}
			b.regs[0] = v
			c.psramWritable = v&xipCtrlWritableM1 != 0
			c.setXIPEnabled(v&1 != 0)
		case xipCtrHitOff:
			b.regs[off/4] = 0
			if c.xip != nil {
				c.xip.hits = 0
			}
		case xipCtrAccOff:
			b.regs[off/4] = 0
			if c.xip != nil {
				c.xip.accs = 0
			}
		case xipStreamAddrOff:
			c.xipStreamAddr = v
		case xipStreamCtrOff:
			// A nonzero write starts a transfer of that many words; zero
			// stops it. STREAM_ADDR is written first by the driver.
			c.xipStreamCtr = v
		}
	}
	b.resetFn = func(c *Chip) {
		b.regs[0] = 0x83
		c.psramWritable = false
		c.xipStreamAddr = 0
		c.xipStreamCtr = 0
		if c.xip != nil {
			c.xip.hits = 0
			c.xip.accs = 0
		}
	}
	return b
}

// readStreamWord reads one STREAM_FIFO word straight from external memory.
// The streaming interface issues background QMI reads and never allocates XIP
// cache lines, so streaming a large block does not evict resident code. The
// transfer runs in flash idle cycles, so it is not charged as a CPU stall.
func (c *Chip) readStreamWord(addr uint32) uint32 {
	if off, ok := c.flashIndex(addr, 4); ok {
		return binary.LittleEndian.Uint32(c.Flash[off:])
	}
	if o, ok := c.flashAliasIndex(addr, 4); ok {
		return binary.LittleEndian.Uint32(c.Flash[o:])
	}
	if off, ok := c.psramOffset(addr); ok {
		if c.psramSize >= 4 && off <= c.psramSize-4 {
			return binary.LittleEndian.Uint32(c.PSRAM[off:])
		}
	}
	return 0
}

// ConfigurePSRAM attaches a PSRAM device on QMI chip select 1. sizeBytes must
// be a power of two up to 16 MiB; 0 detaches it. latencyCycles is the extra
// virtual time charged for each PSRAM access, modelling the external QSPI
// part being slower than on-chip SRAM.
func (c *Chip) ConfigurePSRAM(sizeBytes, latencyCycles uint32, csPin int) {
	if c.cs1IsFlash() || sizeBytes > PSRAMMaxSize || sizeBytes&(sizeBytes-1) != 0 {
		sizeBytes = 0
		latencyCycles = 0
		csPin = 0
	}
	c.invalidateCodeAll()
	c.psramSize = sizeBytes
	c.psramLatency = latencyCycles
	c.psramCS = csPin
	if sizeBytes == 0 {
		c.PSRAM = nil
	} else {
		c.PSRAM = make([]byte, sizeBytes)
	}
	c.syncPSRAMDevinfo()
}

// PSRAMSize returns the configured PSRAM size in bytes, or 0.
func (c *Chip) PSRAMSize() uint32 { return c.psramSize }

// PSRAMLatency returns the per-access stall in virtual cycles.
func (c *Chip) PSRAMLatency() uint32 { return c.psramLatency }

// psramDevinfoSize converts a byte size to the FLASH_DEVINFO size code.
func psramDevinfoSize(size uint32) uint16 {
	if size == 0 {
		return 0
	}
	code := uint16(0)
	for s := uint32(8 * 1024); s < size; s <<= 1 {
		code++
	}
	return code + 1
}

// syncPSRAMDevinfo publishes the attached device to boot RAM, where the SDK's
// flash_devinfo accessors read it. The bootrom does this from OTP at reset on
// real hardware.
func (c *Chip) syncPSRAMDevinfo() {
	// CS0 is the boot flash (up to 16 MiB); CS1 is PSRAM when attached, or
	// the upper 16 MiB of a 32 MiB flash part.
	devinfo := psramDevinfoSize(c.flashCS0Size()) << 8
	if c.psramSize > 0 {
		cs := uint16(c.psramCS)
		if c.psramCS < 0 || c.psramCS > 63 {
			cs = 0
		}
		devinfo |= psramDevinfoSize(c.psramSize)<<12 | cs
	} else if c.cs1IsFlash() {
		// CS1_GPIO is 0 when flash occupies chip select 1; the emulator does
		// not model the QSPI chip-select pin.
		devinfo |= psramDevinfoSize(c.flashCS1Size()) << 12
	}
	c.writeMMIO16(bootramBase+bootramFlashDevinfo, devinfo)
}

// resetPSRAM restores the QMI/XIP reset state and republishes the devinfo.
func (c *Chip) resetPSRAM() {
	if c.xipCtrl != nil {
		c.xipCtrl.regs[0] = 0x83
	}
	c.xipStreamAddr = 0
	c.xipStreamCtr = 0
	c.psramWritable = false
	if c.qmi != nil {
		c.qmi.reset()
	}
	c.syncPSRAMDevinfo()
}

// xipMaintenance reports the cache maintenance window. Writes there are
// operations, not memory: the SDK cleans/invalidates the cache by writing to
// 0x18000000+offset, including a set/way sweep at 0x1bffc000.
func xipMaintenance(addr uint32) bool {
	return addr >= XIPMaintenanceBase && addr < XIPNoTranslateBase
}

// psramOffset maps the cached and uncached QMI window-1 views to a byte offset
// into the PSRAM array. The cached and uncached views are translated through
// ATRANS4..7; the untranslated view at PSRAMNoXlateBase addresses the device
// directly. The maintenance view at PSRAMMaintBase is deliberately absent: it
// carries cache operations, not data, so aliasing it would let a ranged
// maintenance sweep overwrite the PSRAM array.
func (c *Chip) psramOffset(addr uint32) (uint32, bool) {
	if c.cs1IsFlash() {
		return 0, false
	}
	switch {
	case addr >= PSRAMBase && addr < PSRAMBase+PSRAMWindowSize:
		return c.qmiTranslate(addr - PSRAMBase)
	case addr >= PSRAMNoCacheBase && addr < PSRAMNoCacheBase+PSRAMWindowSize:
		return c.qmiTranslate(addr - PSRAMNoCacheBase)
	case addr >= PSRAMNoXlateBase && addr < PSRAMNoXlateBase+PSRAMWindowSize:
		return addr - PSRAMNoXlateBase, true
	}
	return 0, false
}

// qmiTranslate applies the ATRANS4..7 pane translation to an offset within the
// 16 MiB QMI window 1. Window 1 is split into four 4 MiB panes, each with its
// own register: SIZE is the aperture size in 4 KiB pages and BASE the device
// page the pane starts at. An access past SIZE is a bus error, reported as not
// mapped so the caller takes its unhandled path. Translation wraps on the
// 16 MiB boundary.
func (c *Chip) qmiTranslate(win uint32) (uint32, bool) {
	if c.qmi == nil {
		return win, true
	}
	pane := win >> 22
	off := win & 0x003fffff
	reg := c.qmi.block.regs[(0x34+4*(4+pane))/4]
	if off >= (reg>>16)*4096 {
		return 0, false
	}
	return (((reg & 0xffff) << 12) + off) & 0x00ffffff, true
}

// psramAccess charges the external latency. The clock is the same virtual
// 150 MHz counter the peripherals use, so a slow PSRAM also pushes timers and
// DMA forward exactly as a real external memory stall would. The per-cycle
// engines (PWM, DMA, PIO, SHA, HSTX) advance with it; cycle-counted registers
// read Cycles directly and catch up on the next tickPeripherals.
func (c *Chip) psramAccess() {
	c.advanceEngines(uint64(c.psramLatency))
}

// markCodeFetch records that a PSRAM page was fetched as code. It is called
// from the CPU's predecode-miss hook, so the bitmap tracks exactly the pages
// whose cached instructions a store could invalidate.
func (c *Chip) markCodeFetch(pc uint32) {
	if pc >= SRAMBase && pc < SRAMBase+SRAMSize {
		page := (pc - SRAMBase) >> 12
		c.sramCodePages[page>>6] |= uint64(1) << (page & 63)
		c.sramCodeAny = true
		return
	}
	if c.psramSize == 0 || pc < PSRAMBase || pc >= PSRAMNoXlateBase+PSRAMWindowSize {
		return
	}
	off, ok := c.psramOffset(pc)
	if !ok || off >= c.psramSize {
		return
	}
	page := off >> 12
	c.psramCodePages[page>>6] |= uint64(1) << (page & 63)
	c.psramCodeAny = true
}

// psramCodeTouched reports whether [off, off+size) covers a PSRAM page that
// has been fetched as code since the last invalidation.
func (c *Chip) psramCodeTouched(off, size uint32) bool {
	if !c.psramCodeAny || c.psramSize == 0 || size == 0 {
		return false
	}
	first := off >> 12
	last := (off + size - 1) >> 12
	for page := first; page <= last; page++ {
		if c.psramCodePages[page>>6]&(uint64(1)<<(page&63)) != 0 {
			return true
		}
	}
	return false
}

// sramCodeTouched reports whether [off, off+size) covers an SRAM page that
// has been fetched as code since the last invalidation.
func (c *Chip) sramCodeTouched(off, size uint32) bool {
	if !c.sramCodeAny || size == 0 {
		return false
	}
	first := off >> 12
	last := (off + size - 1) >> 12
	for page := first; page <= last; page++ {
		if c.sramCodePages[page>>6]&(uint64(1)<<(page&63)) != 0 {
			return true
		}
	}
	return false
}

// advanceEngines moves the per-cycle engines forward by cycles. It exists for
// virtual-time charges outside Step, chiefly a PSRAM stall in the middle of an
// instruction; those engines would otherwise miss the elapsed cycles while
// timers advanced.
func (c *Chip) advanceEngines(cycles uint64) {
	if cycles == 0 {
		return
	}
	if c.busStall {
		// A DMA engine ticked below is itself reading external memory. The
		// outer loop already owns the clock and will keep advancing engines.
		c.Cycles += cycles
		return
	}
	c.busStall = true
	for range cycles {
		c.Cycles++
		if c.pwm != nil && c.pwm.busy() {
			c.pwm.tick()
		}
		if c.adc != nil && (c.adc.inProgress || c.adc.block.regs[0]&adcCSStartMany != 0) {
			c.adc.tick()
		}
		if c.dma != nil && c.dma.busy() {
			c.dma.tick()
		}
		if c.sha != nil {
			c.sha.tick(c)
		}
		if c.hstx != nil {
			c.hstx.tick()
		}
		pioInputs := c.pioInputLevels()
		for _, p := range c.pio {
			if p != nil {
				p.tickWithInputs(pioInputs)
			}
		}
		c.runDeadlines()
		if c.Cycles >= c.periodicNext {
			c.runPeriodicHooks()
		}
	}
	c.busStall = false
}
