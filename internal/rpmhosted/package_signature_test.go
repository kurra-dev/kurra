package rpmhosted_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/rpmheader"
	"github.com/kurra-dev/kurra/internal/rpmpackage"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

// The fixtures' keys: the RSA key signed the rsa fixtures, the EdDSA key the
// ed ones.
const (
	fixtureRSAKeyID = "59109CDE95CD8624"
	fixtureEdKeyID  = "8A995944672982F3"
)

func fixtureKeys(t *testing.T) []byte {
	t.Helper()
	return readFile(t, "../rpmheader/testdata/keys.asc")
}

// registerFixtureKey registers the fixture keys whose key id matches keyID
// (all of them when empty).
func (e *env) registerFixtureKey(t *testing.T, keyID string) []signingkeys.Key {
	t.Helper()
	parsed, err := signingkeys.Parse(fixtureKeys(t))
	if err != nil {
		t.Fatal(err)
	}
	var chosen []signingkeys.ParsedKey
	for _, p := range parsed {
		if keyID == "" || strings.EqualFold(strings.TrimPrefix(p.KeyID, "0x"), keyID) || strings.HasSuffix(strings.ToUpper(p.Fingerprint), keyID) {
			chosen = append(chosen, p)
		}
	}
	if len(chosen) == 0 {
		t.Fatalf("no fixture key %s among %d", keyID, len(parsed))
	}
	keys, err := e.keys.Add(context.Background(), e.hosted.TenantID, e.hosted.ID, "fixture", "user-admin", chosen)
	if err != nil {
		t.Fatal(err)
	}
	return keys
}

func TestPackageSignatures_VerifiedAgainstRegisteredKeys(t *testing.T) {
	for _, name := range []string{
		"v4-rsa-hdr.vfy-rich-2.5_git1-7.fc44.noarch.rpm",
		"v4-ed-hdr.vfy-rich-2.5_git1-7.fc44.noarch.rpm",
		"v4-rsa-v3payload.vfy-rich-2.5_git1-7.fc44.noarch.rpm",
		"v4-rsa-plusv6.vfy-rich-2.5_git1-7.fc44.noarch.rpm",
		"v6-rsa.vfy-rich-2.5_git1-7.fc44.noarch.rpm",
		"v6-ed.vfy-rich-2.5_git1-7.fc44.noarch.rpm",
		"v6-rsa-plusv4.vfy-rich-2.5_git1-7.fc44.noarch.rpm",
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.registerFixtureKey(t, "")
			e.mustUpload(t, e.hosted, headerFixture(t, name))

			pkgs, err := e.store.ListReady(context.Background(), e.tenant, e.hosted.ID)
			if err != nil || len(pkgs) != 1 {
				t.Fatalf("ListReady = %d packages, err %v", len(pkgs), err)
			}
			want := fixtureRSAKeyID
			if strings.Contains(name, "-ed-") || strings.Contains(name, "-ed.") {
				want = fixtureEdKeyID
			}
			if !strings.Contains(pkgs[0].SignedBy, want) {
				t.Errorf("SignedBy = %q, want it to name key %s", pkgs[0].SignedBy, want)
			}
		})
	}
}

// A signed package fails closed: no registered key, the wrong key, a revoked
// key, a corrupted signature and a signature packet that cannot be read each
// refuse the upload.
func TestPackageSignatures_FailClosed(t *testing.T) {
	v6 := headerFixture(t, "v6-rsa.vfy-rich-2.5_git1-7.fc44.noarch.rpm")

	t.Run("no registered key", func(t *testing.T) {
		e := newEnv(t)
		rec := e.upload(t, e.hosted, v6)
		requireStatus(t, rec, http.StatusUnprocessableEntity)
		if !strings.Contains(rec.Body.String(), "does not verify") {
			t.Errorf("body = %s", rec.Body.String())
		}
	})
	t.Run("another key", func(t *testing.T) {
		e := newEnv(t)
		e.registerFixtureKey(t, fixtureEdKeyID)
		requireStatus(t, e.upload(t, e.hosted, v6), http.StatusUnprocessableEntity)
	})
	t.Run("an unrelated tenant key", func(t *testing.T) {
		e := newEnv(t)
		e.registerKeys(t, e.hosted, newSigner(t).public(t))
		requireStatus(t, e.upload(t, e.hosted, v6), http.StatusUnprocessableEntity)
	})
	t.Run("revoked key", func(t *testing.T) {
		e := newEnv(t)
		for _, k := range e.registerFixtureKey(t, "") {
			if _, err := e.keys.Revoke(context.Background(), e.tenant, e.hosted.ID, k.ID); err != nil {
				t.Fatal(err)
			}
		}
		requireStatus(t, e.upload(t, e.hosted, v6), http.StatusUnprocessableEntity)
	})
	t.Run("keys of another registry do not count", func(t *testing.T) {
		e := newEnv(t)
		e.registerKeys(t, e.signed, fixtureKeys(t))
		requireStatus(t, e.upload(t, e.hosted, v6), http.StatusUnprocessableEntity)
	})
	t.Run("corrupted signature", func(t *testing.T) {
		e := newEnv(t)
		e.registerFixtureKey(t, "")
		p, err := rpmheader.Parse(bytes.NewReader(v6), int64(len(v6)))
		if err != nil {
			t.Fatal(err)
		}
		enc := base64.StdEncoding.EncodeToString(p.Signatures[0].Raw)
		at := bytes.Index(v6, []byte(enc))
		if at < 0 {
			t.Fatal("signature not found in the file")
		}
		bad := bytes.Clone(v6)
		pos := at + len(enc) - 8
		bad[pos] = map[bool]byte{true: 'B', false: 'A'}[bad[pos] == 'A']
		requireStatus(t, e.upload(t, e.hosted, bad), http.StatusUnprocessableEntity)
	})
	t.Run("modified header", func(t *testing.T) {
		// Flipping a byte of the main header's data leaves the file
		// parseable but breaks the signature over it.
		e := newEnv(t)
		e.registerFixtureKey(t, "")
		p, err := rpmheader.Parse(bytes.NewReader(v6), int64(len(v6)))
		if err != nil {
			t.Fatal(err)
		}
		bad := bytes.Clone(v6)
		bad[p.HeaderEnd-1] ^= 0xff
		requireStatus(t, e.upload(t, e.hosted, bad), http.StatusUnprocessableEntity)
	})
	t.Run("signature packet that cannot be read", func(t *testing.T) {
		e := newEnv(t)
		e.registerFixtureKey(t, "")
		requireStatus(t, e.upload(t, e.hosted, headerFixture(t, "cavtest.epel-release-7-5.noarch.rpm")), http.StatusUnprocessableEntity)
	})
	t.Run("nothing was published", func(t *testing.T) {
		e := newEnv(t)
		requireStatus(t, e.upload(t, e.hosted, v6), http.StatusUnprocessableEntity)
		pkgs, err := e.store.ListReady(context.Background(), e.tenant, e.hosted.ID)
		if err != nil || len(pkgs) != 0 {
			t.Fatalf("ListReady = %d packages, err %v", len(pkgs), err)
		}
	})
}

// An unsigned package is accepted, with or without registered keys.
func TestPackageSignatures_UnsignedIsAccepted(t *testing.T) {
	e := newEnv(t)
	e.mustUpload(t, e.hosted, headerFixture(t, "unsigned-v6.vfy-rich-2.5_git1-7.fc44.noarch.rpm"))
	e.registerFixtureKey(t, "")
	e.mustUpload(t, e.hosted, headerFixture(t, "unsigned-v4.vfy-sup-1.0-1.noarch.rpm"))
	pkgs, err := e.store.ListReady(context.Background(), e.tenant, e.hosted.ID)
	if err != nil || len(pkgs) != 2 {
		t.Fatalf("ListReady = %d packages, err %v", len(pkgs), err)
	}
	for _, p := range pkgs {
		if p.SignedBy != "" {
			t.Errorf("%s: SignedBy = %q for an unsigned package", p.Name, p.SignedBy)
		}
	}
}

// A published package keeps what its publish found, for package detail.
func TestPackageSignatures_PublishKeepsTheVerdict(t *testing.T) {
	e := newEnv(t)
	e.gateway.Signatures = signature.New(nil)
	e.registerFixtureKey(t, "")
	e.mustUpload(t, e.hosted, headerFixture(t, "v6-rsa.vfy-rich-2.5_git1-7.fc44.noarch.rpm"))
	e.mustUpload(t, e.hosted, headerFixture(t, "unsigned-v4.vfy-sup-1.0-1.noarch.rpm"))

	pkgs, err := e.store.ListReady(context.Background(), e.tenant, e.hosted.ID)
	if err != nil || len(pkgs) != 2 {
		t.Fatalf("ListReady = %d packages, err %v", len(pkgs), err)
	}
	for _, p := range pkgs {
		rec, ok, err := e.gateway.HostedVerification(context.Background(), e.tenant, rpmpackage.BlobKey(e.hosted.ID, p.ContentDigest))
		if err != nil || !ok {
			t.Fatalf("%s: no record kept (ok %v, err %v)", p.Name, ok, err)
		}
		want, key := signature.StateUnsigned, ""
		if p.SignedBy != "" {
			want, key = signature.StateVerified, p.SignedBy
		}
		if rec.State != want || rec.KeyID != key {
			t.Errorf("%s: record = %s key %q, want %s key %q", p.Name, rec.State, rec.KeyID, want, key)
		}
	}
}
