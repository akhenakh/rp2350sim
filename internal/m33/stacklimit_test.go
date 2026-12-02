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
