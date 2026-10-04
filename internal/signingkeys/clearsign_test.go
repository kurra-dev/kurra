package signingkeys

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/clearsign"
)

func clearSign(t *testing.T, e *openpgp.Entity, text string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := clearsign.Encode(&buf, e.PrivateKey, nil)
	if err != nil {
		t.Fatalf("clearsign.Encode: %v", err)
	}
	if _, err := w.Write([]byte(text)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestVerifyClearSigned(t *testing.T) {
	signer, other := newEntity(t, ed25519), newEntity(t, ed25519)
	reg := registered(t, signer)
	text := "Origin: kurra\nSuite: stable\nNote: - dashes are escaped\n"
	doc := clearSign(t, signer, text)

	t.Run("verifies and returns the signed text", func(t *testing.T) {
		got, v, err := VerifyClearSigned([]Key{reg}, doc)
		if err != nil {
			t.Fatalf("VerifyClearSigned: %v", err)
		}
		if strings.TrimRight(string(got), "\n") != strings.TrimRight(text, "\n") {
			t.Fatalf("text = %q, want %q", got, text)
		}
		if v.Key.ID != reg.ID || v.SignerFingerprint == "" {
			t.Fatalf("verified = %+v", v)
		}
	})

	tests := []struct {
		name    string
		keys    []Key
		doc     []byte
		wantErr error
	}{
		{"unregistered signer", []Key{reg}, clearSign(t, other, text), ErrUnknownSign},
		{"no keys", nil, doc, ErrUnknownSign},
		{"text before the block", []Key{reg}, append([]byte("unsigned\n"), doc...), ErrNotClearSigned},
		{"text after the block", []Key{reg}, append(append([]byte{}, doc...), []byte("Extra: unsigned\n")...), ErrNotClearSigned},
		{"altered signed text", []Key{reg}, bytes.Replace(doc, []byte("Suite: stable"), []byte("Suite: evil__"), 1), ErrBadSig},
		{"plain text", []Key{reg}, []byte(text), ErrNotClearSigned},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, _, err := VerifyClearSigned(tt.keys, tt.doc); !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
		})
	}

	t.Run("trailing newlines after the block are allowed", func(t *testing.T) {
		if _, _, err := VerifyClearSigned([]Key{reg}, append(append([]byte{}, doc...), '\n', '\n')); err != nil {
			t.Fatalf("err = %v", err)
		}
	})
}
