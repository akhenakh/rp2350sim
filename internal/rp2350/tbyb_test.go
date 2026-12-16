package rp2350

import "testing"

func buildTBYBFlash(t *testing.T, versionA, versionB uint16, tbybA, tbybB bool) []byte {
	t.Helper()
	flash := make([]byte, FlashSize)
	for i := range flash {
		flash[i] = 0xff
	}
	const (
		sectorA = 0x20
		sectorB = 0x30
		sectors = 0x10
	)
	entries := []tableEntry{
		{first: sectorA, last: sectorA + sectors - 1, perms: 0x3f, flags: picobinFlagHasName, name: "slot-a"},
		{first: sectorB, last: sectorB + sectors - 1, perms: 0x3f, flags: picobinFlagHasName | 1<<1, name: "slot-b"},
	}
	item := partitionTableItemWords(0xfc008000, entries)
	copy(flash[0:], picobinBlockBytes(item, 0))
	place := func(sector uint32, version uint16, tbyb bool, sp, pc uint32) {
		off := int(sector) * 4096
		putPicobinWords(flash, off, sp, pc)
		words := imageDefItemWords(version, 0)
		if tbyb {
			words[0] |= picobinImageExeTBYB << 16
		}
		copy(flash[off+0x100:], picobinBlockBytes(words, 0))
	}
	place(sectorA, versionA, tbybA, 0x20001000, 0x10001201)
	place(sectorB, versionB, tbybB, 0x20002000, 0x10003401)
	return flash
}

func TestTBYBSelectionAndBootInfo(t *testing.T) {
	flash := buildTBYBFlash(t, 1, 2, false, true)
	pt, ok := ParsePicoPartitionTable(flash)
	if !ok || len(pt.Partitions) != 2 {
		t.Fatalf("partition table = %+v ok=%v", pt, ok)
	}
	if def := ParsePicoImageDef(flash[int(pt.Partitions[1].Offset()):]); !def.Executable || !def.TBYB {
		t.Fatalf("slot B image def = %+v, want executable TBYB", def)
	}
	if def := ParsePicoImageDef(flash[int(pt.Partitions[0].Offset()):]); !def.Executable || def.TBYB {
		t.Fatalf("slot A image def = %+v, want non-TBYB", def)
	}
	// Normal boot prefers the non-TBYB image even though B has the higher version.
	c := New()
	copy(c.Flash, flash)
	c.Boot()
	if _, idx := c.Partition(); idx != 0 {
		t.Fatalf("normal boot partition = %d, want A", idx)
	}
	if c.bootTBYB || c.wd.running {
		t.Fatalf("non-TBYB boot left TBYB state: pending=%v wd=%v", c.bootTBYB, c.wd.running)
	}

	// Pick A/B with and without a flash-update window base.
	cpu := c.CPU0
	work := uint32(SRAMBase + 0x800)
	bOff := pt.Partitions[1].Offset()
	cpu.R[0], cpu.R[1], cpu.R[2], cpu.R[3] = work, 0xc00, 0, 0
	c.rom.stubPickABPartition(c, cpu)
	if cpu.R[0] != 0 {
		t.Fatalf("pick_ab normal = %d, want A", cpu.R[0])
	}
	cpu.R[3] = bOff
	c.rom.stubPickABPartition(c, cpu)
	if cpu.R[0] != 1 {
		t.Fatalf("pick_ab update base = %d, want B", cpu.R[0])
	}

	// A flash-update reboot prefers B even though B is TBYB. The next normal
	// boot (e.g. watchdog timeout without explicit_buy) returns to A.
	cpu.R[0], cpu.R[1], cpu.R[2], cpu.R[3] = 4, 0, bOff, 0
	c.rom.stubReboot(c, cpu)
	c.Boot()
	if _, idx := c.Partition(); idx != 1 {
		t.Fatalf("flash-update boot partition = %d, want B", idx)
	}
	if !c.bootTBYB || !c.wd.running {
		t.Fatalf("TBYB boot armed=%v wd=%v", c.bootTBYB, c.wd.running)
	}
	c.bootType = 4
	out := uint32(SRAMBase + 0x100)
	cpu.R[0], cpu.R[1], cpu.R[2] = out, 5, sysInfoBootInfo
	c.rom.stubGetSysInfo(c, cpu)
	bootWord := c.Read32(out + 4)
	if (bootWord>>16)&0xff != 1 || (bootWord>>24)&0xff != 0x01 {
		t.Fatalf("boot info word = %#x, want partition 1 with buy pending", bootWord)
	}
	// Watchdog expiry resets without buying; normal selection returns to A.
	c.wd.tick(c.NowMicros() + wdTBYBTimeout)
	c.Step()
	if _, idx := c.Partition(); idx != 0 {
		t.Fatalf("rollback boot partition = %d, want A", idx)
	}
	if c.bootTBYB {
		t.Fatal("rollback boot still reports TBYB pending")
	}
}

func TestPartitionImageDefClosedBeyondFirst4K(t *testing.T) {
	flash := make([]byte, FlashSize)
	for i := range flash {
		flash[i] = 0xff
	}
	const sectorA = 0x20
	const partOff = int(sectorA) * 4096
	entries := []tableEntry{
		{first: sectorA, last: sectorA + 7, perms: 0x3f, flags: picobinFlagHasName, name: "slot-a"},
	}
	copy(flash[0:], picobinBlockBytes(partitionTableItemWords(0xfc008000, entries), 0))
	// Mirror a Pico SDK image: the IMAGE_DEF block starts in the first 4 KiB
	// and the closing ignored block lives at the end of the image, beyond it.
	const start = 0x100
	const end = 0x2800
	startBlock := picobinBlockBytes(imageDefItemWords(1, 0), int32(end-start))
	endBlock := picobinBlockBytes(nil, int32(start-end))
	copy(flash[partOff+start:], startBlock)
	copy(flash[partOff+end:], endBlock)
	table := ParsePartitionTable(flash)
	if table == nil || len(table.Entries) != 1 || !table.Entries[0].Bootable() || table.Entries[0].Version != 1<<16 {
		t.Fatalf("partition image def beyond 4K not parsed: %+v", table)
	}
	if got := table.BootPartition(-1); got != 0 {
		t.Fatalf("boot partition = %d, want 0", got)
	}
}

func TestExplicitBuyCommitsTBYB(t *testing.T) {
	flash := buildTBYBFlash(t, 1, 2, false, true)
	pt, _ := ParsePicoPartitionTable(flash)
	bOff := pt.Partitions[1].Offset()
	aOff := pt.Partitions[0].Offset()
	c := New()
	copy(c.Flash, flash)
	c.Boot()
	cpu := c.CPU0
	cpu.R[0], cpu.R[1], cpu.R[2], cpu.R[3] = 4, 0, bOff, 0
	c.rom.stubReboot(c, cpu)
	c.Boot()
	if !c.bootTBYB || !c.wd.running {
		t.Fatalf("TBYB boot not armed: pending=%v wd=%v", c.bootTBYB, c.wd.running)
	}
	// Bad buffer parameters are rejected before touching flash.
	cpu.R[0], cpu.R[1] = uint32(SRAMBase+0x800), 2048
	c.rom.stubExplicitBuy(c, cpu)
	if cpu.R[0] != bootromErrInsufficientResources {
		t.Fatalf("short explicit_buy buffer = %#x", cpu.R[0])
	}
	cpu.R[0], cpu.R[1] = uint32(SRAMBase+0x800), 4096
	c.rom.stubExplicitBuy(c, cpu)
	if cpu.R[0] != bootromOK {
		t.Fatalf("explicit_buy = %d", int32(cpu.R[0]))
	}
	def := ParsePicoImageDef(c.Flash[int(bOff):])
	if !def.Executable || def.TBYB {
		t.Fatalf("slot B after buy = %+v, want cleared TBYB", def)
	}
	for i := uint32(0); i < 4096; i++ {
		if c.Flash[int(aOff)+int(i)] != 0xff {
			t.Fatalf("slot A first sector byte %d = %#x, want erased", i, c.Flash[int(aOff)+int(i)])
		}
	}
	if c.bootTBYB || c.wd.running {
		t.Fatalf("buy did not release TBYB watchdog/state: pending=%v wd=%v", c.bootTBYB, c.wd.running)
	}
	// B remains bootable without the preference on the next normal boot.
	c.Boot()
	if _, idx := c.Partition(); idx != 1 {
		t.Fatalf("post-buy normal boot partition = %d, want B", idx)
	}
	if c.bootTBYB || c.wd.running {
		t.Fatalf("post-buy boot still TBYB: pending=%v wd=%v", c.bootTBYB, c.wd.running)
	}
}
