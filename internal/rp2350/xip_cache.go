package rp2350

// The RP2350 XIP cache is 16 KiB, 8-byte lines, two-way set-associative with
// 1024 sets (RP2350 datasheet §4.4.1). It caches the cached QMI flash windows
// (CS0, plus CS1 when a 32 MiB flash part uses it): the no-cache and
// no-translate aliases bypass it, and a PSRAM device on CS1 keeps its own
// latency path.
//
// The datasheet specifies random replacement. This model uses a per-set 1-bit
// LRU instead so execution stays deterministic: a hit or fill flips the victim
// to the other way. The difference is not observable except under synthetic
// eviction patterns.
//
// Only tags are stored; the data always comes from the flash array. A line is
// identified by the offset into the flash address space (25 bits for two
// 16 MiB chip-select windows):
//
//	byte      off[2:0]
//	set       off[12:3]  (0..1023)
//	tag       off[24:13]
//
// The cache is coupled to the CPU predecode cache: when a line is evicted or
// invalidated, its 8-byte range is dropped from the shared predecode cache so
// flash instructions pay a real fetch after the line leaves the XIP cache.

const (
	// XIPLineSize is the RP2350 cache line size.
	XIPLineSize = 8
	// DefaultXIPLatency is the default virtual-cycle cost of an XIP cache miss.
	// At 150 MHz clk_sys a Quad I/O 8-byte line fill on a 75 MHz QSPI clock is
	// roughly 28-30 QSPI clocks; with command overhead and the QMI pipeline that
	// lands around 16 clk_sys cycles. PSRAM defaults to 4, so flash miss fills
	// are modelled as four times as expensive.
	DefaultXIPLatency = 16

	xipWays     = 2
	xipSets     = 1024
	xipSetShift = 3
	xipSetMask  = xipSets - 1
	xipTagShift = 13
	xipLineMask = XIPLineSize - 1
)

// xipCacheLine is one cache tag entry.
type xipCacheLine struct {
	tag   uint32
	valid bool
}

// xipCache is the XIP cache tag store plus its maintenance counters.
type xipCache struct {
	lines [xipWays][xipSets]xipCacheLine
	// next is the way to replace on the next miss in each set.
	next [xipSets]uint8
	// enabled mirrors XIP_CTRL.EN_SECURE. While disabled the cache neither
	// answers nor allocates, and every access pays the raw QMI latency.
	enabled bool
	hits    uint32
	accs    uint32
}

func newXIPCache() *xipCache {
	x := &xipCache{enabled: true}
	return x
}

// reset returns the cache to its power-on state: enabled, empty and with the
// performance counters cleared.
func (x *xipCache) reset() {
	x.enabled = true
	x.hits = 0
	x.accs = 0
	x.invalidateAll()
}

// invalidateAll drops every tag and resets the replacement state.
func (x *xipCache) invalidateAll() {
	for w := range x.lines {
		clear(x.lines[w][:])
	}
	clear(x.next[:])
}

// countAccess increments the saturating XIP access counter.
func (x *xipCache) countAccess() {
	if x.accs != ^uint32(0) {
		x.accs++
	}
}

// countHit increments the saturating XIP hit counter.
func (x *xipCache) countHit() {
	if x.hits != ^uint32(0) {
		x.hits++
	}
}

// accessLine looks up or fills the line containing off. On a miss it returns
// the evicted line's offset when a valid tag was replaced, so the caller can
// drop the matching predecode entries.
func (x *xipCache) accessLine(off uint32) (hit bool, evicted uint32, evictedOK bool) {
	line := off &^ xipLineMask
	set := (line >> xipSetShift) & xipSetMask
	tag := line >> xipTagShift
	for w := range xipWays {
		e := &x.lines[w][set]
		if e.valid && e.tag == tag {
			// The other way is now the least recently used.
			x.next[set] = uint8(1 - w)
			return true, 0, false
		}
	}
	w := int(x.next[set])
	e := &x.lines[w][set]
	if e.valid {
		evicted = e.tag<<xipTagShift | uint32(set)<<xipSetShift
		evictedOK = true
	}
	e.tag = tag
	e.valid = true
	x.next[set] = uint8(1 - w)
	return false, evicted, evictedOK
}

// invalidateSetWay drops one line selected by the maintenance set/way encoding
// and reports its offset when it was valid.
func (x *xipCache) invalidateSetWay(set, way int) (uint32, bool) {
	if set < 0 || set >= xipSets || way < 0 || way >= xipWays {
		return 0, false
	}
	e := &x.lines[way][set]
	if !e.valid {
		return 0, false
	}
	off := e.tag<<xipTagShift | uint32(set)<<xipSetShift
	*e = xipCacheLine{}
	return off, true
}

// invalidateAddr drops the line holding off, if resident.
func (x *xipCache) invalidateAddr(off uint32) (uint32, bool) {
	line := off &^ xipLineMask
	set := (line >> xipSetShift) & xipSetMask
	tag := line >> xipTagShift
	for w := range xipWays {
		e := &x.lines[w][set]
		if e.valid && e.tag == tag {
			*e = xipCacheLine{}
			return line, true
		}
	}
	return 0, false
}

// XIPState is the serializable XIP cache state. It is stored in snapshots so a
// restored machine resumes with the same cache contents and counters.
type XIPState struct {
	Enabled bool
	Hits    uint32
	Accs    uint32
	Lines   [xipWays][xipSets]XIPLineState
	Next    [xipSets]uint8
}

// XIPLineState is one serialized cache tag entry.
type XIPLineState struct {
	Tag   uint32
	Valid bool
}

func (x *xipCache) snapshot() XIPState {
	s := XIPState{Enabled: x.enabled, Hits: x.hits, Accs: x.accs, Next: x.next}
	for w := range x.lines {
		for set := range x.lines[w] {
			e := &x.lines[w][set]
			s.Lines[w][set] = XIPLineState{Tag: e.tag, Valid: e.valid}
		}
	}
	return s
}

func (x *xipCache) restore(s XIPState) {
	x.enabled = s.Enabled
	x.hits = s.Hits
	x.accs = s.Accs
	x.next = s.Next
	for w := range x.lines {
		for set := range x.lines[w] {
			e := &x.lines[w][set]
			e.tag = s.Lines[w][set].Tag
			e.valid = s.Lines[w][set].Valid
		}
	}
}

// ConfigureXIP sets the virtual cycles charged for each XIP cache miss. Zero
// keeps the cache but removes its wait states, which is useful for fast
// functional runs.
func (c *Chip) ConfigureXIP(latencyCycles uint32) {
	c.xipLatency = latencyCycles
}

// XIPLatency returns the per-miss XIP stall in virtual cycles.
func (c *Chip) XIPLatency() uint32 { return c.xipLatency }

// xipAccess services one cached-window flash read of size bytes at the runtime
// window offset off. It charges one latency per missed 8-byte line and leaves
// the cache untouched while XIP_CTRL has the cache disabled.
func (c *Chip) xipAccess(off uint32, size int) {
	if c.xip == nil || size <= 0 {
		return
	}
	x := c.xip
	x.countAccess()
	if !x.enabled {
		c.advanceEngines(uint64(c.xipLatency))
		return
	}
	first := off &^ xipLineMask
	last := (off + uint32(size) - 1) &^ xipLineMask
	misses := uint64(0)
	for line := first; ; line += XIPLineSize {
		hit, evicted, evictedOK := x.accessLine(line)
		if hit {
			x.countHit()
		} else {
			misses++
			if evictedOK {
				c.invalidateXIPLine(evicted)
			}
		}
		if line >= last {
			break
		}
	}
	c.advanceEngines(misses * uint64(c.xipLatency))
}

// xipRawAccess services a read through a no-cache or no-translate XIP alias.
// The access still counts as XIP traffic but neither queries nor pollutes the
// cache, and it always pays the external flash latency.
func (c *Chip) xipRawAccess() {
	if c.xip != nil {
		c.xip.countAccess()
	}
	c.advanceEngines(uint64(c.xipLatency))
}

// invalidateXIPLine drops the predecode entries for an 8-byte line that just
// left the cache. Both cores share one predecode cache, so invalidating
// through core 0 covers both.
func (c *Chip) invalidateXIPLine(off uint32) {
	if c.CPU0 != nil {
		c.CPU0.InvalidatePredecode(FlashBase+off, XIPLineSize)
	}
}

// setXIPEnabled models XIP_CTRL.EN_SECURE. Disabling it drops the cache and
// turns off the flash predecode fast path so instruction fetches go through
// the bus and pay the raw QMI latency.
func (c *Chip) setXIPEnabled(enabled bool) {
	if c.xip == nil {
		return
	}
	if c.xip.enabled == enabled {
		c.applyXIPEnabled()
		return
	}
	c.xip.enabled = enabled
	c.applyXIPEnabled()
	if !enabled {
		c.invalidateCodeAll()
	}
}

// applyXIPEnabled mirrors the cache state into both cores' fetch fast path.
func (c *Chip) applyXIPEnabled() {
	off := c.xip == nil || !c.xip.enabled
	if c.CPU0 != nil {
		c.CPU0.NoFlashPredecode = off
	}
	if c.CPU1 != nil {
		c.CPU1.NoFlashPredecode = off
	}
}

// resetXIP returns the cache to its reset state and republishes the fetch
// fast-path flags.
func (c *Chip) resetXIP() {
	if c.xip == nil {
		c.xip = newXIPCache()
	} else {
		c.xip.reset()
	}
	c.applyXIPEnabled()
}

// xipMaintenanceWrite executes a cache maintenance operation. Write data is
// ignored: the 3 LSBs of the address select the operation.
func (c *Chip) xipMaintenanceWrite(addr uint32) {
	if c.xip == nil {
		return
	}
	off := addr - XIPMaintenanceBase
	switch off & 7 {
	case 0: // invalidate by set/way
		set := int((off >> xipSetShift) & xipSetMask)
		way := int((off >> 13) & 1)
		if ev, ok := c.xip.invalidateSetWay(set, way); ok {
			c.invalidateXIPLine(ev)
		}
	case 2: // invalidate by address
		// The maintenance mirror encodes the downstream flash address in the
		// low bits (25 bits when a 32 MiB part spans both chip selects).
		if off < c.FlashSize() {
			if ev, ok := c.xip.invalidateAddr(off); ok {
				c.invalidateXIPLine(ev)
			}
		}
	case 1, 3: // clean by set/way or address: flash is read-only
	case 7: // pin set/way: cache-as-SRAM is not modelled
	}
}
