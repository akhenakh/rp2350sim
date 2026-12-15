package sim

import (
	"testing"

	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

func TestBoardFlashSizeReachesChip(t *testing.T) {
	e := New(Options{})
	defer e.Close()

	e.SetBoard(&BoardDef{ID: "small", FlashSizeMB: 4})
	e.mu.Lock()
	got := e.chip.FlashSize()
	e.mu.Unlock()
	if got != 4<<20 {
		t.Fatalf("chip flash = %d, want 4 MiB", got)
	}
	e.SetBoard(&BoardDef{ID: "large", FlashSizeMB: 32})
	e.mu.Lock()
	got = e.chip.FlashSize()
	e.mu.Unlock()
	if got != 32<<20 {
		t.Fatalf("chip flash = %d, want 32 MiB", got)
	}

	e.SetBoard(&BoardDef{ID: "default"})
	e.mu.Lock()
	got = e.chip.FlashSize()
	e.mu.Unlock()
	if got != rp2350.FlashSize {
		t.Fatalf("default chip flash = %d, want %d", got, rp2350.FlashSize)
	}
}
