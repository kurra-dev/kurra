package credential

import "testing"

func TestSealOpen_RoundTrips(t *testing.T) {
	SetEncryptionKey(nil) // force a fresh random key for this test
	key = nil

	ciphertext, err := Seal("super-secret-token")
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	if string(ciphertext) == "super-secret-token" {
		t.Fatal("Seal returned the plaintext unchanged")
	}

	got, err := Open(ciphertext)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if got != "super-secret-token" {
		t.Fatalf("got %q, want %q", got, "super-secret-token")
	}
}

func TestOpen_RejectsTamperedCiphertext(t *testing.T) {
	key = nil
	ciphertext, err := Seal("secret")
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	ciphertext[len(ciphertext)-1] ^= 0xFF // flip a bit near the end

	if _, err := Open(ciphertext); err == nil {
		t.Fatal("expected Open to reject a tampered ciphertext")
	}
}

func TestSeal_ProducesDistinctCiphertextsForSameSecret(t *testing.T) {
	key = nil
	a, err := Seal("same-secret")
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	b, err := Seal("same-secret")
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	if string(a) == string(b) {
		t.Fatal("expected distinct nonces to produce distinct ciphertexts")
	}
}
