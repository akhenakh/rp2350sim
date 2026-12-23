package rp2350

import (
	"reflect"
	"testing"
)

func newPollTestChip(fuse bool, mask uint32) *Chip {
	c := New()
	c.DisablePollFusion = !fuse
	c.CPU1.Parked = true
	base := uint32(SRAMBase + 0x1000)
	c.Write16(base+0, 0x685D) // ldr r5, [r3, #4]  (PIO0 FSTAT)
	c.Write16(base+2, 0x4205) // tst r5, r0
	c.Write16(base+4, 0xD1FC) // bne base
	c.CPU0.R[15] = base
	c.CPU0.R[13] = SRAMBase + 0x8000
	c.CPU0.R[3] = pioBase0
	c.CPU0.R[0] = mask
	return c
}

func comparePollChips(t *testing.T, name string, a, b *Chip) {
	t.Helper()
	if a.Cycles != b.Cycles {
		t.Fatalf("%s: cycles %d != %d", name, a.Cycles, b.Cycles)
	}
	if a.Halted != b.Halted || a.Paused != b.Paused {
		t.Fatalf("%s: halted/paused %v/%v != %v/%v", name, a.Halted, a.Paused, b.Halted, b.Paused)
	}
	sa, sb := a.CPU0.Snapshot(), b.CPU0.Snapshot()
	if !reflect.DeepEqual(sa, sb) {
		t.Fatalf("%s: CPU state differs\nfused=%+v\nref=%+v", name, sa, sb)
	}
	if !reflect.DeepEqual(a.SRAM, b.SRAM) {
		t.Fatalf("%s: SRAM differs", name)
	}
	if !reflect.DeepEqual(a.Hang, b.Hang) {
		t.Fatalf("%s: hang differs: %+v vs %+v", name, a.Hang, b.Hang)
	}
}

func TestPollFusionLoopMatchesInterpreter(t *testing.T) {
	// bit 24 is TXNFULL for SM0 in reset state, so the loop stays taken.
	mask := uint32(1 << 24)
	for _, chunk := range []uint64{1, 7, 64, 4096} {
		ref := newPollTestChip(false, mask)
		fused := newPollTestChip(true, mask)
		for total := uint64(0); total < 8000; {
			n := min(chunk, 8000-total)
			ref.Run(n)
			fused.Run(n)
			total += n
		}
		if fused.PollFusedCycles() == 0 {
			t.Fatalf("chunk %d: fast path never engaged", chunk)
		}
		comparePollChips(t, "loop", fused, ref)
	}
}

func TestPollFusionHangDetectionMatchesInterpreter(t *testing.T) {
	mask := uint32(1 << 24)
	ref := newPollTestChip(false, mask)
	fused := newPollTestChip(true, mask)
	ref.HangCycles = 10_000
	fused.HangCycles = 10_000
	ref.Run(30_000)
	fused.Run(30_000)
	if fused.PollFusedCycles() == 0 {
		t.Fatal("fast path never engaged")
	}
	if fused.Hang == nil {
		t.Fatal("expected hang report")
	}
	comparePollChips(t, "hang", fused, ref)
}

func TestPollFusionExitAndRestore(t *testing.T) {
	// A mask bit that is clear makes the loop exit after one iteration; this
	// exercises the refusal/fallback path and normal resumption.
	mask := uint32(1 << 0) // RXFULL is clear for SM0
	ref := newPollTestChip(false, mask)
	fused := newPollTestChip(true, mask)
	ref.Run(6000)
	fused.Run(6000)
	comparePollChips(t, "exit", fused, ref)

	// Snapshot save/restore must resume identically in both modes.
	snap := fused.Snapshot()
	restored := newPollTestChip(true, mask)
	restored.Restore(snap)
	restored.Run(1000)
	if restored.PollFusedCycles() != 0 {
		t.Fatalf("restored chip reused fused cycles before detection: %d", restored.PollFusedCycles())
	}
	if !reflect.DeepEqual(restored.CPU0.Snapshot(), fused.CPU0.Snapshot()) {
		// The reference chip has run 6000 cycles, restored has only run 1000
		// after restore; compare against a freshly restored reference instead.
		refSnap := newPollTestChip(false, mask)
		refSnap.Restore(snap)
		refSnap.Run(1000)
		if !reflect.DeepEqual(restored.CPU0.Snapshot(), refSnap.CPU0.Snapshot()) {
			t.Fatal("restored fused CPU differs from restored reference")
		}
	}
}
