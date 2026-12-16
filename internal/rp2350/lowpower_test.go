package rp2350

import "testing"

// TestLowPowerGPIOWake checks the POWMAN PWRUP edge detector wakes a dormant
// chip and retains oscillator stability for the firmware's restart path.
func TestLowPowerGPIOWake(t *testing.T) {
	c := New()
	c.Pins.SetExternal(15, false)
	// PWRUP0: source GP15, high/rising edge, enabled.
	c.Write32(powmanBase+powmanPwrUp0, 15|0x100|0x80|0x40)
	c.enterDormant("test")
	c.roscStable = false
	if ps := c.PowerState(); ps.Mode != "dormant" || !ps.Dormant || ps.DormantSource != "test" {
		t.Fatalf("PowerState in dormant = %+v", ps)
	}
	if c.powman.checkGpioWake(c) {
		t.Fatal("wake fired before the pin edge")
	}
	c.Pins.SetExternal(15, true)
	c.checkLowPowerWake()
	if c.Read32(powmanBase+powmanPwrUp0)&0x200 == 0 {
		t.Fatal("PWRUP0.STATUS not latched")
	}
	if c.Dormant {
		t.Fatal("GPIO wake did not leave dormant")
	}
	if ps := c.PowerState(); ps.Mode != "active" || ps.Dormant {
		t.Fatalf("PowerState after wake = %+v", ps)
	}
	if !c.roscStable {
		t.Fatal("ROSC not marked stable after dormant wake")
	}
	// Disabling the wakeup clears STATUS and its pending request.
	c.Write32(powmanBase+powmanPwrUp0, 15|0x100|0x80)
	if c.Read32(powmanBase+powmanPwrUp0)&0x200 != 0 {
		t.Fatal("disabling PWRUP did not clear STATUS")
	}
}

// TestLowPowerDormantTimerWake checks the AON timer alarm wakes dormant mode
// and that ROsc dormant stops/resumes correctly.
func TestLowPowerDormantTimerWake(t *testing.T) {
	c := New()
	writeAONValue(c, powmanBase+powmanSetTime0, 1000)
	c.Write32(powmanBase+powmanTimer, powmanTimerRun)
	writeAONValue(c, powmanBase+powmanAlarm0, 1002)
	c.Write32(powmanBase+powmanINTE, powmanIntTimer)
	c.Write32(powmanBase+powmanTimer, powmanTimerRun|powmanTimerAlarmEnab|powmanTimerPwrUp)
	// Enter dormant through the ROSC DORMANT register like rosc_set_dormant.
	c.Write32(0x400E8000+0x10, 0x636f6d61)
	if !c.Dormant || c.roscStable {
		t.Fatalf("ROSC dormant state Dormant=%v stable=%v", c.Dormant, c.roscStable)
	}
	c.Run(3 * cyclesPerMillisecond)
	if c.Dormant {
		t.Fatal("AON alarm did not wake dormant")
	}
	if c.Read32(powmanBase+powmanReadLower) < 1002 {
		t.Fatal("AON timer did not advance in dormant")
	}
	// Restart via the ROSC CTRL enable value and verify STABLE returns.
	c.Write32(0x400E8000, 0xfab<<12)
	if c.Read32(0x400E8000+0x1c)&(1<<31) == 0 {
		t.Fatal("ROSC STATUS.STABLE not set after restart")
	}
}

// TestLowPowerPstateRebootPreservesSelectedSRAM exercises the switched-core
// power-down wake: persistent SRAM1 survives, powered-off bank0 is cleared,
// virtual time and POWMAN state continue, and CHIP_RESET records the wake.
func TestLowPowerPstateRebootPreservesSelectedSRAM(t *testing.T) {
	c := New()
	c.Cycles = 12345678
	writeAONValue(c, powmanBase+powmanSetTime0, 5000)
	c.Write32(powmanBase+powmanTimer, powmanTimerRun)
	c.Write32(powmanBase+powmanScratch0+6*4, 1) // pstate: SRAM1 on
	c.SRAM[0] = 0x11
	if len(c.SRAM) > 0x40000 {
		c.SRAM[0x40000] = 0x22
	}
	// Request state 1: only SRAM1 powered. STATE.REQ stores ~state.
	c.Write32(powmanBase+powmanState, 0xe0)
	if !c.powman.swcoreDown || !c.powman.stateWait {
		t.Fatalf("power-down not pending: down=%v wait=%v", c.powman.swcoreDown, c.powman.stateWait)
	}
	if ps := c.PowerState(); ps.Mode != "pstate-pending" || !ps.SwitchedCoreDown || ps.PstateSleep {
		t.Fatalf("PowerState pending = %+v", ps)
	}
	c.pstateSleep = true
	if ps := c.PowerState(); ps.Mode != "pstate" || !ps.PstateSleep {
		t.Fatalf("PowerState pstate = %+v", ps)
	}
	c.wakeFromPstate()
	if c.pstateWakeAt == 0 {
		t.Fatal("alarm wake did not schedule pstate wakeup")
	}
	c.pstateSleep = false
	before := c.Cycles
	c.applyPstateWake()
	if c.Cycles < before {
		t.Fatalf("pstate reboot rewound virtual time: %d < %d", c.Cycles, before)
	}
	if c.SRAM[0] != 0 {
		t.Fatal("powered-off SRAM bank0 was not lost")
	}
	if len(c.SRAM) > 0x40000 && c.SRAM[0x40000] != 0x22 {
		t.Fatal("persistent SRAM bank1 did not survive pstate")
	}
	if c.Read32(powmanBase+powmanReadLower) < 5000 {
		t.Fatal("AON timer did not survive pstate")
	}
	if c.Read32(powmanBase+powmanChipReset)&0x02000000 == 0 {
		t.Fatal("CHIP_RESET.HAD_SWCORE_PD not set")
	}
	if c.LastResetReason() != "pstate" {
		t.Fatalf("reset reason = %q, want pstate", c.LastResetReason())
	}
	if c.powman.stateCur != 0xf {
		t.Fatalf("wake power state = %#x, want all domains on", c.powman.stateCur)
	}
}
