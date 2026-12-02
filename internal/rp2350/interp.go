package rp2350

import "math/bits"

// SIO interpolators. Each core has two: INTERP0 supports blend mode and
// INTERP1 supports clamp mode. The registers live at SIO + 0x80 and are
// banked per core like the rest of the SIO block.

const (
	interp0Base     = 0x80
	interp1Base     = 0xc0
	interpStride    = 0x40
	interpAccum0    = 0x00
	interpAccum1    = 0x04
	interpBase0     = 0x08
	interpBase1     = 0x0c
	interpBase2     = 0x10
	interpPop0      = 0x14
	interpPop1      = 0x18
	interpPopFull   = 0x1c
	interpPeek0     = 0x20
	interpPeek1     = 0x24
	interpPeekFull  = 0x28
	interpCtrl0     = 0x2c
	interpCtrl1     = 0x30
	interpAccum0Add = 0x34
	interpAccum1Add = 0x38
	interpBase1and0 = 0x3c
)

type interpState struct {
	accum [2]uint32
	base  [3]uint32
	ctrl  [2]uint32
}

// InterpState is the serializable form of one interpolator.
type InterpState struct {
	Accum [2]uint32
	Base  [3]uint32
	Ctrl  [2]uint32
}

func (in *interpState) snapshot() InterpState {
	return InterpState{Accum: in.accum, Base: in.base, Ctrl: in.ctrl}
}

func (in *interpState) restore(s InterpState) {
	in.accum = s.Accum
	in.base = s.Base
	in.ctrl = s.Ctrl
}

func (s *sioBlock) interpReg(c *Chip, off uint32) (*interpState, int, uint32, bool) {
	if off < interp0Base || off > interp1Base+interpBase1and0 {
		return nil, 0, 0, false
	}
	core := c.core
	if core < 0 || core > 1 {
		core = 0
	}
	idx := int((off - interp0Base) / interpStride)
	reg := (off - interp0Base) % interpStride
	return &s.interp[core][idx], idx, reg, true
}

// readInterp services a processor read; pop aliases advance the accumulators.
func (s *sioBlock) readInterp(c *Chip, off uint32) uint32 {
	_, _, reg, ok := s.interpReg(c, off)
	pop := ok && (reg == interpPop0 || reg == interpPop1 || reg == interpPopFull)
	return s.interpRead(c, off, pop)
}

func (s *sioBlock) peekInterp(c *Chip, off uint32) uint32 {
	return s.interpRead(c, off, false)
}

func (s *sioBlock) interpRead(c *Chip, off uint32, pop bool) uint32 {
	in, idx, reg, ok := s.interpReg(c, off)
	if !ok {
		return 0
	}
	switch reg {
	case interpAccum0:
		return in.accum[0]
	case interpAccum1:
		return in.accum[1]
	case interpBase0:
		return in.base[0]
	case interpBase1:
		return in.base[1]
	case interpBase2:
		return in.base[2]
	case interpCtrl0:
		o0 := in.overflow(0)
		o1 := in.overflow(1)
		v := in.ctrl[0] &^ (7 << 23)
		if o0 {
			v |= 1 << 23
		}
		if o1 {
			v |= 1 << 24
		}
		if o0 || o1 {
			v |= 1 << 25
		}
		return v
	case interpCtrl1:
		return in.ctrl[1]
	case interpAccum0Add, interpAccum1Add:
		lane := 0
		if reg == interpAccum1Add {
			lane = 1
		}
		return in.shiftMask(lane)
	case interpBase1and0:
		return 0
	}
	lane0, lane1, full := in.evaluate(idx)
	if pop {
		// FORCE_MSB only affects the value presented on the bus; the lane
		// results fed back into the accumulators stay unforced.
		next0, next1 := lane0, lane1
		if in.ctrl[0]&(1<<17) != 0 { // CROSS_RESULT lane 0
			next0 = lane1
		}
		if in.ctrl[1]&(1<<17) != 0 {
			next1 = lane0
		}
		in.accum[0], in.accum[1] = next0, next1
	}
	switch reg {
	case interpPop0, interpPeek0:
		return interpForce(lane0, in.ctrl[0])
	case interpPop1, interpPeek1:
		return interpForce(lane1, in.ctrl[1])
	case interpPopFull, interpPeekFull:
		return full
	}
	return 0
}

func (s *sioBlock) writeInterp(c *Chip, off, v uint32) {
	in, idx, reg, ok := s.interpReg(c, off)
	if !ok {
		return
	}
	switch reg {
	case interpAccum0:
		in.accum[0] = v
	case interpAccum1:
		in.accum[1] = v
	case interpBase0:
		in.base[0] = v
	case interpBase1:
		in.base[1] = v
	case interpBase2:
		in.base[2] = v
	case interpCtrl0:
		// INTERP1 uses bit 22 for CLAMP; INTERP0 reserves it and uses
		// bit 21 for BLEND.
		mask := uint32(0x3FFFFF)
		if idx == 1 {
			mask = 0x5FFFFF
		}
		in.ctrl[0] = v & mask
	case interpCtrl1:
		in.ctrl[1] = v & 0x1FFFFF
	case interpAccum0Add:
		in.accum[0] += v & 0xFFFFFF
	case interpAccum1Add:
		in.accum[1] += v & 0xFFFFFF
	case interpBase1and0:
		blend := idx == 0 && in.ctrl[0]&(1<<21) != 0
		s0 := in.ctrl[0]&(1<<15) != 0
		s1 := in.ctrl[1]&(1<<15) != 0
		if blend {
			s0 = s1
		}
		lo := uint32(uint16(v))
		hi := uint32(uint16(v >> 16))
		if s0 {
			lo = uint32(int32(int16(v)))
		}
		if s1 {
			hi = uint32(int32(int16(v >> 16)))
		}
		in.base[0], in.base[1] = lo, hi
	}
}

// shiftMask applies the lane's rotate, mask and sign extension to its input.
func (in *interpState) shiftMask(lane int) uint32 {
	c := in.ctrl[lane]
	src := in.accum[lane]
	if c&(1<<16) != 0 { // CROSS_INPUT
		src = in.accum[1-lane]
	}
	shift := c & 0x1F
	v := bits.RotateLeft32(src, -int(shift))
	lsb := (c >> 5) & 0x1F
	msb := (c >> 10) & 0x1F
	v &= interpMask(lsb, msb)
	if c&(1<<15) != 0 { // SIGNED
		v = signExtend(v, int(msb))
	}
	return v
}

func interpMask(lsb, msb uint32) uint32 {
	if lsb > 31 {
		return 0
	}
	if msb > 31 {
		msb = 31
	}
	if msb >= lsb {
		hi := ^uint32(0)
		if msb < 31 {
			hi = uint32(1)<<(msb+1) - 1
		}
		return hi &^ (uint32(1)<<lsb - 1)
	}
	// MSB below LSB turns the mask inside-out.
	return ^interpMask(msb+1, lsb-1)
}

func signExtend(v uint32, bit int) uint32 {
	if bit < 31 && v&(uint32(1)<<uint(bit)) != 0 {
		return v | ^(uint32(1)<<uint(bit+1) - 1)
	}
	return v
}

func (in *interpState) overflow(lane int) bool {
	c := in.ctrl[lane]
	msb := (c >> 10) & 0x1F
	if msb >= 31 {
		return false
	}
	src := in.accum[lane]
	if c&(1<<16) != 0 {
		src = in.accum[1-lane]
	}
	v := bits.RotateLeft32(src, -int(c&0x1F))
	return v>>(msb+1) != 0
}

// evaluate returns the presented lane results and the full result. idx selects
// INTERP0 (blend) or INTERP1 (clamp).
func (in *interpState) evaluate(idx int) (uint32, uint32, uint32) {
	raw0 := in.shiftMask(0)
	raw1 := in.shiftMask(1)
	lane0 := in.base[0] + raw0
	lane1 := in.base[1] + raw1
	if in.ctrl[0]&(1<<18) != 0 { // ADD_RAW lane 0
		src := in.accum[0]
		if in.ctrl[0]&(1<<16) != 0 {
			src = in.accum[1]
		}
		lane0 = in.base[0] + src
	}
	if in.ctrl[1]&(1<<18) != 0 {
		src := in.accum[1]
		if in.ctrl[1]&(1<<16) != 0 {
			src = in.accum[0]
		}
		lane1 = in.base[1] + src
	}
	full := in.base[2] + raw0 + raw1

	if idx == 0 && in.ctrl[0]&(1<<21) != 0 { // blend
		alpha := raw1 & 0xFF
		lane0 = alpha
		lane1 = interpBlend(in.base[0], in.base[1], alpha, in.ctrl[1]&(1<<15) != 0)
		full = in.base[2] + raw0
	}
	if idx == 1 && in.ctrl[0]&(1<<22) != 0 { // clamp
		lane0 = interpClamp(raw0, in.base[0], in.base[1], in.ctrl[0]&(1<<15) != 0)
	}
	return lane0, lane1, full
}

func interpBlend(base0, base1, alpha uint32, signed bool) uint32 {
	if signed {
		x0 := int64(int32(base0))
		x1 := int64(int32(base1))
		return uint32(int32(x0 + int64(int32(alpha))*(x1-x0)>>8))
	}
	x0 := uint64(base0)
	x1 := uint64(base1)
	return uint32(x0 + uint64(alpha)*(x1-x0)>>8)
}

func interpClamp(v, lo, hi uint32, signed bool) uint32 {
	if signed {
		x, l, h := int32(v), int32(lo), int32(hi)
		if x < l {
			return lo
		}
		if x > h {
			return hi
		}
		return v
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func interpForce(v, ctrl uint32) uint32 {
	if fm := (ctrl >> 19) & 3; fm != 0 {
		v = (v &^ (3 << 28)) | fm<<28
	}
	return v
}
