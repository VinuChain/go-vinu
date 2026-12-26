// Copyright 2017 The go-ethereum Authors
// This file is part of the go-ethereum library.
//
// The go-ethereum library is free software: you can redistribute it and/or modify
// it under the terms of the GNU Lesser General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// The go-ethereum library is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
// GNU Lesser General Public License for more details.
//
// You should have received a copy of the GNU Lesser General Public License
// along with the go-ethereum library. If not, see <http://www.gnu.org/licenses/>.

package crypto

import (
	"bytes"
	"crypto/ecdsa"
	"math/big"
	"reflect"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/common/math"
)

var (
	testmsg     = hexutil.MustDecode("0xce0677bb30baa8cf067c88db9811f4333d131bf8bcf12fe7065d211dce971008")
	testsig     = hexutil.MustDecode("0x90f27b8b488db00b00606796d2987f6a5f59ae62ea05effe84fef5b8b0e549984a691139ad57a3f0b906637673aa2f63d1f55cb1a69199d4009eea23ceaddc9301")
	testpubkey  = hexutil.MustDecode("0x04e32df42865e97135acfb65f3bae71bdc86f4d49150ad6a440b6f15878109880a0a2b2667f7e725ceea70c673093bf67663e0312623c8e091b13cf2c0f11ef652")
	testpubkeyc = hexutil.MustDecode("0x02e32df42865e97135acfb65f3bae71bdc86f4d49150ad6a440b6f15878109880a")
)

func TestEcrecover(t *testing.T) {
	pubkey, err := Ecrecover(testmsg, testsig)
	if err != nil {
		t.Fatalf("recover error: %s", err)
	}
	if !bytes.Equal(pubkey, testpubkey) {
		t.Errorf("pubkey mismatch: want: %x have: %x", testpubkey, pubkey)
	}
}

// TestEcrecoverInvalidRecoveryID checks that recovery ids above 3 are rejected.
// The pure-Go backend must not accept the compressed-key codes 4-7 of the
// underlying compact signature format.
func TestEcrecoverInvalidRecoveryID(t *testing.T) {
	sig := common.CopyBytes(testsig)
	for v := 4; v < 256; v++ {
		sig[RecoveryIDOffset] = byte(v)
		if _, err := Ecrecover(testmsg, sig); err == nil {
			t.Errorf("Ecrecover: no error for recovery id %d", v)
		}
		if _, err := SigToPub(testmsg, sig); err == nil {
			t.Errorf("SigToPub: no error for recovery id %d", v)
		}
	}
}

// TestSignature checks a signature that both builds have to create byte by byte.
func TestSignature(t *testing.T) {
	key, err := HexToECDSA("289c2857d4598e37fb9647507e47a309d6133539bf21a8b9cb6df88fd5232032")
	if err != nil {
		t.Fatal(err)
	}
	want := hexutil.MustDecode("0x9defa1c2b4651bb84078f886927d9437601f2fa7cab434321fee78463415b22501edb8bedea423ceefab7537ca516f25e9a1f24e34adc42ee9377a5d78e8534600")
	sig, err := Sign(testmsg, key)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(sig, want) {
		t.Errorf("wrong signature: got %x, want %x", sig, want)
	}
}

// TestHashLength checks that only hashes of 32 bytes are accepted.
func TestHashLength(t *testing.T) {
	key, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	for _, hash := range [][]byte{nil, testmsg[:31], append(common.CopyBytes(testmsg), 0)} {
		if _, err := Ecrecover(hash, testsig); err == nil {
			t.Errorf("Ecrecover: no error for a hash of %d bytes", len(hash))
		}
		if _, err := SigToPub(hash, testsig); err == nil {
			t.Errorf("SigToPub: no error for a hash of %d bytes", len(hash))
		}
		if _, err := Sign(hash, key); err == nil {
			t.Errorf("Sign: no error for a hash of %d bytes", len(hash))
		}
		if VerifySignature(testpubkey, hash, testsig[:64]) {
			t.Errorf("VerifySignature: valid for a hash of %d bytes", len(hash))
		}
	}
}

// TestCurveCoordinates checks that a point with coordinates outside of [0, P) is rejected,
// even if it is the same point modulo P.
func TestCurveCoordinates(t *testing.T) {
	curve := S256()
	x, y, p := curve.Params().Gx, curve.Params().Gy, curve.Params().P
	if !curve.IsOnCurve(x, y) {
		t.Fatal("generator is not on the curve")
	}
	add, neg := func(a *big.Int) *big.Int { return new(big.Int).Add(a, p) }, func(a *big.Int) *big.Int { return new(big.Int).Neg(a) }

	// Points with x = 1 and y = 1. These coordinates still have 256 bits after adding P.
	one := big.NewInt(1)
	y1 := math.MustParseBig256("0x4218f20ae6c646b363db68605822fb14264ca8d2587fdd6fbc750d587e76a7ee")
	x1 := math.MustParseBig256("0x1fe1e5ef3fceb5c135ab7741333ce5a6e80d68167653f6b2b24bcbcfaaaff507")
	if !curve.IsOnCurve(one, y1) || !curve.IsOnCurve(x1, one) {
		t.Fatal("point with x = 1 or y = 1 is not on the curve")
	}
	for _, point := range [][2]*big.Int{
		{add(x), y}, {x, add(y)}, {neg(x), y}, {x, neg(y)}, {nil, y}, {x, nil},
		{add(one), y1}, {x1, add(one)},
	} {
		if curve.IsOnCurve(point[0], point[1]) {
			t.Errorf("point %v is on the curve", point)
		}
		if x, y := curve.ScalarMult(point[0], point[1], []byte{1}); x != nil || y != nil {
			t.Errorf("ScalarMult accepted the point %v", point)
		}
	}
}

// TestCurveScalars checks that only scalars in the range [1, N) are used.
func TestCurveScalars(t *testing.T) {
	curve := S256()
	params := curve.Params()
	for _, scalar := range []*big.Int{new(big.Int), params.N, new(big.Int).Add(params.N, big.NewInt(1))} {
		if x, y := curve.ScalarMult(params.Gx, params.Gy, scalar.Bytes()); x != nil || y != nil {
			t.Errorf("ScalarMult accepted the scalar %x", scalar)
		}
		if x, y := curve.ScalarBaseMult(scalar.Bytes()); x != nil || y != nil {
			t.Errorf("ScalarBaseMult accepted the scalar %x", scalar)
		}
	}
	last := new(big.Int).Sub(params.N, big.NewInt(1))
	if x, _ := curve.ScalarBaseMult(last.Bytes()); x == nil || x.Cmp(params.Gx) != 0 {
		t.Errorf("wrong result for the scalar N-1: %x", x)
	}
	defer func() {
		if recover() == nil {
			t.Error("no panic for a scalar of 33 bytes")
		}
	}()
	curve.ScalarBaseMult(make([]byte, 33))
}

// TestSignInvalidKey checks that only private keys in the range [1, N) are used.
func TestSignInvalidKey(t *testing.T) {
	key, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	n := S256().Params().N
	// Modulo N, the third one is a valid key. So are the first 32 bytes of the last one.
	for _, d := range []*big.Int{new(big.Int), n, new(big.Int).Add(n, big.NewInt(1)), new(big.Int).Lsh(big.NewInt(1), 256)} {
		if _, err := Sign(testmsg, &ecdsa.PrivateKey{PublicKey: key.PublicKey, D: d}); err == nil {
			t.Errorf("no error for the private key %x", d)
		}
	}
}

// TestSignatureValues checks that R and S have to be in the range [1, N).
func TestSignatureValues(t *testing.T) {
	// R = S = 1 is valid for the key that is recovered from it. So 1 + N would be valid
	// too without a check.
	valid := make([]byte, SignatureLength)
	valid[31], valid[63] = 1, 1
	pubkey, err := Ecrecover(testmsg, valid)
	if err != nil {
		t.Fatal(err)
	}
	if !VerifySignature(pubkey, testmsg, valid[:64]) {
		t.Fatal("R = S = 1 is not valid")
	}
	n := S256().Params().N
	for _, value := range []*big.Int{new(big.Int), n, new(big.Int).Add(n, big.NewInt(1))} {
		for name, offset := range map[string]int{"R": 0, "S": 32} {
			sig := common.CopyBytes(valid)
			copy(sig[offset:], math.PaddedBigBytes(value, 32))
			if VerifySignature(pubkey, testmsg, sig[:64]) {
				t.Errorf("VerifySignature: valid for %s = %x", name, value)
			}
			for v := byte(0); v < 4; v++ {
				sig[RecoveryIDOffset] = v
				if _, err := Ecrecover(testmsg, sig); err == nil {
					t.Errorf("Ecrecover: no error for %s = %x and recovery id %d", name, value, v)
				}
				if _, err := SigToPub(testmsg, sig); err == nil {
					t.Errorf("SigToPub: no error for %s = %x and recovery id %d", name, value, v)
				}
			}
		}
	}
}

func TestVerifySignature(t *testing.T) {
	sig := testsig[:len(testsig)-1] // remove recovery id
	if !VerifySignature(testpubkey, testmsg, sig) {
		t.Errorf("can't verify signature with uncompressed key")
	}
	if !VerifySignature(testpubkeyc, testmsg, sig) {
		t.Errorf("can't verify signature with compressed key")
	}

	if VerifySignature(nil, testmsg, sig) {
		t.Errorf("signature valid with no key")
	}
	if VerifySignature(testpubkey, nil, sig) {
		t.Errorf("signature valid with no message")
	}
	if VerifySignature(testpubkey, testmsg, nil) {
		t.Errorf("nil signature valid")
	}
	if VerifySignature(testpubkey, testmsg, append(common.CopyBytes(sig), 1, 2, 3)) {
		t.Errorf("signature valid with extra bytes at the end")
	}
	if VerifySignature(testpubkey, testmsg, sig[:len(sig)-2]) {
		t.Errorf("signature valid even though it's incomplete")
	}
	wrongkey := common.CopyBytes(testpubkey)
	wrongkey[10]++
	if VerifySignature(wrongkey, testmsg, sig) {
		t.Errorf("signature valid with with wrong public key")
	}
}

// This test checks that VerifySignature rejects malleable signatures with s > N/2.
func TestVerifySignatureMalleable(t *testing.T) {
	sig := hexutil.MustDecode("0x638a54215d80a6713c8d523a6adc4e6e73652d859103a36b700851cb0e61b66b8ebfc1a610c57d732ec6e0a8f06a9a7a28df5051ece514702ff9cdff0b11f454")
	key := hexutil.MustDecode("0x03ca634cae0d49acb401d8a4c6b6fe8c55b70d115bf400769cc1400f3258cd3138")
	msg := hexutil.MustDecode("0xd301ce462d3e639518f482c7f03821fec1e602018630ce621e1e7851c12343a6")
	if VerifySignature(key, msg, sig) {
		t.Error("VerifySignature returned true for malleable signature")
	}
}

func TestDecompressPubkey(t *testing.T) {
	key, err := DecompressPubkey(testpubkeyc)
	if err != nil {
		t.Fatal(err)
	}
	if uncompressed := FromECDSAPub(key); !bytes.Equal(uncompressed, testpubkey) {
		t.Errorf("wrong public key result: got %x, want %x", uncompressed, testpubkey)
	}
	if _, err := DecompressPubkey(nil); err == nil {
		t.Errorf("no error for nil pubkey")
	}
	if _, err := DecompressPubkey(testpubkeyc[:5]); err == nil {
		t.Errorf("no error for incomplete pubkey")
	}
	if _, err := DecompressPubkey(append(common.CopyBytes(testpubkeyc), 1, 2, 3)); err == nil {
		t.Errorf("no error for pubkey with extra bytes at the end")
	}
}

func TestCompressPubkey(t *testing.T) {
	key := &ecdsa.PublicKey{
		Curve: S256(),
		X:     math.MustParseBig256("0xe32df42865e97135acfb65f3bae71bdc86f4d49150ad6a440b6f15878109880a"),
		Y:     math.MustParseBig256("0x0a2b2667f7e725ceea70c673093bf67663e0312623c8e091b13cf2c0f11ef652"),
	}
	compressed := CompressPubkey(key)
	if !bytes.Equal(compressed, testpubkeyc) {
		t.Errorf("wrong public key result: got %x, want %x", compressed, testpubkeyc)
	}
}

func TestPubkeyRandom(t *testing.T) {
	const runs = 200

	for i := 0; i < runs; i++ {
		key, err := GenerateKey()
		if err != nil {
			t.Fatalf("iteration %d: %v", i, err)
		}
		pubkey2, err := DecompressPubkey(CompressPubkey(&key.PublicKey))
		if err != nil {
			t.Fatalf("iteration %d: %v", i, err)
		}
		if !reflect.DeepEqual(key.PublicKey, *pubkey2) {
			t.Fatalf("iteration %d: keys not equal", i)
		}
	}
}

func BenchmarkEcrecoverSignature(b *testing.B) {
	for i := 0; i < b.N; i++ {
		if _, err := Ecrecover(testmsg, testsig); err != nil {
			b.Fatal("ecrecover error", err)
		}
	}
}

func BenchmarkVerifySignature(b *testing.B) {
	sig := testsig[:len(testsig)-1] // remove recovery id
	for i := 0; i < b.N; i++ {
		if !VerifySignature(testpubkey, testmsg, sig) {
			b.Fatal("verify error")
		}
	}
}

func BenchmarkDecompressPubkey(b *testing.B) {
	for i := 0; i < b.N; i++ {
		if _, err := DecompressPubkey(testpubkeyc); err != nil {
			b.Fatal(err)
		}
	}
}
