package rpmhosted_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/ProtonMail/go-crypto/openpgp"

	"github.com/kurra-dev/kurra/internal/registries"
)

func (e *env) adminRequest(method, path, token string, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	return serve(e.router, req)
}

func (e *env) pending(t *testing.T, reg registries.Registry) (revision int64, repomd []byte) {
	t.Helper()
	rec := e.adminRequest(http.MethodGet, e.pendingPath(reg), tokenMember, nil)
	requireStatus(t, rec, http.StatusOK)
	n, err := strconv.ParseInt(rec.Header().Get("X-Kurra-Snapshot-Revision"), 10, 64)
	if err != nil {
		t.Fatalf("revision header %q: %v", rec.Header().Get("X-Kurra-Snapshot-Revision"), err)
	}
	return n, rec.Body.Bytes()
}

func (e *env) putSignature(reg registries.Registry, query string, sig []byte) *httptest.ResponseRecorder {
	path := e.pendingPath(reg) + "/signature"
	if query != "" {
		path += "?" + query
	}
	return e.adminRequest(http.MethodPut, path, tokenMember, sig)
}

// The whole handshake of a registry with tenant signing: nothing is served
// before the first signature, the tenant fetches the pending repomd.xml and
// signs it outside kurra, and kurra verifies the signature against the
// registered key and serves the pair verbatim.
func TestTenantSigning_Handshake(t *testing.T) {
	e := newEnv(t)
	s := newSigner(t)
	e.registerKeys(t, e.signed, s.public(t))

	rec := e.upload(t, e.signed, testRPM(t))
	requireStatus(t, rec, http.StatusCreated)
	var created map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created["snapshot_state"] != "pending" || created["snapshot_revision"] != float64(1) {
		t.Fatalf("upload response = %v, want a pending revision 1", created)
	}

	// Nothing is served while the first snapshot waits for its signature.
	requireStatus(t, e.getMember("/rpm/signed/repodata/repomd.xml"), http.StatusNotFound)
	requireStatus(t, e.getMember("/rpm/signed/repodata/repomd.xml.asc"), http.StatusNotFound)

	revision, repomd := e.pending(t, e.signed)
	if revision != 1 || !strings.Contains(string(repomd), "<revision>1</revision>") {
		t.Fatalf("pending revision = %d, repomd = %s", revision, repomd)
	}

	// A signature kurra cannot verify is a 422, and does not activate anything.
	requireStatus(t, e.putSignature(e.signed, "", []byte("not a signature")), http.StatusUnprocessableEntity)
	stranger := newSigner(t)
	requireStatus(t, e.putSignature(e.signed, "", stranger.sign(t, repomd)), http.StatusUnprocessableEntity)
	requireStatus(t, e.putSignature(e.signed, "", s.sign(t, []byte("some other document"))), http.StatusUnprocessableEntity)
	requireStatus(t, e.putSignature(e.signed, "", nil), http.StatusBadRequest)
	requireStatus(t, e.getMember("/rpm/signed/repodata/repomd.xml"), http.StatusNotFound)

	sig := s.sign(t, repomd)
	rec = e.putSignature(e.signed, "revision=1", sig)
	requireStatus(t, rec, http.StatusOK)

	// The pair is served verbatim, and verifies the way a client checks it.
	got := e.getMember("/rpm/signed/repodata/repomd.xml")
	requireStatus(t, got, http.StatusOK)
	if !bytes.Equal(got.Body.Bytes(), repomd) {
		t.Fatal("served repomd.xml differs from the one that was signed")
	}
	gotSig := e.getMember("/rpm/signed/repodata/repomd.xml.asc")
	requireStatus(t, gotSig, http.StatusOK)
	if !bytes.Equal(gotSig.Body.Bytes(), sig) {
		t.Fatal("served signature differs from the uploaded one")
	}
	ring, err := openpgp.ReadArmoredKeyRing(bytes.NewReader(s.public(t)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := openpgp.CheckArmoredDetachedSignature(ring, bytes.NewReader(got.Body.Bytes()), bytes.NewReader(gotSig.Body.Bytes()), nil); err != nil {
		t.Fatalf("served pair does not verify: %v", err)
	}
	// The repository's public key is served for gpgkey=.
	key := e.getMember("/rpm/signed/repodata/repomd.xml.key")
	requireStatus(t, key, http.StatusOK)
	if !bytes.Contains(key.Body.Bytes(), []byte("BEGIN PGP PUBLIC KEY BLOCK")) || bytes.Contains(key.Body.Bytes(), []byte("PRIVATE")) {
		t.Fatalf("repomd.xml.key = %s", key.Body.String())
	}
	// Nothing is waiting for a signature any more.
	requireStatus(t, e.adminRequest(http.MethodGet, e.pendingPath(e.signed), tokenMember, nil), http.StatusNotFound)
	requireStatus(t, e.putSignature(e.signed, "", sig), http.StatusNotFound)

	// The metadata the signed repomd.xml names is served.
	requireStatus(t, e.getMember("/rpm/signed/repodata/"+metadataName(t, string(repomd), "primary")), http.StatusOK)
}

// A newer upload replaces the pending repomd.xml. The served snapshot stays
// the last signed one until the tenant signs the new one, and a signature of
// the replaced one is a 409, not a 422.
func TestTenantSigning_NewerUploadSupersedesPending(t *testing.T) {
	e := newEnv(t)
	s := newSigner(t)
	e.registerKeys(t, e.signed, s.public(t))

	e.mustUpload(t, e.signed, testRPM(t))
	_, first := e.pending(t, e.signed)
	requireStatus(t, e.putSignature(e.signed, "", s.sign(t, first)), http.StatusOK)

	e.mustUpload(t, e.signed, headerFixture(t, "unsigned-v4.vfy-sup-1.0-1.noarch.rpm"))
	revision, second := e.pending(t, e.signed)
	if revision != 2 || bytes.Equal(first, second) {
		t.Fatalf("pending revision = %d, same repomd = %v", revision, bytes.Equal(first, second))
	}
	// Still the first, signed snapshot, listing one package.
	served := e.getMember("/rpm/signed/repodata/repomd.xml")
	requireStatus(t, served, http.StatusOK)
	if !bytes.Equal(served.Body.Bytes(), first) {
		t.Fatal("the served repomd.xml changed before the new one was signed")
	}

	// A third upload replaces the second before it is signed.
	e.mustUpload(t, e.signed, headerFixture(t, "unsigned-v4.vfy-big-1.0-1.noarch.hdr.rpm"))
	revision, third := e.pending(t, e.signed)
	if revision != 3 {
		t.Fatalf("pending revision = %d, want 3", revision)
	}

	for _, tc := range []struct {
		name  string
		query string
		sig   []byte
	}{
		{"signature of the replaced snapshot", "", s.sign(t, second)},
		{"revision of the replaced snapshot", "revision=2", s.sign(t, third)},
	} {
		rec := e.putSignature(e.signed, tc.query, tc.sig)
		requireStatus(t, rec, http.StatusConflict)
		if !strings.Contains(rec.Body.String(), "stale_pending") {
			t.Errorf("%s: body = %s", tc.name, rec.Body.String())
		}
	}
	requireStatus(t, e.putSignature(e.signed, "revision=abc", s.sign(t, third)), http.StatusBadRequest)

	requireStatus(t, e.putSignature(e.signed, "revision=3", s.sign(t, third)), http.StatusOK)
	served = e.getMember("/rpm/signed/repodata/repomd.xml")
	if !bytes.Equal(served.Body.Bytes(), third) {
		t.Fatal("the signed snapshot is not the one served")
	}
	primary := gunzip(t, e.getMember("/rpm/signed/repodata/"+metadataName(t, served.Body.String(), "primary")).Body.Bytes())
	for _, want := range []string{"kurra-test", "vfy-sup", "vfy-big"} {
		if !strings.Contains(string(primary), "<name>"+want+"</name>") {
			t.Errorf("signed primary.xml lacks %s", want)
		}
	}
}

func TestTenantSigning_RevokedKeyAndRegistryRules(t *testing.T) {
	e := newEnv(t)
	s := newSigner(t)
	keys := e.registerKeys(t, e.signed, s.public(t))
	e.mustUpload(t, e.signed, testRPM(t))
	_, repomd := e.pending(t, e.signed)

	// The registry without tenant signing has no handshake.
	requireStatus(t, e.adminRequest(http.MethodGet, e.pendingPath(e.hosted), tokenMember, nil), http.StatusConflict)
	requireStatus(t, e.putSignature(e.hosted, "", s.sign(t, repomd)), http.StatusConflict)
	// A mirror and an unknown registry neither.
	requireStatus(t, e.adminRequest(http.MethodGet, e.pendingPath(e.mirror), tokenMember, nil), http.StatusConflict)

	// Another tenant, and a read-only member, cannot use it.
	if rec := e.adminRequest(http.MethodPut, e.pendingPath(e.signed)+"/signature", tokenOther, s.sign(t, repomd)); rec.Code != http.StatusForbidden && rec.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant signature: status = %d", rec.Code)
	}
	requireStatus(t, e.adminRequest(http.MethodPut, e.pendingPath(e.signed)+"/signature", tokenReader, s.sign(t, repomd)), http.StatusForbidden)

	// A lapsed license stops activation, not the fetch of what to sign.
	e.ent.licensed.Store(false)
	requireStatus(t, e.putSignature(e.signed, "", s.sign(t, repomd)), http.StatusForbidden)
	requireStatus(t, e.adminRequest(http.MethodGet, e.pendingPath(e.signed), tokenMember, nil), http.StatusOK)
	e.ent.licensed.Store(true)

	// A revoked key no longer verifies.
	if _, err := e.keys.Revoke(context.Background(), e.tenant, e.signed.ID, keys[0].ID); err != nil {
		t.Fatal(err)
	}
	requireStatus(t, e.putSignature(e.signed, "", s.sign(t, repomd)), http.StatusUnprocessableEntity)
	requireStatus(t, e.getMember("/rpm/signed/repodata/repomd.xml.key"), http.StatusNotFound)
}

// A signed repository keeps serving after the license lapses.
func TestTenantSigning_LapsedLicenseStillServesSignedRepository(t *testing.T) {
	e := newEnv(t)
	s := newSigner(t)
	e.registerKeys(t, e.signed, s.public(t))
	e.mustUpload(t, e.signed, testRPM(t))
	_, repomd := e.pending(t, e.signed)
	requireStatus(t, e.putSignature(e.signed, "", s.sign(t, repomd)), http.StatusOK)

	e.ent.licensed.Store(false)
	requireStatus(t, e.getMember("/rpm/signed/repodata/repomd.xml"), http.StatusOK)
	requireStatus(t, e.getMember("/rpm/signed/repodata/repomd.xml.asc"), http.StatusOK)
	requireStatus(t, e.getMember("/rpm/signed/Packages/kurra-test-1.0.0-1.noarch.rpm"), http.StatusOK)
}

// Without tenant signing there is no signature to serve.
func TestUnsignedRegistryHasNoSignatureOrKey(t *testing.T) {
	e := newEnv(t)
	e.mustUpload(t, e.hosted, testRPM(t))
	requireStatus(t, e.getMember("/rpm/corp/repodata/repomd.xml.asc"), http.StatusNotFound)
	requireStatus(t, e.getMember("/rpm/corp/repodata/repomd.xml.key"), http.StatusNotFound)
}
