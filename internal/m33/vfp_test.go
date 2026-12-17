package m33

import (
	"math"
	"testing"
)

// TestVFPFused covers the fused multiply-add forms emitted by optimized C
// code (the Waveshare FatFs demo uses vfma.f32 in its time/bench paths).
func TestVFPFused(t *testing.T) {
	cases := []struct {
		name string
		hw1  uint16
		hw2  uint16
		want float32
	}{
		{"vfma", 0xEEA0, 0x0A81, 7},   // 1 + 2*3
		{"vfms", 0xEEA0, 0x0AC1, -5},  // 1 - 2*3
		{"vfnma", 0xEE90, 0x0AC1, 5},  // -1 + 2*3
		{"vfnms", 0xEE90, 0x0A81, -7}, // -1 - 2*3
		{"vnmla", 0xEE10, 0x0AC1, -7}, // -(1 + 2*3)
		{"vnmls", 0xEE10, 0x0A81, 5},  // -(1 - 2*3)
	}
	for _, tc := range cases {
		cpu := New(newTestBus())
		cpu.S[0] = math.Float32bits(1)
		cpu.S[1] = math.Float32bits(2)
		cpu.S[2] = math.Float32bits(3)
		cpu.exec32Coproc(tc.hw1, tc.hw2)
		if got := math.Float32frombits(cpu.S[0]); got != tc.want {
			t.Errorf("%s = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestVFPExceptionFlagsAndVMSR(t *testing.T) {
	cpu := New(newTestBus())
	cpu.S[1] = math.Float32bits(1)
	cpu.S[2] = 0
	cpu.exec32Coproc(0xEE80, 0x0A81) // vdiv.f32 s0, s1, s2
	if !math.IsInf(float64(math.Float32frombits(cpu.S[0])), 1) {
		t.Fatalf("1/0 = %v, want +Inf", math.Float32frombits(cpu.S[0]))
	}
	if cpu.FPSCR&fpscrDZC == 0 {
		t.Fatal("VDIV 1/0 did not set DZC")
	}

	cpu.S[1] = math.Float32bits(1)
	cpu.S[2] = math.Float32bits(float32(math.Ldexp(1, -24))) // lost when added to 1
	cpu.exec32Coproc(0xEE30, 0x0A81)                         // vadd.f32 s0, s1, s2
	if cpu.S[0] != math.Float32bits(1) || cpu.FPSCR&(fpscrDZC|fpscrIXC) != fpscrDZC|fpscrIXC {
		t.Fatalf("cumulative inexact VADD flags: result=%#x FPSCR=%#x", cpu.S[0], cpu.FPSCR)
	}

	cpu.S[2] = 0x01000001            // 16777217 is not exactly representable as float32
	cpu.exec32Coproc(0xEEB8, 0x0AC1) // vcvt.f32.s32 s0, s2
	if cpu.FPSCR&fpscrIXC == 0 {
		t.Fatal("inexact integer-to-float conversion did not set IXC")
	}

	cpu.R[0] = fpscrN | fpscrDZC | fpscrIXC
	cpu.exec32Coproc(0xEEE1, 0x0A10) // vmsr fpscr, r0
	if got := cpu.FPSCR & (fpscrN | fpscrDZC | fpscrIXC); got != fpscrN|fpscrDZC|fpscrIXC {
		t.Fatalf("VMSR FPSCR = %#x, want cumulative flags retained", got)
	}
	cpu.R[0] = 0
	cpu.exec32Coproc(0xEEE1, 0x0A10) // vmsr fpscr, r0
	if cpu.FPSCR != 0 {
		t.Fatalf("VMSR zero left FPSCR=%#x", cpu.FPSCR)
	}
}

// TestVCVTIntBits checks that float-to-integer conversions write the integer
// bit pattern, not an IEEE-754 float re-encoding of the integer.
func TestVCVTIntBits(t *testing.T) {
	cases := []struct {
		name string
		hw1  uint16
		hw2  uint16
		in   float32
		want uint32
	}{
		{"vcvt.s32.f32", 0xEEBD, 0x0AE0, 3.7, 3},
		{"vcvt.s32.f32 negative", 0xEEBD, 0x0AE0, -3.7, 0xFFFFFFFD},
		{"vcvt.u32.f32", 0xEEBC, 0x0AE0, 3.7, 3},
	}
	for _, tc := range cases {
		cpu := New(newTestBus())
		cpu.S[1] = math.Float32bits(tc.in)
		cpu.exec32Coproc(tc.hw1, tc.hw2)
		if cpu.Halted {
			t.Fatalf("%s halted: %s", tc.name, cpu.HaltReason)
		}
		if got := cpu.S[0]; got != tc.want {
			t.Errorf("%s = %#x, want %#x", tc.name, got, tc.want)
		}
	}
}

// TestVFPMultiLoadStore covers non-writeback VLDMIA/VSTMIA. Their W=0,
// L=1/0 encoding overlaps the single-register VLDR/VSTR pattern; P=0 is what
// distinguishes the block forms.
func TestVFPMultiLoadStore(t *testing.T) {
	cpu := New(newExecBus())
	cpu.R[0] = 0x20000400
	for i := range 4 {
		cpu.Bus.Write32(cpu.R[0]+uint32(i*4), math.Float32bits(float32(i+1)))
	}
	cpu.exec32Coproc(0xEC90, 0x0A04) // vldmia r0, {s0-s3}
	if cpu.Halted {
		t.Fatalf("vldmia halted: %s", cpu.HaltReason)
	}
	for i := range 4 {
		if got := math.Float32frombits(cpu.S[i]); got != float32(i+1) {
			t.Fatalf("s%d = %v, want %v", i, got, float32(i+1))
		}
	}
	if cpu.R[0] != 0x20000400 {
		t.Fatalf("non-writeback vldmia changed r0 to %#x", cpu.R[0])
	}
	cpu.R[0] = 0x20000600
	for i := range 4 {
		cpu.Bus.Write32(cpu.R[0]+uint32(i*4), math.Float32bits(float32(i+20)))
	}
	cpu.exec32Coproc(0xECB0, 0x0A04) // vldmia r0!, {s0-s3}
	if cpu.R[0] != 0x20000610 {
		t.Fatalf("writeback vldmia left r0 at %#x, want 0x20000610", cpu.R[0])
	}

	cpu.R[0] = 0x20000500
	for i := range 4 {
		cpu.S[i] = math.Float32bits(float32(i + 10))
	}
	cpu.exec32Coproc(0xEC80, 0x0A04) // vstmia r0, {s0-s3}
	for i := range 4 {
		got := math.Float32frombits(cpu.Bus.Read32(cpu.R[0] + uint32(i*4)))
		if got != float32(i+10) {
			t.Fatalf("stored s%d = %v, want %v", i, got, float32(i+10))
		}
	}
}

// TestVFPDoubleRegisterBounds checks that an undefined D16-D31 encoding halts
// the guest instead of panicking the host on S[32].
func TestVFPDoubleRegisterBounds(t *testing.T) {
	cpu := New(newExecBus())
	cpu.R[0] = 0x20000400
	cpu.exec32Coproc(0xEDD0, 0x0B00) // vldr d16, [r0]
	if !cpu.Halted {
		t.Fatal("undefined D16 load did not halt")
	}
	if cpu.HaltReason != "undefined VFP double register" {
		t.Fatalf("halt reason = %q", cpu.HaltReason)
	}
}

// TestVFPFlagTransfers checks the VMRS/VMSR masks: VMRS only copies NZCV
// (APSR.Q belongs to the DSP extension, not FPSCR.QC) and VMSR keeps the
// implemented modes AHP/DN/FZ/RMode.
func TestVFPFlagTransfers(t *testing.T) {
	cpu := New(newExecBus())
	cpu.APSR = flagQ | fpscrN | fpscrV
	cpu.FPSCR = fpscrZ | fpscrC | 1<<27 // Z, C, QC
	cpu.exec32Coproc(0xEEF1, 0xFA10)    // vmrs APSR_nzcv, fpscr
	if cpu.APSR&flagQ == 0 {
		t.Fatal("VMRS cleared APSR.Q")
	}
	if cpu.APSR&fpscrN != 0 || cpu.APSR&fpscrV != 0 ||
		cpu.APSR&fpscrZ == 0 || cpu.APSR&fpscrC == 0 {
		t.Fatalf("APSR after VMRS = %#x", cpu.APSR)
	}

	want := uint32(1<<26 | 1<<25 | 1<<24 | 3<<22 | 1<<7 | 0x1F)
	cpu.R[0] = want | 0x0000_0040    // bit 6 is reserved
	cpu.exec32Coproc(0xEEE1, 0x0A10) // vmsr fpscr, r0
	if cpu.FPSCR != want {
		t.Fatalf("FPSCR = %#x, want %#x", cpu.FPSCR, want)
	}
}

// TestVFPFPCARespectsASPEN checks that executing an FP instruction only sets
// CONTROL.FPCA when automatic state preservation is enabled.
func TestVFPFPCARespectsASPEN(t *testing.T) {
	cpu := New(newExecBus())
	cpu.FPCCR = 0 // ASPEN and LSPEN clear
	cpu.CONTROL = 0
	cpu.exec32Coproc(0xEE30, 0x0A81) // vadd.f32 s0, s1, s2
	if cpu.CONTROL&4 != 0 {
		t.Fatal("FPCA set with ASPEN clear")
	}
	if !cpu.FPUActive {
		t.Fatal("FPU not marked active with ASPEN clear")
	}

	cpu.FPCCR = fpcASPN
	cpu.CONTROL = 0
	cpu.exec32Coproc(0xEE30, 0x0A81)
	if cpu.CONTROL&4 == 0 {
		t.Fatal("FPCA not set with ASPEN enabled")
	}
}

// TestVFPDoubleMoveUndefined checks that VMOV.F64 Dd, Dm halts even for
// D0-D15: FPv5-SP has no double-precision data processing, and a D16-D31
// encoding used to index past S[31] and panic the host.
func TestVFPDoubleMoveUndefined(t *testing.T) {
	for _, hw2 := range []uint16{0x0B41, 0x5B61} { // vmov.f64 d0,d1 / d5,d17
		cpu := New(newExecBus())
		cpu.exec32Coproc(0xEEB0, hw2)
		if !cpu.Halted {
			t.Fatalf("%04x: undefined VMOV.F64 did not halt", hw2)
		}
		if cpu.HaltReason != "undefined VFP double register" {
			t.Fatalf("%04x: halt reason = %q", hw2, cpu.HaltReason)
		}
	}
}

// TestVFPBlockOddStart guards the VMOV Dm,Rt,Rt2 dispatch mask: the
// non-writeback VSTMIA/VLDMIA forms starting at an odd single register
// (ECC0/ECD0) used to be mistaken for the double core transfer.
func TestVFPBlockOddStart(t *testing.T) {
	cpu := New(newExecBus())
	cpu.R[0] = 0x20000500
	cpu.S[1] = math.Float32bits(11)
	cpu.S[2] = math.Float32bits(22)
	cpu.exec32Coproc(0xECC0, 0x0A02) // vstmia r0, {s1-s2}
	if cpu.Halted {
		t.Fatalf("vstmia odd start halted: %s", cpu.HaltReason)
	}
	if cpu.R[0] != 0x20000500 {
		t.Fatalf("non-writeback vstmia changed r0 to %#x", cpu.R[0])
	}
	if got := cpu.Bus.Read32(0x20000500); got != math.Float32bits(11) {
		t.Fatalf("store s1 = %#x", got)
	}
	if got := cpu.Bus.Read32(0x20000504); got != math.Float32bits(22) {
		t.Fatalf("store s2 = %#x", got)
	}
	cpu.S[1], cpu.S[2] = 0, 0
	cpu.exec32Coproc(0xECD0, 0x0A02) // vldmia r0, {s1-s2}
	if cpu.Halted {
		t.Fatalf("vldmia odd start halted: %s", cpu.HaltReason)
	}
	if math.Float32frombits(cpu.S[1]) != 11 || math.Float32frombits(cpu.S[2]) != 22 {
		t.Fatalf("load odd start = %v,%v", math.Float32frombits(cpu.S[1]), math.Float32frombits(cpu.S[2]))
	}
}

// TestVFPVMOVDoubleStillWorks checks the corrected mask still matches
// EC4x/EC5x.
func TestVFPVMOVDoubleStillWorks(t *testing.T) {
	cpu := New(newTestBus())
	cpu.R[2], cpu.R[3] = 0x11223344, 0x55667788
	cpu.exec32Coproc(0xEC43, 0x2B15) // vmov d5, r2, r3
	if cpu.Halted {
		t.Fatalf("vmov d5 halted: %s", cpu.HaltReason)
	}
	if cpu.S[10] != 0x11223344 || cpu.S[11] != 0x55667788 {
		t.Fatalf("d5 = %#x %#x", cpu.S[10], cpu.S[11])
	}
	cpu.R[2], cpu.R[3] = 0, 0
	cpu.exec32Coproc(0xEC53, 0x2B15) // vmov r2, r3, d5
	if cpu.R[2] != 0x11223344 || cpu.R[3] != 0x55667788 {
		t.Fatalf("vmov read = %#x %#x", cpu.R[2], cpu.R[3])
	}
}

// TestVFPVMOVSinglePair checks the coproc-10 form keeps the low register bit:
// vmov s1, s2, r0, r1 is EC41 0A30, not S0/S1.
func TestVFPVMOVSinglePair(t *testing.T) {
	cpu := New(newTestBus())
	cpu.R[0], cpu.R[1] = 0x11223344, 0x55667788
	cpu.exec32Coproc(0xEC41, 0x0A30) // vmov s1, s2, r0, r1
	if cpu.Halted {
		t.Fatalf("vmov s1,s2 halted: %s", cpu.HaltReason)
	}
	if cpu.S[1] != 0x11223344 || cpu.S[2] != 0x55667788 {
		t.Fatalf("s1,s2 = %#x %#x", cpu.S[1], cpu.S[2])
	}
	cpu.R[0], cpu.R[1] = 0, 0
	cpu.exec32Coproc(0xEC51, 0x0A30) // vmov r0, r1, s1, s2
	if cpu.R[0] != 0x11223344 || cpu.R[1] != 0x55667788 {
		t.Fatalf("vmov s1,s2 read = %#x %#x", cpu.R[0], cpu.R[1])
	}
}

// TestVFPVMOVHighDoubleRejected covers D16-D31: the assembler rejects them,
// and the encoding must halt instead of aliasing D0-D15.
func TestVFPVMOVHighDoubleRejected(t *testing.T) {
	for _, hw2 := range []uint16{0x0B33, 0x0B3F} { // d19 and d31 forms
		cpu := New(newTestBus())
		cpu.exec32Coproc(0xEC41, hw2)
		if !cpu.Halted || cpu.HaltReason != "undefined VFP double register" {
			t.Fatalf("%04x: halted=%v reason=%q", hw2, cpu.Halted, cpu.HaltReason)
		}
	}
	cpu := New(newTestBus())
	cpu.exec32Coproc(0xEC41, 0x0A3F) // s31, s32: no consecutive partner
	if !cpu.Halted || cpu.HaltReason != "undefined VFP single register pair" {
		t.Fatalf("s31 pair halted=%v reason=%q", cpu.Halted, cpu.HaltReason)
	}
}

// Only VRINTX reports inexact; the other VRINT forms leave FPSCR.IXC alone
// (ARMv8 FPRoundInt's exact argument). The FE-space forms are .F32 only on
// FPv5-SP; F16 and F64 encodings are UNDEFINED and must halt.
func TestVFPRoundFlagsAndDecoding(t *testing.T) {
	run := func(hw1, hw2 uint16, in float32) (*CPU, float32) {
		t.Helper()
		cpu := New(newTestBus())
		cpu.S[1] = math.Float32bits(in)
		cpu.exec32Coproc(hw1, hw2)
		return cpu, math.Float32frombits(cpu.S[0])
	}

	if cpu, got := run(0xFEB9, 0x0A60, 2.5); got != 2 || cpu.FPSCR&fpscrIXC != 0 {
		t.Fatalf("vrintn 2.5 = %v IXC=%v, want 2 and no inexact", got, cpu.FPSCR&fpscrIXC != 0)
	}
	if cpu, got := run(0xEEB7, 0x0A60, 2.5); got != 2 || cpu.FPSCR&fpscrIXC == 0 {
		t.Fatalf("vrintx 2.5 = %v IXC=%v, want 2 and inexact", got, cpu.FPSCR&fpscrIXC != 0)
	}
	if cpu, got := run(0xEEB6, 0x0A60, 1.9); got != 2 || cpu.FPSCR&fpscrIXC != 0 {
		t.Fatalf("vrintr 1.9 = %v IXC=%v, want 2 and no inexact", got, cpu.FPSCR&fpscrIXC != 0)
	}
	if cpu, got := run(0xEEB6, 0x0A60, -1.9); got != -2 || cpu.FPSCR&fpscrIXC != 0 {
		t.Fatalf("vrintr -1.9 = %v IXC=%v", got, cpu.FPSCR&fpscrIXC != 0)
	}

	// RMode=11 (toward zero): VRINTR and VRINTX honour it.
	cpu := New(newTestBus())
	cpu.FPSCR = 3 << 22
	cpu.S[1] = math.Float32bits(1.9)
	cpu.exec32Coproc(0xEEB6, 0x0A60) // vrintr
	if got := math.Float32frombits(cpu.S[0]); got != 1 {
		t.Fatalf("vrintr RZ = %v, want 1", got)
	}
	cpu = New(newTestBus())
	cpu.FPSCR = 3 << 22
	cpu.S[1] = math.Float32bits(-1.9)
	cpu.exec32Coproc(0xEEB7, 0x0A60) // vrintx
	if got := math.Float32frombits(cpu.S[0]); got != -1 {
		t.Fatalf("vrintx RZ = %v, want -1", got)
	}
	if cpu.FPSCR&fpscrIXC == 0 {
		t.Fatal("vrintx did not report inexact")
	}

	for _, tc := range []struct {
		name     string
		hw1, hw2 uint16
	}{
		{"vrinta.f64", 0xFEB8, 0x0B41},
		{"vrinta.f16", 0xFEB8, 0x0940},
	} {
		cpu := New(newTestBus())
		cpu.exec32Coproc(tc.hw1, tc.hw2)
		if !cpu.Halted {
			t.Fatalf("%s did not halt", tc.name)
		}
	}
}

// TestVFPRoundToIntegral covers the ARMv8 VRINT forms emitted by floorf,
// ceilf and friends (read_vsys uses vrintm.f32).
func TestVFPRoundToIntegral(t *testing.T) {
	cases := []struct {
		name string
		hw1  uint16
		want float32
	}{
		{"vrintn 2.5", 0xFEB9, 2},   // ties to even
		{"vrintn 3.5", 0xFEB9, 4},   // ties to even
		{"vrinta -2.5", 0xFEB8, -3}, // ties away from zero
		{"vrintp -1.2", 0xFEBA, -1},
		{"vrintm -1.2", 0xFEBB, -2},
		{"vrintz", 0xEEB6, 1},
	}
	for _, tc := range cases {
		cpu := New(newTestBus())
		in := float32(-1.2)
		switch tc.name {
		case "vrintn 2.5":
			in = 2.5
		case "vrintn 3.5":
			in = 3.5
		case "vrinta -2.5":
			in = -2.5
		case "vrintz":
			in = 1.9
		}
		cpu.S[1] = math.Float32bits(in)
		hw2 := uint16(0x0A60)
		if tc.name == "vrintz" {
			hw2 = 0x0AE0
		}
		cpu.exec32Coproc(tc.hw1, hw2)
		if cpu.Halted {
			t.Fatalf("%s halted: %s", tc.name, cpu.HaltReason)
		}
		if got := math.Float32frombits(cpu.S[0]); got != tc.want {
			t.Errorf("%s(%v) = %v, want %v", tc.name, in, got, tc.want)
		}
	}
}

// TestVFPSelect covers VSEL<c>.F32 in the FE space, emitted by the compiler
// for conditional float expressions. Encodings from llvm-mc -mcpu=cortex-m33.
func TestVFPSelect(t *testing.T) {
	cases := []struct {
		name     string
		hw1, hw2 uint16
		apsr     uint32
		sd       int
		sn, sm   int
		want     float32
	}{
		// vseleq.f32 s14, s14, s15 (destination overlaps Sn)
		{"eq taken", 0xFE07, 0x7A27, flagZ, 14, 14, 15, 2},
		{"eq not taken", 0xFE07, 0x7A27, 0, 14, 14, 15, 3},
		// vselvs.f32 s0, s1, s2
		{"vs taken", 0xFE10, 0x0A81, flagV, 0, 1, 2, 2},
		{"vs not taken", 0xFE10, 0x0A81, 0, 0, 1, 2, 3},
		// vselge.f32 s3, s4, s5
		{"ge taken n=v=0", 0xFE62, 0x1A22, 0, 3, 4, 5, 2},
		{"ge taken n=v=1", 0xFE62, 0x1A22, flagN | flagV, 3, 4, 5, 2},
		{"ge not taken", 0xFE62, 0x1A22, flagN, 3, 4, 5, 3},
		// vselgt.f32 s6, s7, s8
		{"gt taken", 0xFE33, 0x3A84, 0, 6, 7, 8, 2},
		{"gt zeq", 0xFE33, 0x3A84, flagZ, 6, 7, 8, 3},
		{"gt n!=v", 0xFE33, 0x3A84, flagN, 6, 7, 8, 3},
		// Register-field boundaries (D/N/M split bits).
		// vselgt.f32 s31, s0, s15 (destination overlaps Sm)
		{"gt s31 overlaps Sm", 0xFE70, 0xFA27, 0, 31, 0, 15, 2},
		{"gt s31 not taken", 0xFE70, 0xFA27, flagZ, 31, 0, 15, 3},
		// vseleq.f32 s31, s16, s31
		{"eq s31 overlaps Sm", 0xFE48, 0xFA2F, flagZ, 31, 16, 31, 2},
		// vselvs.f32 s16, s31, s0
		{"vs s31 source", 0xFE1F, 0x8A80, flagV, 16, 31, 0, 2},
		// vselge.f32 s0, s31, s16
		{"ge s31 source", 0xFE2F, 0x0A88, 0, 0, 31, 16, 2},
	}
	for _, tc := range cases {
		cpu := New(newTestBus())
		cpu.APSR = tc.apsr
		cpu.S[tc.sn] = math.Float32bits(2)
		cpu.S[tc.sm] = math.Float32bits(3)
		cpu.exec32Coproc(tc.hw1, tc.hw2)
		if cpu.Halted {
			t.Fatalf("%s halted: %s", tc.name, cpu.HaltReason)
		}
		if got := math.Float32frombits(cpu.S[tc.sd]); got != tc.want {
			t.Errorf("%s: s%d = %v, want %v", tc.name, tc.sd, got, tc.want)
		}
		if cpu.APSR != tc.apsr || cpu.FPSCR != 0 {
			t.Errorf("%s modified flags: APSR=%#x FPSCR=%#x", tc.name, cpu.APSR, cpu.FPSCR)
		}
	}
}

func TestVFPSelectRejectsInvalidEncoding(t *testing.T) {
	for _, hw2 := range []uint16{0x0B01, 0x0901, 0x0A10, 0x0A40} {
		cpu := New(newTestBus())
		cpu.exec32Coproc(0xFE00, hw2)
		if !cpu.Halted {
			t.Fatalf("hw2 %04x: VSEL did not halt", hw2)
		}
	}
}

// TestVFPDispatchFESpace exhausts the FE instruction-space low byte. Bit 7
// selects VRINT (1) from VSEL (0); every valid form must execute and every
// reserved encoding must halt instead of falling into the wrong decoder.
func TestVFPDispatchFESpace(t *testing.T) {
	for low := 0; low <= 0xFF; low++ {
		hw1 := uint16(0xFE00 | low)
		cpu := New(newTestBus())
		if low&0x80 == 0 {
			// VSEL<c>.F32 takes a valid .F32 hw2.
			cpu.exec32Coproc(hw1, 0x0A00)
			if cpu.Halted {
				t.Fatalf("VSEL %04x halted: %s", hw1, cpu.HaltReason)
			}
			continue
		}
		validRound := low&0xB0 == 0xB0 && low&0xF >= 8 && low&0xF <= 11
		cpu.exec32Coproc(hw1, 0x0A40)
		if validRound && cpu.Halted {
			t.Fatalf("VRINT %04x halted: %s", hw1, cpu.HaltReason)
		}
		if !validRound && !cpu.Halted {
			t.Fatalf("reserved %04x did not halt", hw1)
		}
	}
}
