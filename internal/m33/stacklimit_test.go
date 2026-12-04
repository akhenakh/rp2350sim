package m33

import "testing"

func TestStackLimitAbortsPush(t *testing.T) {
	c := New(newTestBus())
	c.SetStackLimits(0x7000, c.PSPLIM)
	c.R[13] = 0x7004
	c.MSP = c.R[13]
	calls := 0
	c.StackFault = func(*CPU) bool { calls++; return true }

	c.pushList(1 << 0) // new SP 0x7000 == limit, allowed
	if calls != 0 || c.R[13] != 0x7000 {
		t.Fatalf("push to the limit: calls=%d SP=%#x", calls, c.R[13])
	}
	c.pushList(1 << 0) // new SP 0x6ffc below the limit
	if calls != 1 || c.R[13] != 0x7000 {
		t.Fatalf("push below the limit: calls=%d SP=%#x", calls, c.R[13])
	}
}

func TestStackLimitUsesActiveStack(t *testing.T) {
	c := New(newTestBus())
	c.SetStackLimits(0x7000, 0x6000)
	c.CONTROL = 2 // thread uses PSP
	c.IPSR = 0
	c.R[13] = 0x6004
	c.PSP = c.R[13]
	calls := 0
	c.StackFault = func(*CPU) bool { calls++; return true }
	c.pushList(1<<0 | 1<<1) // 8 bytes: 0x5ffc is below PSPLIM
	if calls != 1 || c.R[13] != 0x6004 {
		t.Fatalf("PSP limit: calls=%d SP=%#x", calls, c.R[13])
	}

	// Handler mode always checks MSPLIM.
	c.IPSR = 6
	c.R[13] = 0x7000
	c.pushList(1 << 0)
	if calls != 2 || c.R[13] != 0x7000 {
		t.Fatalf("MSP limit in handler: calls=%d SP=%#x", calls, c.R[13])
	}
}

func TestStackLimitSetReg(t *testing.T) {
	c := New(newTestBus())
	c.SetStackLimits(0x7000, c.PSPLIM)
	c.R[13] = 0x7008
	calls := 0
	c.StackFault = func(*CPU) bool { calls++; return true }
	c.setReg(13, 0x6ff0)
	if calls != 1 || c.R[13] != 0x7008 {
		t.Fatalf("setReg below limit: calls=%d SP=%#x", calls, c.R[13])
	}
}

func runStackWrite(t *testing.T, hw1, hw2 uint16, sp, limit uint32) {
	t.Helper()
	b := newTestBusAt(0x20000000, 1<<16)
	c := New(b)
	c.IPSR = 0
	c.CONTROL = 0
	c.SetStackLimits(limit, 0) // MSPLIM
	c.R[13] = sp
	c.MSP = sp
	c.R[15] = 0x20000000
	b.Write16(0x20000000, hw1)
	b.Write16(0x20000002, hw2)

	calls := 0
	c.StackFault = func(*CPU) bool { calls++; return true }
	c.Step()

	if calls != 1 {
		t.Fatalf("StackFault calls = %d, want 1", calls)
	}
	if c.R[13] != sp {
		t.Fatalf("SP = %#x, want %#x", c.R[13], sp)
	}
	for a := limit - 16; a < limit; a += 4 {
		if got := b.Read32(a); got != 0 {
			t.Fatalf("memory below the limit at %#x = %#x", a, got)
		}
	}
}

func TestStackLimitLoadToSP(t *testing.T) {
	b := newTestBusAt(0x20000000, 1<<16)
	c := New(b)
	const limit = 0x20008000
	c.SetStackLimits(limit, 0)
	c.R[13] = limit
	c.MSP = limit
	c.R[0] = 0x20000000 // ldr.w sp, [r0]
	b.Write32(0x20000000, limit-16)
	b.Write16(0x20000010, 0xF8D0)
	b.Write16(0x20000012, 0xD000)
	c.R[15] = 0x20000010
	calls := 0
	c.StackFault = func(*CPU) bool { calls++; return true }
	c.Step()
	if calls != 1 {
		t.Fatalf("StackFault calls = %d, want 1", calls)
	}
	if c.R[13] != limit {
		t.Fatalf("SP = %#x, want unchanged %#x", c.R[13], limit)
	}

	// A load at or above the limit commits.
	b.Write32(0x20000000, limit+16)
	calls = 0
	c.R[15] = 0x20000010
	c.Step()
	if calls != 0 || c.R[13] != limit+16 {
		t.Fatalf("valid load: calls=%d SP=%#x", calls, c.R[13])
	}
}

func TestStackLimitPrechecksDescendingWrites(t *testing.T) {
	const limit = 0x20008000
	// strd r0, r1, [sp, #-8]!
	runStackWrite(t, 0xE96D, 0x0102, limit+4, limit)
	// str.w r0, [sp, #-8]!
	runStackWrite(t, 0xF84D, 0x0D08, limit+4, limit)
	// ldmdb sp!, {r0, r1}
	runStackWrite(t, 0xE93D, 0x0003, limit+4, limit)
	// vpush {d0, d1} (16 bytes)
	runStackWrite(t, 0xED2D, 0x0B04, limit+8, limit)
}
