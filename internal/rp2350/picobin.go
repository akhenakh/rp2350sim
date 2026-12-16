package rp2350

import (
	"encoding/binary"
	"errors"
	"strings"
)

// RP2350 picobin blocks. The bootrom discovers metadata by scanning the first
// 4 KiB of flash (or a partition) for a valid block loop. The formats are
// documented in the RP2350 datasheet sections 5.1.5, 5.9.3 and 5.9.4; the
// Pico SDK exposes the constants in boot/picobin.h.
const (
	picobinBlockMarkerStart = 0xffffded3
	picobinBlockMarkerEnd   = 0xab123579

	picobinItemImageType      = 0x42
	picobinItemVersion        = 0x48
	picobinItemPartitionTable = 0x0a
	picobinItemLast           = 0x7f // raw type byte 0xff

	picobinImageTypeMask = 0x000f
	picobinImageExe      = 0x1
	picobinSecurityMask  = 0x0030
	picobinSecurityS     = 0x2
	picobinCPUMask       = 0x0700
	picobinCPUArm        = 0x0
	picobinChipMask      = 0x7000
	picobinChipRP2350    = 0x1
	picobinImageExeTBYB  = 0x8000

	picobinPermMask      = 0xfc000000
	picobinPermShift     = 26
	picobinFirstMask     = 0x00001fff
	picobinLastMask      = 0x03ffe000
	picobinLastShift     = 13
	picobinPartFlagsMask = 0x03ffffff

	picobinFlagHasID         = 1 << 0
	picobinFlagLinkTypeMask  = 0x6
	picobinFlagLinkTypeShift = 1
	picobinFlagLinkValMask   = 0x78
	picobinFlagLinkValShift  = 3
	picobinFlagExtraCount    = 0x180
	picobinFlagExtraShift    = 7
	picobinFlagHasName       = 1 << 12

	picobinPartLinkTypeA = 1 // this entry is the B slot of an A/B pair
	picobinSearchWindow  = 4096
)

// PicoImageDef is the image metadata found in an IMAGE_DEF block.
type PicoImageDef struct {
	Found       bool
	Executable  bool
	ImageType   uint16
	Security    uint16
	CPU         uint16
	Chip        uint16
	Version     uint32
	Major       uint16
	Minor       uint16
	Rollback    uint16
	HasRollback bool
	TBYB        bool
}

// PicoPartition is one entry of a real RP2350 PARTITION_TABLE item.
type PicoPartition struct {
	Index       int
	FirstSector uint32
	LastSector  uint32
	Permissions uint32
	Flags       uint32
	HasID       bool
	ID          uint64
	ExtraFams   []uint32
	HasName     bool
	Name        string
}

// Offset returns the flash storage offset of the partition (4 KiB sectors).
func (p PicoPartition) Offset() uint32 { return p.FirstSector * 4096 }

// Size returns the partition size in bytes.
func (p PicoPartition) Size() uint32 {
	if p.LastSector < p.FirstSector {
		return 0
	}
	return (p.LastSector - p.FirstSector + 1) * 4096
}

// LinkType returns the partition link type field (0 none, 1 B slot, 2 owner).
func (p PicoPartition) LinkType() uint32 {
	return (p.Flags & picobinFlagLinkTypeMask) >> picobinFlagLinkTypeShift
}

// LinkValue returns the linked partition number.
func (p PicoPartition) LinkValue() uint32 {
	return (p.Flags & picobinFlagLinkValMask) >> picobinFlagLinkValShift
}

// LocationAndPermissions returns the first word reported by the bootrom's
// get_partition_table_info() for this partition.
func (p PicoPartition) LocationAndPermissions() uint32 {
	return (p.Permissions << picobinPermShift) |
		(p.FirstSector & picobinFirstMask) |
		((p.LastSector & 0x1fff) << picobinLastShift)
}

// FlagsAndPermissions returns the second word reported for this partition.
func (p PicoPartition) FlagsAndPermissions() uint32 {
	return (p.Permissions << picobinPermShift) | (p.Flags & picobinPartFlagsMask)
}

// PicoPartitionTable is a parsed RP2350 PARTITION_TABLE item.
type PicoPartitionTable struct {
	UnpartitionedFlags uint32
	Singleton          bool
	Partitions         []PicoPartition
}

// UnpartitionedLocation returns the bootrom's fixed 32 MiB unpartitioned
// range with the table's unpartitioned permissions.
func (t *PicoPartitionTable) UnpartitionedLocation() uint32 {
	perms := t.UnpartitionedFlags & picobinPermMask
	if perms == 0 {
		perms = 0xfc000000
	}
	return perms | (0x1fff << picobinLastShift)
}

// UnpartitionedFlagsAndPermissions returns the second unpartitioned word.
func (t *PicoPartitionTable) UnpartitionedFlagsAndPermissions() uint32 {
	perms := t.UnpartitionedFlags & picobinPermMask
	if perms == 0 {
		perms = 0xfc000000
	}
	return perms | (t.UnpartitionedFlags & picobinPartFlagsMask)
}

// FindB returns the index of the B slot linked from partition A, or -1.
func (t *PicoPartitionTable) FindB(a int) int {
	if a < 0 || a >= len(t.Partitions) {
		return -1
	}
	for i, p := range t.Partitions {
		if p.LinkType() == picobinPartLinkTypeA && int(p.LinkValue()) == a {
			return i
		}
	}
	return -1
}

type picobinBlock struct {
	offset        int
	nextRel       int32
	imageType     *picobinImageType
	imageTypeItem int // word offset of the IMAGE_TYPE item header from the block start
	version       *picobinVersion
	partitionTab  *PicoPartitionTable
}

type picobinImageType struct {
	flags uint16
}

type picobinVersion struct {
	major, minor, rollback uint16
	hasRollback            bool
}

func picobinWord(data []byte, wordOff int) (uint32, bool) {
	off := wordOff * 4
	if wordOff < 0 || off < 0 || off+4 > len(data) {
		return 0, false
	}
	return binary.LittleEndian.Uint32(data[off:]), true
}

func picobinItemSize(header uint32) int {
	if header&0x80 != 0 {
		return int(uint16(header >> 8))
	}
	return int(uint8(header >> 8))
}

func picobinItemType(header uint32) uint8 { return uint8(header & 0x7f) }

// parsePicobinBlock parses a block at data[byteOff:] and returns the block
// and its total length in bytes.
func parsePicobinBlock(data []byte, byteOff int) (picobinBlock, int, bool) {
	var b picobinBlock
	if byteOff < 0 || byteOff%4 != 0 || byteOff+12 > len(data) {
		return b, 0, false
	}
	// Work on the segment's words from the block start.
	words := data[byteOff:]
	if binary.LittleEndian.Uint32(words[0:4]) != picobinBlockMarkerStart {
		return b, 0, false
	}
	const fixedTailWords = 2 // next_block_rel and marker_end after last item header
	p := 1                   // first item header
	firstItem := p
	for p+fixedTailWords <= len(words)/4 {
		header := binary.LittleEndian.Uint32(words[p*4:])
		rawType := uint8(header)
		if rawType == 0xff || picobinItemType(header) == picobinItemLast {
			// The last item's size counts the words between the first item
			// and this header (not including this header itself).
			if picobinItemSize(header) != p-firstItem {
				return b, 0, false
			}
			next, ok1 := picobinWord(words, p+1)
			end, ok2 := picobinWord(words, p+2)
			if !ok1 || !ok2 || end != picobinBlockMarkerEnd {
				return b, 0, false
			}
			b.offset = byteOff
			b.nextRel = int32(next)
			if err := b.parseItems(words[:p*4]); err != nil {
				return picobinBlock{}, 0, false
			}
			return b, (p + 3) * 4, true
		}
		size := picobinItemSize(header)
		if size < 1 || p+size > len(words)/4-fixedTailWords {
			return b, 0, false
		}
		p += size
	}
	return b, 0, false
}

// parseItems parses the items of a block whose bytes end just before the LAST
// item header.
func (b *picobinBlock) parseItems(items []byte) error {
	p := 1 // skip marker start
	limit := len(items) / 4
	for p < limit {
		header := binary.LittleEndian.Uint32(items[p*4:])
		size := picobinItemSize(header)
		if size < 1 || p+size > limit {
			return errors.New("picobin: item exceeds block")
		}
		switch picobinItemType(header) {
		case picobinItemImageType:
			flags := uint16(header >> 16)
			b.imageType = &picobinImageType{flags: flags}
			b.imageTypeItem = p
		case picobinItemVersion:
			if size < 2 {
				return errors.New("picobin: short VERSION item")
			}
			dataWord := binary.LittleEndian.Uint32(items[(p+1)*4:])
			v := &picobinVersion{major: uint16(dataWord >> 16), minor: uint16(dataWord)}
			if rows := int(byte(header >> 24)); rows > 0 {
				if size < 3 {
					return errors.New("picobin: short rollback VERSION item")
				}
				v.hasRollback = true
				v.rollback = uint16(binary.LittleEndian.Uint32(items[(p+2)*4:]))
			}
			b.version = v
		case picobinItemPartitionTable:
			pt, err := parsePartitionTableItem(items[p*4:], size)
			if err != nil {
				return err
			}
			b.partitionTab = pt
		}
		p += size
	}
	return nil
}

func parsePartitionTableItem(item []byte, size int) (*PicoPartitionTable, error) {
	words := make([]uint32, size)
	for i := range words {
		words[i] = binary.LittleEndian.Uint32(item[i*4:])
	}
	header := words[0]
	count := int((header >> 24) & 0x0f)
	pt := &PicoPartitionTable{Singleton: header&0x80000000 != 0}
	if size < 2 {
		return nil, errors.New("picobin: short PARTITION_TABLE item")
	}
	pt.UnpartitionedFlags = words[1]
	cursor := 2 // words after header and unpartitioned flags
	pt.Partitions = make([]PicoPartition, 0, count)
	for i := range count {
		if cursor+2 > len(words) {
			return nil, errors.New("picobin: truncated partition table")
		}
		locPerms := words[cursor]
		flagsPerms := words[cursor+1]
		cursor += 2
		perms := (locPerms & picobinPermMask) >> picobinPermShift
		if (flagsPerms & picobinPermMask) != (perms << picobinPermShift) {
			return nil, errors.New("picobin: partition permissions mismatch")
		}
		p := PicoPartition{
			Index:       i,
			FirstSector: locPerms & picobinFirstMask,
			LastSector:  (locPerms & picobinLastMask) >> picobinLastShift,
			Permissions: perms,
			Flags:       flagsPerms & picobinPartFlagsMask,
		}
		if p.LastSector < p.FirstSector {
			return nil, errors.New("picobin: partition end before start")
		}
		if p.Flags&picobinFlagHasID != 0 {
			if cursor+2 > len(words) {
				return nil, errors.New("picobin: truncated partition ID")
			}
			p.HasID = true
			p.ID = uint64(words[cursor]) | uint64(words[cursor+1])<<32
			cursor += 2
		}
		extra := int((p.Flags & picobinFlagExtraCount) >> picobinFlagExtraShift)
		if cursor+extra > len(words) {
			return nil, errors.New("picobin: truncated extra family IDs")
		}
		for range extra {
			p.ExtraFams = append(p.ExtraFams, words[cursor])
			cursor++
		}
		if p.Flags&picobinFlagHasName != 0 {
			if cursor >= len(words) {
				return nil, errors.New("picobin: truncated partition name")
			}
			n := int(item[cursor*4] & 0x7f)
			nameWords := 1 + n/4
			if cursor+nameWords > len(words) {
				return nil, errors.New("picobin: partition name exceeds item")
			}
			var sb strings.Builder
			sb.Grow(n)
			for j := range n {
				b := (j + 1) / 4
				shift := uint(((j + 1) % 4) * 8)
				sb.WriteByte(byte(words[cursor+b] >> shift))
			}
			p.HasName = true
			p.Name = sb.String()
			cursor += nameWords
		}
		pt.Partitions = append(pt.Partitions, p)
	}
	return pt, nil
}

// parsePicobinLoop finds a valid block loop starting in the first searchLimit
// bytes of data. It returns blocks in linked-list order starting at the lowest
// addressed block.
func parsePicobinLoop(data []byte, searchLimit int) ([]picobinBlock, bool) {
	if searchLimit <= 0 || searchLimit > len(data) {
		searchLimit = len(data)
	}
	searchLimit &^= 3
	for off := 0; off+12 <= searchLimit; off += 4 {
		if binary.LittleEndian.Uint32(data[off:off+4]) != picobinBlockMarkerStart {
			continue
		}
		if blocks, ok := followPicobinLoop(data, off); ok {
			return blocks, true
		}
	}
	return nil, false
}

func followPicobinLoop(data []byte, start int) ([]picobinBlock, bool) {
	var blocks []picobinBlock
	seen := map[int]bool{}
	cur := start
	for len(blocks) < 64 {
		if cur < start || cur < 0 || cur%4 != 0 || cur >= len(data) || seen[cur] {
			return nil, false
		}
		blk, n, ok := parsePicobinBlock(data, cur)
		if !ok || n <= 0 || cur+n > len(data) {
			return nil, false
		}
		seen[cur] = true
		blocks = append(blocks, blk)
		next := cur + int(blk.nextRel)
		if next == start {
			return blocks, len(blocks) > 0
		}
		cur = next
	}
	return nil, false
}

// ParsePicoPartitionTable parses a real RP2350 partition table embedded in a
// picobin block loop within the first 4 KiB of flash.
func ParsePicoPartitionTable(flash []byte) (*PicoPartitionTable, bool) {
	blocks, ok := parsePicobinLoop(flash, picobinSearchWindow)
	if !ok {
		return nil, false
	}
	var pt *PicoPartitionTable
	for _, b := range blocks {
		if b.partitionTab != nil {
			pt = b.partitionTab
		}
	}
	if pt == nil {
		return nil, false
	}
	return pt, true
}

// ParsePicoImageDef scans the first 4 KiB of data for a block loop containing
// an IMAGE_DEF and returns the selected executable image metadata (the last
// Arm/RP2350 IMAGE_DEF in the loop, matching the bootrom's loop order rule).
func ParsePicoImageDef(data []byte) PicoImageDef {
	def, _ := parsePicoImageDefAt(data)
	return def
}

// parsePicoImageDefAt also returns the byte offset of the selected IMAGE_TYPE
// item header within data, so explicit_buy can clear the TBYB bit in place.
func parsePicoImageDefAt(data []byte) (PicoImageDef, int) {
	var out PicoImageDef
	typeOff := -1
	blocks, ok := parsePicobinLoop(data, picobinSearchWindow)
	if !ok {
		return out, typeOff
	}
	for _, b := range blocks {
		if b.imageType == nil {
			continue
		}
		flags := b.imageType.flags
		def := PicoImageDef{
			Found:      true,
			ImageType:  flags & picobinImageTypeMask,
			Security:   (flags & picobinSecurityMask) >> 4,
			CPU:        (flags & picobinCPUMask) >> 8,
			Chip:       (flags & picobinChipMask) >> 12,
			Executable: flags&picobinImageTypeMask == picobinImageExe && (flags&picobinCPUMask)>>8 == picobinCPUArm && (flags&picobinChipMask)>>12 == picobinChipRP2350,
			TBYB:       flags&picobinImageExeTBYB != 0,
		}
		if b.version != nil {
			def.HasRollback = b.version.hasRollback
			def.Rollback = b.version.rollback
			def.Major = b.version.major
			def.Minor = b.version.minor
			def.Version = uint32(b.version.major)<<16 | uint32(b.version.minor)
		}
		out = def
		typeOff = b.offset + b.imageTypeItem*4
	}
	return out, typeOff
}
