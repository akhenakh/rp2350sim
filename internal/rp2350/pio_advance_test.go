package rp2350

import "testing"

// TestAdvancePIOExecutesEnabledSMs is a regression test for the idle-skip
// path: advancePIO used to advance only the SM dividers, freezing enabled
// state machines for the whole skipped interval. Autonomous PIO programs
// (e.g. PIO+DMA display streaming) must keep executing while the CPU
// sleeps, exactly as on hardware.
func TestAdvancePIOExecutesEnabledSMs(t *testing.T) {
	c := New()
	const base = pioBase0
	// Program at addr 0: jmp x--, 0 (JMP kind 0, cond X-- = 2, addr 0).
	c.Write32(base+0x48, 0x0040)
	// EXEC: set x, 31 on SM0.
	c.Write32(base+0xD8, 0xE03F)
	if got := c.pio[0].sm[0].x; got != 31 {
		t.Fatalf("setup: x=%d want 31", got)
	}
	// Enable SM0 (CTRL.SM_ENABLE bit 0), divider reset value is 1.
	c.Write32(base+0x00, 0x1)
	c.advancePIO(10)
	if got := c.pio[0].sm[0].x; got != 21 {
		t.Fatalf("after advancePIO(10): x=%d want 21 (SM must execute during idle skip)", got)
	}
	// Disabled SMs still take the cheap divider-only path and do not run.
	c.Write32(base+0x00, 0x0)
	c.advancePIO(10)
	if got := c.pio[0].sm[0].x; got != 21 {
		t.Fatalf("disabled SM executed during advance: x=%d want 21", got)
	}
}
