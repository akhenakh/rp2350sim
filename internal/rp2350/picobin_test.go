package rp2350

import (
	"encoding/binary"
	"testing"
)

func putPicobinWords(b []byte, off int, words ...uint32) {
	for i, w := range words {
		binary.LittleEndian.PutUint32(b[off+i*4:], w)
	}
}

func picobinBlockBytes(itemWords []uint32, nextRel int32) []byte {
	b := make([]byte, 0, (len(itemWords)+4)*4)
	appendWord := func(w uint32) {
		var buf [4]byte
		binary.LittleEndian.PutUint32(buf[:], w)
		b = append(b, buf[:]...)
	}
	appendWord(picobinBlockMarkerStart)
	for _, w := range itemWords {
		appendWord(w)
	}
	appendWord(0xff | uint32(len(itemWords))<<8)
	appendWord(uint32(nextRel))
	appendWord(picobinBlockMarkerEnd)
	return b
}

func imageDefItemWords(major, minor uint16) []uint32 {
	flags := uint32(picobinImageExe) | uint32(picobinSecurityS)<<4 | uint32(picobinCPUArm)<<8 | uint32(picobinChipRP2350)<<12
	words := []uint32{(1 << 8) | picobinItemImageType | flags<<16}
	// VERSION item: header type 0x48, size 2 words, major/minor word.
	words = append(words, (2<<8)|picobinItemVersion, uint32(major)<<16|uint32(minor))
	return words
}

func packNameWords(name string) []uint32 {
	b := make([]byte, ((1+len(name)+3)/4)*4)
	b[0] = byte(len(name))
	copy(b[1:], name)
	words := make([]uint32, len(b)/4)
	for i := range words {
		words[i] = binary.LittleEndian.Uint32(b[i*4:])
	}
	return words
}

type tableEntry struct {
	first, last uint32
	perms       uint32
	flags       uint32
	id          uint64
	extra       []uint32
	name        string
}

func partitionTableItemWords(unpartitioned uint32, entries []tableEntry) []uint32 {
	var data []uint32
	for _, e := range entries {
		loc := (e.perms << 26) | (e.first & 0x1fff) | ((e.last & 0x1fff) << 13)
		fl := (e.perms << 26) | (e.flags & 0x03ffffff)
		data = append(data, loc, fl)
		if e.flags&picobinFlagHasID != 0 {
			data = append(data, uint32(e.id), uint32(e.id>>32))
		}
		data = append(data, e.extra...)
		if e.flags&picobinFlagHasName != 0 {
			data = append(data, packNameWords(e.name)...)
		}
	}
	size := 2 + len(data)
	header := uint32(picobinItemPartitionTable) | uint32(size)<<8 | uint32(len(entries))<<24
	return append([]uint32{header, unpartitioned}, data...)
}

func buildRealTableFlash(t *testing.T, versionA, versionB uint16, updateSlot int) []byte {
	t.Helper()
	flash := make([]byte, FlashSize)
	for i := range flash {
		flash[i] = 0xff
	}
	const (
		sectorA = 0x200
		sectorB = 0x300
		sizeMB  = 0x100
	)
	entries := []tableEntry{
		{first: sectorA, last: sectorA + sizeMB - 1, perms: 0x3f, flags: picobinFlagHasID | picobinFlagHasName, id: 1, name: "Firmware A"},
		{first: sectorB, last: sectorB + sizeMB - 1, perms: 0x3f, flags: picobinFlagHasID | picobinFlagHasName | 1<<1, id: 2, name: "Firmware B"},
	}
	item := partitionTableItemWords(0xfc008000, entries)
	block := picobinBlockBytes(item, 0)
	copy(flash[0:], block)

	// Executable images: vector table at the partition start and a minimal
	// IMAGE_DEF block in its first 4 KiB.
	place := func(sector uint32, version uint16, sp, pc uint32) {
		off := int(sector) * 4096
		putPicobinWords(flash, off, sp, pc)
		def := picobinBlockBytes(imageDefItemWords(version, 0), 0)
		copy(flash[off+0x100:], def)
	}
	place(sectorA, versionA, 0x20001000, 0x10001201)
	place(sectorB, versionB, 0x20002000, 0x10003401)
	_ = updateSlot
	return flash
}

func TestPicoPartitionTableParse(t *testing.T) {
	flash := buildRealTableFlash(t, 2, 5, -1)
	pt, ok := ParsePicoPartitionTable(flash)
	if !ok {
		t.Fatal("no partition table parsed")
	}
	if len(pt.Partitions) != 2 {
		t.Fatalf("partitions = %d", len(pt.Partitions))
	}
	if pt.UnpartitionedFlags != 0xfc008000 {
		t.Fatalf("unpartitioned flags = %#x", pt.UnpartitionedFlags)
	}
	a, b := pt.Partitions[0], pt.Partitions[1]
	if a.Offset() != 0x200000 || a.Size() != 0x100000 || a.Name != "Firmware A" || a.ID != 1 || !a.HasID {
		t.Fatalf("partition A = %+v", a)
	}
	if b.Offset() != 0x300000 || b.Name != "Firmware B" || b.ID != 2 || b.LinkType() != picobinPartLinkTypeA || b.LinkValue() != 0 {
		t.Fatalf("partition B = %+v", b)
	}
	if pt.FindB(0) != 1 || pt.FindB(1) != -1 {
		t.Fatalf("FindB(0)=%d FindB(1)=%d", pt.FindB(0), pt.FindB(1))
	}
	if def := ParsePicoImageDef(flash[0x300000 : 0x300000+picobinSearchWindow]); !def.Executable || def.Version != 5<<16 {
		t.Fatalf("image def = %+v", def)
	}
}

func TestRealPartitionBootSelection(t *testing.T) {
	flash := buildRealTableFlash(t, 2, 5, -1)
	c := New()
	copy(c.Flash, flash)
	if got := ParsePartitionTable(c.Flash); got == nil || len(got.Entries) != 2 {
		t.Fatalf("converted table = %+v", got)
	}
	c.Boot()
	if _, idx := c.Partition(); idx != 1 {
		t.Fatalf("booted partition = %d, want B slot", idx)
	}
	if c.partOffset != 0x300000 || c.partSize != 0x100000 {
		t.Fatalf("partition window = %#x/%#x", c.partOffset, c.partSize)
	}
	if c.BootSP() != 0x20002000 || c.BootEntry() != 0x10003400 {
		t.Fatalf("vector = sp %#x pc %#x", c.BootSP(), c.BootEntry())
	}
	if got := c.Read32(FlashBase + 4); got != 0x10003401 {
		t.Fatalf("translated vector = %#x", got)
	}
	vec, err := BootVector(c.Flash)
	if err != nil || binary.LittleEndian.Uint32(vec[4:]) != 0x10003401 {
		t.Fatalf("BootVector = % x err=%v", vec, err)
	}
}

func readWords(c *Chip, addr uint32, n int) []uint32 {
	out := make([]uint32, n)
	for i := range n {
		out[i] = c.Read32(addr + uint32(i*4))
	}
	return out
}

func TestPartitionTableInfoBootrom(t *testing.T) {
	flash := buildRealTableFlash(t, 2, 5, -1)
	c := New()
	copy(c.Flash, flash)
	c.Boot()
	cpu := c.CPU0
	out := uint32(SRAMBase + 0x100)
	cpu.R[0], cpu.R[1], cpu.R[2] = out, 32, 0x0001|0x0010|0x0020
	c.rom.stubPartitionTableInfo(c, cpu)
	if cpu.R[0] != 12 {
		t.Fatalf("GP ret = %d, want 12 words", cpu.R[0])
	}
	got := readWords(c, out, 12)
	want0 := uint32(0x0001 | 0x0010 | 0x0020)
	if got[0] != want0 {
		t.Fatalf("flags = %#x, want %#x", got[0], want0)
	}
	if got[1] != (2 | 0x100) {
		t.Fatalf("PT_INFO count = %#x", got[1])
	}
	if got[2] != 0xffffe000 || got[3] != 0xfc008000 {
		t.Fatalf("unpartitioned = %#x/%#x", got[2], got[3])
	}
	// Partition 0: location/flags + 64-bit ID.
	if got[4] != ((0x3f<<26)|0x200|(0x2ff<<13)) || got[5] != ((0x3f<<26)|picobinFlagHasID|picobinFlagHasName) {
		t.Fatalf("partition A loc/flags = %#x/%#x", got[4], got[5])
	}
	if got[6] != 1 || got[7] != 0 {
		t.Fatalf("partition A id = %#x/%#x", got[6], got[7])
	}

	// Single partition, family IDs and name.
	req := uint32(0x8000|0x0040|0x0080) | 1<<24
	cpu.R[0], cpu.R[1], cpu.R[2] = out, 16, req
	c.rom.stubPartitionTableInfo(c, cpu)
	if cpu.R[0] != 4 { // flags + 3 words of name B ("Firmware B" = 10 chars -> 3 words)
		t.Fatalf("single name ret = %d", cpu.R[0])
	}
	got = readWords(c, out, 4)
	nameWords := packNameWords("Firmware B")
	wantSingle := append([]uint32{0x8000 | 0x0040 | 0x0080}, nameWords...)
	for i, w := range wantSingle {
		if got[i] != w {
			t.Fatalf("single word[%d] = %#x, want %#x", i, got[i], w)
		}
	}

	// get_b_partition and pick_ab_partition.
	cpu.R[0] = 0
	c.rom.stubGetBPartition(c, cpu)
	if cpu.R[0] != 1 {
		t.Fatalf("get_b_partition = %d", cpu.R[0])
	}
	cpu.R[0] = 1
	c.rom.stubGetBPartition(c, cpu)
	if cpu.R[0] != bootromErrNotFound {
		t.Fatalf("get_b_partition(A=B) = %#x", cpu.R[0])
	}
	cpu.R[0], cpu.R[1], cpu.R[2], cpu.R[3] = uint32(SRAMBase+0x400), 0x1000, 0, 0
	c.rom.stubPickABPartition(c, cpu)
	if cpu.R[0] != 1 {
		t.Fatalf("pick_ab highest = %d, want 1", cpu.R[0])
	}
	cpu.R[3] = FlashBase + 0x200000
	c.rom.stubPickABPartition(c, cpu)
	if cpu.R[0] != 0 {
		t.Fatalf("pick_ab update A = %d, want 0", cpu.R[0])
	}
}

func TestRealPartitionFlashUpdatePreference(t *testing.T) {
	// A has a higher version, but the flash update writes B and reboot
	// must prefer B for the one-shot boot.
	flash := buildRealTableFlash(t, 5, 3, 1)
	c := New()
	copy(c.Flash, flash)
	c.Boot()
	if _, idx := c.Partition(); idx != 0 {
		t.Fatalf("normal boot partition = %d, want A", idx)
	}
	cpu := c.CPU0
	cpu.R[0] = 4
	cpu.R[1] = 0
	cpu.R[2] = FlashBase + 0x300000
	cpu.R[3] = 0
	c.rom.stubReboot(c, cpu)
	if c.preferredPartition != 1 {
		t.Fatalf("preferred partition = %d, want 1", c.preferredPartition)
	}
	c.Boot()
	if _, idx := c.Partition(); idx != 1 {
		t.Fatalf("flash-update boot partition = %d, want B", idx)
	}
	c.Boot()
	if _, idx := c.Partition(); idx != 0 {
		t.Fatalf("next boot partition = %d, want A again", idx)
	}
}
