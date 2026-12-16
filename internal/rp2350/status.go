package rp2350

// PowerInfo describes the chip's low-power state and pending wake deadlines.
// The cores are frozen in dormant and Pstate modes; virtual time still
// advances to the next alarm or wake edge.
type PowerInfo struct {
	Mode             string `json:"mode"` // active, pstate-pending, pstate, dormant
	Dormant          bool   `json:"dormant"`
	DormantSource    string `json:"dormant_source,omitempty"`
	PstateSleep      bool   `json:"pstate_sleep"`
	SwitchedCoreDown bool   `json:"switched_core_down"`
	PstateWakeAt     uint64 `json:"pstate_wake_at_cycle,omitempty"`
	AlarmWakeAt      uint64 `json:"alarm_wake_at_cycle,omitempty"`
}

// PowerState reports the current low-power mode, wake source and deadlines.
func (c *Chip) PowerState() PowerInfo {
	info := PowerInfo{
		Mode:          "active",
		Dormant:       c.Dormant,
		DormantSource: c.dormantSource,
		PstateSleep:   c.pstateSleep,
		PstateWakeAt:  c.pstateWakeAt,
	}
	if c.powman != nil {
		info.SwitchedCoreDown = c.powman.swcoreDown
		info.AlarmWakeAt = c.powman.wakeCycle(c)
	}
	switch {
	case c.Dormant:
		info.Mode = "dormant"
	case c.pstateSleep:
		info.Mode = "pstate"
	case info.SwitchedCoreDown:
		info.Mode = "pstate-pending"
	}
	return info
}

// BootTBYBPending reports whether the current boot selected an unbought TBYB
// image (BOOT_TBYB_AND_UPDATE_FLAG_BUY_PENDING in BOOT_INFO).
func (c *Chip) BootTBYBPending() bool { return c.bootTBYB }

// BootType reports the SYS_INFO_BOOT_INFO boot type for the current boot.
func (c *Chip) BootType() uint8 { return c.bootType }
