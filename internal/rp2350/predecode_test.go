package rp2350

import "testing"

// TestPredecodeSelfModifyingSRAM rewrites an instruction through the bus after
// it has been fetched. The cache must drop the stale entry, which is the
// pattern used by TinyGo's runtime and by flash-resident loaders that copy a
// routine into SRAM and jump into it.
func TestPredecodeSelfModifyingSRAM(t *testing.T) {
	c := New()
	c.CPU1.Parked = true
	c.CPU0.R[13] = SRAMBase + 0x1000
	c.Write16(SRAMBase, 0x2001)   // movs r0, #1
	c.Write16(SRAMBase+2, 0xE7FE) // b .
	c.CPU0.R[15] = SRAMBase
	c.Step()
	if c.CPU0.R[0] != 1 {
		t.Fatalf("r0 = %d before rewrite, want 1", c.CPU0.R[0])
	}

	c.Write16(SRAMBase, 0x2002) // movs r0, #2
	c.CPU0.R[15] = SRAMBase
	c.Step()
	if c.CPU0.R[0] != 2 {
		t.Fatalf("r0 = %d after rewrite, want 2 (stale predecode entry)", c.CPU0.R[0])
	}
}

// TestPredecodeDebuggerPoke patches flash through the debugger path after it
// has been executed; the predecode cache must be invalidated like any other
// flash write.
func TestPredecodeDebuggerPoke(t *testing.T) {
	c := New()
	c.CPU1.Parked = true
	if err := c.LoadSegment(FlashBase, []byte{0x03, 0x20, 0xFE, 0xE7}); err != nil {
		t.Fatal(err)
	}
	c.CPU0.R[15] = FlashBase
	c.Step()
	if c.CPU0.R[0] != 3 {
		t.Fatalf("r0 = %d, want 3", c.CPU0.R[0])
	}

	if !c.PokeFlash(FlashBase, 0x04) { // movs r0, #4
		t.Fatal("PokeFlash rejected the XIP address")
	}
	c.CPU0.R[15] = FlashBase
	c.Step()
	if c.CPU0.R[0] != 4 {
		t.Fatalf("r0 = %d after debugger poke, want 4 (stale predecode entry)", c.CPU0.R[0])
	}
}

// TestPredecodeFlashUpdate loads code, runs it, then reloads flash with new
// code at the same address. A generation bump must invalidate both cores.
func TestPredecodeFlashUpdate(t *testing.T) {
	c := New()
	c.CPU1.Parked = true
	if err := c.LoadSegment(FlashBase, []byte{0x03, 0x20, 0xFE, 0xE7}); err != nil {
		t.Fatal(err)
	}
	c.CPU0.R[15] = FlashBase
	c.Step()
	if c.CPU0.R[0] != 3 {
		t.Fatalf("r0 = %d, want 3", c.CPU0.R[0])
	}

	c.LoadFlashImage([]byte{0x04, 0x20})
	c.CPU0.R[15] = FlashBase
	c.Step()
	if c.CPU0.R[0] != 4 {
		t.Fatalf("r0 = %d after flash reload, want 4 (stale predecode entry)", c.CPU0.R[0])
	}
}

// TestPredecodePSRAMDataStoreKeepsCache checks ordinary PSRAM RAM traffic does
// not flush instructions cached from code pages, while a code-page store does.
func TestPredecodePSRAMDataStoreKeepsCache(t *testing.T) {
	c := New()
	c.CPU1.Parked = true
	c.ConfigurePSRAM(1<<20, 0, 8)
	c.Write32(xipBase, xipCtrlWritableM1)
	c.Write16(PSRAMNoXlateBase, 0xBF00) // nop
	c.CPU0.R[15] = PSRAMBase
	c.Step()
	if !c.psramCodeTouched(0, 2) {
		t.Fatal("fetch did not mark the PSRAM code page")
	}
	gen := c.MemoryGeneration()
	c.Write32(PSRAMNoXlateBase+0x2000, 0x11223344) // data page
	if c.MemoryGeneration() != gen {
		t.Fatal("data-page store flushed the predecode cache")
	}
	c.Write32(PSRAMNoXlateBase, 0x11223344) // code page
	if c.MemoryGeneration() == gen {
		t.Fatal("code-page store did not flush the predecode cache")
	}
}

// TestPredecodePSRAMWideInstructionMarksBothPages checks a Thumb-2 fetch that
// straddles a page boundary marks the second page as well.
func TestPredecodePSRAMWideInstructionMarksBothPages(t *testing.T) {
	c := New()
	c.CPU1.Parked = true
	c.ConfigurePSRAM(1<<20, 0, 8)
	c.Write32(xipBase, xipCtrlWritableM1)
	c.Write16(PSRAMNoXlateBase+0xFFE, 0xF000)
	c.Write16(PSRAMNoXlateBase+0x1000, 0x0000)
	c.CPU0.R[15] = PSRAMBase + 0xFFE
	c.Step()
	if !c.psramCodeTouched(0xFFE, 2) || !c.psramCodeTouched(0x1000, 2) {
		t.Fatalf("wide fetch pages: %v %v",
			c.psramCodeTouched(0xFFE, 2), c.psramCodeTouched(0x1000, 2))
	}
}
