package sim

import "testing"

func TestEmuSnapshotRoundTrip(t *testing.T) {
	e := New(Options{})

	e.mu.Lock()
	e.chip.Cycles = 12345
	e.chip.SRAM[0] = 0xAB
	e.mu.Unlock()

	path := t.TempDir() + "/state.gob"
	if err := e.SaveSnapshot(path); err != nil {
		t.Fatal(err)
	}

	e.mu.Lock()
	e.chip.Cycles = 0
	e.chip.SRAM[0] = 0
	e.mu.Unlock()

	if err := e.LoadSnapshot(path); err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.chip.Cycles != 12345 || e.chip.SRAM[0] != 0xAB {
		t.Fatalf("restored cycles=%d sram0=%#x", e.chip.Cycles, e.chip.SRAM[0])
	}
}
