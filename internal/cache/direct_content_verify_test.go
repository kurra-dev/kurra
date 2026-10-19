package cache

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

// Cache-first mode refuses a module the checksum database refutes with a
// definitive ErrContentMismatch and stores nothing (see
// TestContentVerify_ADefinitiveMismatchRefusesWithoutAPolicy). Direct mode runs
// the fetch through fetchDirect, which never calls verifySignature, so the
// definitive refusal — the only place the sum.golang.org verdict lives —
// is skipped. The refuted bytes are served and promoted into the cache.
//
// Direct mode must be no weaker than cache-first for a definitive content
// mismatch: the bytes must be refused and nothing promoted. Regression guard
// for the 2026-10-18 security audit Finding 6.
func TestContentVerify_DirectModeStillRefusesADefinitiveMismatch(t *testing.T) {
	f := contentFile(t, registry.VerificationInvalid)
	f.adapter.definitive = true

	rc, _, err := f.gw.fetchMode(context.Background(), f.principal, f.art, f.adapter, FetchModeDirect)
	if err == nil {
		// A fix may surface the refusal only while the body is read, the way
		// an ExpectedSHA mismatch does in direct mode; capture that too.
		_, err = io.Copy(io.Discard, rc)
		_ = rc.Close()
	}

	var mismatch *ErrContentMismatch
	if !errors.As(err, &mismatch) || !errors.Is(err, ErrIntegrity) {
		t.Fatalf("direct mode served a module the checksum database refutes; "+
			"want an ErrContentMismatch that is an ErrIntegrity, got %v", err)
	}
}

// Cache-first mode refuses an invalid file under a signatures:require policy
// with ErrSignatureBlocked (see
// TestContentVerify_PolicyRefusalLeavesNothingStoredAndIsIndexed). Direct mode
// runs fetchDirect, which recorded the verdict but never enforced the policy,
// so a require policy let an unsigned/invalid file stream straight through.
//
// Direct mode must be no weaker than cache-first for a registry-signature
// policy: the body must be refused at EOF, not served. Regression guard for
// the 2026-10-19c security audit Finding 12.
func TestContentVerify_DirectModeEnforcesTheSignaturePolicy(t *testing.T) {
	f := contentFile(t, registry.VerificationInvalid)
	f.gw.Signature = &enforcing{}

	rc, _, err := f.gw.fetchMode(context.Background(), f.principal, f.art, f.adapter, FetchModeDirect)
	if err == nil {
		// The refusal may surface only while the body is read, as a cksum
		// mismatch does in direct mode; capture that too.
		_, err = io.Copy(io.Discard, rc)
		_ = rc.Close()
	}

	var blocked *ErrSignatureBlocked
	if !errors.As(err, &blocked) {
		t.Fatalf("direct mode served an invalid file under signatures:require; "+
			"want an ErrSignatureBlocked, got %v", err)
	}
}
