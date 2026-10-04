package apthosted_test

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/signingkeys"
)

func hello(version string) deb { return deb{name: "hello", version: version, arch: "amd64"} }

func TestSigning_NothingIsServedUntilTheTenantSigns(t *testing.T) {
	e := newEnv(t)
	s := newSigner(t)
	e.registerKeys(t, e.signed, s.public(t))
	rec := e.upload(t, e.signed, uploadForm{data: hello("1.0").bytes(), suite: "stable"})
	requireStatus(t, rec, http.StatusCreated)
	if body := decode(t, rec); body["snapshot_state"] != "pending" || body["snapshot_revision"] != float64(1) {
		t.Fatalf("upload response = %v", body)
	}
	for _, path := range []string{"Release", "InRelease", "Release.gpg", "main/binary-amd64/Packages", "main/binary-amd64/Packages.xz"} {
		rec := e.getMember("/apt/signed/dists/stable/" + path)
		requireStatus(t, rec, http.StatusNotFound)
		if !strings.Contains(rec.Body.String(), "no signed Release yet") {
			t.Errorf("%s: %s", path, rec.Body.String())
		}
	}
	// The package file itself is served: apt only reaches it through a signed
	// index, and the file's own digest is what the index checks.
	requireStatus(t, e.getMember("/apt/signed/pool/h/hello/hello_1.0_amd64.deb"), http.StatusOK)

	release := e.signAndActivate(t, e.signed, "stable", s)
	got := e.readFile(t, "/apt/signed/dists/stable/Release")
	if !bytes.Equal(got, release) {
		t.Fatal("the served Release differs from the one that was signed")
	}
	requireStatus(t, e.getMember("/apt/signed/dists/stable/main/binary-amd64/Packages.xz"), http.StatusOK)
}

func TestSigning_TheTenantsDocumentsAreServedVerbatim(t *testing.T) {
	e := newEnv(t)
	s := newSigner(t)
	keys := e.registerKeys(t, e.signed, s.public(t))
	e.publish(t, e.signed, "stable", hello("1.0"))
	revision, release := e.pending(t, e.signed, "stable")
	gpg, inRelease := s.detach(t, release), s.clearsign(t, release)
	rec := e.putSignatures(e.signed, "stable", revision, gpg, inRelease)
	requireStatus(t, rec, http.StatusOK)
	if body := decode(t, rec); body["state"] != "active" || body["suite"] != "stable" || body["signed_by"] == "" || body["revision"] != float64(1) {
		t.Fatalf("response = %v", body)
	}

	if got := e.readFile(t, "/apt/signed/dists/stable/Release.gpg"); !bytes.Equal(got, gpg) {
		t.Error("Release.gpg is not the uploaded signature, byte for byte")
	}
	if got := e.readFile(t, "/apt/signed/dists/stable/InRelease"); !bytes.Equal(got, inRelease) {
		t.Error("InRelease is not the uploaded document, byte for byte")
	}
	rel := e.getMember("/apt/signed/dists/stable/Release.gpg")
	if rel.Header().Get("Content-Type") != "application/pgp-signature" {
		t.Errorf("Release.gpg content type = %q", rel.Header().Get("Content-Type"))
	}
	// What is served verifies with the registered key, as apt will check it.
	if _, err := signingkeys.VerifyDetached(keys, e.readFile(t, "/apt/signed/dists/stable/Release"), e.readFile(t, "/apt/signed/dists/stable/Release.gpg")); err != nil {
		t.Errorf("served Release.gpg does not verify: %v", err)
	}
	if _, _, err := signingkeys.VerifyClearSigned(keys, e.readFile(t, "/apt/signed/dists/stable/InRelease")); err != nil {
		t.Errorf("served InRelease does not verify: %v", err)
	}
}

func TestSigning_EitherDocumentAloneIsEnoughAndTheOtherIsNotServed(t *testing.T) {
	e := newEnv(t)
	s := newSigner(t)
	e.registerKeys(t, e.signed, s.public(t))
	e.publish(t, e.signed, "stable", hello("1.0"))
	revision, release := e.pending(t, e.signed, "stable")
	requireStatus(t, e.putSignatures(e.signed, "stable", revision, s.detach(t, release), nil), http.StatusOK)
	requireStatus(t, e.getMember("/apt/signed/dists/stable/Release.gpg"), http.StatusOK)
	requireStatus(t, e.getMember("/apt/signed/dists/stable/InRelease"), http.StatusNotFound)

	e.publish(t, e.signed, "stable", hello("1.1"))
	revision, release = e.pending(t, e.signed, "stable")
	requireStatus(t, e.putSignatures(e.signed, "stable", revision, nil, s.clearsign(t, release)), http.StatusOK)
	requireStatus(t, e.getMember("/apt/signed/dists/stable/InRelease"), http.StatusOK)
	requireStatus(t, e.getMember("/apt/signed/dists/stable/Release.gpg"), http.StatusNotFound)
}

func TestSigning_RefusesSignaturesThatDoNotVerify(t *testing.T) {
	e := newEnv(t)
	s, stranger := newSigner(t), newSigner(t)
	e.registerKeys(t, e.signed, s.public(t))
	e.publish(t, e.signed, "stable", hello("1.0"))
	revision, release := e.pending(t, e.signed, "stable")
	other := append([]byte("Origin: someone else\n"), release...)

	tests := []struct {
		name       string
		gpg, inrel []byte
		want       string
	}{
		{"a key that is not registered", stranger.detach(t, release), nil, "release_gpg"},
		{"a binary Release.gpg", s.detachBinary(t, release), nil, "armored"},
		{"a signature of other text", s.detach(t, other), nil, "release_gpg"},
		{"garbage as a signature", []byte("garbage"), nil, "armored"},
		{"an InRelease of an unregistered key", nil, stranger.clearsign(t, release), "in_release"},
		{"an InRelease of other text", nil, s.clearsign(t, other), "does not contain the pending Release"},
		{"an InRelease with unsigned text before it", nil, append([]byte("Origin: forged\n"), s.clearsign(t, release)...), "in_release"},
		{"an InRelease with unsigned text after it", nil, append(s.clearsign(t, release), []byte("Origin: forged\n")...), "in_release"},
		{"a good Release.gpg next to a bad InRelease", s.detach(t, release), s.clearsign(t, other), "does not contain"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := e.putSignatures(e.signed, "stable", revision, tt.gpg, tt.inrel)
			requireStatus(t, rec, http.StatusUnprocessableEntity)
			if !strings.Contains(rec.Body.String(), tt.want) {
				t.Errorf("body = %s, want it to contain %q", rec.Body.String(), tt.want)
			}
		})
	}
	// Nothing was activated by any of them.
	requireStatus(t, e.getMember("/apt/signed/dists/stable/Release"), http.StatusNotFound)

	// A body with no signature at all is a bad request.
	requireStatus(t, e.putSignatures(e.signed, "stable", revision, nil, nil), http.StatusBadRequest)
}

func TestSigning_AnInReleaseMayDifferByWhitespaceOnly(t *testing.T) {
	e := newEnv(t)
	s := newSigner(t)
	e.registerKeys(t, e.signed, s.public(t))
	e.publish(t, e.signed, "stable", hello("1.0"))
	revision, release := e.pending(t, e.signed, "stable")
	// A cleartext signature strips trailing whitespace and some tools write
	// CRLF: neither changes what was signed.
	padded := strings.ReplaceAll(string(release), "\n", "  \n")
	requireStatus(t, e.putSignatures(e.signed, "stable", revision, nil, s.clearsign(t, []byte(padded))), http.StatusOK)
}

func TestSigning_ANewerChangeMakesTheOldSignatureStale(t *testing.T) {
	e := newEnv(t)
	s := newSigner(t)
	e.registerKeys(t, e.signed, s.public(t))
	e.publish(t, e.signed, "stable", hello("1.0"))
	revision1, release1 := e.pending(t, e.signed, "stable")
	gpg1 := s.detach(t, release1)

	// A newer upload replaces the pending Release.
	e.publish(t, e.signed, "stable", hello("1.1"))
	revision2, release2 := e.pending(t, e.signed, "stable")
	if revision2 == revision1 || bytes.Equal(release1, release2) {
		t.Fatalf("the pending Release was not replaced: %s %s", revision1, revision2)
	}

	// The signature of the first one is stale, whether or not it names a revision.
	for _, rev := range []string{revision1, ""} {
		rec := e.putSignatures(e.signed, "stable", rev, gpg1, nil)
		requireStatus(t, rec, http.StatusConflict)
		if !strings.Contains(rec.Body.String(), "stale_pending") {
			t.Errorf("revision %q: body = %s", rev, rec.Body.String())
		}
	}
	requireStatus(t, e.getMember("/apt/signed/dists/stable/Release"), http.StatusNotFound)
	// Naming the right revision with the wrong signature is stale too.
	requireStatus(t, e.putSignatures(e.signed, "stable", revision1, s.detach(t, release2), nil), http.StatusConflict)
	// The current one works.
	requireStatus(t, e.putSignatures(e.signed, "stable", revision2, s.detach(t, release2), nil), http.StatusOK)
	// And a second activation of the same revision finds nothing pending.
	requireStatus(t, e.putSignatures(e.signed, "stable", revision2, s.detach(t, release2), nil), http.StatusNotFound)
}

func TestSigning_TheActiveReleaseKeepsServingWhileANewOneWaits(t *testing.T) {
	e := newEnv(t)
	s := newSigner(t)
	e.registerKeys(t, e.signed, s.public(t))
	e.publish(t, e.signed, "stable", hello("1.0"))
	first := e.signAndActivate(t, e.signed, "stable", s)

	e.publish(t, e.signed, "stable", hello("1.1"))
	if got := e.readFile(t, "/apt/signed/dists/stable/Release"); !bytes.Equal(got, first) {
		t.Fatal("an unsigned change replaced the signed Release")
	}
	// The index files of the signed Release are still served, and the new
	// package's file is already there.
	if idx := string(e.readFile(t, "/apt/signed/dists/stable/main/binary-amd64/Packages")); strings.Contains(idx, "1.1") {
		t.Errorf("the active index lists the unsigned change:\n%s", idx)
	}
	requireStatus(t, e.getMember("/apt/signed/pool/h/hello/hello_1.1_amd64.deb"), http.StatusOK)

	second := e.signAndActivate(t, e.signed, "stable", s)
	if got := e.readFile(t, "/apt/signed/dists/stable/Release"); !bytes.Equal(got, second) || bytes.Equal(first, second) {
		t.Fatal("the new Release was not activated")
	}
}

func TestSigning_EachSuiteIsSignedOnItsOwn(t *testing.T) {
	e := newEnv(t)
	s := newSigner(t)
	e.registerKeys(t, e.signed, s.public(t))
	e.publish(t, e.signed, "stable", hello("1.0"))
	e.publish(t, e.signed, "testing", hello("2.0"))
	e.signAndActivate(t, e.signed, "stable", s)
	requireStatus(t, e.getMember("/apt/signed/dists/stable/Release"), http.StatusOK)
	requireStatus(t, e.getMember("/apt/signed/dists/testing/Release"), http.StatusNotFound)

	// A change to testing leaves stable alone.
	stableRelease := e.readFile(t, "/apt/signed/dists/stable/Release")
	e.publish(t, e.signed, "testing", hello("2.1"))
	if got := e.readFile(t, "/apt/signed/dists/stable/Release"); !bytes.Equal(got, stableRelease) {
		t.Error("a change in one suite changed another's Release")
	}
	// The signature of one suite's Release is not accepted for the other.
	_, testingRelease := e.pending(t, e.signed, "testing")
	rec := e.putSignatures(e.signed, "stable", "", s.detach(t, testingRelease), nil)
	if rec.Code == http.StatusOK {
		t.Fatalf("a testing signature was accepted for stable: %s", rec.Body.String())
	}
	requireStatus(t, e.putSignatures(e.signed, "testing", "", s.detach(t, testingRelease), nil), http.StatusOK)
}

func TestSigning_NeedsTheTenantSigningSettingAndTheLicense(t *testing.T) {
	e := newEnv(t)
	s := newSigner(t)
	e.registerKeys(t, e.hosted, s.public(t))
	e.publish(t, e.hosted, "stable", hello("1.0"))
	// A registry without tenant signing has no pending Release.
	pend := httptestGet(e, e.adminPath(e.hosted, "/apt/suites/stable/pending-release"), tokenAdmin)
	requireStatus(t, pend, http.StatusConflict)
	requireStatus(t, e.putSignatures(e.hosted, "stable", "", []byte("x"), nil), http.StatusConflict)
	// Its Release is served unsigned, at once.
	requireStatus(t, e.getMember("/apt/corp/dists/stable/Release"), http.StatusOK)
	requireStatus(t, e.getMember("/apt/corp/dists/stable/Release.gpg"), http.StatusNotFound)
	requireStatus(t, e.getMember("/apt/corp/dists/stable/InRelease"), http.StatusNotFound)

	e.registerKeys(t, e.signed, s.public(t))
	e.publish(t, e.signed, "stable", hello("1.0"))
	revision, release := e.pending(t, e.signed, "stable")
	e.ent.licensed.Store(false)
	requireStatus(t, e.putSignatures(e.signed, "stable", revision, s.detach(t, release), nil), http.StatusForbidden)
	// Fetching the pending Release needs no license.
	e.pending(t, e.signed, "stable")
	// An unknown suite.
	requireStatus(t, httptestGet(e, e.adminPath(e.signed, "/apt/suites/nothing/pending-release"), tokenAdmin), http.StatusNotFound)
	// Other tenants and other roles.
	requireStatus(t, httptestGet(e, e.adminPath(e.signed, "/apt/suites/stable/pending-release"), tokenOther), http.StatusForbidden)
	requireStatus(t, httptestGet(e, e.adminPath(e.signed, "/apt/suites/stable/pending-release"), tokenReader), http.StatusForbidden)
}

func TestSigning_AMirrorHasNoSuites(t *testing.T) {
	e := newEnv(t)
	requireStatus(t, httptestGet(e, e.adminPath(e.mirror, "/apt/suites"), tokenAdmin), http.StatusConflict)
	requireStatus(t, httptestGet(e, e.adminPath(e.mirror, "/apt/suites/stable/pending-release"), tokenAdmin), http.StatusConflict)
}

func TestSuites_ListsActiveAndPendingSnapshots(t *testing.T) {
	e := newEnv(t)
	s := newSigner(t)
	e.registerKeys(t, e.signed, s.public(t))
	e.publish(t, e.signed, "stable", hello("1.0"))
	e.signAndActivate(t, e.signed, "stable", s)
	e.publish(t, e.signed, "stable", hello("1.1"))
	e.publish(t, e.signed, "testing", hello("2.0"))

	rec := httptestGet(e, e.adminPath(e.signed, "/apt/suites"), tokenAdmin)
	requireStatus(t, rec, http.StatusOK)
	suites, _ := decode(t, rec)["suites"].([]any)
	if len(suites) != 2 {
		t.Fatalf("suites = %v", suites)
	}
	stable, testing_ := suites[0].(map[string]any), suites[1].(map[string]any)
	if stable["suite"] != "stable" || stable["generation"] != float64(2) || stable["active"] == nil || stable["pending"] == nil {
		t.Errorf("stable = %v", stable)
	}
	if active := stable["active"].(map[string]any); active["revision"] != float64(1) || active["signed_by"] == "" {
		t.Errorf("stable active = %v", active)
	}
	if pending := stable["pending"].(map[string]any); pending["revision"] != float64(2) {
		t.Errorf("stable pending = %v", pending)
	}
	if testing_["suite"] != "testing" || testing_["active"] != nil || testing_["pending"] == nil {
		t.Errorf("testing = %v", testing_)
	}
	requireStatus(t, httptestGet(e, e.adminPath(e.signed, "/apt/suites"), tokenOther), http.StatusForbidden)
}

// A registry whose Release files expire makes the tenant keep signing: the
// Release carries a Valid-Until, and once half the period has passed a fresh
// Release with a later Date is generated, waiting for a signature.
func TestValidUntil_ForcesPeriodicResigning(t *testing.T) {
	e := newEnv(t)
	s := newSigner(t)
	e.registerKeys(t, e.expiring, s.public(t))
	e.publish(t, e.expiring, "stable", hello("1.0"))
	first := e.signAndActivate(t, e.expiring, "stable", s)
	text := string(first)
	date := mustDate(t, field(text, "Date"))
	until := mustDate(t, field(text, "Valid-Until"))
	if until.Sub(date) != 4*24*time.Hour {
		t.Fatalf("Valid-Until is %v after Date, want 4 days", until.Sub(date))
	}

	// Before half the period nothing is renewed.
	e.advance(36 * time.Hour)
	requireStatus(t, e.getMember("/apt/expiring/dists/stable/Release"), http.StatusOK)
	requireStatus(t, httptestGet(e, e.adminPath(e.expiring, "/apt/suites/stable/pending-release"), tokenAdmin), http.StatusNotFound)

	// After it, a read triggers a renewal: a pending Release of the same
	// packages with a later Date and a later Valid-Until, while the signed one
	// keeps serving.
	e.advance(13 * time.Hour)
	if got := e.readFile(t, "/apt/expiring/dists/stable/Release"); !bytes.Equal(got, first) {
		t.Fatal("the signed Release stopped serving before its Valid-Until")
	}
	revision, renewed := e.pending(t, e.expiring, "stable")
	if revision != "2" {
		t.Fatalf("pending revision = %s, want 2", revision)
	}
	renewedText := string(renewed)
	if !mustDate(t, field(renewedText, "Date")).After(date) || !mustDate(t, field(renewedText, "Valid-Until")).After(until) {
		t.Errorf("renewed Release:\n%s", renewedText)
	}
	// Asking again does not pile up renewals.
	if rev, _ := e.pending(t, e.expiring, "stable"); rev != "2" {
		t.Errorf("a second look made revision %s", rev)
	}
	// Signing it renews the trust.
	requireStatus(t, e.putSignatures(e.expiring, "stable", revision, s.detach(t, renewed), s.clearsign(t, renewed)), http.StatusOK)
	if got := e.readFile(t, "/apt/expiring/dists/stable/Release"); !bytes.Equal(got, renewed) {
		t.Fatal("the renewed Release is not served")
	}
	// The renewal lists the same indexes, so a client that has the old ones
	// does not have to download them again.
	for _, line := range strings.Split(text, "\n") {
		if strings.HasSuffix(line, "Packages.xz") && !strings.Contains(renewedText, line) {
			t.Errorf("the renewed Release lacks the index line %q", line)
		}
	}
}

func mustDate(t *testing.T, s string) time.Time {
	t.Helper()
	d, err := time.Parse("Mon, 02 Jan 2006 15:04:05 MST", s)
	if err != nil {
		t.Fatalf("date %q: %v", s, err)
	}
	return d
}
