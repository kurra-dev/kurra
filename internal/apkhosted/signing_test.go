package apkhosted_test

import (
	"bytes"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/apkfile"
	"github.com/kurra-dev/kurra/internal/apkfile/apkfiletest"
)

func TestSigning_PendingUntilSigned(t *testing.T) {
	e := newEnv(t)
	s := newSigner(t)
	e.register(t, e.signed, s)

	e.publish(t, e.signed, s.pkg("hello", "1.0-r0"))
	// Not served before the tenant signs it.
	if rec := e.get(e.signed, branch+"/main/x86_64/APKINDEX.tar.gz", tokenMember); rec.Code != http.StatusNotFound {
		t.Fatalf("index before signing: %d", rec.Code)
	}
	if rec := e.get(e.signed, branch+"/main/x86_64/hello-1.0-r0.apk", tokenMember); rec.Code != http.StatusNotFound {
		t.Fatalf("package before signing: %d", rec.Code)
	}

	revision, content := e.pending(t, e.signed, "x86_64")
	if revision == "" {
		t.Fatal("no revision header")
	}
	if rec := e.putSignature(e.signed, "x86_64", sigQuery(s, revision), s.sign(t, apkfile.AlgoSHA256, content)); rec.Code != http.StatusOK {
		t.Fatalf("signature: %d %s", rec.Code, rec.Body.String())
	}

	served := e.readIndex(t, e.signed, "x86_64")
	idx, err := apkfile.ParseIndex(bytes.NewReader(served))
	if err != nil {
		t.Fatal(err)
	}
	if idx.Signature == nil || idx.Signature.KeyName != s.name || idx.Signature.Algo != apkfile.AlgoSHA256 {
		t.Fatalf("signature = %+v", idx.Signature)
	}
	// A client verifies the signature over the content segment.
	if err := apkfiletest.Verify(&s.key.PublicKey, idx.Signature, idx.SignedBytes()); err != nil {
		t.Fatalf("served signature does not verify: %v", err)
	}
	if !bytes.Equal(idx.SignedBytes(), content) {
		t.Fatal("the served content segment is not the pending one")
	}
	requireStatus(t, e.get(e.signed, branch+"/main/x86_64/hello-1.0-r0.apk", tokenMember), http.StatusOK)

	// A new package makes a new pending index; the signed one keeps serving.
	e.publish(t, e.signed, s.pkg("world", "1.0-r0"))
	if names := e.indexNames(t, e.signed, "x86_64"); !slices.Equal(names, []string{"hello-1.0-r0"}) {
		t.Fatalf("index while pending = %v", names)
	}
	if !bytes.Equal(e.readIndex(t, e.signed, "x86_64"), served) {
		t.Fatal("the served index changed before the new one was signed")
	}
	revision2, content2 := e.pending(t, e.signed, "x86_64")
	if revision2 == revision {
		t.Fatalf("revision did not grow: %s", revision2)
	}
	requireStatus(t, e.putSignature(e.signed, "x86_64", sigQuery(s, revision2), s.sign(t, apkfile.AlgoSHA256, content2)), http.StatusOK)
	if names := e.indexNames(t, e.signed, "x86_64"); !slices.Equal(names, []string{"hello-1.0-r0", "world-1.0-r0"}) {
		t.Fatalf("index after signing = %v", names)
	}
}

func TestSigning_SHA1AndNamedKeys(t *testing.T) {
	e := newEnv(t)
	s, other := newSigner(t), newSigner(t)
	other.name = "other@example.test.rsa.pub"
	e.register(t, e.signed, other)
	e.register(t, e.signed, s)

	e.publish(t, e.signed, s.pkg("hello", "1.0-r0"))
	revision, content := e.pending(t, e.signed, "x86_64")
	q := "key_name=" + s.name + "&hash=sha1&revision=" + revision
	requireStatus(t, e.putSignature(e.signed, "x86_64", q, s.sign(t, apkfile.AlgoSHA1, content)), http.StatusOK)
	idx, err := apkfile.ParseIndex(bytes.NewReader(e.readIndex(t, e.signed, "x86_64")))
	if err != nil || idx.Signature == nil || idx.Signature.Algo != apkfile.AlgoSHA1 {
		t.Fatalf("parse: %v, signature = %+v", err, idx.Signature)
	}
	if err := apkfiletest.Verify(&s.key.PublicKey, idx.Signature, idx.SignedBytes()); err != nil {
		t.Fatal(err)
	}
}

func TestSigning_Refusals(t *testing.T) {
	e := newEnv(t)
	s, stranger := newSigner(t), newSigner(t)
	e.publish(t, e.signed, pkg{name: "hello", version: "1.0-r0", arch: "x86_64"})
	revision, content := e.pending(t, e.signed, "x86_64")

	// No key registered yet.
	if rec := e.putSignature(e.signed, "x86_64", sigQuery(s, revision), s.sign(t, apkfile.AlgoSHA256, content)); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("no registered key: %d %s", rec.Code, rec.Body.String())
	}
	e.register(t, e.signed, s)

	cases := []struct {
		name  string
		query string
		sig   []byte
		want  int
	}{
		{"signed by an unregistered key", sigQuery(s, revision), stranger.sign(t, apkfile.AlgoSHA256, content), http.StatusUnprocessableEntity},
		{"signature of other bytes", sigQuery(s, revision), s.sign(t, apkfile.AlgoSHA256, append([]byte("x"), content...)), http.StatusUnprocessableEntity},
		{"hash does not match", "key_name=" + s.name + "&hash=sha1", s.sign(t, apkfile.AlgoSHA256, content), http.StatusUnprocessableEntity},
		{"unknown hash", "key_name=" + s.name + "&hash=md5", s.sign(t, apkfile.AlgoSHA256, content), http.StatusBadRequest},
		{"no key name", "hash=sha256", s.sign(t, apkfile.AlgoSHA256, content), http.StatusBadRequest},
		{"empty signature", sigQuery(s, revision), nil, http.StatusBadRequest},
		{"bad revision", "key_name=" + s.name + "&revision=zero", s.sign(t, apkfile.AlgoSHA256, content), http.StatusBadRequest},
	}
	for _, tc := range cases {
		if rec := e.putSignature(e.signed, "x86_64", tc.query, tc.sig); rec.Code != tc.want {
			t.Errorf("%s: status = %d, want %d (%s)", tc.name, rec.Code, tc.want, rec.Body.String())
		}
	}
	// Nothing was activated by any of them.
	if rec := e.get(e.signed, branch+"/main/x86_64/APKINDEX.tar.gz", tokenMember); rec.Code != http.StatusNotFound {
		t.Fatalf("index after refused signatures: %d", rec.Code)
	}

	// A registry without tenant signing has no handshake.
	rec := e.admin(http.MethodGet, e.repoPath(e.hosted, "main", "x86_64", "pending-index"), tokenAdmin, nil)
	requireStatus(t, rec, http.StatusConflict)
	// Nothing waits on a repository that has no package.
	requireStatus(t, e.admin(http.MethodGet, e.repoPath(e.signed, "main", "aarch64", "pending-index"), tokenAdmin, nil), http.StatusNotFound)
}

func TestSigning_StalePending(t *testing.T) {
	e := newEnv(t)
	s := newSigner(t)
	e.register(t, e.signed, s)

	e.publish(t, e.signed, s.pkg("hello", "1.0-r0"))
	oldRevision, oldContent := e.pending(t, e.signed, "x86_64")
	oldSig := s.sign(t, apkfile.AlgoSHA256, oldContent)

	// A newer change replaces the pending index while the tenant signs.
	e.publish(t, e.signed, s.pkg("world", "1.0-r0"))

	// The revision named is no longer the pending one.
	rec := e.putSignature(e.signed, "x86_64", sigQuery(s, oldRevision), oldSig)
	requireStatus(t, rec, http.StatusConflict)
	if !strings.Contains(rec.Body.String(), "stale_pending") {
		t.Fatalf("body = %s", rec.Body.String())
	}
	// With no revision named, a signature that verifies the older index is
	// stale, not a bad signature.
	rec = e.putSignature(e.signed, "x86_64", sigQuery(s, ""), oldSig)
	requireStatus(t, rec, http.StatusConflict)
	if !strings.Contains(rec.Body.String(), "stale_pending") {
		t.Fatalf("body = %s", rec.Body.String())
	}

	// Signing the current one works.
	newRevision, newContent := e.pending(t, e.signed, "x86_64")
	if newRevision == oldRevision {
		t.Fatal("revision did not change")
	}
	if n, _ := strconv.Atoi(newRevision); n <= 0 {
		t.Fatalf("revision = %q", newRevision)
	}
	requireStatus(t, e.putSignature(e.signed, "x86_64", sigQuery(s, newRevision), s.sign(t, apkfile.AlgoSHA256, newContent)), http.StatusOK)
	if names := e.indexNames(t, e.signed, "x86_64"); !slices.Equal(names, []string{"hello-1.0-r0", "world-1.0-r0"}) {
		t.Fatalf("index = %v", names)
	}
	// Nothing is pending after activation.
	requireStatus(t, e.admin(http.MethodGet, e.repoPath(e.signed, "main", "x86_64", "pending-index"), tokenAdmin, nil), http.StatusNotFound)
}

func TestSigning_LapsedLicenseCannotActivate(t *testing.T) {
	e := newEnv(t)
	s := newSigner(t)
	e.register(t, e.signed, s)
	e.publish(t, e.signed, s.pkg("hello", "1.0-r0"))
	revision, content := e.pending(t, e.signed, "x86_64")
	e.ent.licensed.Store(false)
	requireStatus(t, e.putSignature(e.signed, "x86_64", sigQuery(s, revision), s.sign(t, apkfile.AlgoSHA256, content)), http.StatusForbidden)
}
