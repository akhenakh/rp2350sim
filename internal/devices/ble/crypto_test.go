package ble

import (
	"bytes"
	"encoding/hex"
	"math/rand"
	"testing"
)

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("bad hex: %v", err)
	}
	return b
}

func TestAESCMACRFC4493(t *testing.T) {
	key := mustHex(t, "2b7e151628aed2a6abf7158809cf4f3c")
	vectors := []struct {
		name string
		msg  string
		want string
	}{
		{"empty", "", "bb1d6929e95937287fa37d129b756746"},
		{"16", "6bc1bee22e409f96e93d7e117393172a", "070a16b46b4d4144f79bdd9dd04a287c"},
		{"40", "6bc1bee22e409f96e93d7e117393172aae2d8a571e03ac9c9eb76fac45af8e5130c81c46a35ce411", "dfa66747de9ae63030ca32611497c827"},
		{"64", "6bc1bee22e409f96e93d7e117393172aae2d8a571e03ac9c9eb76fac45af8e5130c81c46a35ce411e5fbc1191a0a52eff69f2445df4f9b17ad2b417be66c3710", "51f0bebf7e3b9d92fc49741779363cfe"},
	}
	for _, tc := range vectors {
		got := aesCMAC(key, mustHex(t, tc.msg))
		want := mustHex(t, tc.want)
		if !bytes.Equal(got[:], want) {
			t.Errorf("%s: CMAC = %x, want %x", tc.name, got, want)
		}
	}
}

func TestP256GenerateDeterministicAndECDH(t *testing.T) {
	_, pub1 := generateP256(rand.New(rand.NewSource(1)))
	_, pub1b := generateP256(rand.New(rand.NewSource(1)))
	if pub1 != pub1b {
		t.Fatal("same seed produced different public keys")
	}
	privA, pubA := generateP256(rand.New(rand.NewSource(4)))
	privB, pubB := generateP256(rand.New(rand.NewSource(5)))
	pubAPeer, err := parseP256(pubA[:32], pubA[32:])
	if err != nil {
		t.Fatalf("parse pubA: %v", err)
	}
	pubBPeer, err := parseP256(pubB[:32], pubB[32:])
	if err != nil {
		t.Fatalf("parse pubB: %v", err)
	}
	dhA, err := privA.ECDH(pubBPeer)
	if err != nil {
		t.Fatalf("ECDH A: %v", err)
	}
	dhB, err := privB.ECDH(pubAPeer)
	if err != nil {
		t.Fatalf("ECDH B: %v", err)
	}
	if !bytes.Equal(dhA, dhB) || len(dhA) != 32 {
		t.Fatalf("ECDH mismatch: %x vs %x", dhA, dhB)
	}
}
