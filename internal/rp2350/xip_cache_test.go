package rp2350

import (
	"encoding/binary"
	"testing"
)

// xipCost runs fn and returns the virtual cycles it consumed.
func xipCost(c *Chip, fn func()) uint64 {
	start := c.Cycles
	fn()
	return c.Cycles - start
}

func TestXIPCacheHitMissAndLineSize(t *testing.T) {
	c := New()
	c.CPU1.Parked = true
	c.ConfigureXIP(16)
	const off = uint32(0x2000)

	for addr := FlashBase + off; addr < FlashBase+off+8; addr++ {
		c.Flash[addr-FlashBase] = byte(addr)
	}
	if got := xipCost(c, func() { c.Read32(FlashBase + off) }); got != 16 {
		t.Fatalf("first read cost %d cycles, want 16", got)
	}
	// The rest of the line hits, for every access size.
	if got := xipCost(c, func() { c.Read32(FlashBase + off + 4) }); got != 0 {
		t.Fatalf("same-line word hit cost %d", got)
	}
	if got := xipCost(c, func() { c.Read16(FlashBase + off + 6) }); got != 0 {
		t.Fatalf("same-line halfword hit cost %d", got)
	}
	if got := xipCost(c, func() { c.Read8(FlashBase + off + 7) }); got != 0 {
		t.Fatalf("same-line byte hit cost %d", got)
	}
	// The next line is a new miss.
	if got := xipCost(c, func() { c.Read32(FlashBase + off + 8) }); got != 16 {
		t.Fatalf("next-line read cost %d, want 16", got)
	}
}

func TestXIPCacheUnalignedCrossLine(t *testing.T) {
	c := New()
	c.ConfigureXIP(16)
	const off = uint32(0x3000)
	c.Flash[off+6] = 0x6
	c.Flash[off+7] = 0x7
	c.Flash[off+8] = 0x8
	c.Flash[off+9] = 0x9

	// Prime only the first line.
	if got := xipCost(c, func() { c.Read16(FlashBase + off) }); got != 16 {
		t.Fatalf("prime cost %d", got)
	}
	// Bytes 6..9 straddle into the next line: one miss.
	if got := xipCost(c, func() {
		if v := c.Read32(FlashBase + off + 6); v != 0x09080706 {
			t.Fatalf("cross-line word = %#x", v)
		}
	}); got != 16 {
		t.Fatalf("cross-line read cost %d, want one miss", got)
	}
	// Both lines are resident now.
	if got := xipCost(c, func() { c.Read32(FlashBase + off + 6) }); got != 0 {
		t.Fatalf("cross-line hit cost %d", got)
	}
}

func TestXIPCachePartitionTranslation(t *testing.T) {
	c := buildPartitionFlash(t, 0)
	// Slot B is booted: runtime offset 0x100 maps to storage 0x300100.
	binary.LittleEndian.PutUint32(c.Flash[0x300100:], 0xfeedface)
	c.Boot()
	c.xip.hits, c.xip.accs = 0, 0

	if got := xipCost(c, func() {
		if v := c.Read32(FlashBase + 0x100); v != 0xfeedface {
			t.Fatalf("translated read = %#x", v)
		}
	}); got != 16 {
		t.Fatalf("translated miss cost %d", got)
	}
	if got := xipCost(c, func() { c.Read32(FlashBase + 0x104) }); got != 0 {
		t.Fatalf("translated hit cost %d", got)
	}
	// Runtime offset 0x100 and storage 0x300100 share one line; the no-cache
	// alias follows the partition too and must not populate the cache.
	c.xip.invalidateAll()
	c.xip.hits, c.xip.accs = 0, 0
	if got := xipCost(c, func() { c.Read32(XIPNoCacheBase + 0x100) }); got != 16 {
		t.Fatalf("no-cache alias read cost %d", got)
	}
	if c.xip.accs != 1 || c.xip.hits != 0 {
		t.Fatalf("no-cache access counters hit=%d acc=%d", c.xip.hits, c.xip.accs)
	}
	if got := xipCost(c, func() { c.Read32(FlashBase + 0x100) }); got != 16 {
		t.Fatalf("cached read after no-cache alias cost %d, cache was polluted", got)
	}
}

func TestXIPUncachedAliasesBypass(t *testing.T) {
	for _, base := range []uint32{XIPNoCacheBase, XIPNoTranslateBase} {
		c := New()
		c.ConfigureXIP(16)
		const off = uint32(0x4000)
		binary.LittleEndian.PutUint32(c.Flash[off:], 0xaabbccdd)

		if got := xipCost(c, func() {
			if v := c.Read32(base + off); v != 0xaabbccdd {
				t.Fatalf("%#x alias read = %#x", base, v)
			}
		}); got != 16 {
			t.Fatalf("%#x read cost %d, want raw latency", base, got)
		}
		if c.xip.hits != 0 {
			t.Fatalf("%#x alias counted a hit", base)
		}
		// The cached window is still cold.
		if got := xipCost(c, func() { c.Read32(FlashBase + off) }); got != 16 {
			t.Fatalf("%#x alias populated the cache", base)
		}
	}
}

func TestXIPCacheInvalidation(t *testing.T) {
	const off = uint32(0x4000)
	miss := func(c *Chip) uint64 { return xipCost(c, func() { c.Read32(FlashBase + off) }) }

	c := New()
	c.ConfigureXIP(16)
	binary.LittleEndian.PutUint32(c.Flash[off:], 0x11223344)

	if got := miss(c); got != 16 {
		t.Fatalf("prime cost %d", got)
	}
	if got := miss(c); got != 0 {
		t.Fatalf("hit cost %d", got)
	}

	// Invalidate by address: write into the maintenance mirror with op 2.
	c.Write32(XIPMaintenanceBase+off|2, 0)
	if got := miss(c); got != 16 {
		t.Fatalf("after invalidate-by-address cost %d", got)
	}

	// Clean operations do not invalidate a read-only flash line.
	c.Write32(XIPMaintenanceBase+off|2, 0) // drop it again
	c.Read32(FlashBase + off)
	c.Write32(XIPMaintenanceBase+off|3, 0) // clean by address
	if got := miss(c); got != 0 {
		t.Fatalf("clean-by-address invalidated the line: %d", got)
	}
	c.Write32(XIPMaintenanceBase|1, 0) // clean by set/way
	if got := miss(c); got != 0 {
		t.Fatalf("clean-by-set/way invalidated the line: %d", got)
	}

	// Invalidate by set/way at way 0 (the first fill lands there).
	c.xip.invalidateAll()
	c.Read32(FlashBase + off)
	set := (off >> xipSetShift) & xipSetMask
	c.Write32(XIPMaintenanceBase|uint32(set)<<xipSetShift, 0)
	if got := miss(c); got != 16 {
		t.Fatalf("after invalidate-by-set/way cost %d", got)
	}

	// A flash program invalidates the cache through invalidateCodeAll.
	c.Read32(FlashBase + off)
	if !c.programFlashRange(off, []byte{0x00}) {
		t.Fatal("programFlashRange rejected the update")
	}
	if got := miss(c); got != 16 {
		t.Fatalf("after flash program cost %d", got)
	}

	// So does an explicit bulk invalidation.
	c.Read32(FlashBase + off)
	c.invalidateCodeAll()
	if got := miss(c); got != 16 {
		t.Fatalf("after invalidateCodeAll cost %d", got)
	}
}

func TestXIPCacheTwoWayLRU(t *testing.T) {
	c := New()
	c.ConfigureXIP(16)
	const (
		off0 = uint32(0x0000) // set 0, way 0 on the first fill
		off1 = uint32(0x2000) // +8192: same set
		off2 = uint32(0x4000) // +16384: same set
		off3 = uint32(0x0008) // set 1
	)
	cost := func(off uint32) uint64 { return xipCost(c, func() { c.Read32(FlashBase + off) }) }

	if cost(off0) != 16 || cost(off1) != 16 {
		t.Fatal("first two fills must miss")
	}
	if cost(off0) != 0 || cost(off1) != 0 {
		t.Fatal("both ways must hit")
	}
	// LRU order after hitting way 0 then way 1 is way 0; off2 evicts it.
	if cost(off2) != 16 {
		t.Fatal("third line must miss")
	}
	if cost(off1) != 0 {
		t.Fatal("off1 was evicted instead of the LRU line")
	}
	if cost(off0) != 16 {
		t.Fatal("off0 should have been evicted")
	}
	// A different set does not collide.
	if cost(off3) != 16 || cost(off0) != 0 || cost(off3) != 0 {
		t.Fatal("distinct set collided")
	}
	// All 1024 sets are independent: one line at each set's first window
	// address survives.
	c.xip.invalidateAll()
	for set := uint32(0); set < xipSets; set++ {
		off := set << xipSetShift
		if got := cost(off); got != 16 {
			t.Fatalf("set %d first access cost %d", set, got)
		}
	}
	for set := uint32(0); set < xipSets; set++ {
		off := set << xipSetShift
		if got := cost(off); got != 0 {
			t.Fatalf("set %d second access cost %d", set, got)
		}
	}
}

// TestXIPEvictionInvalidatesPredecode is the DOOM case: code and data share
// the unified cache, so a data read that evicts a code line must also drop the
// functional predecode entry or the next fetch would hide the miss.
func TestXIPEvictionInvalidatesPredecode(t *testing.T) {
	c := New()
	c.CPU1.Parked = true
	c.ConfigureXIP(16)
	const codeOff = uint32(0x1000) // set 512
	const dataOff1 = uint32(0x3000)
	const dataOff2 = uint32(0x5000)
	set0 := (codeOff >> xipSetShift) & xipSetMask
	set1 := (dataOff1 >> xipSetShift) & xipSetMask
	set2 := (dataOff2 >> xipSetShift) & xipSetMask
	if set0 != set1 || set0 != set2 {
		t.Fatal("test addresses must share a cache set")
	}

	// Vector table and a `b .` loop in flash.
	binary.LittleEndian.PutUint32(c.Flash[0:], 0x20080000)
	binary.LittleEndian.PutUint32(c.Flash[4:], FlashBase+codeOff|1)
	binary.LittleEndian.PutUint16(c.Flash[codeOff:], 0xE7FE)
	c.CPU0.SetVectorTable(FlashBase)
	c.Cycles = 0

	// First fetch misses both the predecode and the XIP cache.
	if got := xipCost(c, func() { c.Step() }); got != 17 {
		t.Fatalf("first step cost %d, want 1+16", got)
	}
	// Predecode now serves the loop for free.
	if got := xipCost(c, func() { c.Step() }); got != 1 {
		t.Fatalf("cached step cost %d, want 1", got)
	}

	// Fill the second way, then evict the code line with a third same-set
	// line. The eviction must drop the predecode entry too.
	if got := xipCost(c, func() { c.Read32(FlashBase + dataOff1) }); got != 16 {
		t.Fatalf("data fill cost %d", got)
	}
	if got := xipCost(c, func() { c.Read32(FlashBase + dataOff2) }); got != 16 {
		t.Fatalf("data eviction cost %d", got)
	}
	if got := xipCost(c, func() { c.Step() }); got != 17 {
		t.Fatalf("step after eviction cost %d, want a fresh XIP miss", got)
	}
}

// TestXIPDisabledBypassesPredecode checks XIP_CTRL.EN_SECURE = 0: every fetch
// and read pays the raw QMI latency, and the predecode fast path is off.
func TestXIPDisabledBypassesPredecode(t *testing.T) {
	c := New()
	c.CPU1.Parked = true
	c.ConfigureXIP(16)
	const off = uint32(0x6000)
	c.Read32(FlashBase + off) // prime one line

	c.Write32(xipBase, 0) // clear EN_SECURE
	if c.xip.enabled {
		t.Fatal("cache still enabled after EN_SECURE=0")
	}
	if !c.CPU0.NoFlashPredecode || !c.CPU1.NoFlashPredecode {
		t.Fatal("predecode fast path still enabled with the XIP cache off")
	}
	if got := xipCost(c, func() { c.Read32(FlashBase + off) }); got != 16 {
		t.Fatalf("disabled-cache read cost %d", got)
	}
	if got := xipCost(c, func() { c.Read32(FlashBase + off) }); got != 16 {
		t.Fatalf("second disabled-cache read cost %d", got)
	}
	if c.xip.hits != 0 {
		t.Fatalf("disabled cache reported %d hits", c.xip.hits)
	}

	// A flash fetch must go to the bus every time.
	binary.LittleEndian.PutUint32(c.Flash[0:], 0x20080000)
	binary.LittleEndian.PutUint32(c.Flash[4:], FlashBase+0x7000|1)
	binary.LittleEndian.PutUint16(c.Flash[0x7000:], 0xE7FE)
	c.CPU0.SetVectorTable(FlashBase)
	c.Cycles = 0
	if got := xipCost(c, func() { c.Step() }); got != 17 {
		t.Fatalf("fetch with cache off cost %d", got)
	}
	if got := xipCost(c, func() { c.Step() }); got != 17 {
		t.Fatalf("second fetch with cache off cost %d", got)
	}

	c.Write32(xipBase, 1) // EN_SECURE back on
	if !c.xip.enabled || c.CPU0.NoFlashPredecode {
		t.Fatal("cache did not re-enable")
	}
}

func TestXIPCountersAndStatus(t *testing.T) {
	c := New()
	c.ConfigureXIP(16)
	const off = uint32(0x8000)
	c.Read32(FlashBase + off) // miss
	c.Read32(FlashBase + off) // hit

	// Reading the stat/counter registers must not disturb the cache.
	if got := c.Read32(xipBase + xipStatOff); got != 1<<1 {
		t.Fatalf("STAT with an idle FIFO = %#x", got)
	}
	if got := c.Read32(xipBase + xipCtrHitOff); got != 1 {
		t.Fatalf("CTR_HIT = %d, want 1", got)
	}
	if got := c.Read32(xipBase + xipCtrAccOff); got != 2 {
		t.Fatalf("CTR_ACC = %d, want 2", got)
	}
	// Writes clear the counters.
	c.Write32(xipBase+xipCtrHitOff, 0xdeadbeef)
	c.Write32(xipBase+xipCtrAccOff, 0xdeadbeef)
	if c.xip.hits != 0 || c.xip.accs != 0 {
		t.Fatalf("counters after clear: hit=%d acc=%d", c.xip.hits, c.xip.accs)
	}
	// A raw alias access counts toward ACC but never toward HIT.
	c.Read32(XIPNoCacheBase + off)
	if c.xip.accs != 1 || c.xip.hits != 0 {
		t.Fatalf("raw alias counters: hit=%d acc=%d", c.xip.hits, c.xip.accs)
	}
}

// TestXIPStreamBypassesCache pins the datasheet's streaming rule: FIFO words
// come straight from external memory and do not allocate or evict XIP lines.
func TestXIPStreamBypassesCache(t *testing.T) {
	c := New()
	c.ConfigureXIP(16)
	const off = uint32(0x9000)
	for i := uint32(0); i < 4; i++ {
		binary.LittleEndian.PutUint32(c.Flash[off+i*4:], 0x5a5a0000+i)
	}
	c.Read32(FlashBase + off) // prime the line
	hits, accs := c.xip.hits, c.xip.accs

	c.Write32(xipBase+xipStreamAddrOff, FlashBase+off)
	c.Write32(xipBase+xipStreamCtrOff, 4)
	for i := uint32(0); i < 4; i++ {
		if got := c.Read32(xipBase + xipStreamFifoOff); got != 0x5a5a0000+i {
			t.Fatalf("stream word %d = %#x", i, got)
		}
	}
	if c.xip.hits != hits || c.xip.accs != accs {
		t.Fatalf("stream touched counters: hit=%d acc=%d", c.xip.hits, c.xip.accs)
	}
	if got := xipCost(c, func() { c.Read32(FlashBase + off) }); got != 0 {
		t.Fatalf("stream evicted the resident line: cost %d", got)
	}
	if got := c.Read32(xipBase + xipStatOff); got != 1<<1 {
		t.Fatalf("STAT after drain = %#x", got)
	}
}

func TestXIPDebuggerPeeksAreSideEffectFree(t *testing.T) {
	c := New()
	c.ConfigureXIP(16)
	const off = uint32(0xa000)
	c.Flash[off] = 0x42
	cycles, hits, accs := c.Cycles, c.xip.hits, c.xip.accs
	lines := c.xip.snapshot().Lines

	if b, ok := c.Peek8(FlashBase + off); !ok || b != 0x42 {
		t.Fatalf("Peek8 = %#x ok=%v", b, ok)
	}
	if _, ok := c.PeekBytes(FlashBase+off, 8); !ok {
		t.Fatal("PeekBytes failed")
	}
	if c.Cycles != cycles || c.xip.hits != hits || c.xip.accs != accs {
		t.Fatal("peek charged cycles or counters")
	}
	if c.xip.snapshot().Lines != lines {
		t.Fatal("peek changed the cache tags")
	}
	// The cache is still cold for the bus path.
	if got := xipCost(c, func() { c.Read32(FlashBase + off) }); got != 16 {
		t.Fatalf("read after peeks cost %d, peeks warmed the cache", got)
	}
}

// TestXIPStateSurvivesSnapshot covers save/restore of latency, tags and
// counters through the gob snapshot path.
func TestXIPStateSurvivesSnapshot(t *testing.T) {
	c := New()
	c.ConfigureXIP(7)
	const off = uint32(0xb000)
	c.Read32(FlashBase + off)
	c.Read32(FlashBase + off) // one hit
	s := c.Snapshot()

	c2 := New()
	c2.ConfigureXIP(16)
	if err := c2.Validate(s); err != nil {
		t.Fatal(err)
	}
	c2.Restore(s)
	if c2.XIPLatency() != 7 {
		t.Fatalf("restored latency %d", c2.XIPLatency())
	}
	if c2.xip.hits != 1 || c2.xip.accs != 2 {
		t.Fatalf("restored counters hit=%d acc=%d", c2.xip.hits, c2.xip.accs)
	}
	if got := xipCost(c2, func() { c2.Read32(FlashBase + off) }); got != 0 {
		t.Fatalf("restored line cost %d, want a hit", got)
	}
}
