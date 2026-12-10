package gt911

import "testing"

// fakeBus serves register reads from a sparse register file and records
// writes, mirroring the device protocol.
type fakeBus struct {
	regs    map[uint16]byte
	written [][2]byte
}

func (b *fakeBus) Tx(addr uint16, w, r []byte) error {
	if len(w) < 2 {
		return nil
	}
	reg := uint16(w[0])<<8 | uint16(w[1])
	if len(w) > 2 {
		for _, v := range w[2:] {
			b.written = append(b.written, [2]byte{byte(reg), v})
			reg++
		}
		return nil
	}
	for i := range r {
		r[i] = b.regs[reg]
		reg++
	}
	return nil
}

func TestConfigureAndReadTouch(t *testing.T) {
	bus := &fakeBus{regs: map[uint16]byte{
		0x8140: '9', 0x8141: '1', 0x8142: '1', 0x8143: 0,
		0x814E: 0x81,                             // buffered, 1 point
		0x814F: 0x03, 0x8150: 0xF0, 0x8151: 0x00, // id 3, x=240
		0x8152: 0x58, 0x8153: 0x02, // y=600
		0x8154: 0x20, 0x8155: 0x00, // size 32
	}}
	d := New(bus)
	if err := d.Configure(Config{}); err != nil {
		t.Fatal(err)
	}
	pts, err := d.ReadTouch()
	if err != nil {
		t.Fatal(err)
	}
	if len(pts) != 1 || pts[0] != (Point{ID: 3, X: 240, Y: 600, Size: 32}) {
		t.Fatalf("points = %+v", pts)
	}
	// The report is consumed by writing 0 to the status register.
	found := false
	for _, w := range bus.written {
		if w == [2]byte{0x4E, 0x00} {
			found = true
		}
	}
	if !found {
		t.Fatalf("status clear not written: %v", bus.written)
	}
}

func TestConfigureRejectsWrongID(t *testing.T) {
	bus := &fakeBus{regs: map[uint16]byte{0x8140: 'X'}}
	d := New(bus)
	if err := d.Configure(Config{}); err == nil {
		t.Fatal("accepted a wrong product ID")
	}
}
