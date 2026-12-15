package rp2350

import "testing"

func TestConfigureFlashSize(t *testing.T) {
	c := New()
	if err := c.ConfigureFlash(4 << 20); err != nil {
		t.Fatal(err)
	}
	if c.FlashSize() != 4<<20 {
		t.Fatalf("flash size = %d, want 4 MiB", c.FlashSize())
	}
	// FLASH_DEVINFO CS0 size code for 4 MiB is 10 (4 KiB << 10).
	if got := c.Read16(bootramBase + bootramFlashDevinfo); got != uint16(10)<<8 {
		t.Fatalf("FLASH_DEVINFO = %#x, want %#x", got, uint16(10)<<8)
	}
	if got := flashJEDEC(c.FlashSize()); got[2] != byte(22) {
		t.Fatalf("JEDEC capacity = %#x, want 0x16", got[2])
	}
	// The top of the configured flash is readable; one byte past is not.
	if err := c.LoadSegment(FlashBase+4<<20-4, []byte{1, 2, 3, 4}); err != nil {
		t.Fatal(err)
	}
	if got := c.Read32(FlashBase + 4<<20 - 4); got != 0x04030201 {
		t.Fatalf("top word = %#x", got)
	}
	if _, ok := c.Peek8(FlashBase + 4<<20); ok {
		t.Fatal("Peek8 read past a 4 MiB flash")
	}
	if err := c.LoadSegment(FlashBase+4<<20-1, []byte{1, 2}); err == nil {
		t.Fatal("LoadSegment accepted a segment past the configured flash")
	}
	if _, ok := c.flashIndex(FlashBase+4<<20, 1); ok {
		t.Fatal("flashIndex mapped past a 4 MiB flash")
	}
	// The XIP aliases share the configured bound.
	if _, ok := c.flashAliasIndex(XIPNoCacheBase+4<<20, 1); ok {
		t.Fatal("no-cache alias mapped past a 4 MiB flash")
	}
	if _, ok := c.flashAliasIndex(XIPNoTranslateBase+4<<20, 1); ok {
		t.Fatal("no-translate alias mapped past a 4 MiB flash")
	}
}

func TestConfigureFlash32MiB(t *testing.T) {
	c := New()
	if err := c.ConfigureFlash(32 << 20); err != nil {
		t.Fatal(err)
	}
	if c.FlashSize() != 32<<20 || c.flashCS0Size() != 16<<20 || c.flashCS1Size() != 16<<20 {
		t.Fatalf("sizes: total=%d cs0=%d cs1=%d", c.FlashSize(), c.flashCS0Size(), c.flashCS1Size())
	}
	// FLASH_DEVINFO reports 16 MiB on both CS0 and CS1.
	wantInfo := uint16(12)<<8 | uint16(12)<<12
	if got := c.Read16(bootramBase + bootramFlashDevinfo); got != wantInfo {
		t.Fatalf("FLASH_DEVINFO = %#x, want %#x", got, wantInfo)
	}
	// PSRAM on CS1 is rejected because the upper flash half owns CS1.
	c.ConfigurePSRAM(8<<20, 4, 8)
	if c.PSRAMSize() != 0 || c.PSRAM != nil {
		t.Fatalf("PSRAM attached on a 32 MiB flash: size=%d", c.PSRAMSize())
	}
	// Upper half is CS1: cached, uncached and untranslated views all read it.
	const off = 0x1234
	want := []byte{0x11, 0x22, 0x33, 0x44}
	if err := c.LoadSegment(PSRAMBase+off, want); err != nil {
		t.Fatal(err)
	}
	for _, base := range []uint32{PSRAMBase, PSRAMNoCacheBase, PSRAMNoXlateBase} {
		if got := c.Read32(base + off); got != 0x44332211 {
			t.Fatalf("CS1 flash alias %#x read %#x", base, got)
		}
	}
	// The lower half still maps CS0.
	if err := c.LoadSegment(FlashBase+0x100, []byte{0xaa}); err != nil {
		t.Fatal(err)
	}
	if got := c.Read8(FlashBase + 0x100); got != 0xaa {
		t.Fatalf("CS0 byte = %#x", got)
	}
	if _, ok := c.Peek8(PSRAMBase + 16<<20); ok {
		t.Fatal("Peek8 read past the CS1 16 MiB window")
	}
	// Both JEDEC chip-select probes report 16 MiB parts.
	if got := flashJEDEC(c.flashCS0Size()); got[2] != 0x18 {
		t.Fatalf("CS0 JEDEC = %#x", got[2])
	}
	if got := flashJEDEC(c.flashCS1Size()); got[2] != 0x18 {
		t.Fatalf("CS1 JEDEC = %#x", got[2])
	}
	// A host-loaded segment can span the 16 MiB CS0/CS1 boundary.
	span := []byte{0xa1, 0xa2, 0xa3, 0xa4}
	if err := c.LoadSegment(FlashBase+16<<20-2, span); err != nil {
		t.Fatal(err)
	}
	if got := c.Read16(FlashBase + 16<<20 - 2); got != 0xa2a1 {
		t.Fatalf("CS0 end of spanning segment = %#x", got)
	}
	if got := c.Read16(PSRAMBase); got != 0xa4a3 {
		t.Fatalf("CS1 start of spanning segment = %#x", got)
	}
}

func TestFlash16MiBRejectsCS1FlashSegment(t *testing.T) {
	c := New()
	if err := c.ValidateSegment(PSRAMBase, []byte{1, 2, 3, 4}); err == nil {
		t.Fatal("16 MiB chip accepted a CS1 flash segment without PSRAM")
	}
}

func TestConfigureFlashRejectsInvalidSizes(t *testing.T) {
	c := New()
	for _, size := range []uint32{1024, 4096, 3 << 20, 64 << 20} {
		if err := c.ConfigureFlash(size); err == nil {
			t.Fatalf("ConfigureFlash(%d) was accepted", size)
		}
	}
	if c.FlashSize() != FlashSize {
		t.Fatalf("rejected ConfigureFlash changed the flash size to %d", c.FlashSize())
	}
	if err := c.ConfigureFlash(0); err != nil {
		t.Fatal(err)
	}
	if c.FlashSize() != FlashSize {
		t.Fatalf("ConfigureFlash(0) = %d, want default %d", c.FlashSize(), FlashSize)
	}
}

func TestSnapshotValidatesConfiguredFlashSize(t *testing.T) {
	small := New()
	if err := small.ConfigureFlash(4 << 20); err != nil {
		t.Fatal(err)
	}
	snap := small.Snapshot()
	small2 := New()
	if err := small2.ConfigureFlash(4 << 20); err != nil {
		t.Fatal(err)
	}
	if err := small2.Validate(snap); err != nil {
		t.Fatal(err)
	}
	large := New()
	if err := large.Validate(snap); err == nil {
		t.Fatal("a 4 MiB snapshot validated against a 16 MiB flash")
	}
}
