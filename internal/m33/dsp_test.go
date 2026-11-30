package m33

import "testing"

// UDF.W (B<c>.W T3 with cond 1111) and the unallocated cond 1110 must halt,
// not branch through condTrue's AL fallback.
func TestUDFWideHalts(t *testing.T) {
	for _, tc := range []struct {
		name string
		hw1  uint16
	}{
		{"udf.w", 0xF7F0}, // cond 1111
		{"cond 1110", 0xF7B0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bus := codeBus()
			put16(t, bus, 0x9000, tc.hw1, 0xA000)
			c := New(bus)
			stepAt(t, c, 0x9000)
			if !c.Halted {
				t.Fatal("undefined wide branch did not halt")
			}
		})
	}
}

// The encodings come from llvm-mc -triple=thumbv8m.main -mattr=+dsp.
func TestParallelAddSub(t *testing.T) {
	cases := []struct {
		name string
		hw1  uint16
		hw2  uint16
		a, b uint32
		want uint32
	}{
		{"uqsub16 underflow", 0xfad2, 0xf156, 100<<16 | 50, 200<<16 | 60, 0},
		{"uqsub16 normal", 0xfad2, 0xf156, 0xffff<<16 | 50, 1<<16 | 20, 0xfffe<<16 | 30},
		{"uqadd16 saturates", 0xfa92, 0xf156, 0xff00<<16 | 10, 0x0100<<16 | 20, 0xffff<<16 | 30},
		{"sadd16 wraps", 0xfa92, 0xf106, 0x7fff<<16 | 0xfffe, 1<<16 | 2, 0x8000 << 16},
		{"shadd16 halves", 0xfa92, 0xf126, 0x4000<<16 | 0x2000, 0x4000<<16 | 0x2000, 0x4000<<16 | 0x2000},
		{"uadd8 lanes", 0xfa82, 0xf146, 0x01020304, 0x01010101, 0x02030405},
		{"uadd8 wraps", 0xfa82, 0xf146, 0xffffffff, 1, 0xffffff00},
		{"sasx", 0xfaa2, 0xf106, 100<<16 | 10, 20<<16 | 3, 103<<16 | 0xfff6},
		{"ssax", 0xfae2, 0xf106, 100<<16 | 10, 20<<16 | 3, 97<<16 | 30},
	}
	for _, tc := range cases {
		c := New(newTestBus())
		c.R[2] = tc.a
		c.R[6] = tc.b
		c.exec32Unary(tc.hw1, tc.hw2)
		if c.Halted {
			t.Fatalf("%s: halted: %s", tc.name, c.HaltReason)
		}
		if c.R[1] != tc.want {
			t.Fatalf("%s: r1 = %#08x, want %#08x", tc.name, c.R[1], tc.want)
		}
	}
}
