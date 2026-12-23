package rp2350

import (
	"encoding/binary"
	"testing"

	"github.com/akhenakh/rp2350sim/internal/m33"
)

func mustFaultPlan(t *testing.T, specs ...m33.FaultSpec) *m33.FaultPlan {
	t.Helper()
	p, err := m33.NewFaultPlan(specs)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// TestChipFaultCoreIsolation runs the same two-instruction loop on both
// cores and checks that a core-1 plan only changes core 1's register.
func TestChipFaultCoreIsolation(t *testing.T) {
	c := New()
	const base0 = SRAMBase
	const base1 = SRAMBase + 0x10
	c.Write16(base0, 0x3001)   // adds r0, #1
	c.Write16(base0+2, 0xE7FD) // b base0
	c.Write16(base1, 0x3101)   // adds r1, #1
	c.Write16(base1+2, 0xE7FD) // b base1

	c.CPU0.R[15] = base0
	c.CPU0.R[13] = SRAMBase + 0x10000
	c.CPU1.R[15] = base1
	c.CPU1.R[13] = SRAMBase + 0x20000

	var events []m33.FaultEvent
	c.CPU1.OnFault = func(ev m33.FaultEvent) { events = append(events, ev) }
	c.CPU1.SetFaults(mustFaultPlan(t, m33.FaultSpec{
		PC: base1, Nth: 1, Kind: m33.FaultRegZero, Reg: 1, When: m33.FaultAfter,
	}))

	c.Run(3)
	if c.CPU0.R[0] != 2 {
		t.Fatalf("core 0 r0 = %d, want 2 (fault leaked across cores)", c.CPU0.R[0])
	}
	if c.CPU1.R[1] != 1 {
		t.Fatalf("core 1 r1 = %d, want 1 after the reset on its first occurrence", c.CPU1.R[1])
	}
	if len(events) != 1 || events[0].PC != base1 || events[0].Kind != m33.FaultRegZero {
		t.Fatalf("core 1 events = %+v", events)
	}
}

func TestChipFetchSkewMPUReportsIACCVIOL(t *testing.T) {
	c := New()
	c.CPU1.Parked = true
	n := c.ppb[0]
	n.shcsr |= 1 << 16 // MEMFAULTENA
	// Region 0: 0x20000000-0x20000FFF, RW any, executable.
	n.write(0xD98, 0)
	n.write(0xD9C, 0x20000000|(1<<1))
	n.write(0xDA0, (0x20000FFF&^0x1F)|1)
	// Region 1: 0x20001000-0x2000101F, read-only privileged, executable but
	// unreadable/executable-denied from unprivileged Thread mode.
	n.write(0xD98, 1)
	n.write(0xD9C, 0x20001000|(2<<1))
	n.write(0xDA0, (0x2000101F&^0x1F)|1)
	n.write(0xD94, 1) // ENABLE, no PRIVDEFENA

	binary.LittleEndian.PutUint32(c.SRAM[0x00:], 0x20000F00)
	binary.LittleEndian.PutUint32(c.SRAM[0x10:], 0x20000061) // MemManage vector
	binary.LittleEndian.PutUint16(c.SRAM[0x40:], 0x3001)     // trigger adds r0,#1
	binary.LittleEndian.PutUint16(c.SRAM[0x60:], 0xBF00)     // handler nop
	binary.LittleEndian.PutUint16(c.SRAM[0x1000:], 0xBF00)   // skewed target
	c.CPU0.VTOR = 0x20000000
	c.CPU0.MSP = 0x20000F00
	c.CPU0.R[13] = 0x20000F00
	c.CPU0.IPSR = 0
	c.CPU0.CONTROL = 1 // unprivileged thread
	c.CPU0.R[15] = 0x20000040
	c.CPU0.SetFaults(mustFaultPlan(t, m33.FaultSpec{
		PC: 0x20000040, Nth: 1, Kind: m33.FaultFetchSkew, Skew: 0xFC0,
	}))

	c.Step()
	if c.CPU0.IPSR != 4 {
		t.Fatalf("IPSR = %d, want MemManage", c.CPU0.IPSR)
	}
	if n.cfsr&1 == 0 {
		t.Fatalf("CFSR = %#x, want IACCVIOL", n.cfsr)
	}
	if n.cfsr&2 != 0 || n.cfsr&0x80 != 0 {
		t.Fatalf("CFSR = %#x, want no DACCVIOL/MMARVALID", n.cfsr)
	}
	if pc := stackPC(c); pc != 0x20000040 {
		t.Fatalf("stacked PC = %#x, want 0x20000040", pc)
	}
}

func TestChipFaultSnapshotRestore(t *testing.T) {
	c := New()
	const base = SRAMBase
	c.Write16(base, 0x3001)   // adds r0, #1
	c.Write16(base+2, 0xE7FD) // b base
	c.CPU0.R[15] = base
	c.CPU0.R[13] = SRAMBase + 0x10000
	c.CPU1.Parked = true
	c.CPU0.SetFaults(mustFaultPlan(t, m33.FaultSpec{
		PC: base, Nth: 2, Kind: m33.FaultRegZero, Reg: 0, When: m33.FaultAfter,
	}))
	c.Run(2) // one add and its branch back to the loop head
	st := c.CPU0.Faults().Status()[0]
	if st.Fired || st.Seen != 1 || c.CPU0.R[0] != 1 {
		t.Fatalf("pre-snapshot: status=%+v r0=%d", st, c.CPU0.R[0])
	}
	snap := c.Snapshot()
	if !snap.CPU0.Faults.Active || len(snap.CPU0.Faults.Entries) != 1 ||
		snap.CPU0.Faults.Entries[0].Seen != 1 || snap.CPU0.Faults.Entries[0].Fired {
		t.Fatalf("snapshot fault state = %+v", snap.CPU0.Faults)
	}

	c2 := New()
	var events []m33.FaultEvent
	c2.CPU0.OnFault = func(ev m33.FaultEvent) { events = append(events, ev) }
	c2.Restore(snap)
	c2.Run(2) // second occurrence: add makes 2, post-fault clears it to 0
	if c2.CPU0.R[0] != 0 || len(events) != 1 || events[0].Nth != 2 ||
		events[0].RegBefore != 2 || events[0].RegAfter != 0 {
		t.Fatalf("post-restore: r0=%d events=%+v", c2.CPU0.R[0], events)
	}
	st = c2.CPU0.Faults().Status()[0]
	if !st.Fired || st.Seen != 2 {
		t.Fatalf("post-restore status = %+v", st)
	}
}

func TestChipFaultDebuggerStep(t *testing.T) {
	c := New()
	c.Debug = NewDebugger()
	const base = SRAMBase
	c.Write16(base, 0xEA4F)   // mov.w r0, r1
	c.Write16(base+2, 0x0001) // rn = r1
	c.Write16(base+4, 0xBF00) // nop
	c.CPU0.R[15] = base
	c.CPU0.R[13] = SRAMBase + 0x10000
	c.CPU0.R[1] = 0x55
	c.CPU1.Parked = true
	c.CPU0.SetFaults(mustFaultPlan(t, m33.FaultSpec{
		PC: base, Nth: 1, Kind: m33.FaultSkip,
	}))

	c.StepDebug(0)
	if c.CPU0.R[0] != 0 || c.CPU0.R[15] != base+4 {
		t.Fatalf("stepped fault: r0=%#x pc=%#x", c.CPU0.R[0], c.CPU0.R[15])
	}
	if !c.Debug.Stopped || c.Debug.StopReason != "step" || c.Debug.StopPC != base+4 {
		t.Fatalf("debugger stop = %q pc=%#x", c.Debug.StopReason, c.Debug.StopPC)
	}
	if !c.CPU0.Faults().Status()[0].Fired {
		t.Fatal("fault did not fire in StepDebug")
	}
}

func TestChipFaultDoesNotFireWhileIdle(t *testing.T) {
	c := New()
	c.CPU0.Sleeping = true
	c.CPU1.Parked = true
	c.CPU0.SetFaults(mustFaultPlan(t, m33.FaultSpec{
		PC: SRAMBase, Nth: 1, Kind: m33.FaultSkip,
	}))
	fired := false
	c.CPU0.OnFault = func(m33.FaultEvent) { fired = true }

	ran := c.Run(1000)
	if ran != 1000 || c.Cycles != 1000 {
		t.Fatalf("idle run advanced %d cycles (chip cycles %d), want 1000", ran, c.Cycles)
	}
	if fired || c.CPU0.Faults().Status()[0].Seen != 0 {
		t.Fatalf("idle run triggered a fault: fired=%v status=%+v", fired, c.CPU0.Faults().Status())
	}
	if c.CPU0.Cycles != 0 {
		t.Fatalf("idle run retired %d instructions", c.CPU0.Cycles)
	}
}
