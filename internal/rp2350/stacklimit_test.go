package rp2350

import (
	"encoding/binary"
	"testing"
)

func TestStackLimitRaisesUsageFault(t *testing.T) {
	c := New()
	c.CPU1.Parked = true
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
