package typosquat

import (
	"context"
	"errors"
	"testing"
)

func detectorFixture() *Detector {
	return NewDetector(NewPopularityIndex(LoadEmbeddedSeed()))
}

func TestDetect_CleanExactMatch(t *testing.T) {
	d := detectorFixture()
	res, err := d.Detect(context.Background(), "pypi", "requests")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Score != 0 {
		t.Errorf("exact match should score 0, got %d (%+v)", res.Score, res)
	}
}

// A single-bit flip of a SHORT popular name ("vue" → "vud") is now detected
// and blocked: step 3 is gated on a length floor, not editsAllowed (which was
// 0 for names shorter than 5 and so used to skip short bitsquats entirely).
func TestDetect_ShortBitsquatBlocks(t *testing.T) {
	d := detectorFixture()
	res, err := d.Detect(context.Background(), "npm", "vud") // 'e'^'d' = 0x01, a single-bit flip of "vue"
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Candidate != "vue" || res.Score < MaliciousThreshold {
		t.Fatalf("short bitsquat of a popular name should block: got %+v (want candidate vue, score >= %d)", res, MaliciousThreshold)
	}
}

// Guardrail for the short-name change: a plain short neighbour that is NOT a
// single-bit flip ("cue" vs "vue", a multi-bit substitution, QWERTY-adjacent)
// must NOT be blocked — short names still get no plain edit-distance coverage,
// so a legitimate short sibling is never a false Block.
func TestDetect_ShortPlainNeighbourNotBlocked(t *testing.T) {
	d := detectorFixture()
	res, err := d.Detect(context.Background(), "npm", "cue")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Score >= MaliciousThreshold {
		t.Fatalf("a legitimate short neighbour must not be blocked: got %+v", res)
	}
}

func TestDetect_CleanUnrelatedName(t *testing.T) {
	d := detectorFixture()
	res, err := d.Detect(context.Background(), "npm", "my-companys-internal-widget-lib")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Score != 0 || res.Candidate != "" {
		t.Errorf("unrelated name should be clean, got %+v", res)
	}
}

// TestDetect_ClassicVector_PyPIRequests covers the exact vector named in
// the spec: "reqeusts" (an adjacent-letter transposition) vs the real
// PyPI package "requests".
func TestDetect_ClassicVector_PyPIRequests(t *testing.T) {
	d := detectorFixture()
	res, err := d.Detect(context.Background(), "pypi", "reqeusts")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Candidate != "requests" {
		t.Fatalf("expected candidate %q, got %q (%+v)", "requests", res.Candidate, res)
	}
	if res.Distance != 1 {
		t.Errorf("expected distance 1 (adjacent transposition), got %d", res.Distance)
	}
	if res.Score < SuspiciousThreshold {
		t.Errorf("expected at least Suspicious, got score %d", res.Score)
	}
	if len(res.Reasons) == 0 {
		t.Error("expected at least one reason")
	}
}

// TestDetect_ClassicVector_PowerShell covers the spec's other named
// vector: "p0wer-shell" (leetspeak '0' for 'o', plus an inserted
// hyphen) vs the real npm package "powershell".
func TestDetect_ClassicVector_PowerShell(t *testing.T) {
	d := detectorFixture()
	res, err := d.Detect(context.Background(), "npm", "p0wer-shell")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Candidate != "powershell" {
		t.Fatalf("expected candidate %q, got %q (%+v)", "powershell", res.Candidate, res)
	}
	// Caught by the homoglyph/leetspeak skeleton match, not raw edit
	// distance (the hyphen insertion alone would already push this to
	// distance 2, but the skeleton collision is the stronger, more
	// specific signal and fires first).
	if res.Distance != -1 {
		t.Errorf("expected a skeleton-match hit (Distance -1), got Distance %d", res.Distance)
	}
	if res.Score < SuspiciousThreshold {
		t.Errorf("expected at least Suspicious, got score %d", res.Score)
	}
}

func TestDetect_BitSquat(t *testing.T) {
	idx := NewPopularityIndex(map[string][]string{"npm": {"chalk"}})
	d := NewDetector(idx)
	res, err := d.Detect(context.Background(), "npm", "chalj") // single-bit flip of "chalk"
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Candidate != "chalk" {
		t.Fatalf("expected candidate %q, got %q", "chalk", res.Candidate)
	}
	if res.Score < MaliciousThreshold {
		t.Errorf("bit-squat should score high, got %d", res.Score)
	}
}

// errScorer always fails — used to verify Detect propagates a
// RiskScorer error rather than silently treating it as "no signal".
type errScorer struct{ err error }

func (s errScorer) Score(context.Context, string, string, string) (int, []string, error) {
	return 0, nil, s.err
}

func TestDetect_RiskScorerErrorPropagates(t *testing.T) {
	idx := NewPopularityIndex(map[string][]string{"pypi": {"requests"}})
	d := NewDetector(idx)
	wantErr := errors.New("metadata backend unavailable")
	d.Scorer = errScorer{err: wantErr}

	_, err := d.Detect(context.Background(), "pypi", "reqeusts")
	if err == nil {
		t.Fatal("expected an error from a failing RiskScorer")
	}
	if !errors.Is(err, wantErr) {
		t.Errorf("expected wrapped %v, got %v", wantErr, err)
	}
}

func TestDetect_UnconfiguredEcosystemAlwaysClean(t *testing.T) {
	idx := NewPopularityIndex(map[string][]string{"npm": {"chalk"}})
	d := NewDetector(idx)
	res, err := d.Detect(context.Background(), "cargo", "chalj")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Score != 0 {
		t.Errorf("an ecosystem with no seed data should never flag anything, got %+v", res)
	}
}
