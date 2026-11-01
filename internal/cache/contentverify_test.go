package cache

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

// contentAdapter is a fakeAdapter whose ecosystem publishes something a file's
// own bytes are checked against.
type contentAdapter struct {
	*fakeAdapter
	covers bool
	state  registry.VerificationState
	// definitive makes an invalid verdict one that refuses on its own.
	definitive bool
	calls      int
	seen       []byte
	seenAt     string
	reasons    string
}

func newContentAdapter(body string, state registry.VerificationState) *contentAdapter {
	return &contentAdapter{fakeAdapter: &fakeAdapter{name: "go", body: body}, covers: true, state: state}
}

func (a *contentAdapter) VerifiesContent(registry.Artifact) bool { return a.covers }
func (a *contentAdapter) VerificationScheme() string             { return registry.SchemeChecksumDatabase }

func (a *contentAdapter) VerifyContent(_ context.Context, _ registry.Artifact, content registry.ContentFile) registry.Verification {
	a.calls++
	a.seenAt = content.Path
	a.seen, _ = os.ReadFile(content.Path)
	v := registry.Verification{State: a.state, Scheme: registry.SchemeChecksumDatabase, KeyID: "sum.test", Definitive: a.definitive}
	if a.state != registry.VerificationVerified {
		v.Reason = "the file's hash does not match the checksum database"
	}
	return v
}

type contentFixture struct {
	gw        *Gateway
	adapter   *contentAdapter
	principal auth.Principal
	art       registry.Artifact
}

func contentFile(t *testing.T, state registry.VerificationState) contentFixture {
	t.Helper()
	adapter := newContentAdapter("module-zip-bytes", state)
	gw, principal, art := ageGateway(adapter.fakeAdapter, memstore.New())
	gw.Signatures = signature.New(nil)
	art.Ecosystem = "go"
	return contentFixture{gw: gw, adapter: adapter, principal: principal, art: art}
}

func (f contentFixture) fetch(t *testing.T) error {
	t.Helper()
	rc, _, err := f.gw.FetchWithAdapter(context.Background(), f.principal, f.art, f.adapter)
	if err == nil {
		_ = rc.Close()
	}
	return err
}

func (f contentFixture) stored(t *testing.T) (signature.Record, bool) {
	t.Helper()
	rec, ok, err := f.gw.Signatures.Stored(context.Background(), f.principal.TenantID, storageKey(f.principal, f.art))
	if err != nil {
		t.Fatal(err)
	}
	return rec, ok
}

// The verifier is shown exactly the bytes that were fetched, the result is
// kept with the file, and the temp copy does not outlive the fetch.
func TestContentVerify_MissJudgesTheFetchedBytesAndKeepsTheResult(t *testing.T) {
	f := contentFile(t, registry.VerificationVerified)
	if err := f.fetch(t); err != nil {
		t.Fatal(err)
	}
	if f.adapter.calls != 1 || string(f.adapter.seen) != "module-zip-bytes" {
		t.Fatalf("verifier ran %d times and saw %q", f.adapter.calls, f.adapter.seen)
	}
	rec, ok := f.stored(t)
	if !ok || rec.State != signature.StateVerified || rec.Scheme != registry.SchemeChecksumDatabase || rec.KeyID != "sum.test" {
		t.Fatalf("record = %+v, %v", rec, ok)
	}
	if _, err := os.Stat(f.adapter.seenAt); !os.IsNotExist(err) {
		t.Fatalf("the temp copy of the file was left behind: %v", err)
	}
}

// Every build records; none refuses on its own.
func TestContentVerify_AFailingFileIsRecordedAndStillServedWithoutAPolicy(t *testing.T) {
	f := contentFile(t, registry.VerificationInvalid)
	if err := f.fetch(t); err != nil {
		t.Fatalf("recording must not refuse a pull: %v", err)
	}
	if rec, _ := f.stored(t); rec.State != signature.StateInvalid || rec.Reason == "" {
		t.Fatalf("record = %+v", rec)
	}
}

// A verdict the verifier calls definitive refuses on its own, as a digest
// mismatch does: a 502-class integrity error, nothing stored, no record, and no
// temp copy left behind.
func TestContentVerify_ADefinitiveMismatchRefusesWithoutAPolicy(t *testing.T) {
	f := contentFile(t, registry.VerificationInvalid)
	f.adapter.definitive = true

	err := f.fetch(t)
	var mismatch *ErrContentMismatch
	if !errors.As(err, &mismatch) || !errors.Is(err, ErrIntegrity) || mismatch.Reason == "" || mismatch.Scheme != registry.SchemeChecksumDatabase {
		t.Fatalf("want ErrContentMismatch that is an ErrIntegrity, got %v", err)
	}
	store, _ := f.gw.storageFor(context.Background(), f.principal.TenantID)
	if exists, _ := store.Exists(context.Background(), storageKey(f.principal, f.art)); exists {
		t.Fatal("refused file left in storage")
	}
	if rec, ok := f.stored(t); ok {
		t.Fatalf("a record was kept for a refused file: %+v", rec)
	}
	if _, err := os.Stat(f.adapter.seenAt); !os.IsNotExist(err) {
		t.Fatalf("the temp copy was left behind after a refusal: %v", err)
	}
	// The next pull asks the upstream again rather than finding a cached copy.
	if err := f.fetch(t); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("second pull: %v", err)
	}
}

// Only an invalid verdict can be definitive: one that could not judge, or that
// verified, never refuses.
func TestContentVerify_DefinitiveOnlyRefusesAnInvalidVerdict(t *testing.T) {
	for _, state := range []registry.VerificationState{registry.VerificationVerified, registry.VerificationUnverifiable} {
		f := contentFile(t, state)
		f.adapter.definitive = true
		if err := f.fetch(t); err != nil {
			t.Fatalf("%s: %v", state, err)
		}
	}
}

func TestContentVerify_PolicyRefusalLeavesNothingStoredAndIsIndexed(t *testing.T) {
	f := contentFile(t, registry.VerificationInvalid)
	f.gw.Signature = &enforcing{}
	refusals := &recordedRefusals{}
	f.gw.Refusals = refusals

	var blocked *ErrSignatureBlocked
	if err := f.fetch(t); !errors.As(err, &blocked) {
		t.Fatalf("want ErrSignatureBlocked, got %v", err)
	}
	store, _ := f.gw.storageFor(context.Background(), f.principal.TenantID)
	if exists, _ := store.Exists(context.Background(), storageKey(f.principal, f.art)); exists {
		t.Fatal("refused file left in storage")
	}
	if len(refusals.events) != 1 || refusals.events[0].Gate != policy.GateSignature {
		t.Fatalf("refusals = %+v", refusals.events)
	}
	if _, err := os.Stat(f.adapter.seenAt); !os.IsNotExist(err) {
		t.Fatalf("the temp copy was left behind after a refusal: %v", err)
	}
}

// A cached pull is judged from the kept record; the verifier is not asked again.
func TestContentVerify_CachedPullUsesTheRecord(t *testing.T) {
	f := contentFile(t, registry.VerificationVerified)
	if err := f.fetch(t); err != nil {
		t.Fatal(err)
	}
	f.gw.Signature = &enforcing{}
	for range 3 {
		if err := f.fetch(t); err != nil {
			t.Fatalf("a verified cached file was refused: %v", err)
		}
	}
	if f.adapter.calls != 1 {
		t.Fatalf("verifier ran %d times, want only the first", f.adapter.calls)
	}
}

// A file cached before records were kept is checked once, from storage, then
// served from its record.
func TestContentVerify_FileWithNoRecordIsReadBackFromStorageOnce(t *testing.T) {
	f := contentFile(t, registry.VerificationVerified)
	if err := f.fetch(t); err != nil {
		t.Fatal(err)
	}
	f.gw.Signatures = signature.New(nil) // forget the record
	policyCheck := &enforcing{}
	f.gw.Signature = policyCheck
	f.adapter.calls = 0

	for range 3 {
		if err := f.fetch(t); err != nil {
			t.Fatal(err)
		}
	}
	if policyCheck.verified != 1 || f.adapter.calls != 1 {
		t.Fatalf("policy re-verified %d times, verifier ran %d; want 1 and 1", policyCheck.verified, f.adapter.calls)
	}
	if string(f.adapter.seen) != "module-zip-bytes" {
		t.Fatalf("verifier saw %q reading the cached file back", f.adapter.seen)
	}
}

// A file that is not being cached has no bytes to read back.
func TestContentVerify_UncachedFileCannotBeJudgedLive(t *testing.T) {
	f := contentFile(t, registry.VerificationVerified)
	rec := f.gw.verifyStoredContent(context.Background(), f.principal, f.art, f.adapter, "", f.adapter)
	if rec.State != signature.StateUnverifiable || rec.Scheme != registry.SchemeChecksumDatabase {
		t.Fatalf("record = %+v", rec)
	}
	if f.adapter.calls != 0 {
		t.Fatal("the verifier ran with nothing to read")
	}
}

func TestContentVerify_FilesTheEcosystemPublishesNothingAboutAreNotJudged(t *testing.T) {
	f := contentFile(t, registry.VerificationVerified)
	f.adapter.covers = false
	f.gw.Signature = &enforcing{}
	if err := f.fetch(t); err != nil {
		t.Fatal(err)
	}
	if f.adapter.calls != 0 {
		t.Fatalf("verifier ran %d times for a file it does not cover", f.adapter.calls)
	}
	if _, ok := f.stored(t); ok {
		t.Fatal("a record was kept for a file nothing judges")
	}
}

func TestContentVerify_NoRecorderMeansNoCopyAndNoCheck(t *testing.T) {
	f := contentFile(t, registry.VerificationVerified)
	f.gw.Signatures = nil
	if err := f.fetch(t); err != nil {
		t.Fatal(err)
	}
	if f.adapter.calls != 0 {
		t.Fatalf("verifier ran %d times with no recorder", f.adapter.calls)
	}
}

func TestContentVerify_StatusCoversContentVerifiers(t *testing.T) {
	f := contentFile(t, registry.VerificationVerified)
	if err := f.fetch(t); err != nil {
		t.Fatal(err)
	}
	st, covered, err := f.gw.SignatureStatus(context.Background(), f.principal, f.art, storageKey(f.principal, f.art), f.adapter)
	if err != nil || !covered || !st.Recorded || st.Record.State != signature.StateVerified {
		t.Fatalf("status = %+v covered=%v err=%v", st, covered, err)
	}
	f.adapter.covers = false
	if _, covered, _ := f.gw.SignatureStatus(context.Background(), f.principal, f.art, "k", f.adapter); covered {
		t.Fatal("a file nothing judges must not report a status")
	}
}

func TestContentSpool(t *testing.T) {
	var none *contentSpool
	if n, err := none.Write([]byte("x")); n != 1 || err != nil {
		t.Fatalf("a nil spool must swallow writes: %d, %v", n, err)
	}
	if _, ok := none.ready(); ok {
		t.Fatal("a nil spool is not a copy of anything")
	}
	none.Close()

	s := newContentSpool("", nil, defaultSpoolMaxFileBytes)
	if s == nil {
		t.Skip("no temp directory")
	}
	_, _ = s.Write([]byte("abc"))
	path, ok := s.ready()
	if !ok {
		t.Fatal("spool not ready")
	}
	if got, _ := os.ReadFile(path); string(got) != "abc" {
		t.Fatalf("spool holds %q", got)
	}
	s.Close()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("Close must remove the temp file")
	}

	// A copy that overflowed is not a faithful one, and never fails the stream.
	over := newContentSpool("", nil, defaultSpoolMaxFileBytes)
	defer over.Close()
	over.n = over.max
	if n, err := over.Write([]byte("more")); n != 4 || err != nil {
		t.Fatalf("an overflowing write must still look like success: %d, %v", n, err)
	}
	if _, ok := over.ready(); ok {
		t.Fatal("an overflowed spool must not be offered as the file")
	}
}
