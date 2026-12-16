package ble

import (
	"crypto/aes"
	"crypto/ecdh"
	"crypto/elliptic"
	"math/big"
)

// reverseCopy writes src in reverse byte order into dst. Bluetooth sends
// 128/256-bit SMP keys and nonces least-significant octet first; the SMP
// engine works on BTstack's big-endian internal form.
func reverseCopy(dst, src []byte) {
	n := min(len(dst), len(src))
	for i := range n {
		dst[i] = src[n-1-i]
	}
}

func reverseBytes(src []byte) []byte {
	out := make([]byte, len(src))
	reverseCopy(out, src)
	return out
}

func aesCMAC(key, msg []byte) [16]byte {
	block, err := aes.NewCipher(key)
	if err != nil {
		panic("ble: invalid AES key length")
	}
	var zero [16]byte
	var l [16]byte
	block.Encrypt(l[:], zero[:])

	shift := func(in [16]byte) [16]byte {
		var out [16]byte
		carry := byte(0)
		for i := 15; i >= 0; i-- {
			out[i] = in[i]<<1 | carry
			carry = in[i] >> 7
		}
		if in[0]&0x80 != 0 {
			out[15] ^= 0x87
		}
		return out
	}
	k1 := shift(l)
	k2 := shift(k1)

	n := (len(msg) + 15) / 16
	if n == 0 {
		n = 1
	}
	var last [16]byte
	complete := len(msg) > 0 && len(msg)%16 == 0
	if complete {
		copy(last[:], msg[(n-1)*16:])
		for i := range last {
			last[i] ^= k1[i]
		}
	} else {
		tail := msg[(n-1)*16:]
		copy(last[:], tail)
		last[len(tail)] = 0x80
		for i := range last {
			last[i] ^= k2[i]
		}
	}

	var x [16]byte
	for i := 0; i < n-1; i++ {
		var y [16]byte
		for j := range y {
			y[j] = x[j] ^ msg[i*16+j]
		}
		block.Encrypt(x[:], y[:])
	}
	var y [16]byte
	for j := range y {
		y[j] = x[j] ^ last[j]
	}
	block.Encrypt(x[:], y[:])
	return x
}

// f4(U, V, X, Z) used by LE Secure Connections confirmation values.
func smpF4(u, v, x []byte, z byte) [16]byte {
	msg := make([]byte, 0, 65)
	msg = append(msg, u[:32]...)
	msg = append(msg, v[:32]...)
	msg = append(msg, z)
	return aesCMAC(x[:16], msg)
}

// f5(W, N1, N2, A1, A2) derives MacKey and LTK from the DHKey.
func smpF5(w, n1, n2, a1, a2 []byte) (macKey, ltk [16]byte) {
	salt := []byte{0x6C, 0x88, 0x83, 0x91, 0xAA, 0xF5, 0xA5, 0x38, 0x60, 0x37, 0x0B, 0xDB, 0x5A, 0x60, 0x83, 0xBE}
	t := aesCMAC(salt, w[:32])
	msg := make([]byte, 0, 53)
	msg = append(msg, 0) // counter
	msg = append(msg, 'b', 't', 'l', 'e')
	msg = append(msg, n1[:16]...)
	msg = append(msg, n2[:16]...)
	msg = append(msg, a1[:7]...)
	msg = append(msg, a2[:7]...)
	msg = append(msg, 0x01, 0x00) // length = 256 bits
	macKey = aesCMAC(t[:], msg)
	msg[0] = 1
	ltk = aesCMAC(t[:], msg)
	return macKey, ltk
}

// f6(W, N1, N2, R, IOcap, A1, A2) produces the DHKey check value. iocap is
// the 3-byte [AuthReq, OOB, IO capability] tuple from a pairing packet.
func smpF6(w, n1, n2, r, iocap, a1, a2 []byte) [16]byte {
	msg := make([]byte, 0, 65)
	msg = append(msg, n1[:16]...)
	msg = append(msg, n2[:16]...)
	msg = append(msg, r[:16]...)
	msg = append(msg, iocap[:3]...)
	msg = append(msg, a1[:7]...)
	msg = append(msg, a2[:7]...)
	return aesCMAC(w[:16], msg)
}

func smpIOcap(pairing []byte) []byte {
	return []byte{pairing[3], pairing[2], pairing[1]}
}

var p256Order = elliptic.P256().Params().N

// generateP256 creates a deterministic P-256 keypair from the controller's
// PRNG. The public key is returned in SMP internal (big-endian X || Y) form.
func generateP256(rng interface{ Read([]byte) (int, error) }) (*ecdh.PrivateKey, [64]byte) {
	var pub [64]byte
	raw := make([]byte, 32)
	if _, err := rng.Read(raw); err != nil {
		panic("ble: deterministic PRNG failed")
	}
	// Map the 256-bit draw into [1, N-1].
	limit := new(big.Int).Sub(p256Order, big.NewInt(1))
	d := new(big.Int).SetBytes(raw)
	d.Mod(d, limit)
	d.Add(d, big.NewInt(1))
	scalar := d.FillBytes(make([]byte, 32))
	priv, err := ecdh.P256().NewPrivateKey(scalar)
	if err != nil {
		panic("ble: P-256 key generation failed")
	}
	uncompressed := priv.PublicKey().Bytes()
	copy(pub[:32], uncompressed[1:33])
	copy(pub[32:], uncompressed[33:65])
	return priv, pub
}

func parseP256(x, y []byte) (*ecdh.PublicKey, error) {
	uncompressed := make([]byte, 65)
	uncompressed[0] = 0x04
	copy(uncompressed[1:33], x)
	copy(uncompressed[33:65], y)
	return ecdh.P256().NewPublicKey(uncompressed)
}
