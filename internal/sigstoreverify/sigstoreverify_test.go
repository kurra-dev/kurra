package sigstoreverify

import (
	"errors"
	"testing"
)

func TestVerify_MalformedBundleIsInvalid(t *testing.T) {
	for _, bundle := range []string{"", "not json", `{}`, `{"mediaType":"application/vnd.dev.sigstore.bundle.v0.3+json"}`} {
		_, err := Verify(Input{Bundle: []byte(bundle), Algorithm: "sha256", Digest: make([]byte, 32)})
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("bundle %q: err = %v, want ErrInvalid", bundle, err)
		}
	}
}

// An unusable trust root is a failure to verify, not a verdict on the bundle.
func TestVerify_UnusableTrustRootIsNotAVerdict(t *testing.T) {
	_, err := Verify(Input{Bundle: []byte("{}"), Algorithm: "sha256", Digest: make([]byte, 32), TrustedRoot: []byte("nope")})
	if err == nil || errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want a non-ErrInvalid error", err)
	}
}

func TestDigestFromHex(t *testing.T) {
	if b, err := DigestFromHex("00ff"); err != nil || len(b) != 2 || b[1] != 0xff {
		t.Fatalf("got %v, %v", b, err)
	}
	if _, err := DigestFromHex("zz"); err == nil {
		t.Fatal("want an error for non-hex")
	}
}

func TestIdentityLabel(t *testing.T) {
	if got := (Identity{Workflow: "w", Repository: "r", Subject: "s"}).Label(); got != "w" {
		t.Fatal(got)
	}
	if got := (Identity{Repository: "r", Subject: "s"}).Label(); got != "r" {
		t.Fatal(got)
	}
	if got := (Identity{Subject: "s"}).Label(); got != "s" {
		t.Fatal(got)
	}
}
