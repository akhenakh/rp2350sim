package devices

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

// at24c models the AT24C32/64 two-wire EEPROM: two address bytes, 32-byte page
// writes that wrap within the page, sequential reads that wrap at the end of
// the array, and a self-timed write cycle during which the device NACKs its
// address. Defaults match the AT24C32 (4 KiB, 32-byte pages).
type at24c struct {
	chip *rp2350.Chip
	now  func() uint64 // virtual microseconds
	mem  []byte
	page int
	wr   time.Duration
	file string
	err  string

	ptr       int
	addrBytes int
	writing   bool
	busyUntil uint64
	writes    uint64
}

func newAT24C(chip *rp2350.Chip, opts PresetOptions) *at24c {
	d := &at24c{chip: chip, mem: make([]byte, 4096), page: 32}
	// The datasheet allows 10 ms at 3.3 V (20 ms at 1.8 V). The stock TinyGo
	// driver waits 2 ms, so default to a typical cycle and let wr_ms select the
	// datasheet worst case.
	d.wr = 2 * time.Millisecond
	if opts.WrMS > 0 {
		d.wr = time.Duration(opts.WrMS) * time.Millisecond
	}
	if chip != nil {
		d.now = chip.NowMicros
	} else {
		d.now = func() uint64 { return 0 }
	}
	d.file = opts.File
	for i := range d.mem {
		d.mem[i] = 0xff
	}
	d.load()
	return d
}

func (d *at24c) load() {
	if d.file == "" {
		return
	}
	b, err := os.ReadFile(d.file)
	if err != nil {
		if !os.IsNotExist(err) {
			d.err = err.Error()
		}
		return
	}
	copy(d.mem, b)
	if len(b) < len(d.mem) {
		for i := len(b); i < len(d.mem); i++ {
			d.mem[i] = 0xff
		}
	}
}

func (d *at24c) save() {
	if d.file == "" {
		return
	}
	if dir := filepath.Dir(d.file); dir != "." {
		_ = os.MkdirAll(dir, 0o755)
	}
	if err := os.WriteFile(d.file, d.mem, 0o644); err != nil {
		d.err = err.Error()
	}
}

// AckAddress reports that the device is ready for a new transaction. A write
// cycle NACKs every access until it completes, which is ACK polling.
func (d *at24c) AckAddress() bool {
	return d.now() >= d.busyUntil
}

func (d *at24c) BeginTransaction() {
	d.addrBytes = 0
	d.writing = false
}

func (d *at24c) EndTransaction() {
	if !d.writing {
		return
	}
	d.writing = false
	d.busyUntil = d.now() + uint64(d.wr/time.Microsecond)
	d.writes++
	d.save()
}

func (d *at24c) Write(b byte) { _ = d.WriteAck(b) }

func (d *at24c) WriteAck(b byte) bool {
	if d.now() < d.busyUntil {
		return false
	}
	switch d.addrBytes {
	case 0:
		d.ptr = int(b) << 8
		d.addrBytes = 1
	case 1:
		d.ptr |= int(b)
		d.ptr &= len(d.mem) - 1
		d.addrBytes = 2
	default:
		d.mem[d.ptr] = b
		d.writing = true
		// The low address bits wrap inside the page; the page itself stays.
		d.ptr = (d.ptr &^ (d.page - 1)) | ((d.ptr + 1) & (d.page - 1))
	}
	return true
}

func (d *at24c) Read() byte {
	v, _ := d.ReadAck()
	return v
}

func (d *at24c) ReadAck() (byte, bool) {
	if d.now() < d.busyUntil {
		return 0xff, false
	}
	v := d.mem[d.ptr]
	d.ptr = (d.ptr + 1) & (len(d.mem) - 1)
	return v, true
}

func (d *at24c) PresetState() []string {
	out := []string{
		fmt.Sprintf("size %d B, page %d, wr %v", len(d.mem), d.page, d.wr),
		fmt.Sprintf("ptr 0x%04x, writes %d", d.ptr, d.writes),
	}
	if d.now() < d.busyUntil {
		out = append(out, "write cycle busy (address NACK)")
	}
	if d.err != "" {
		out = append(out, "file: "+d.err)
	}
	base := d.ptr &^ 0xf
	if base+16 > len(d.mem) {
		base = len(d.mem) - 16
	}
	line := fmt.Sprintf("%04x:% x", base, d.mem[base:base+16])
	return append(out, line)
}
