package rp2350

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// The emulator recognises a simple, documented flash partition table at the
// base of flash. The picobin/picotool table is a boot block with hash/signature
// items; this format keeps the same A/B idea without the signed-boot state.
//
//	0x000  magic   0x50543235 ("PT25")
//	0x004  version 1
//	0x008  count   number of entries (<=16)
//	0x00c  active  preferred entry, 0 = choose automatically
//	0x010  reserved[16]
//	0x020  entries[16], 16 bytes each:
//	        0x0 offset  bytes from the flash base
//	        0x4 size    bytes
//	        0x8 flags   bit 0 executable, bit 1 B slot of an A/B pair
//	        0xc version higher wins within a pair
const (
	partitionMagic    = 0x50543235
	partitionHeader   = 0x20
	partitionEntryLen = 16
	partitionMax      = 16
	partitionExe      = 1 << 0
	partitionB        = 1 << 1
)

// Partition is one flash slot.
type Partition struct {
	Offset  uint32
	Size    uint32
	Flags   uint32
	Version uint32
	TBYB    bool
}

// Bootable reports whether the slot contains executable firmware.
func (p Partition) Bootable() bool { return p.Flags&partitionExe != 0 }

// PartitionTable is the parsed table.
type PartitionTable struct {
	Active  int
	Entries []Partition
}

// ParsePartitionTable reads an emulator PT25 table or a real RP2350 picobin
// PARTITION_TABLE from the first 4 KiB of flash. It returns nil when neither
// is present or when the table is malformed.
func ParsePartitionTable(flash []byte) *PartitionTable {
	if len(flash) >= 4 && binary.LittleEndian.Uint32(flash) == partitionMagic {
		return parsePT25PartitionTable(flash)
	}
	if table, ok := parsePicoBootPartitionTable(flash); ok {
		return table
	}
	return nil
}

func parsePT25PartitionTable(flash []byte) *PartitionTable {
	if len(flash) < partitionHeader || binary.LittleEndian.Uint32(flash) != partitionMagic {
		return nil
	}
	if binary.LittleEndian.Uint32(flash[4:]) != 1 {
		return nil
	}
	n := int(binary.LittleEndian.Uint32(flash[8:]))
	if n <= 0 || n > partitionMax || len(flash) < partitionHeader+n*partitionEntryLen {
		return nil
	}
	t := &PartitionTable{Active: int(binary.LittleEndian.Uint32(flash[12:])), Entries: make([]Partition, n)}
	for i := range n {
		off := partitionHeader + i*partitionEntryLen
		e := flash[off : off+partitionEntryLen]
		p := Partition{
			Offset:  binary.LittleEndian.Uint32(e),
			Size:    binary.LittleEndian.Uint32(e[4:]),
			Flags:   binary.LittleEndian.Uint32(e[8:]),
			Version: binary.LittleEndian.Uint32(e[12:]),
		}
		// A slot must lie inside the image. Reject the whole table otherwise:
		// selecting an out-of-range slot must never index past the flash array.
		// A zero-size entry is an unused slot; a bootable one needs at least
		// the eight vector bytes.
		if p.Size != 0 {
			end := uint64(p.Offset) + uint64(p.Size)
			if end > uint64(len(flash)) || uint64(p.Offset) >= uint64(len(flash)) {
				return nil
			}
		}
		if p.Bootable() && p.Size < 8 {
			return nil
		}
		t.Entries[i] = p
	}
	for i := range t.Entries {
		a := t.Entries[i]
		if a.Size == 0 {
			continue
		}
		for j := i + 1; j < len(t.Entries); j++ {
			b := t.Entries[j]
			if b.Size == 0 {
				continue
			}
			if uint64(a.Offset) < uint64(b.Offset)+uint64(b.Size) &&
				uint64(b.Offset) < uint64(a.Offset)+uint64(a.Size) {
				return nil
			}
		}
	}
	return t
}

// parsePicoBootPartitionTable converts a real RP2350 partition table into the
// emulator's boot-slot view. Executable slots are marked by an Arm/RP2350
// IMAGE_DEF in the first 4 KiB of the partition; their version comes from the
// IMAGE_DEF VERSION item, and B slots are marked by the A/B link flag.
func parsePicoBootPartitionTable(flash []byte) (*PartitionTable, bool) {
	pt, ok := ParsePicoPartitionTable(flash)
	if !ok {
		return nil, false
	}
	t := &PartitionTable{Entries: make([]Partition, 0, len(pt.Partitions))}
	for i, p := range pt.Partitions {
		off := uint64(p.Offset())
		size := uint64(p.Size())
		if off+size > uint64(len(flash)) {
			return nil, false
		}
		e := Partition{Offset: uint32(off), Size: uint32(size)}
		if p.LinkType() == picobinPartLinkTypeA {
			e.Flags |= partitionB
		}
		window := flash[off : off+size]
		def := ParsePicoImageDef(window)
		if def.Executable {
			e.Flags |= partitionExe
			e.Version = def.Version
			e.TBYB = def.TBYB
		}
		// A real B slot linked to its A is an A/B pair; the existing
		// selection still orders by image version.
		_ = i
		t.Entries = append(t.Entries, e)
	}
	// A table with no bootable executable slot is still a valid table for
	// bootrom queries; callers that need a boot slot will reject it.
	return t, true
}

// BootVector returns the eight vector bytes the bootrom would execute from a
// raw flash image, following a partition table when one is present. It is the
// single validation path for both the runner and the UI.
func BootVector(flash []byte) ([]byte, error) {
	if len(flash) < 8 {
		return nil, errors.New("flash image is too small to hold a vector table")
	}
	off := uint64(0)
	if t := ParsePartitionTable(flash); t != nil {
		idx := t.BootPartition(-1)
		if idx < 0 {
			return nil, errors.New("flash partition table has no bootable slot")
		}
		off = uint64(t.Entries[idx].Offset)
	} else if len(flash) >= 4 && binary.LittleEndian.Uint32(flash) == partitionMagic {
		return nil, errors.New("malformed flash partition table")
	}
	if off+8 > uint64(len(flash)) {
		return nil, fmt.Errorf("flash vector at %#x is outside the image", off)
	}
	return append([]byte(nil), flash[off:off+8]...), nil
}

// BootPartition picks the slot the bootrom would run: an explicit active or
// preferred slot, otherwise the best executable entry. During a normal boot a
// non-TBYB image always beats a TBYB image; versions break ties within the
// same TBYB state. A FLASH_UPDATE preference still wins for its one-shot boot
// so the newly written TBYB image can be tried.
func (t *PartitionTable) BootPartition(preferred int) int {
	if preferred >= 0 && preferred < len(t.Entries) && t.Entries[preferred].Bootable() {
		return preferred
	}
	if t.Active > 0 && t.Active <= len(t.Entries) && t.Entries[t.Active-1].Bootable() {
		return t.Active - 1
	}
	best := -1
	for i, e := range t.Entries {
		if !e.Bootable() {
			continue
		}
		if best < 0 {
			best = i
			continue
		}
		b := t.Entries[best]
		if b.TBYB != e.TBYB {
			if b.TBYB {
				best = i
			}
			continue
		}
		if e.Version > b.Version {
			best = i
		}
	}
	return best
}

// Find returns the partition containing a storage offset.
func (t *PartitionTable) Find(off uint32) int {
	for i, e := range t.Entries {
		if off >= e.Offset && off < e.Offset+e.Size {
			return i
		}
	}
	return -1
}
