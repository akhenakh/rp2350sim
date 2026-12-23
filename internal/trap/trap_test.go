package trap

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/akhenakh/rp2350sim/internal/debug"
	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

func testInfo() *debug.Info {
	return &debug.Info{Functions: []debug.Function{
		{Name: "main.nop_end", Linkage: "main.nop_end", Addr: 0x10000120},
		{Name: "sensor_end", Linkage: "sensor_end", Addr: 0x20000040},
	}}
}

func TestParseKV(t *testing.T) {
	spec, err := ParseKV("nop_end")
	if err != nil || spec.PC != "nop_end" || spec.Core != nil || spec.Label != "" {
		t.Fatalf("bare spec = %+v, %v", spec, err)
	}
	spec, err = ParseKV("pc=0x10000120,core=1,label=sled_guard")
	if err != nil {
		t.Fatal(err)
	}
	if spec.PC != "0x10000120" || spec.Core == nil || *spec.Core != 1 || spec.Label != "sled_guard" {
		t.Fatalf("mapping spec = %+v", spec)
	}
	if got := spec.KV(); got != "pc=0x10000120,core=1,label=sled_guard" {
		t.Fatalf("KV = %q", got)
	}
	anyCore, err := ParseKV("pc=main.nop_end,core=any,label=guard")
	if err != nil || anyCore.Core != nil || anyCore.Label != "guard" {
		t.Fatalf("any core spec = %+v, %v", anyCore, err)
	}
	if got := anyCore.KV(); got != "pc=main.nop_end,label=guard" {
		t.Fatalf("any core KV = %q", got)
	}
}

func TestParseKVErrors(t *testing.T) {
	bad := []string{
		"", "pc=0x10000001", "pc=main,core=2", "pc=main,core=-1",
		"pc=main,core=x", "pc=main,bogus=1", "pc=main,pc=main",
		"pc=main,label=", "pc=main,core=0,", "core=0,label=guard",
	}
	for _, s := range bad {
		if got, err := ParseKV(s); err == nil {
			t.Errorf("ParseKV(%q) accepted: %+v", s, got)
		}
	}
}

func TestYAMLSpec(t *testing.T) {
	var doc struct {
		Traps []Spec `yaml:"traps"`
	}
	err := yaml.Unmarshal([]byte(`
traps:
  - nop_end
  - { pc: main.nop_end, core: 0, label: sled_end }
  - { pc: 0x10000200, core: 1 }
`), &doc)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Traps) != 3 {
		t.Fatalf("traps = %+v", doc.Traps)
	}
	if doc.Traps[0].PC != "nop_end" || doc.Traps[0].Core != nil || doc.Traps[0].Label != "" {
		t.Fatalf("trap0 = %+v", doc.Traps[0])
	}
	if tr := doc.Traps[1]; tr.PC != "main.nop_end" || tr.Core == nil || *tr.Core != 0 || tr.Label != "sled_end" {
		t.Fatalf("trap1 = %+v", tr)
	}
	if tr := doc.Traps[2]; tr.PC != "0x10000200" || tr.Core == nil || *tr.Core != 1 {
		t.Fatalf("trap2 = %+v", tr)
	}
	var payload struct {
		Traps []Spec `yaml:"traps"`
	}
	payload.Traps = doc.Traps
	data, err := yaml.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	var back struct {
		Traps []Spec `yaml:"traps"`
	}
	if err := yaml.Unmarshal(data, &back); err != nil {
		t.Fatalf("round trip: %v\n%s", err, data)
	}
	if len(back.Traps) != 3 || back.Traps[1].KV() != doc.Traps[1].KV() {
		t.Fatalf("round trip = %+v\n%s", back.Traps, data)
	}
}

func TestYAMLSpecScalarInteger(t *testing.T) {
	var doc struct {
		Traps []Spec `yaml:"traps"`
	}
	if err := yaml.Unmarshal([]byte("traps: [0x10000200, 268435968, \"0x10000200\"]\n"), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Traps) != 3 {
		t.Fatalf("traps = %+v", doc.Traps)
	}
	for i, tr := range doc.Traps {
		if tr.PC != "0x10000200" {
			t.Fatalf("trap[%d].PC = %q", i, tr.PC)
		}
	}
	var bad struct {
		Traps []Spec `yaml:"traps"`
	}
	if err := yaml.Unmarshal([]byte("traps: [-1]\n"), &bad); err == nil {
		t.Fatal("negative scalar trap accepted")
	}
}

func TestYAMLSpecErrors(t *testing.T) {
	bad := []string{
		"traps: [{ pc: main, core: 2 }]",
		"traps: [{ pc: main, bogus: 1 }]",
		"traps: [{ pc: main, pc: main }]",
		"traps: [{ label: guard }]",
		"traps: [{ pc: 0x10000001 }]",
		"traps: [[main]]",
		"traps: [{ pc: main, label: [x] }]",
	}
	for _, s := range bad {
		var doc struct {
			Traps []Spec `yaml:"traps"`
		}
		if err := yaml.Unmarshal([]byte(s), &doc); err == nil {
			t.Errorf("YAML accepted: %s -> %+v", s, doc.Traps)
		}
	}
}

func TestResolveAndValidateList(t *testing.T) {
	info := testInfo()
	if _, err := ParseKV("main.nop_end,core=1,label=guard"); err == nil {
		t.Fatal("comma-separated bare PC accepted")
	}
	spec, err := ParseKV("pc=main.nop_end,core=1,label=guard")
	if err != nil {
		t.Fatal(err)
	}
	got, err := spec.Resolve(info)
	if err != nil {
		t.Fatal(err)
	}
	if got.PC != 0x10000120 || got.Core != 1 || got.Label != "guard" {
		t.Fatalf("resolved = %+v", got)
	}
	got, err = (Spec{PC: "main.nop_end"}).Resolve(info)
	if err != nil || got.Core != -1 || got.Label != "main.nop_end" {
		t.Fatalf("default resolved = %+v, %v", got, err)
	}
	if _, err := (Spec{PC: "missing"}).Resolve(info); err == nil ||
		!strings.Contains(err.Error(), "known symbol") {
		t.Fatalf("missing symbol error = %v", err)
	}
	if _, err := (Spec{PC: "missing"}).Resolve(nil); err == nil ||
		!strings.Contains(err.Error(), "no debug info") {
		t.Fatalf("no-info error = %v", err)
	}
	if got, err := (Spec{PC: "0x10000008"}).Resolve(nil); err != nil || got.PC != 0x10000008 {
		t.Fatalf("numeric no-info = %+v, %v", got, err)
	}

	if err := ValidateList([]Spec{
		{PC: "main.nop_end"},
		{PC: "main.nop_end", Core: new(1)},
	}); err == nil || !strings.Contains(err.Error(), "duplicate trap") {
		t.Fatalf("duplicate list error = %v", err)
	}
	if err := ValidateList([]Spec{
		{PC: "0X00000120"},
		{PC: "0x120"},
	}); err == nil || !strings.Contains(err.Error(), "duplicate trap") {
		t.Fatalf("non-canonical hex duplicate list error = %v", err)
	}
	list, err := ResolveList([]Spec{
		{PC: "main.nop_end", Core: new(0)},
		{PC: "main.nop_end", Core: new(1)},
	}, info)
	if err != nil || len(list) != 2 {
		t.Fatalf("same-explicit-PC per-core list = %+v, %v", list, err)
	}
	if _, err := ResolveList([]Spec{
		{PC: "main.nop_end"},
		{PC: "main.nop_end", Core: new(0)},
	}, info); err == nil || !strings.Contains(err.Error(), "duplicate trap") {
		t.Fatalf("resolved any/core duplicate error = %v", err)
	}
}

func TestInstallAndAdd(t *testing.T) {
	c := rp2350.New()
	info := testInfo()
	core1 := new(1)
	if err := Install(c, []Spec{
		{PC: "main.nop_end", Label: "sled0"},
		{PC: "sensor_end", Core: core1, Label: "sled1"},
	}, info); err != nil {
		t.Fatal(err)
	}
	got := c.Traps()
	if len(got) != 2 || got[0].PC != 0x10000120 || got[0].Core != -1 ||
		got[0].Label != "sled0" || got[1].PC != 0x20000040 || got[1].Core != 1 {
		t.Fatalf("installed traps = %+v", got)
	}
	added, err := Add(c, Spec{PC: "0x10000400", Label: "extra"}, info)
	if err != nil || added.PC != 0x10000400 {
		t.Fatalf("Add = %+v, %v", added, err)
	}
	if len(c.Traps()) != 3 {
		t.Fatalf("after Add = %+v", c.Traps())
	}
	if _, err := Add(c, Spec{PC: "main.nop_end"}, info); err == nil ||
		!strings.Contains(err.Error(), "duplicate trap") {
		t.Fatalf("duplicate Add error = %v", err)
	}
	if err := Install(c, nil, info); err != nil {
		t.Fatal(err)
	}
	if c.Traps() != nil {
		t.Fatalf("empty Install kept traps: %+v", c.Traps())
	}
}
