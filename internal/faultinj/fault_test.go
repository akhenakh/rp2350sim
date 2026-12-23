package faultinj

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/akhenakh/rp2350sim/internal/debug"
	"github.com/akhenakh/rp2350sim/internal/m33"
	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

func testInfo() *debug.Info {
	return &debug.Info{Functions: []debug.Function{
		{Name: "main.worker", Linkage: "main.worker", Addr: 0x10000100},
		{Name: "sensor_task", Linkage: "sensor_task", Addr: 0x20000020},
	}}
}

func TestParseKV(t *testing.T) {
	spec, err := ParseKV("core=1,nth=3,pc=0x10000200,kind=reg_bitflip,reg=3,bit=31,when=after")
	if err != nil {
		t.Fatal(err)
	}
	if spec.Core != 1 || spec.Nth != 3 || spec.PC != "0x10000200" ||
		spec.Kind != "reg-bitflip" || spec.Reg != "r3" || spec.Bit == nil || *spec.Bit != 31 ||
		spec.When != "after" {
		t.Fatalf("spec = %+v", spec)
	}
	if got := spec.KV(); got != "pc=0x10000200,kind=reg-bitflip,core=1,nth=3,reg=r3,bit=31,when=after" {
		t.Fatalf("KV = %q", got)
	}
	skip, err := ParseKV("pc=main,kind=skip")
	if err != nil {
		t.Fatal(err)
	}
	if skip.Nth != 1 || skip.Core != 0 || skip.When != "before" || skip.Kind != "skip" {
		t.Fatalf("defaults = %+v", skip)
	}
	zero, err := ParseKV("pc=0x10000000,kind=reg-zero,reg=14")
	if err != nil || zero.Reg != "r14" {
		t.Fatalf("reg14 = %+v, %v", zero, err)
	}
}

func TestSkewAndWindowSpecs(t *testing.T) {
	cases := []struct {
		kv      string
		kvCanon string
		kind    m33.FaultKind
		skew    int32
		window  uint32
	}{
		{"pc=0x10000000,kind=pc-skew,skew=-2", "pc=0x10000000,kind=pc-skew,skew=-2", m33.FaultPCSkew, -2, 1},
		{"pc=0x10000000,kind=fetch-skew,skew=4", "pc=0x10000000,kind=fetch-skew,skew=4", m33.FaultFetchSkew, 4, 1},
		{"pc=0x10000000,kind=skip,window=3", "pc=0x10000000,kind=skip,window=3", m33.FaultSkip, 0, 3},
		{"pc=0x10000000,kind=opcode-bitflip,bit=0,window=4", "pc=0x10000000,kind=opcode-bitflip,bit=0,window=4", m33.FaultOpcodeBitFlip, 0, 4},
	}
	for _, tc := range cases {
		spec, err := ParseKV(tc.kv)
		if err != nil {
			t.Fatalf("ParseKV(%q): %v", tc.kv, err)
		}
		if spec.Kind != tc.kind.String() || spec.Skew != tc.skew || spec.Window != tc.window {
			t.Fatalf("ParseKV(%q) = %+v", tc.kv, spec)
		}
		if got := spec.KV(); got != tc.kvCanon {
			t.Fatalf("KV(%q) = %q, want %q", tc.kv, got, tc.kvCanon)
		}
		resolved, err := spec.Resolve(testInfo())
		if err != nil {
			t.Fatal(err)
		}
		if resolved.Kind != tc.kind || resolved.Skew != tc.skew || resolved.Window != tc.window {
			t.Fatalf("Resolve(%q) = %+v", tc.kv, resolved)
		}
	}
	for _, bad := range []string{
		"pc=main,kind=pc-skew",
		"pc=main,kind=pc-skew,skew=0",
		"pc=main,kind=pc-skew,skew=1",
		"pc=main,kind=fetch-skew,skew=4098",
		"pc=main,kind=skip,skew=2",
		"pc=main,kind=pc-skew,skew=2,reg=r0",
		"pc=main,kind=pc-skew,skew=2,bit=1",
		"pc=main,kind=skip,window=0",
		"pc=main,kind=reg-zero,reg=r0,window=2",
		"pc=main,kind=pc-skew,skew=2,when=after",
	} {
		if got, err := ParseKV(bad); err == nil {
			t.Errorf("ParseKV(%q) accepted: %+v", bad, got)
		}
	}

	var doc struct {
		Faults []Spec `yaml:"faults"`
	}
	if err := yaml.Unmarshal([]byte(`
faults:
  - { pc: main.worker, kind: fetch-skew, skew: 2 }
  - { pc: main.worker, kind: skip, window: 3 }
`), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Faults) != 2 || doc.Faults[0].Skew != 2 || doc.Faults[0].Window != 1 ||
		doc.Faults[1].Window != 3 || doc.Faults[1].Skew != 0 {
		t.Fatalf("YAML skew/window = %+v", doc.Faults)
	}
	withBad := []string{
		"faults: [{pc: main.worker, kind: pc-skew, skew: 0}]",
		"faults: [{pc: main.worker, kind: paint, skew: 2}]",
		"faults: [{pc: main.worker, kind: skip, window: 0}]",
		"faults: [{pc: main.worker, kind: fetch-skew, skew: 3}]",
	}
	for _, src := range withBad {
		var d struct {
			Faults []Spec `yaml:"faults"`
		}
		if err := yaml.Unmarshal([]byte(src), &d); err == nil {
			t.Errorf("YAML accepted: %s -> %+v", src, d.Faults)
		}
	}
}

func TestParseKVErrors(t *testing.T) {
	bad := []string{
		"", "kind=skip", "pc=0x10000000", "pc=0x10000000,kind=skip,bogus=1",
		"pc=0x10000000,pc=0x10000000,kind=skip", "pc=0x10000000,kind=skip,core=2",
		"pc=0x10000000,kind=skip,nth=0", "pc=0x10000001,kind=skip",
		"pc=0x10000000,kind=bogus", "pc=0x10000000,kind=skip,when=after",
		"pc=0x10000000,kind=skip,when=sometimes", "pc=0x10000000,kind=reg-zero",
		"pc=0x10000000,kind=reg-zero,reg=r15", "pc=0x10000000,kind=reg-bitflip,reg=r1",
		"pc=0x10000000,kind=opcode-bitflip,bit=32", "pc=0x10000000,kind=skip,reg=r1",
		"pc=0x10000000,kind=skip,bit=1", "pc=0x10000000,kind=reg-zero,reg=r1,bit=1",
		"pc=0x10000000,kind=skip,reg", "pc=0x10000000,kind=skip,,when=before",
		"pc=0x10000000,kind=skip,=x", "pc=0x10000000,kind=skip,reg=",
	}
	for _, s := range bad {
		if got, err := ParseKV(s); err == nil {
			t.Errorf("ParseKV(%q) accepted: %+v", s, got)
		}
	}
}

func TestYAMLSpec(t *testing.T) {
	var doc struct {
		Faults []Spec `yaml:"faults"`
	}
	err := yaml.Unmarshal([]byte(`
faults:
  - { pc: main.worker, kind: reg-bitflip, reg: r3, bit: 7, when: after, nth: 2 }
  - { pc: 0x10000200, kind: skip }
  - { core: 1, pc: 268435456, kind: opcode-bitflip, bit: 16 }
`), &doc)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Faults) != 3 {
		t.Fatalf("faults = %+v", doc.Faults)
	}
	f0 := doc.Faults[0]
	if f0.PC != "main.worker" || f0.Kind != "reg-bitflip" || f0.Reg != "r3" ||
		f0.Bit == nil || *f0.Bit != 7 || f0.When != "after" || f0.Nth != 2 {
		t.Fatalf("fault0 = %+v", f0)
	}
	if f1 := doc.Faults[1]; f1.PC != "0x10000200" || f1.Nth != 1 || f1.When != "before" {
		t.Fatalf("fault1 = %+v", f1)
	}
	if f2 := doc.Faults[2]; f2.Core != 1 || f2.PC != "0x10000000" || f2.Bit == nil || *f2.Bit != 16 {
		t.Fatalf("fault2 = %+v", f2)
	}
	// Step formatting uses YAMLNode; make sure it round-trips.
	var back struct {
		Faults []Spec `yaml:"faults"`
	}
	var payload struct {
		Faults []Spec `yaml:"faults"`
	}
	payload.Faults = doc.Faults
	data, err := yaml.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(data, &back); err != nil {
		t.Fatalf("round trip: %v\n%s", err, data)
	}
	if len(back.Faults) != 3 || back.Faults[0].KV() != doc.Faults[0].KV() {
		t.Fatalf("round trip = %+v\n%s", back.Faults, data)
	}
}

func TestYAMLSpecErrors(t *testing.T) {
	bad := []string{
		"faults: [{ pc: main, kind: skip, bogus: 1 }]",
		"faults: [{ pc: main, kind: skip, pc: main }]",
		"faults: [{ kind: skip }]",
		"faults: [{ pc: main }]",
		"faults: [{ pc: main, kind: reg-zero }]",
		"faults: [{ pc: main, kind: skip, bit: 1 }]",
		"faults: [{ pc: main, kind: opcode-bitflip }]",
		"faults: [{ pc: main, kind: skip, nth: 0 }]",
		"faults: [{ pc: main, kind: skip, core: 2 }]",
		"faults: [{ pc: 0x10000001, kind: skip }]",
		"faults: [{ pc: main, kind: skip, when: later }]",
		"faults: [skip]",
	}
	for _, s := range bad {
		var doc struct {
			Faults []Spec `yaml:"faults"`
		}
		if err := yaml.Unmarshal([]byte(s), &doc); err == nil {
			t.Errorf("YAML accepted: %s -> %+v", s, doc.Faults)
		}
	}
}

func TestResolveAndValidateList(t *testing.T) {
	info := testInfo()
	spec, err := ParseKV("pc=main.worker,kind=reg-zero,reg=r0")
	if err != nil {
		t.Fatal(err)
	}
	got, err := spec.Resolve(info)
	if err != nil {
		t.Fatal(err)
	}
	if got.PC != 0x10000100 || got.Kind != m33.FaultRegZero || got.Nth != 1 || got.When != m33.FaultBefore {
		t.Fatalf("resolved = %+v", got)
	}
	if _, err := (Spec{PC: "missing", Kind: "skip", Nth: 1}).Resolve(info); err == nil ||
		!strings.Contains(err.Error(), "known symbol") {
		t.Fatalf("missing symbol error = %v", err)
	}
	if _, err := (Spec{PC: "missing", Kind: "skip", Nth: 1}).Resolve(nil); err == nil ||
		!strings.Contains(err.Error(), "no debug info") {
		t.Fatalf("no-info symbol error = %v", err)
	}
	if got, err := (Spec{PC: "0x10000008", Kind: "skip", Nth: 1}).Resolve(nil); err != nil || got.PC != 0x10000008 {
		t.Fatalf("numeric no-info resolve = %+v, %v", got, err)
	}

	byCore, err := ResolveAll([]Spec{
		{PC: "main.worker", Kind: "skip", Nth: 1},
		{Core: 1, PC: "sensor_task", Kind: "reg-ones", Reg: "r2", Nth: 2},
	}, info)
	if err != nil {
		t.Fatal(err)
	}
	if len(byCore[0]) != 1 || byCore[0][0].PC != 0x10000100 || len(byCore[1]) != 1 || byCore[1][0].PC != 0x20000020 {
		t.Fatalf("ResolveAll = %+v", byCore)
	}
	if err := ValidateList([]Spec{
		{PC: "main", Kind: "skip", Nth: 1},
		{PC: "main", Kind: "reg-zero", Reg: "r0", Nth: 1},
	}); err == nil || !strings.Contains(err.Error(), "duplicate trigger") {
		t.Fatalf("ValidateList duplicate = %v", err)
	}
	if err := ValidateList([]Spec{
		{PC: "0X00000008", Kind: "skip", Nth: 1},
		{PC: "0x8", Kind: "skip", Nth: 1},
	}); err == nil || !strings.Contains(err.Error(), "duplicate trigger") {
		t.Fatalf("ValidateList non-canonical hex duplicate = %v", err)
	}
}

func TestInstallAndInject(t *testing.T) {
	c := rp2350.New()
	info := testInfo()
	err := Install(c, []Spec{
		{PC: "main.worker", Kind: "skip", Nth: 1},
		{Core: 1, PC: "sensor_task", Kind: "reg-zero", Reg: "r0", Nth: 1},
	}, info)
	if err != nil {
		t.Fatal(err)
	}
	if st := c.CPU0.Faults().Status(); len(st) != 1 || st[0].PC != 0x10000100 {
		t.Fatalf("CPU0 plan = %+v", st)
	}
	if st := c.CPU1.Faults().Status(); len(st) != 1 || st[0].PC != 0x20000020 {
		t.Fatalf("CPU1 plan = %+v", st)
	}

	resolved, err := Inject(c, Spec{PC: "0x10000104", Kind: "opcode-bitflip", Bit: new(3), Nth: 2}, info)
	if err != nil || resolved.PC != 0x10000104 {
		t.Fatalf("Inject = %+v, %v", resolved, err)
	}
	if st := c.CPU0.Faults().Status(); len(st) != 2 {
		t.Fatalf("CPU0 after Inject = %+v", st)
	}
	if _, err := Inject(c, Spec{PC: "main.worker", Kind: "skip", Nth: 1}, info); err == nil ||
		!strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("duplicate Inject error = %v", err)
	}
	if st := c.CPU0.Faults().Status(); len(st) != 2 {
		t.Fatalf("failed Inject changed plan: %+v", st)
	}
	if err := Install(c, nil, info); err != nil {
		t.Fatal(err)
	}
	if c.CPU0.Faults() != nil || c.CPU1.Faults() != nil {
		t.Fatal("empty Install did not clear plans")
	}
}
