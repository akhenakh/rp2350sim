package sim

import (
	"encoding/binary"
	"fmt"

	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

// PartitionEntryInfo is one parsed boot table entry.
type PartitionEntryInfo struct {
	Index    int    `json:"index"`
	Offset   uint32 `json:"offset"`
	Size     uint32 `json:"size"`
	Bootable bool   `json:"bootable"`
	BSlot    bool   `json:"b_slot,omitempty"`
	TBYB     bool   `json:"tbyb_pending,omitempty"`
	Version  uint32 `json:"version,omitempty"`
	Name     string `json:"name,omitempty"`
	ID       string `json:"id,omitempty"`
	LinkType uint32 `json:"link_type,omitempty"`
	LinkTo   *int   `json:"link_to,omitempty"`
}

// ImageDefInfo is the parsed picobin IMAGE_DEF at the selected boot slot.
type ImageDefInfo struct {
	Found      bool   `json:"found"`
	Executable bool   `json:"executable"`
	TBYB       bool   `json:"tbyb"`
	ImageType  uint16 `json:"image_type,omitempty"`
	Security   uint16 `json:"security,omitempty"`
	CPU        uint16 `json:"cpu,omitempty"`
	Chip       uint16 `json:"chip,omitempty"`
	Version    uint32 `json:"version,omitempty"`
	Major      uint16 `json:"major,omitempty"`
	Minor      uint16 `json:"minor,omitempty"`
	Rollback   uint16 `json:"rollback,omitempty"`
}

// PartitionInfo is the boot metadata view used by the MCP server: the parsed
// table, selected slot, vector entry and picobin IMAGE_DEF details.
type PartitionInfo struct {
	Type        string               `json:"type"` // none, pt25, picobin
	Active      int                  `json:"active,omitempty"`
	BootSlot    int                  `json:"boot_slot"`
	BootOffset  uint32               `json:"boot_offset,omitempty"`
	BootSize    uint32               `json:"boot_size,omitempty"`
	BootEntry   uint32               `json:"boot_entry,omitempty"`
	ResetReason string               `json:"reset_reason,omitempty"`
	FlashBytes  uint32               `json:"flash_bytes"`
	Entries     []PartitionEntryInfo `json:"entries"`
	ImageDef    *ImageDefInfo        `json:"image_def,omitempty"`
}

// PartitionInfo reports the parsed PT25/picobin boot table and selected slot.
func (e *Machine) PartitionInfo() PartitionInfo {
	e.mu.Lock()
	defer e.mu.Unlock()
	info := PartitionInfo{
		Type:     "none",
		BootSlot: -1,
		FlashBytes: func() uint32 {
			if e.chip == nil {
				return 0
			}
			return e.chip.FlashSize()
		}(),
	}
	if e.chip == nil {
		info.Entries = []PartitionEntryInfo{}
		return info
	}
	info.BootEntry = e.chip.BootEntry()
	info.ResetReason = e.chip.LastResetReason()
	table, slot := e.chip.Partition()
	if table != nil {
		info.BootSlot = slot
		info.Entries = make([]PartitionEntryInfo, 0, len(table.Entries))
		if len(e.chip.Flash) >= 4 && binary.LittleEndian.Uint32(e.chip.Flash[:4]) == 0x50543235 {
			info.Type = "pt25"
			info.Active = table.Active
		} else {
			info.Type = "picobin"
		}
		pico, _ := rp2350.ParsePicoPartitionTable(e.chip.Flash)
		for i, p := range table.Entries {
			entry := PartitionEntryInfo{
				Index:    i,
				Offset:   p.Offset,
				Size:     p.Size,
				Bootable: p.Bootable(),
				BSlot:    p.Flags&(1<<1) != 0,
				TBYB:     p.TBYB,
				Version:  p.Version,
			}
			if pico != nil && i < len(pico.Partitions) {
				pp := pico.Partitions[i]
				entry.Name = pp.Name
				if pp.HasID {
					entry.ID = fmt.Sprintf("0x%016x", pp.ID)
				}
				if lt := pp.LinkType(); lt != 0 {
					entry.LinkType = lt
					link := int(pp.LinkValue())
					entry.LinkTo = &link
				}
			}
			info.Entries = append(info.Entries, entry)
		}
		if slot >= 0 && slot < len(table.Entries) {
			info.BootOffset = table.Entries[slot].Offset
			info.BootSize = table.Entries[slot].Size
		}
	} else {
		info.Entries = []PartitionEntryInfo{}
	}
	// The picobin IMAGE_DEF sits at the start of the booted partition (or at
	// flash offset 0 for a flat image).
	off := int(info.BootOffset)
	if table == nil {
		off = 0
	}
	if off >= 0 && off < len(e.chip.Flash) {
		def := rp2350.ParsePicoImageDef(e.chip.Flash[off:])
		if def.Found {
			info.ImageDef = &ImageDefInfo{
				Found:      def.Found,
				Executable: def.Executable,
				TBYB:       def.TBYB,
				ImageType:  def.ImageType,
				Security:   def.Security,
				CPU:        def.CPU,
				Chip:       def.Chip,
				Version:    def.Version,
				Major:      def.Major,
				Minor:      def.Minor,
				Rollback:   def.Rollback,
			}
		}
	}
	return info
}
