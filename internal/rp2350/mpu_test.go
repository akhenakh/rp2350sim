package rp2350

import (
	"encoding/binary"
	"testing"
)

// mpuTestChip builds a machine with the MPU enabled, region 0 covering
// [0x20000000, 0x2003FFFF] (code, vectors and stack) and the given AP/XN.
// Everything above 0x20040000 is left uncovered.
func mpuTestChip(t *testing.T, ap uint32, xn uint32, privdef bool) *Chip {
	t.Helper()
	c := New()
	n := c.ppb[0]
	n.shcsr |= 1 << 16 // MEMFAULTENA
	n.write(0xD98, 0)  // MPU_RNR
	n.write(0xD9C, 0x20000000|(ap<<1)|xn)
	n.write(0xDA0, (0x2003FFFF&^0x1F)|1)
	ctrl := uint32(1)
	if privdef {
		ctrl |= 4
	}
	n.write(0xD94, ctrl)

	binary.LittleEndian.PutUint32(c.SRAM[0x100+16:], 0x20000201) // MemManage
	binary.LittleEndian.PutUint32(c.SRAM[0x100+12:], 0x20000201) // HardFault
	c.CPU0.VTOR = 0x20000100
	c.CPU0.MSP = 0x2003F000
	c.CPU0.R[13] = 0x2003F000
	c.CPU0.IPSR = 0
	c.CPU0.CONTROL = 1 // unprivileged thread
	c.CPU1.Parked = true
	c.core = 0
	return c
}

func stackPC(c *Chip) uint32 {
	sp := c.CPU0.MSP
	return binary.LittleEndian.Uint32(c.SRAM[sp+24-0x20000000:])
}

func TestMPUDataFaultStacksFaultingPC(t *testing.T) {
	c := mpuTestChip(t, 1, 0, false)                  // AP=01 RW any, XN=0
	binary.LittleEndian.PutUint16(c.SRAM[0:], 0x6808) // ldr r0, [r1]
	binary.LittleEndian.PutUint16(c.SRAM[2:], 0xE7FE) // b .
	c.CPU0.R[15] = 0x20000000
	c.CPU0.R[1] = 0x20040000 // uncovered

	c.Step()

	if c.CPU0.IPSR != 4 {
		t.Fatalf("IPSR = %d, want MemManage (4)", c.CPU0.IPSR)
	}
	if c.CPU0.R[15] != 0x20000200 {
		t.Fatalf("PC = %#x, want handler 0x20000200", c.CPU0.R[15])
	}
	if pc := stackPC(c); pc != 0x20000000 {
		t.Fatalf("stacked PC = %#x, want faulting 0x20000000", pc)
	}
	n := c.ppb[0]
	if n.mmfar != 0x20040000 {
		t.Fatalf("MMFAR = %#x", n.mmfar)
	}
	if n.cfsr&0x80 == 0 || n.cfsr&2 == 0 {
		t.Fatalf("CFSR = %#x, want DACCVIOL+MMARVALID", n.cfsr)
	}
}

func TestMPUFaultEscalatesWhenDisabled(t *testing.T) {
	c := mpuTestChip(t, 1, 0, false)
	c.ppb[0].shcsr &^= 1 << 16 // MEMFAULTENA off
	binary.LittleEndian.PutUint16(c.SRAM[0:], 0x6808)
	binary.LittleEndian.PutUint16(c.SRAM[2:], 0xE7FE)
	c.CPU0.R[15] = 0x20000000
	c.CPU0.R[1] = 0x20040000 // uncovered

	c.Step()
	if c.CPU0.IPSR != 3 {
		t.Fatalf("IPSR = %d, want HardFault (3) with MemManage disabled", c.CPU0.IPSR)
	}
	if c.ppb[0].hfsr&(1<<30) == 0 {
		t.Fatalf("HFSR = %#x, want FORCED", c.ppb[0].hfsr)
	}
}

func TestMPUUnprivilegedWriteDenied(t *testing.T) {
	c := mpuTestChip(t, 1, 0, false)
	c.Write32(0x20040000, 0xDEADBEEF) // host write, must bypass the MPU
	if got := binary.LittleEndian.Uint32(c.SRAM[0x40000:]); got != 0xDEADBEEF {
		t.Fatalf("host write = %#x", got)
	}

	// Now a CPU store through the unprivileged context.
	binary.LittleEndian.PutUint16(c.SRAM[0x10:], 0x6008) // str r0, [r1]
	binary.LittleEndian.PutUint16(c.SRAM[0x12:], 0xE7FE)
	c.CPU0.R[15] = 0x20000010
	c.CPU0.R[0] = 0x11223344
	c.CPU0.R[1] = 0x20040000
	c.Step()
	if c.CPU0.IPSR != 4 {
		t.Fatalf("IPSR = %d, want MemManage", c.CPU0.IPSR)
	}
	if got := binary.LittleEndian.Uint32(c.SRAM[0x40000:]); got != 0xDEADBEEF {
		t.Fatalf("denied store changed memory to %#x", got)
	}
}

func TestMPUPrivilegedDefaultMap(t *testing.T) {
	// PRIVDEFENA=0: a privileged access outside every region faults.
	c := mpuTestChip(t, 1, 0, false)
	c.CPU0.CONTROL = 0
	binary.LittleEndian.PutUint16(c.SRAM[0x20:], 0x6808) // ldr r0, [r1]
	binary.LittleEndian.PutUint16(c.SRAM[0x22:], 0xE7FE)
	c.CPU0.R[15] = 0x20000020
	c.CPU0.R[1] = 0x20040000
	c.Step()
	if c.CPU0.IPSR != 4 {
		t.Fatalf("PRIVDEFENA=0 privileged access did not fault (IPSR=%d)", c.CPU0.IPSR)
	}

	// PRIVDEFENA=1: the background map allows it.
	c = mpuTestChip(t, 1, 0, true)
	c.CPU0.CONTROL = 0
	binary.LittleEndian.PutUint16(c.SRAM[0x20:], 0x6808)
	binary.LittleEndian.PutUint16(c.SRAM[0x22:], 0xE7FE)
	c.CPU0.R[15] = 0x20000020
	c.CPU0.R[1] = 0x20040000
	c.Step()
	if c.CPU0.IPSR != 0 {
		t.Fatalf("PRIVDEFENA=1 privileged access faulted (IPSR=%d)", c.CPU0.IPSR)
	}
}

func TestMPUExecuteNever(t *testing.T) {
	c := mpuTestChip(t, 1, 1, false) // XN set
	c.CPU0.R[15] = 0x20000000
	c.Step()
	if c.CPU0.IPSR != 4 {
		t.Fatalf("IPSR = %d, want MemManage", c.CPU0.IPSR)
	}
	if c.ppb[0].cfsr&1 == 0 {
		t.Fatalf("CFSR = %#x, want IACCVIOL", c.ppb[0].cfsr)
	}
}

func TestMPUDMABypassesMPU(t *testing.T) {
	c := mpuTestChip(t, 1, 0, false)
	binary.LittleEndian.PutUint32(c.SRAM[0x41000:], 0xCAFEBABE)
	c.dma.ch[0] = dmaChannel{
		active: true,
		read:   0x20041000,
		write:  0x20042000,
		count:  1,
		reload: 1,
		ctrl:   dmaCtrlEN | (2 << 2), // 32-bit transfers
	}
	c.dma.step(0, &c.dma.ch[0])
	if got := binary.LittleEndian.Uint32(c.SRAM[0x42000:]); got != 0xCAFEBABE {
		t.Fatalf("DMA copy = %#x, want 0xCAFEBABE", got)
	}
	if c.ppb[0].cfsr != 0 {
		t.Fatalf("DMA raised CFSR %#x", c.ppb[0].cfsr)
	}
}

func TestMPU32BitFetchAcrossXNRegion(t *testing.T) {
	c := New()
	c.CPU1.Parked = true
	n := c.ppb[0]
	n.shcsr |= 1 << 16 // MEMFAULTENA
	// Region 0: 0x20000000-0x2000001F executable. Region 1: 0x20-0x3F XN.
	n.write(0xD98, 0)
	n.write(0xD9C, 0x20000000|(1<<1))
	n.write(0xDA0, (0x2000001F&^0x1F)|1)
	n.write(0xD98, 1)
	n.write(0xD9C, 0x20000020|(1<<1)|1)
	n.write(0xDA0, (0x2000003F&^0x1F)|1)
	n.write(0xD94, 1)

	binary.LittleEndian.PutUint32(c.SRAM[0x00:], 0x20001000) // MSP
	binary.LittleEndian.PutUint32(c.SRAM[0x10:], 0x20000009) // MemManage
	binary.LittleEndian.PutUint16(c.SRAM[0x08:], 0xE7FE)     // handler: b .
	c.CPU0.VTOR = 0x20000000
	c.CPU0.MSP = 0x20001000
	c.CPU0.R[13] = 0x20001000
	c.CPU0.IPSR = 0
	c.CPU0.CONTROL = 0
	c.CPU0.R[15] = 0x2000001E
	// mov.w r0, r0 spans 0x1E-0x21: first halfword executable, second XN.
	binary.LittleEndian.PutUint16(c.SRAM[0x1E:], 0xEA4F)
	binary.LittleEndian.PutUint16(c.SRAM[0x20:], 0x0000)

	c.Step()
	if c.CPU0.IPSR != 4 {
		t.Fatalf("IPSR = %d, want MemManage", c.CPU0.IPSR)
	}
	if c.ppb[0].cfsr&1 == 0 {
		t.Fatalf("CFSR = %#x, want IACCVIOL", c.ppb[0].cfsr)
	}
	if pc := stackPC(c); pc != 0x2000001E {
		t.Fatalf("stacked PC = %#x, want 0x2000001E", pc)
	}
}

func TestMPUHFNMIENA(t *testing.T) {
	c := mpuTestChip(t, 1, 0, false)
	n := c.ppb[0]
	c.inCPU = true
	c.core = 0
	defer func() { c.inCPU = false }()

	// HFNMIENA=0: NMI, HardFault and FAULTMASK handlers bypass the MPU.
	n.write(0xD94, 1)
	c.CPU0.IPSR = 2 // NMI
	if !c.mpuAllowed(0x20040000, 1, false, false) {
		t.Fatal("NMI access faulted with HFNMIENA=0")
	}
	c.CPU0.IPSR = 3 // HardFault
	if !c.mpuAllowed(0x20040000, 1, false, false) {
		t.Fatal("HardFault access faulted with HFNMIENA=0")
	}
	c.CPU0.IPSR = 16 // configurable handler
	c.CPU0.FAULTMASK = 1
	if !c.mpuAllowed(0x20040000, 1, false, false) {
		t.Fatal("FAULTMASK handler access faulted with HFNMIENA=0")
	}
	c.CPU0.IPSR = 0 // FAULTMASK also boosts Thread mode
	if !c.mpuAllowed(0x20040000, 1, false, false) {
		t.Fatal("FAULTMASK thread access faulted with HFNMIENA=0")
	}

	// HFNMIENA=1 keeps the MPU active in those handlers.
	c.CPU0.FAULTMASK = 0
	n.write(0xD94, 3)
	for _, ipsr := range []uint32{2, 3} {
		c.CPU0.IPSR = ipsr
		if c.mpuAllowed(0x20040000, 1, false, false) {
			t.Fatalf("HFNMIENA=1 bypassed the MPU in IPSR %d", ipsr)
		}
	}
}

func TestMPUReadOnlyRegion(t *testing.T) {
	c := mpuTestChip(t, 2, 0, false) // AP=10: RO privileged
	c.CPU0.IPSR = 16                 // privileged configurable handler
	binary.LittleEndian.PutUint32(c.SRAM[0x1000:], 0x12345678)
	c.CPU0.R[15] = 0x20000030
	binary.LittleEndian.PutUint16(c.SRAM[0x30:], 0x6008) // str r0, [r1]
	binary.LittleEndian.PutUint16(c.SRAM[0x32:], 0xE7FE)
	c.CPU0.R[0] = 0
	c.CPU0.R[1] = 0x20001000
	c.Step()
	if c.ppb[0].cfsr&2 == 0 {
		t.Fatalf("privileged write to RO region did not fault (CFSR=%#x)", c.ppb[0].cfsr)
	}
}

func TestMPUPPBDefaultMap(t *testing.T) {
	c := mpuTestChip(t, 1, 0, false) // PRIVDEFENA=0, PPB uncovered
	c.inCPU = true
	c.core = 0
	defer func() { c.inCPU = false }()

	c.CPU0.CONTROL = 0 // privileged thread
	if !c.mpuAllowed(0xE000ED94, 4, true, false) {
		t.Fatal("privileged PPB access faulted")
	}
	if c.mpuAllowed(0xE000ED94, 4, false, true) {
		t.Fatal("execute from the PPB was allowed")
	}
	c.CPU0.CONTROL = 1 // unprivileged thread
	if c.mpuAllowed(0xE000ED94, 4, false, false) {
		t.Fatal("unprivileged PPB read was allowed")
	}
}

func TestMPUCrossRegionPermissions(t *testing.T) {
	c := mpuTestChip(t, 1, 0, true) // PRIVDEFENA=1
	n := c.ppb[0]
	// Region 0: 0x20000000-0x2000001F, RW any, executable.
	n.write(0xD98, 0)
	n.write(0xD9C, 0x20000000|(1<<1))
	n.write(0xDA0, (0x2000001F&^0x1F)|1)
	// Region 1: 0x20000020-0x2000003F, read-only privileged, XN.
	n.write(0xD98, 1)
	n.write(0xD9C, 0x20000020|(2<<1)|1)
	n.write(0xDA0, (0x2000003F&^0x1F)|1)
	n.write(0xD94, 5) // ENABLE | PRIVDEFENA

	c.inCPU = true
	c.core = 0
	c.CPU0.CONTROL = 0
	defer func() { c.inCPU = false }()

	// A word at 0x1E crosses into the read-only region.
	if c.mpuAllowed(0x2000001E, 4, true, false) {
		t.Fatal("write crossing into a read-only region was allowed")
	}
	if !c.mpuAllowed(0x2000001E, 4, false, false) {
		t.Fatal("read crossing into a readable region was denied")
	}
	if c.mpuAllowed(0x2000001E, 4, false, true) {
		t.Fatal("fetch crossing into an XN region was allowed")
	}
}

func TestMPUVectorFetchBypassesMPU(t *testing.T) {
	c := mpuTestChip(t, 1, 0, false) // PRIVDEFENA=0, unprivileged thread
	c.CPU0.VTOR = 0x20040000         // vector table outside every region
	binary.LittleEndian.PutUint32(c.SRAM[0x40000+4*15:], 0x20000101)
	c.inCPU = true
	c.core = 0
	defer func() { c.inCPU = false }()

	c.CPU0.Exception(15) // SysTick
	if c.CPU0.IPSR != 15 {
		t.Fatalf("IPSR = %d, want 15", c.CPU0.IPSR)
	}
	if c.ppb[0].cfsr != 0 {
		t.Fatalf("vector fetch raised CFSR %#x", c.ppb[0].cfsr)
	}
	if c.CPU0.R[15] != 0x20000100 {
		t.Fatalf("PC = %#x, want 0x20000100", c.CPU0.R[15])
	}
}

func TestMPU32BitFetchAcrossUnreadableRegion(t *testing.T) {
	c := New()
	c.CPU1.Parked = true
	n := c.ppb[0]
	n.shcsr |= 1 << 16 // MEMFAULTENA
	// Region 0: 0x20000000-0x2000001F, RW any, executable.
	n.write(0xD98, 0)
	n.write(0xD9C, 0x20000000|(1<<1))
	n.write(0xDA0, (0x2000001F&^0x1F)|1)
	// Region 1: 0x20000020-0x2000003F, read-only privileged, executable but
	// unreadable from unprivileged Thread mode.
	n.write(0xD98, 1)
	n.write(0xD9C, 0x20000020|(2<<1))
	n.write(0xDA0, (0x2000003F&^0x1F)|1)
	n.write(0xD94, 1) // ENABLE, no PRIVDEFENA

	binary.LittleEndian.PutUint32(c.SRAM[0x00:], 0x20001000)
	binary.LittleEndian.PutUint32(c.SRAM[0x10:], 0x20000009) // MemManage
	binary.LittleEndian.PutUint16(c.SRAM[0x08:], 0xE7FE)     // handler: b .
	c.CPU0.VTOR = 0x20000000
	c.CPU0.MSP = 0x20001000
	c.CPU0.R[13] = 0x20001000
	c.CPU0.IPSR = 0
	c.CPU0.CONTROL = 1 // unprivileged thread
	c.CPU0.R[15] = 0x2000001E
	// mov.w r0, r0 spans 0x1E-0x21: first half unprivileged-readable, second
	// half unreadable.
	binary.LittleEndian.PutUint16(c.SRAM[0x1E:], 0xEA4F)
	binary.LittleEndian.PutUint16(c.SRAM[0x20:], 0x0000)

	c.Step()
	if c.CPU0.IPSR != 4 {
		t.Fatalf("IPSR = %d, want MemManage", c.CPU0.IPSR)
	}
	if c.ppb[0].cfsr&1 == 0 {
		t.Fatalf("CFSR = %#x, want IACCVIOL", c.ppb[0].cfsr)
	}
	if c.ppb[0].cfsr&2 != 0 || c.ppb[0].cfsr&0x80 != 0 {
		t.Fatalf("CFSR = %#x, want no DACCVIOL/MMARVALID", c.ppb[0].cfsr)
	}
	if pc := stackPC(c); pc != 0x2000001E {
		t.Fatalf("stacked PC = %#x, want 0x2000001E", pc)
	}
}

func TestMPUDeferredFaultKeepsITState(t *testing.T) {
	c := mpuTestChip(t, 1, 0, false)                     // region 0 covers code and vectors
	binary.LittleEndian.PutUint16(c.SRAM[0x00:], 0xBF08) // it eq
	binary.LittleEndian.PutUint16(c.SRAM[0x02:], 0x6808) // ldreq r0, [r1]
	binary.LittleEndian.PutUint16(c.SRAM[0x04:], 0xE7FE) // b .
	c.CPU0.APSR = 0x40000000                             // Z=1: take the IT
	c.CPU0.R[15] = 0x20000000
	c.CPU0.R[1] = 0x20040000 // uncovered: deferred MemManage fault

	c.Step() // it eq
	c.Step() // ldreq: fault raised after the instruction retires
	if c.CPU0.IPSR != 4 {
		t.Fatalf("IPSR = %d, want MemManage", c.CPU0.IPSR)
	}
	sp := c.CPU0.MSP
	xpsr := binary.LittleEndian.Uint32(c.SRAM[sp+28-0x20000000:])
	itstate := ((xpsr>>10)&0x3F)<<2 | (xpsr>>25)&3
	if itstate == 0 {
		t.Fatalf("stacked xPSR %#x lost the IT state", xpsr)
	}
	if pc := stackPC(c); pc != 0x20000002 {
		t.Fatalf("stacked PC = %#x, want 0x20000002", pc)
	}
}
