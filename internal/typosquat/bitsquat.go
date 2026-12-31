package typosquat

// IsBitSquat reports whether requested is a single-bit-flip variant of
// candidate: exactly one byte differs between them, and that byte's
// value differs from candidate's corresponding byte by exactly one bit.
// This is the "bitsquatting" attack — registering the name a stray
// cosmic-ray/RAM bit-flip would turn a popular package's name into en
// route to a client with corrupted memory, at a scale (registry
// download volume) where that happens often enough to be worth
// exploiting.
//
// Byte-wise, not rune-wise, deliberately: a real bit flip happens in
// memory at the byte level, after encoding — extending this to
// multi-byte UTF-8 names wouldn't model the attack it detects.
func IsBitSquat(requested, candidate string) bool {
	if len(requested) != len(candidate) || len(requested) == 0 {
		return false
	}
	diffs := 0
	for i := 0; i < len(requested); i++ {
		x := requested[i] ^ candidate[i]
		if x == 0 {
			continue
		}
		diffs++
		if diffs > 1 || !isPowerOfTwo(x) {
			return false
		}
	}
	return diffs == 1
}

func isPowerOfTwo(x byte) bool {
	return x != 0 && x&(x-1) == 0
}
