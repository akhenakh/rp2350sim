package rp2350

import (
	"encoding/binary"
	"fmt"
	"log/slog"

	"github.com/akhenakh/rp2350sim/internal/m33"
)

// Synthetic RP2350 bootrom.
//
// The Pico SDK calls rom_func_lookup() during runtime_init (and uses more ROM
// services for flash and reboot). A real RP2350 answers those calls from a
// 32 KB mask ROM; firmware is entitled to treat the table as opaque and only
// reads the two well-known pointers at 0x14 and 0x18.
//
// The emulator builds that table and backs each entry with a Go function. A
// call lands on a synthetic address inside the ROM range; Chip.stepCore sees
// it before decoding and performs the call as a normal function return. This
// keeps the CPU core free of chip-specific knowledge and lets the stubs use
// the real bus and chip state.

const (
	bootromMagicOffset              = 0x10
	bootromFuncTablePtr             = 0x14 // 16-bit pointer to the (opaque) function table
	bootromLookupPtr                = 0x16 // 16-bit pointer to rom_table_lookup, Thumb bit set
	bootromSyntheticBase            = 0x7000
	bootromSyntheticStride          = 4
	bootromDataBase                 = 0x7800
	bootromFuncTableData            = 0x7c00
	bootromParkLoop                 = 0x7ff0     // b . ; core 1 returns here and parks
	bootromMagic                    = 0x0002754d // 'M', 'u', 0x02
	bootromVersion                  = 3
	sysInfoChipInfo                 = 0x0001
	sysInfoCritical                 = 0x0002
	sysInfoCPUInfo                  = 0x0004
	sysInfoFlashDevInfo             = 0x0008
	sysInfoBootRandom               = 0x0010
	sysInfoNonce                    = 0x0020
	sysInfoBootInfo                 = 0x0040
	bootromOK                       = 0
	bootromErrNotPermitted          = ^uint32(3)  // -4
	bootromErrInvalidArg            = ^uint32(4)  // -5
	bootromErrInsufficientResources = ^uint32(8)  // -9
	bootromErrInvalidAddr           = ^uint32(9)  // -10
	bootromErrBadAlignment          = ^uint32(10) // -11
	bootromErrInvalidState          = ^uint32(11) // -12
	bootromErrUnsupportedMod        = ^uint32(17) // -18
	bootromErrBufferTooSmall        = ^uint32(12) // -13
	bootromErrPrecondition          = ^uint32(13) // -14
	bootromErrNotFound              = ^uint32(16) // -17
	bootromRebootReason             = "bootrom reboot requested"
	rebootNoReturnOnSuccess         = 0x0100
)

// romStub is called with the CPU at the synthetic address. It reads arguments
// from R0-R3, writes its result to R0 and returns to LR.
type romStub func(c *Chip, cpu *m33.CPU)

type bootROM struct {
	chip    *Chip
	hooks   map[uint32]romStub
	funcs   map[uint32]uint32 // code -> synthetic address
	data    map[uint32]uint32 // code -> address of the value in ROM
	next    uint32
	strings []byte
}

// installBootROM fills c.ROM with the table the SDK expects and registers the
// stubs.
func installBootROM(c *Chip) *bootROM {
	b := &bootROM{
		chip:  c,
		hooks: map[uint32]romStub{},
		funcs: map[uint32]uint32{},
		data:  map[uint32]uint32{},
		next:  bootromSyntheticBase,
	}
	lookupAddr := b.addHook(b.lookup)

	write16 := func(off int, v uint16) { c.ROM[off] = byte(v); c.ROM[off+1] = byte(v >> 8) }
	write16(bootromFuncTablePtr, uint16(bootromFuncTableData))
	write16(bootromLookupPtr, uint16(lookupAddr|1))
	// A core 1 entry that returns lands in the bootrom launch routine's exit
	// path on hardware; park it instead of executing address zero.
	write16(bootromParkLoop, 0xE7FE)
	put32 := func(off int, v uint32) {
		c.ROM[off] = byte(v)
		c.ROM[off+1] = byte(v >> 8)
		c.ROM[off+2] = byte(v >> 16)
		c.ROM[off+3] = byte(v >> 24)
	}
	put32(bootromMagicOffset, bootromMagic|uint32(bootromVersion)<<24)
	// ROM_DATA_FLASH_DEVINFO16_PTR is a pointer literal to the boot RAM copy
	// of the flash/PSRAM device sizes. The SDK dereferences it during PSRAM
	// initialisation and flash programming.
	put32(bootromDevinfoPtr, bootramBase+bootramFlashDevinfo)
	// The SDK does not inspect the table contents, but keep a plausible
	// header so a firmware that dumps it sees something.
	for i := range 16 {
		put32(bootromFuncTableData+i*4, 0)
	}

	// Memory and maths helpers (RP2350 ROM service codes).
	b.addFunc("MC", b.stubMemcpy)
	b.addFunc("MS", b.stubMemset)
	b.addFunc("C4", b.stubMemcpy)
	b.addFunc("S4", b.stubMemset)
	b.addFunc("L3", b.stubCLZ)
	b.addFunc("P3", b.stubPopcount)
	b.addFunc("R3", b.stubReverse)
	b.addFunc("T3", b.stubCTZ)

	// Startup and system services.
	b.addFunc("SR", b.stubOK) // bootrom_state_reset
	b.addFunc("SS", b.stubOK) // set_bootrom_stack
	b.addFunc("GS", b.stubGetSysInfo)
	b.addFunc("RB", b.stubReboot)
	b.addFunc("UB", b.stubUSBBoot)

	// Flash and XIP services. The emulator maps flash directly, so these only
	// need to update the backing array.
	b.addFunc("RE", b.stubFlashErase)
	b.addFunc("RP", b.stubFlashProgram)
	b.addFunc("FC", b.stubOK)      // flush cache
	b.addFunc("CX", b.stubOK)      // enter command XIP
	b.addFunc("EX", b.stubOK)      // exit XIP
	b.addFunc("IF", b.stubOK)      // connect internal flash
	b.addFunc("FO", b.stubFlashOp) // flash op
	b.addFunc("FA", b.stubFlashRuntimeToStorageAddr)
	b.addFunc("RA", b.stubOK) // reset address translation
	b.addFunc("XM", b.stubOK) // select XIP read mode

	// Partition metadata and A/B selection come from real RP2350 picobin
	// PARTITION_TABLE blocks when present. Secure-boot verification and
	// chaining remain unsupported rather than returning garbage.
	b.addFunc("AB", b.stubPickABPartition)
	b.addFunc("CI", b.stubUnsupported)
	b.addFunc("EB", b.stubExplicitBuy)
	b.addFunc("GB", b.stubGetBPartition)
	b.addFunc("GP", b.stubPartitionTableInfo)
	b.addFunc("GU", b.stubUnsupported)
	b.addFunc("LP", b.stubLoadPartitionTable)
	b.addFunc("RC", b.stubUnsupported)
	b.addFunc("SC", b.stubUnsupported)
	b.addFunc("SP", b.stubUnsupported)
	b.addFunc("VB", b.stubUnsupported)

	// OTP access: reads and writes rows through the fuse model.
	b.addFunc("OA", b.stubOTPAccess)

	// Data services.
	b.addData("CR", b.addString("rp2350sim synthetic bootrom"))
	b.addData("GR", b.addString("rp2350sim"))
	b.addData("FD", bootromDevinfoPtr)
	b.addData("PT", 0)
	b.addData("XF", 0)
	copy(c.ROM[bootromDataBase:], b.strings)
	return b
}

func (b *bootROM) addHook(fn romStub) uint32 {
	addr := b.next
	b.next += bootromSyntheticStride
	b.hooks[addr] = fn
	return addr
}

func (b *bootROM) addFunc(code string, fn romStub) {
	if len(code) != 2 {
		panic("bootrom: code must be two characters")
	}
	b.funcs[romCode(code)] = b.addHook(fn)
}

func (b *bootROM) addData(code string, addr uint32) {
	b.data[romCode(code)] = addr
}

func (b *bootROM) addString(s string) uint32 {
	addr := uint32(bootromDataBase + len(b.strings))
	b.strings = append(b.strings, s...)
	b.strings = append(b.strings, 0)
	return addr
}

func romCode(code string) uint32 { return uint32(code[0]) | uint32(code[1])<<8 }

// exec runs a synthetic ROM call. It reports whether pc was handled.
func (b *bootROM) exec(c *Chip, cpu *m33.CPU, pc uint32) bool {
	if pc == bootromParkLoop {
		// A core 1 entry that returns lands here. Park the core instead of
		// executing the table bytes, matching the bootrom's exit path.
		cpu.Parked = true
		cpu.Cycles++
		return true
	}
	stub, ok := b.hooks[pc]
	if !ok {
		return false
	}
	lr := cpu.R[14]
	stub(c, cpu)
	if !cpu.Halted {
		cpu.R[15] = lr &^ 1
	}
	cpu.Cycles++
	return true
}

// lookup implements rom_table_lookup: (code, mask) -> pointer or NULL.
func (b *bootROM) lookup(c *Chip, cpu *m33.CPU) {
	code := cpu.R[0]
	if addr, ok := b.funcs[code]; ok {
		cpu.R[0] = addr | 1 // Thumb function pointer
		c.Logger.Debug("bootrom lookup", slog.String("code", codeName(code)), slog.String("kind", "func"))
		return
	}
	if addr, ok := b.data[code]; ok {
		cpu.R[0] = addr
		c.Logger.Debug("bootrom lookup", slog.String("code", codeName(code)), slog.String("kind", "data"))
		return
	}
	cpu.R[0] = 0
	c.Logger.Warn("bootrom lookup: unsupported code", slog.String("code", codeName(code)))
}

func codeName(code uint32) string {
	return fmt.Sprintf("%c%c (%#04x)", byte(code), byte(code>>8), code)
}

// ---- stubs ----

func (b *bootROM) stubOK(c *Chip, cpu *m33.CPU) { cpu.R[0] = bootromOK }

func (b *bootROM) stubUnsupported(c *Chip, cpu *m33.CPU) {
	c.Logger.Warn("bootrom: unsupported service called", slog.String("pc", fmtHex(cpu.R[15])))
	cpu.R[0] = bootromErrInvalidState
}

func (b *bootROM) stubMemcpy(c *Chip, cpu *m33.CPU) {
	dst, src, n := cpu.R[0], cpu.R[1], cpu.R[2]
	for i := range n {
		c.Write8(dst+i, c.Read8(src+i))
	}
	cpu.R[0] = dst
}

func (b *bootROM) stubMemset(c *Chip, cpu *m33.CPU) {
	dst, val, n := cpu.R[0], byte(cpu.R[1]), cpu.R[2]
	for i := range n {
		c.Write8(dst+i, val)
	}
	cpu.R[0] = dst
}

func (b *bootROM) stubCLZ(c *Chip, cpu *m33.CPU) {
	v := cpu.R[0]
	n := uint32(32)
	for v != 0 {
		n--
		v >>= 1
	}
	cpu.R[0] = n
}

func (b *bootROM) stubCTZ(c *Chip, cpu *m33.CPU) {
	v := cpu.R[0]
	if v == 0 {
		cpu.R[0] = 32
		return
	}
	n := uint32(0)
	for v&1 == 0 {
		n++
		v >>= 1
	}
	cpu.R[0] = n
}

func (b *bootROM) stubPopcount(c *Chip, cpu *m33.CPU) {
	v := cpu.R[0]
	n := uint32(0)
	for v != 0 {
		n += v & 1
		v >>= 1
	}
	cpu.R[0] = n
}

func (b *bootROM) stubReverse(c *Chip, cpu *m33.CPU) {
	v := cpu.R[0]
	var r uint32
	for range 32 {
		r = r<<1 | v&1
		v >>= 1
	}
	cpu.R[0] = r
}

func (b *bootROM) stubGetSysInfo(c *Chip, cpu *m33.CPU) {
	out, size, kind := cpu.R[0], cpu.R[1], cpu.R[2]
	// Each answer starts with the selector word, matching the bootrom ABI.
	write := func(words ...uint32) {
		for i, w := range words {
			c.Write32(out+4*uint32(i), w)
		}
		cpu.R[0] = uint32(len(words))
	}
	switch kind {
	case sysInfoChipInfo: // package, device id, wafer id
		if size >= 4 {
			write(kind, uint32(c.packageSel), sysInfoChipID, 0)
			return
		}
	case sysInfoCritical:
		if size >= 2 {
			write(kind, 0)
			return
		}
	case sysInfoCPUInfo: // cpu_type (ARM) | supported bitmap << 8
		if size >= 2 {
			write(kind, 0x0000_0100)
			return
		}
	case sysInfoFlashDevInfo:
		if size >= 2 {
			write(kind, uint32(c.Read16(bootramBase+bootramFlashDevinfo)))
			return
		}
	case sysInfoBootRandom:
		if size >= 5 {
			seed := uint32(c.Cycles) ^ 0x9e3779b9
			words := []uint32{kind}
			for range 4 {
				seed = seed*1664525 + 1013904223
				words = append(words, seed)
			}
			write(words...)
			return
		}
	case sysInfoNonce:
		if size >= 3 {
			seed := uint32(c.Cycles) ^ sysInfoChipID
			w0 := seed*1664525 + 1013904223
			write(kind, w0, w0*1664525+1013904223)
			return
		}
	case sysInfoBootInfo:
		if size >= 5 {
			_, partition := c.Partition()
			bootWord := uint32(0xFF) | uint32(c.bootType)<<8 // diagnostic index -1
			if partition >= 0 {
				bootWord |= uint32(partition) << 16
			} else {
				bootWord |= 0xFF << 16
			}
			if c.bootTBYB {
				bootWord |= 0x01 << 24 // BOOT_TBYB_AND_UPDATE_FLAG_BUY_PENDING
			}
			write(kind, bootWord, 0, c.rebootParams[0], c.rebootParams[1])
			return
		}
	}
	cpu.R[0] = 0
}

func (b *bootROM) stubReboot(c *Chip, cpu *m33.CPU) {
	flags, delayMS, p0 := cpu.R[0], cpu.R[1], cpu.R[2]
	kind := flags & 0xF
	switch kind {
	case 4: // REBOOT2_FLAG_REBOOT_TYPE_FLASH_UPDATE: p0 = updated region
		if table, _ := c.Partition(); table != nil {
			off := p0
			if p0 >= FlashBase {
				off = p0 - FlashBase
			}
			if idx := table.Find(off); idx >= 0 {
				c.PreferPartition(idx)
				c.Logger.Info("bootrom reboot into partition",
					slog.Int("partition", idx), slog.String("update_base", fmtHex(p0)))
			}
		}
	case 0xD: // REBOOT2_FLAG_REBOOT_TYPE_PC_SP: p0 = PC, p1 = SP
		c.Logger.Warn("bootrom PC/SP reboot requested (not modelled)",
			slog.String("pc", fmtHex(p0)), slog.String("sp", fmtHex(cpu.R[3])))
	default:
		if flags != 0 {
			c.Logger.Debug("bootrom reboot type not modelled; resetting to flash",
				slog.String("flags", fmtHex(flags)))
		}
	}
	c.pendingBootType = uint8(kind)
	c.pendingRebootParams = [2]uint32{p0, cpu.R[3]}
	c.Logger.Debug("bootrom reboot", slog.Uint64("delay_ms", uint64(delayMS)))
	c.requestReset("bootrom", uint64(delayMS)*cyclesPerMillisecond)
	cpu.R[0] = bootromOK
	if flags&rebootNoReturnOnSuccess != 0 {
		cpu.Parked = true
	}
}

func (b *bootROM) stubUSBBoot(c *Chip, cpu *m33.CPU) {
	c.Logger.Warn("bootrom USB boot requested (not modelled)")
	cpu.Halt("bootrom USB boot requested")
}

// OTP command flags from the bootrom otp_access API.
const (
	otpCmdRowMask = 0x0000ffff
	otpCmdWrite   = 0x00010000
	otpCmdECC     = 0x00020000
)

// stubOTPAccess implements otp_access(buf, buf_len, row_and_flags): rows are
// 2 bytes wide with ECC, or 4 bytes wide with the 24-bit raw value in the low
// three bytes. Writes obey fuse semantics, and the first locked or clearing
// row stops the transfer.
func (b *bootROM) stubOTPAccess(c *Chip, cpu *m33.CPU) {
	buf, bufLen, flags := cpu.R[0], cpu.R[1], cpu.R[2]
	row := int(flags & otpCmdRowMask)
	write := flags&otpCmdWrite != 0
	ecc := flags&otpCmdECC != 0
	unit := uint32(4)
	if ecc {
		unit = 2
	}
	if buf%unit != 0 {
		cpu.R[0] = bootromErrBadAlignment
		return
	}
	count := int(bufLen / unit)
	for i := range count {
		r := row + i
		if r >= OTPRows {
			cpu.R[0] = bootromErrInvalidArg
			return
		}
		off := buf + uint32(i)*unit
		if write {
			var raw uint32
			if ecc {
				data := uint16(c.Read8(off)) | uint16(c.Read8(off+1))<<8
				raw = c.otp.eccWriteTarget(r, otpEncodeRow(data))
			} else {
				raw = uint32(c.Read8(off)) | uint32(c.Read8(off+1))<<8 | uint32(c.Read8(off+2))<<16
			}
			if code := c.otp.writeRow(r, raw); code != bootromOK {
				c.Logger.Debug("otp write failed", slog.Int("row", r), slog.Uint64("code", uint64(code)))
				cpu.R[0] = code
				return
			}
			c.Logger.Debug("otp write", slog.Int("row", r), slog.String("raw", fmtHex(raw)))
			continue
		}
		v, code := c.otp.readRow(r)
		if code != bootromOK {
			c.Logger.Debug("otp read failed", slog.Int("row", r), slog.Uint64("code", uint64(code)))
			cpu.R[0] = code
			return
		}
		if ecc {
			data, ok := otpDecodeRow(v)
			if !ok {
				c.Logger.Warn("otp read: uncorrectable ECC error", slog.Int("row", r), slog.String("raw", fmtHex(v)))
			}
			c.Write8(off, byte(data))
			c.Write8(off+1, byte(data>>8))
			continue
		}
		c.Write8(off, byte(v))
		c.Write8(off+1, byte(v>>8))
		c.Write8(off+2, byte(v>>16))
	}
	cpu.R[0] = bootromOK
}

// Partition-table ROM APIs. GP returns the resident partition-table
// projection in the order documented in RP2350 datasheet section 5.4.8.16.
// The emulator parses the on-flash picobin PARTITION_TABLE on demand so a
// firmware updated table is visible immediately, matching the bootrom's hash
// check for changes made through the flash API.
func partitionImageDef(flash []byte, p PicoPartition) PicoImageDef {
	off := uint64(p.Offset())
	size := uint64(p.Size())
	if off+size > uint64(len(flash)) {
		return PicoImageDef{}
	}
	return ParsePicoImageDef(flash[off : off+size])
}

func partitionTableUnpartitioned(pt *PicoPartitionTable) (location, flags uint32) {
	if pt != nil {
		return pt.UnpartitionedLocation(), pt.UnpartitionedFlagsAndPermissions()
	}
	// No table: the factory default unpartitioned space is fully accessible
	// and accepts the standard families. The exact family bits are not used
	// by the ROM query caller; keep the permission bits all-readable/writable.
	perms := uint32(0xfc000000)
	return perms | (0x1fff << picobinLastShift), perms
}

func picobinNameWords(name string) []uint32 {
	if len(name) > 127 {
		name = name[:127]
	}
	n := 1 + len(name)
	words := make([]uint32, (n+3)/4)
	b := make([]byte, len(words)*4)
	b[0] = byte(len(name))
	copy(b[1:], name)
	for i := range words {
		words[i] = binary.LittleEndian.Uint32(b[i*4:])
	}
	return words
}

func (b *bootROM) stubPartitionTableInfo(c *Chip, cpu *m33.CPU) {
	out, words, req := cpu.R[0], int(cpu.R[1]), cpu.R[2]
	const supportedMask = 0x0001 | 0x8010 | 0x0020 | 0x0040 | 0x0080
	flags := req & supportedMask
	if flags == 0 {
		cpu.R[0] = bootromErrInvalidArg
		return
	}
	pt, present := ParsePicoPartitionTable(c.Flash)
	single := flags&0x8000 != 0
	idx := -1
	if single {
		idx = int((req >> 24) & 0xff)
		if !present || idx >= len(pt.Partitions) {
			cpu.R[0] = bootromErrInvalidArg
			return
		}
	}
	res := []uint32{flags}
	if flags&0x0001 != 0 {
		count := uint32(0)
		has := uint32(0)
		if present {
			count = uint32(len(pt.Partitions))
			has = 0x100
		}
		loc, fl := partitionTableUnpartitioned(pt)
		res = append(res, count|has, loc, fl)
	}
	var indices []int
	if single {
		indices = []int{idx}
	} else if present {
		indices = make([]int, len(pt.Partitions))
		for i := range indices {
			indices[i] = i
		}
	}
	for _, i := range indices {
		p := pt.Partitions[i]
		if flags&0x0010 != 0 {
			res = append(res, p.LocationAndPermissions(), p.FlagsAndPermissions())
		}
		if flags&0x0020 != 0 && p.HasID {
			res = append(res, uint32(p.ID), uint32(p.ID>>32))
		}
		if flags&0x0040 != 0 {
			res = append(res, p.ExtraFams...)
		}
		if flags&0x0080 != 0 && p.HasName {
			res = append(res, picobinNameWords(p.Name)...)
		}
	}
	if words < len(res) {
		cpu.R[0] = bootromErrBufferTooSmall
		return
	}
	for i, w := range res {
		c.Write32(out+uint32(i)*4, w)
	}
	cpu.R[0] = uint32(len(res))
}

func (b *bootROM) stubLoadPartitionTable(c *Chip, cpu *m33.CPU) {
	// The emulator parses the on-flash table on demand; report it as loaded.
	cpu.R[0] = bootromOK
}

func (b *bootROM) stubGetBPartition(c *Chip, cpu *m33.CPU) {
	pt, ok := ParsePicoPartitionTable(c.Flash)
	if !ok {
		cpu.R[0] = bootromErrNotFound
		return
	}
	if idx := pt.FindB(int(cpu.R[0])); idx >= 0 {
		cpu.R[0] = uint32(idx)
		return
	}
	cpu.R[0] = bootromErrNotFound
}

func (b *bootROM) stubPickABPartition(c *Chip, cpu *m33.CPU) {
	a := int(cpu.R[2])
	updateBase := cpu.R[3]
	pt, ok := ParsePicoPartitionTable(c.Flash)
	if !ok || a < 0 || a >= len(pt.Partitions) {
		cpu.R[0] = bootromErrPrecondition
		return
	}
	candidates := []int{a}
	if bidx := pt.FindB(a); bidx >= 0 {
		candidates = append(candidates, bidx)
	}
	matchesUpdate := func(i int) bool {
		if updateBase == 0 {
			return false
		}
		off := pt.Partitions[i].Offset()
		return updateBase == off || updateBase == FlashBase+off
	}
	best := -1
	var bestVer uint32
	bestTBYB := false
	for _, i := range candidates {
		def := partitionImageDef(c.Flash, pt.Partitions[i])
		if !def.Executable {
			continue
		}
		if matchesUpdate(i) {
			cpu.R[0] = uint32(i)
			return
		}
		if best < 0 ||
			(bestTBYB && !def.TBYB) ||
			(bestTBYB == def.TBYB && def.Version > bestVer) {
			best, bestVer, bestTBYB = i, def.Version, def.TBYB
		}
	}
	if best < 0 {
		cpu.R[0] = bootromErrNotFound
		return
	}
	cpu.R[0] = uint32(best)
}

// partitionPartner returns A/B partner index for a partition table entry, or
// -1 when the partition is not linked to another slot.
func partitionPartner(pt *PicoPartitionTable, idx int) int {
	if pt == nil || idx < 0 || idx >= len(pt.Partitions) {
		return -1
	}
	if p := pt.Partitions[idx]; p.LinkType() == picobinPartLinkTypeA {
		if a := int(p.LinkValue()); a >= 0 && a < len(pt.Partitions) && a != idx {
			return a
		}
	}
	for i, p := range pt.Partitions {
		if i != idx && p.LinkType() == picobinPartLinkTypeA && int(p.LinkValue()) == idx {
			return i
		}
	}
	return -1
}

// stubExplicitBuy commits a TBYB image. It clears the IMAGE_DEF TBYB flag by
// erasing and rewriting the image's first flash sector without the bit, erases
// the A/B partner's first sector so it cannot win a later versioned boot, and
// releases the TBYB watchdog.
func (b *bootROM) stubExplicitBuy(c *Chip, cpu *m33.CPU) {
	buf, size := cpu.R[0], cpu.R[1]
	if buf%4 != 0 || size%4 != 0 {
		cpu.R[0] = bootromErrBadAlignment
		return
	}
	if size < 4096 {
		cpu.R[0] = bootromErrInsufficientResources
		return
	}
	table, idx := c.Partition()
	if table == nil || idx < 0 {
		cpu.R[0] = bootromErrPrecondition
		return
	}
	pt, ok := ParsePicoPartitionTable(c.Flash)
	if !ok || idx >= len(pt.Partitions) {
		cpu.R[0] = bootromErrPrecondition
		return
	}
	off := pt.Partitions[idx].Offset()
	partSize := pt.Partitions[idx].Size()
	if uint64(off)+uint64(partSize) > uint64(len(c.Flash)) || partSize < 4096 {
		cpu.R[0] = bootromErrInvalidAddr
		return
	}
	window := c.Flash[off : off+partSize]
	def, typeOff := parsePicoImageDefAt(window)
	if !def.Found || !def.TBYB {
		cpu.R[0] = bootromErrPrecondition
		return
	}
	if typeOff < 0 || typeOff+4 > 4096 {
		cpu.R[0] = bootromErrInvalidState
		return
	}
	sector := append([]byte(nil), window[:4096]...)
	header := binary.LittleEndian.Uint32(sector[typeOff:])
	header &^= uint32(picobinImageExeTBYB) << 16
	binary.LittleEndian.PutUint32(sector[typeOff:], header)
	if !c.eraseFlashRange(off, 4096) || !c.programFlashRange(off, sector) {
		cpu.R[0] = bootromErrInvalidAddr
		return
	}
	if mate := partitionPartner(pt, idx); mate >= 0 {
		moff := pt.Partitions[mate].Offset()
		if uint64(moff)+4096 <= uint64(len(c.Flash)) {
			c.eraseFlashRange(moff, 4096)
		}
	}
	c.partTable = ParsePartitionTable(c.Flash)
	c.bootTBYB = false
	if c.wd != nil {
		c.wd.disarm()
	}
	c.Logger.Debug("bootrom explicit_buy", slog.Int("partition", idx),
		slog.String("offset", fmtHex(off)))
	cpu.R[0] = bootromOK
}

// The RP2350 flash ROM services take flash offsets, not bus addresses:
//
//	flash_range_erase(offset, count, block_size, erase_cmd)
//	flash_range_program(offset, src, count)
//
// Sizes are validated against the configured flash array; the block size and erase
// command are advisory because every erase here produces 0xFF.
func (b *bootROM) stubFlashErase(c *Chip, cpu *m33.CPU) {
	offset, count := cpu.R[0], cpu.R[1]
	if offset%4096 != 0 || count%4096 != 0 {
		cpu.R[0] = bootromErrBadAlignment
		return
	}
	if !c.eraseFlashRange(offset, count) {
		c.Logger.Warn("bootrom flash erase out of range",
			slog.String("offset", fmtHex(offset)), slog.Uint64("bytes", uint64(count)))
		cpu.R[0] = bootromErrInvalidAddr
		return
	}
	c.Logger.Debug("flash erase", slog.String("offset", fmtHex(offset)), slog.Uint64("bytes", uint64(count)))
	cpu.R[0] = bootromOK
}

func (b *bootROM) stubFlashProgram(c *Chip, cpu *m33.CPU) {
	offset, src, count := cpu.R[0], cpu.R[1], cpu.R[2]
	if count == 0 {
		cpu.R[0] = bootromOK
		return
	}
	if offset%256 != 0 || count%256 != 0 {
		cpu.R[0] = bootromErrBadAlignment
		return
	}
	if count > uint32(len(c.Flash)) || offset > uint32(len(c.Flash))-count {
		c.Logger.Warn("bootrom flash program out of range",
			slog.String("offset", fmtHex(offset)), slog.Uint64("bytes", uint64(count)))
		cpu.R[0] = bootromErrInvalidAddr
		return
	}
	data := make([]byte, count)
	for i := range data {
		data[i] = c.Read8(src + uint32(i))
	}
	if !c.programFlashRange(offset, data) {
		cpu.R[0] = bootromErrInvalidAddr
		return
	}
	c.Logger.Debug("flash program", slog.String("offset", fmtHex(offset)), slog.Uint64("bytes", uint64(count)))
	cpu.R[0] = bootromOK
}

// stubFlashOp implements the bootrom flash_op(flags, addr, size, buf) service
// used by picotool-style code: flags.bit0 selects runtime vs storage
// addresses and bits 16:18 select erase, program or read.
func (b *bootROM) stubFlashOp(c *Chip, cpu *m33.CPU) {
	flags, addr, size, buf := cpu.R[0], cpu.R[1], cpu.R[2], cpu.R[3]
	op := (flags >> 16) & 0x7
	if flags&1 != 0 { // runtime address, translated through the boot partition
		off, ok := c.flashIndex(addr, 0)
		if !ok {
			cpu.R[0] = bootromErrInvalidAddr
			return
		}
		addr = off
	}
	if addr > uint32(len(c.Flash)) || size > uint32(len(c.Flash))-addr {
		cpu.R[0] = bootromErrInvalidAddr
		return
	}
	switch op {
	case 0: // erase
		if addr%4096 != 0 || size%4096 != 0 {
			cpu.R[0] = bootromErrBadAlignment
			return
		}
		if !c.eraseFlashRange(addr, size) {
			cpu.R[0] = bootromErrInvalidAddr
			return
		}
	case 1: // program
		if addr%256 != 0 || size%256 != 0 {
			cpu.R[0] = bootromErrBadAlignment
			return
		}
		data := make([]byte, size)
		for i := range data {
			data[i] = c.Read8(buf + uint32(i))
		}
		if !c.programFlashRange(addr, data) {
			cpu.R[0] = bootromErrInvalidAddr
			return
		}
	case 2: // read
		for i := range size {
			c.Write8(buf+i, c.Flash[addr+i])
		}
	default:
		cpu.R[0] = bootromErrInvalidArg
		return
	}
	cpu.R[0] = bootromOK
}

// stubFlashRuntimeToStorageAddr translates one runtime XIP address through the
// booted partition mapping. The result is a flash storage offset.
func (b *bootROM) stubFlashRuntimeToStorageAddr(c *Chip, cpu *m33.CPU) {
	off, ok := c.flashIndex(cpu.R[0], 0)
	if !ok {
		cpu.R[0] = bootromErrInvalidAddr
		return
	}
	cpu.R[0] = off
}
