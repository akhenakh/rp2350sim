package rp2350

import (
	"encoding/binary"
	"testing"
)

func TestStackLimitRaisesUsageFault(t *testing.T) {
	c := New()
	c.CPU1.Parked = true
	c.ppb[0].shcsr |= 1 << 18 // USGFAULTENA
	// Vector table at 0x20000100; UsageFault (6) -> handler.
	binary.LittleEndian.PutUint32(c.SRAM[0x100+4*6:], 0x20000201)
	binary.LittleEndian.PutUint16(c.SRAM[0x200:], 0xE7FE) // b .
	c.CPU0.VTOR = 0x20000100
	c.CPU0.SetStackLimits(0x20001000, c.CPU0.PSPLIM)
	c.CPU0.MSP = 0x20001020
	c.CPU0.R[13] = 0x20001020 // frame at 0x20001000 fits at the limit
	c.CPU0.R[15] = 0x20000000
	binary.LittleEndian.PutUint16(c.SRAM[0:], 0xB5FF) // push {r0-r7, lr}

	c.Step()
	if c.CPU0.IPSR != 6 {
		t.Fatalf("IPSR = %d, want UsageFault 6", c.CPU0.IPSR)
	}
	if c.ppb[0].cfsr&(1<<20) == 0 {
		t.Fatalf("CFSR = %#x, want UFSR.STKOF", c.ppb[0].cfsr)
	}
	if c.CPU0.R[15] != 0x20000200 {
		t.Fatalf("PC = %#x, want handler", c.CPU0.R[15])
	}
}

func TestStackLimitEscalatesWhenDisabled(t *testing.T) {
	c := New()
	c.CPU1.Parked = true
	// UsageFault disabled, HardFault vector present.
	binary.LittleEndian.PutUint32(c.SRAM[0x100+4*3:], 0x20000201) // HardFault
	binary.LittleEndian.PutUint16(c.SRAM[0x200:], 0xE7FE)         // b .
	c.CPU0.VTOR = 0x20000100
	c.CPU0.SetStackLimits(0x20001000, c.CPU0.PSPLIM)
	c.CPU0.MSP = 0x20001020
	c.CPU0.R[13] = 0x20001020
	c.CPU0.R[15] = 0x20000000
	binary.LittleEndian.PutUint16(c.SRAM[0:], 0xB5FF)

	c.Step()
	if c.CPU0.IPSR != 3 {
		t.Fatalf("IPSR = %d, want HardFault (3) with UsageFault disabled", c.CPU0.IPSR)
	}
	if c.ppb[0].hfsr&(1<<30) == 0 {
		t.Fatalf("HFSR = %#x, want FORCED", c.ppb[0].hfsr)
	}
}

func TestStackLimitHFNMIgnore(t *testing.T) {
	c := New()
	c.core = 0
	c.CPU0.IPSR = 2 // NMI
	c.CPU0.SetStackLimits(0x20001000, c.CPU0.PSPLIM)
	c.CPU0.R[13] = 0x20000FF0
	c.ppb[0].ccr |= 1 << 10 // STKOFHFNMIGN
	if c.stackLimitFault(c.CPU0) {
		t.Fatal("stack fault at NMI priority was not ignored")
	}
	if c.ppb[0].cfsr&(1<<20) == 0 {
		t.Fatal("STKOF was not recorded")
	}
}

func TestStackLimitMSRExempt(t *testing.T) {
	c := New()
	c.CPU1.Parked = true
	c.ppb[0].shcsr |= 1 << 18                                     // USGFAULTENA
	binary.LittleEndian.PutUint32(c.SRAM[0x100+4*6:], 0x20000201) // UsageFault
	binary.LittleEndian.PutUint16(c.SRAM[0x200:], 0xE7FE)         // b .
	c.CPU0.VTOR = 0x20000100
	c.CPU0.MSP = 0x20001000
	c.CPU0.R[13] = c.CPU0.MSP
	c.CPU0.R[15] = 0x20000000
	c.CPU0.R[0] = 0x20002000 // MSPLIM above the current MSP
	c.CPU0.R[1] = 0x20003000 // new MSP
	// msr msplim, r0 ; nop ; msr msp, r1 ; nop
	for i, hw := range []uint16{0xF380, 0x880A, 0xBF00, 0xF381, 0x8808, 0xBF00} {
		binary.LittleEndian.PutUint16(c.SRAM[i*2:], hw)
	}
	for range 4 {
		c.Step()
	}
	if c.CPU0.IPSR != 0 {
		t.Fatalf("MSR stack updates faulted (IPSR=%d, CFSR=%#x)", c.CPU0.IPSR, c.ppb[0].cfsr)
	}
	if c.CPU0.MSP != 0x20003000 {
		t.Fatalf("MSP = %#x, want 0x20003000", c.CPU0.MSP)
	}
}

func TestStackLimitExceptionEntry(t *testing.T) {
	c := New()
	c.CPU1.Parked = true
	c.ppb[0].shcsr |= 1 << 18                                      // USGFAULTENA
	binary.LittleEndian.PutUint32(c.SRAM[0x100+4*6:], 0x20000201)  // UsageFault
	binary.LittleEndian.PutUint16(c.SRAM[0x200:], 0xE7FE)          // handler
	binary.LittleEndian.PutUint32(c.SRAM[0x100+4*15:], 0x20000301) // SysTick
	binary.LittleEndian.PutUint16(c.SRAM[0x300:], 0xE7FE)
	c.CPU0.VTOR = 0x20000100
	c.CPU0.CONTROL = 2 // Thread uses PSP
	c.CPU0.PSP = 0x20001010
	c.CPU0.R[13] = c.CPU0.PSP
	c.CPU0.SetStackLimits(c.CPU0.MSPLIM, 0x20001000)
	c.CPU0.MSP = 0x20002000
	c.CPU0.IPSR = 0
	c.inCPU = true
	c.core = 0
	defer func() { c.inCPU = false }()

	c.CPU0.Exception(15)

	if c.CPU0.IPSR != 6 {
		t.Fatalf("IPSR = %d, want UsageFault 6", c.CPU0.IPSR)
	}
	if c.ppb[0].cfsr&(1<<20) == 0 {
		t.Fatalf("CFSR = %#x, want UFSR.STKOF", c.ppb[0].cfsr)
	}
	if c.CPU0.PSP != 0x20001000 {
		t.Fatalf("PSP = %#x, want the limit 0x20001000", c.CPU0.PSP)
	}
	if c.CPU0.R[15] != 0x20000200 {
		t.Fatalf("PC = %#x, want UsageFault handler", c.CPU0.R[15])
	}
	// No part of the abandoned process frame may be written below the limit.
	for _, off := range []uint32{0xFE0, 0xFE4, 0xFF0, 0xFFC} {
		if got := binary.LittleEndian.Uint32(c.SRAM[off:]); got != 0 {
			t.Fatalf("frame word at %#x = %#x, want untouched", 0x20000000+off, got)
		}
	}
	// The UsageFault frame was stacked on MSP, not on the overflowed PSP.
	if c.CPU0.MSP != 0x20001FE0 {
		t.Fatalf("MSP = %#x, want the UsageFault frame at 0x20001fe0", c.CPU0.MSP)
	}
}
