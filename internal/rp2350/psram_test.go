package rp2350

import "testing"

func TestPSRAMWindowWriteGateAndLatency(t *testing.T) {
	c := New()
	c.ConfigurePSRAM(8*1024*1024, 5, 8)

	// Window 1 is read-only until XIP_CTRL.WRITABLE_M1 is set: the write is
	// dropped but still costs an external access.
	before := c.Cycles
	c.Write32(PSRAMBase, 0xdeadbeef)
	if got := c.Cycles - before; got != 5 {
		t.Fatalf("read-only write cost = %d cycles, want 5", got)
	}
	if v := c.Read32(PSRAMBase); v != 0 {
		t.Fatalf("read-only window stored %#x", v)
	}

	c.Write32(xipBase, xipCtrlWritableM1)
	before = c.Cycles
	c.Write32(PSRAMBase, 0xdeadbeef)
	if got := c.Cycles - before; got != 5 {
		t.Fatalf("write cost = %d cycles, want 5", got)
	}
	before = c.Cycles
	if v := c.Read32(PSRAMNoCacheBase); v != 0xdeadbeef {
		t.Fatalf("uncached read = %#x, want 0xdeadbeef", v)
	}
	if got := c.Cycles - before; got != 5 {
		t.Fatalf("read cost = %d cycles, want 5", got)
	}
	if v := c.Read32(PSRAMMaintBase); v != 0 {
		t.Fatalf("maintenance read = %#x, want 0", v)
	}
	if v := c.Read32(PSRAMNoXlateBase); v != 0xdeadbeef {
		t.Fatalf("no-translate read = %#x, want 0xdeadbeef", v)
	}
}

// A ranged cache-maintenance sweep inside the PSRAM maintenance window must
// not alias the data array: the window carries cache operations, so writes are
// no-ops and reads are not data.
func TestPSRAMMaintenanceWindowDoesNotAliasData(t *testing.T) {
	c := New()
	c.ConfigurePSRAM(8*1024*1024, 0, 8)
	c.Write32(xipBase, xipCtrlWritableM1)
	c.Write32(PSRAMBase, 0xdeadbeef)

	c.Write32(PSRAMMaintBase, 0)
	c.Write32(PSRAMMaintBase+0x4000, 0xffffffff)

	if got := c.Read32(PSRAMBase); got != 0xdeadbeef {
		t.Fatalf("maintenance write corrupted PSRAM: %#x", got)
	}
	if got := c.Read32(PSRAMMaintBase); got != 0 {
		t.Fatalf("maintenance read = %#x, want 0", got)
	}
	if len(c.Unhandled) != 0 {
		t.Fatalf("maintenance window reported unhandled accesses: %v", c.Unhandled)
	}
}

func TestPSRAMSizeLimitAndDevinfo(t *testing.T) {
	c := New()
	c.ConfigurePSRAM(2*1024*1024, 0, 19)
	if got := c.PSRAMSize(); got != 2*1024*1024 {
		t.Fatalf("size = %d", got)
	}
	devinfo := c.Read16(bootramBase + bootramFlashDevinfo)
	if want := uint16(9)<<12 | 12<<8 | 19; devinfo != want {
		t.Fatalf("FLASH_DEVINFO = %#x, want %#x", devinfo, want)
	}
	c.Write32(xipBase, xipCtrlWritableM1)
	c.Write32(PSRAMBase+2*1024*1024, 1)
	if c.Unhandled[PSRAMBase+2*1024*1024] == 0 {
		t.Fatal("an access past the configured size was not reported")
	}

	c.ConfigurePSRAM(0, 0, 0)
	if got := c.Read16(bootramBase + bootramFlashDevinfo); got != 12<<8 {
		t.Fatalf("devinfo without PSRAM = %#x, want default CS0 size", got)
	}
}

func TestQMIProvidesPSRAMID(t *testing.T) {
	c := New()
	c.ConfigurePSRAM(8*1024*1024, 0, 8)

	c.Write32(qmiBase, 1|1<<7) // DIRECT_CSR.EN | AUTO_CS1N
	if v := c.Read32(qmiBase); v&(1<<1) != 0 {
		t.Fatalf("DIRECT_CSR reports busy: %#x", v)
	}
	c.Write32(qmiBase+4, 0x9f)
	for range 7 {
		c.Write32(qmiBase+4, 0xff)
	}
	var got [8]byte
	for i := range got {
		got[i] = byte(c.Read32(qmiBase + 8))
	}
	if got[5] != psramIDKGD || got[6] != psramIDEID {
		t.Fatalf("JEDEC ID = % x, want KGD %#x EID %#x", got, psramIDKGD, psramIDEID)
	}
	if v := c.Read32(qmiBase); v&(1<<16) == 0 {
		t.Fatalf("DIRECT_CSR should be RXEMPTY after the queue drains: %#x", v)
	}
}

func TestXIPCacheMaintenanceIsNoOp(t *testing.T) {
	c := New()
	// The SDK's cache clean-all writes the set/way sweep at this address.
	const sweep = XIPNoTranslateBase - 16*1024
	c.Write8(sweep, 0)
	const reserved = XIPMaintenanceBase + 0x02000000 + 0x1234
	c.Write8(reserved, 0)
	if len(c.Unhandled) != 0 {
		t.Fatalf("maintenance window reported unhandled accesses: %v", c.Unhandled)
	}
	if v := c.Read32(reserved); v != 0 {
		t.Fatalf("maintenance read = %#x", v)
	}
}

// ATRANS5 with a 4 MiB aperture at device offset 0 maps 0x11400000 to PSRAM 0,
// while a different pane (ATRANS4) keeps its own mapping.
func TestPSRAMATRANSTranslation(t *testing.T) {
	c := New()
	c.ConfigurePSRAM(8*1024*1024, 0, 8)
	c.Write32(xipBase, xipCtrlWritableM1)

	c.Write32(qmiBase+0x48, 0x04000000) // ATRANS5: SIZE 4 MiB, BASE 0
	c.Write32(qmiBase+0x44, 0x04000400) // ATRANS4: SIZE 4 MiB, BASE 4 MiB

	c.Write32(PSRAMBase+0x400000, 0xdeadbeef) // 0x11400000 -> PSRAM[0]
	if v := c.Read32(PSRAMNoXlateBase); v != 0xdeadbeef {
		t.Fatalf("0x11400000 translated to PSRAM[%#x], want 0", v)
	}
	if v := c.Read32(PSRAMBase); v != 0 {
		t.Fatalf("pane 0 aliased the pane 1 write: %#x", v)
	}
	if v := c.Read32(PSRAMNoXlateBase + 0x400000); v != 0 {
		t.Fatalf("device offset 4 MiB = %#x, want 0", v)
	}
}

// An access past ATRANSx.SIZE is a bus error, i.e. an unhandled access.
func TestPSRAMATRANSApertureBound(t *testing.T) {
	c := New()
	c.ConfigurePSRAM(8*1024*1024, 0, 8)
	c.Write32(xipBase, xipCtrlWritableM1)
	c.Write32(qmiBase+0x44, 0x00010000) // ATRANS4: SIZE 1 page, BASE 0

	c.Write32(PSRAMBase, 0x12345678)
	if v := c.Read32(PSRAMBase); v != 0x12345678 {
		t.Fatalf("in-aperture read = %#x, want 0x12345678", v)
	}
	if v := c.Read32(PSRAMBase + 0x1000); v != 0 {
		t.Fatalf("read past the aperture = %#x, want 0", v)
	}
	if c.Unhandled[PSRAMBase+0x1000] == 0 {
		t.Fatal("read past ATRANS4.SIZE was not reported unhandled")
	}
}

// ATRANS4 BASE selects the device page the pane starts at.
func TestPSRAMATRANSBaseOffset(t *testing.T) {
	c := New()
	c.ConfigurePSRAM(8*1024*1024, 0, 8)
	c.Write32(xipBase, xipCtrlWritableM1)
	c.Write32(qmiBase+0x44, 0x04000400) // ATRANS4: SIZE 4 MiB, BASE 4 MiB

	c.Write32(PSRAMNoXlateBase+0x400000, 0xa5a5a5a5)
	if v := c.Read32(PSRAMBase); v != 0xa5a5a5a5 {
		t.Fatalf("0x11000000 = %#x, want 0xa5a5a5a5", v)
	}
	if v := c.Read32(PSRAMNoXlateBase); v != 0 {
		t.Fatalf("device offset 0 = %#x, want 0", v)
	}
}

// Reset configures an identity mapping for both QMI windows.
func TestPSRAMATRANSResetIsIdentity(t *testing.T) {
	c := New()
	c.ConfigurePSRAM(8*1024*1024, 0, 8)
	c.Write32(xipBase, xipCtrlWritableM1)

	c.Write32(PSRAMNoXlateBase, 0x11111111)
	c.Write32(PSRAMNoXlateBase+0x400000, 0x22222222)
	if v := c.Read32(PSRAMBase); v != 0x11111111 {
		t.Fatalf("0x11000000 = %#x, want PSRAM[0]", v)
	}
	if v := c.Read32(PSRAMBase + 0x400000); v != 0x22222222 {
		t.Fatalf("0x11400000 = %#x, want PSRAM[4 MiB]", v)
	}
}

// Direct mode completes transfers instantly: TXEMPTY is set and BUSY clear as
// soon as the command byte is accepted.
func TestQMIDirectTXEMPTY(t *testing.T) {
	c := New()
	c.ConfigurePSRAM(8*1024*1024, 0, 8)

	c.Write32(qmiBase, 1|1<<7) // DIRECT_CSR.EN | AUTO_CS1N
	v := c.Read32(qmiBase)
	if v&1 == 0 {
		t.Fatalf("DIRECT_CSR cleared EN: %#x", v)
	}
	if v&(1<<1) != 0 {
		t.Fatalf("DIRECT_CSR reports busy: %#x", v)
	}
	if v&(1<<11) == 0 {
		t.Fatalf("DIRECT_CSR should be TXEMPTY: %#x", v)
	}
	if v&(1<<16) == 0 {
		t.Fatalf("DIRECT_CSR should be RXEMPTY: %#x", v)
	}
}

// TestQMIIDRestartsAfterCSDeassert checks a partial JEDEC ID transfer does not
// leak its byte index into the next command when ASSERT_CS is released.
func TestQMIIDRestartsAfterCSDeassert(t *testing.T) {
	c := New()
	c.ConfigurePSRAM(8*1024*1024, 0, 8)
	drain := func(n int) [8]byte {
		var got [8]byte
		for i := range n {
			got[i] = byte(c.Read32(qmiBase + 8))
		}
		return got
	}
	c.Write32(qmiBase, 1|1<<2) // EN | ASSERT_CS0N
	c.Write32(qmiBase+4, 0x9F)
	for range 3 {
		c.Write32(qmiBase+4, 0xFF)
	}
	drain(4)
	c.Write32(qmiBase, 1)      // release CS0
	c.Write32(qmiBase, 1|1<<2) // assert it again
	c.Write32(qmiBase+4, 0x9F)
	for range 2 {
		c.Write32(qmiBase+4, 0xFF)
	}
	got := drain(3)
	if got != [8]byte{0xEF, 0x40, 0x18} {
		t.Fatalf("ID after CS deassert = % x", got[:3])
	}
}

// TestQMIIDRestartsAfterAutoCS checks AUTO_CS transfers also end after the
// eight-byte JEDEC ID, so a later read starts at byte zero.
func TestQMIIDRestartsAfterAutoCS(t *testing.T) {
	c := New()
	c.ConfigurePSRAM(8*1024*1024, 0, 8)
	read := func() [8]byte {
		c.Write32(qmiBase+4, 0x9F)
		for range 7 {
			c.Write32(qmiBase+4, 0xFF)
		}
		var got [8]byte
		for i := range got {
			got[i] = byte(c.Read32(qmiBase + 8))
		}
		return got
	}
	c.Write32(qmiBase, 1|1<<7) // EN | AUTO_CS1N
	first := read()
	second := read()
	if first != second {
		t.Fatalf("AUTO_CS ID reads differ: % x vs % x", first, second)
	}
	if second[5] != psramIDKGD || second[6] != psramIDEID {
		t.Fatalf("second AUTO_CS ID = % x", second)
	}
}
