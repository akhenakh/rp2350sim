package rp2350

import "testing"

const interpSIO = uint32(SIOBase)

const interpDefaultCtrl = 31 << 10 // shift 0, mask 0..31

func TestInterpTimesTable(t *testing.T) {
	c := New()
	c.core = 0
	base := interpSIO + interp0Base
	c.Write32(base+interpCtrl0, interpDefaultCtrl)
	c.Write32(base+interpAccum0, 0)
	c.Write32(base+interpBase0, 9)
	for i := 1; i <= 10; i++ {
		if got := c.Read32(base + interpPop0); got != uint32(9*i) {
			t.Fatalf("pop[0] #%d = %d, want %d", i, got, 9*i)
		}
	}
}

func TestInterpMovingMask(t *testing.T) {
	c := New()
	c.core = 0
	base := interpSIO + interp0Base
	c.Write32(base+interpAccum0, 0x1234abcd)
	want := []uint32{0x0d, 0xc0, 0xb00, 0xa000, 0x40000, 0x300000, 0x2000000, 0x10000000}
	for i, w := range want {
		ctrl := uint32(i*4)<<5 | uint32(i*4+3)<<10
		c.Write32(base+interpCtrl0, ctrl)
		if got := c.Read32(base + interpAccum0Add); got != w {
			t.Fatalf("nibble %d = %#x, want %#x", i, got, w)
		}
	}
	// SIGNED extends from the masked MSB.
	for i, w := range []uint32{0xfffffffd, 0xffffffc0, 0xfffffb00, 0xffffa000, 0x40000, 0x300000, 0x2000000, 0x10000000} {
		ctrl := uint32(1)<<15 | uint32(i*4)<<5 | uint32(i*4+3)<<10
		c.Write32(base+interpCtrl0, ctrl)
		if got := c.Read32(base + interpAccum0Add); got != w {
			t.Fatalf("signed nibble %d = %#x, want %#x", i, got, w)
		}
	}
}

func TestInterpCrossLanes(t *testing.T) {
	c := New()
	c.core = 0
	base := interpSIO + interp0Base
	c.Write32(base+interpCtrl0, interpDefaultCtrl|1<<17)
	c.Write32(base+interpCtrl1, interpDefaultCtrl|1<<17)
	c.Write32(base+interpAccum0, 123)
	c.Write32(base+interpAccum1, 456)
	c.Write32(base+interpBase0, 1)
	c.Write32(base+interpBase1, 0)
	wantPeek := []uint32{124, 457, 125, 458, 126}
	wantPop := []uint32{456, 124, 457, 125, 458}
	for i := range wantPeek {
		peek0 := c.Read32(base + interpPeek0)
		pop1 := c.Read32(base + interpPop1)
		if peek0 != wantPeek[i] || pop1 != wantPop[i] {
			t.Fatalf("step %d: peek0=%d pop1=%d, want %d/%d", i, peek0, pop1, wantPeek[i], wantPop[i])
		}
	}
}

func TestInterpBlend(t *testing.T) {
	c := New()
	c.core = 0
	base := interpSIO + interp0Base
	c.Write32(base+interpCtrl0, interpDefaultCtrl|1<<21)
	c.Write32(base+interpCtrl1, interpDefaultCtrl)
	c.Write32(base+interpBase0, 500)
	c.Write32(base+interpBase1, 1000)
	want := []uint32{500, 582, 666, 748, 832, 914, 998}
	for i, w := range want {
		c.Write32(base+interpAccum1, uint32(255*i/6))
		if got := c.Read32(base + interpPeek1); got != w {
			t.Fatalf("blend %d = %d, want %d", i, got, w)
		}
	}
}

func TestInterpClamp(t *testing.T) {
	c := New()
	c.core = 0
	base := interpSIO + interp1Base
	ctrl := uint32(2) | uint32(29)<<10 | uint32(1)<<15 | uint32(1)<<21
	c.Write32(base+interpCtrl0, ctrl)
	c.Write32(base+interpBase0, 0)
	c.Write32(base+interpBase1, 255)
	want := []uint32{0, 0, 0, 0, 0, 64, 128, 192, 255}
	for i, in := range []int32{-1024, -768, -512, -256, 0, 256, 512, 768, 1024} {
		c.Write32(base+interpAccum0, uint32(in))
		if got := c.Read32(base + interpPeek0); got != want[i] {
			t.Fatalf("clamp %d = %d, want %d", in, got, want[i])
		}
	}
}
