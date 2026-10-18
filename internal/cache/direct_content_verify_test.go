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
