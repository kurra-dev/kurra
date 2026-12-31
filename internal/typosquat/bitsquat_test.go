package typosquat

import "testing"

func TestIsBitSquat(t *testing.T) {
	// "chalk" (0x63 0x68 0x61 0x6c 0x6b) with the low bit of the last
	// byte flipped: 0x6b ^ 0x01 = 0x6a = 'j' -> "chalj". A single-bit
	// flip, single differing byte: a genuine bitsquat.
	if !IsBitSquat("chalj", "chalk") {
		t.Error(`expected "chalj" to be a bit-squat of "chalk"`)
	}

	// Flipping bit 5 of 'e' (0x65) gives 'g' (0x67, differs by two bits:
	// 0x65^0x67 = 0x02, which IS a single bit — pick a genuine two-bit
	// example instead: 'e' (0x65) vs 'i' (0x69): 0x65^0x69 = 0x0c =
	// 0b1100, two bits set, not a valid bitsquat.
	if IsBitSquat("axios-i", "axios-e") {
		t.Error(`"axios-i" should not be a bit-squat of "axios-e" (two-bit difference)`)
	}

	// Different lengths can never be a bitsquat.
	if IsBitSquat("chalks", "chalk") {
		t.Error("different-length strings must never be a bit-squat")
	}

	// Two differing bytes, even if each is individually a single-bit
	// flip, is not a bitsquat (the attack models exactly one flipped
	// bit in memory).
	if IsBitSquat("bhalj", "chalk") {
		t.Error("two differing bytes must not count as a bit-squat")
	}

	// Identical strings are not a bitsquat of themselves.
	if IsBitSquat("chalk", "chalk") {
		t.Error("identical strings must not be a bit-squat")
	}

	if IsBitSquat("", "") {
		t.Error("empty strings must not be a bit-squat")
	}
}

func TestIsPowerOfTwo(t *testing.T) {
	for _, b := range []byte{1, 2, 4, 8, 16, 32, 64, 128} {
		if !isPowerOfTwo(b) {
			t.Errorf("isPowerOfTwo(%d) = false, want true", b)
		}
	}
	for _, b := range []byte{0, 3, 5, 6, 7, 12, 255} {
		if isPowerOfTwo(b) {
			t.Errorf("isPowerOfTwo(%d) = true, want false", b)
		}
	}
}
