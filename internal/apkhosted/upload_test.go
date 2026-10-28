package apkhosted_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/apkfile"
	"github.com/kurra-dev/kurra/internal/apkpackage"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/signature"
)

func TestUpload_PublishesAndServesUnsignedIndex(t *testing.T) {
	e := newEnv(t)
	p := pkg{name: "hello", version: "1.0-r0", arch: "x86_64"}
	data := p.bytes()

	rec := e.upload(t, e.hosted, uploadForm{data: data, filename: p.filename(), branch: branch})
	requireStatus(t, rec, http.StatusCreated)
	var body struct {
		OK           bool   `json:"ok"`
		Name         string `json:"name"`
		Arch         string `json:"arch"`
		SHA256       string `json:"sha256"`
		Repositories []struct {
			Branch, Repo, Arch string
			SnapshotState      string `json:"snapshot_state"`
		} `json:"repositories"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.OK || body.Name != "hello" || body.SHA256 != sha256Hex(data) || len(body.Repositories) != 1 ||
		body.Repositories[0].Repo != "main" || body.Repositories[0].Arch != "x86_64" || body.Repositories[0].SnapshotState != apkpackage.SnapshotActive {
		t.Fatalf("response = %s", rec.Body.String())
	}

	if names := e.indexNames(t, e.hosted, "x86_64"); !slices.Equal(names, []string{"hello-1.0-r0"}) {
		t.Fatalf("index = %v", names)
	}
	// Unsigned: the served index is the bare content segment.
	idx, err := apkfile.ParseIndex(bytes.NewReader(e.readIndex(t, e.hosted, "x86_64")))
	if err != nil || idx.Signature != nil {
		t.Fatalf("parse: %v, signature = %v", err, idx.Signature)
	}
	if got := idx.Entries[0]; got.Size != int64(len(data)) || !strings.HasPrefix(got.Checksum, "Q1") {
		t.Fatalf("entry = %+v", got)
	}

	// The package file, byte for byte, immutable.
	dl := e.get(e.hosted, branch+"/main/x86_64/hello-1.0-r0.apk", tokenMember)
	requireStatus(t, dl, http.StatusOK)
	if !bytes.Equal(dl.Body.Bytes(), data) {
		t.Fatal("served package differs from the upload")
	}
	if cc := dl.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Fatalf("Cache-Control = %q", cc)
	}

	// Conditional, HEAD and Range requests.
	req := httptest.NewRequest(http.MethodGet, "/apk/corp/"+branch+"/main/x86_64/hello-1.0-r0.apk", nil)
	req.SetBasicAuth("token", tokenMember)
	req.Header.Set("If-None-Match", dl.Header().Get("ETag"))
	requireStatus(t, serve(e.router, req), http.StatusNotModified)

	req = httptest.NewRequest(http.MethodHead, "/apk/corp/"+branch+"/main/x86_64/hello-1.0-r0.apk", nil)
	req.SetBasicAuth("token", tokenMember)
	head := serve(e.router, req)
	requireStatus(t, head, http.StatusOK)
	if head.Header().Get("Content-Length") == "" || head.Body.Len() != 0 {
		t.Fatalf("HEAD: length %q, body %d", head.Header().Get("Content-Length"), head.Body.Len())
	}

	req = httptest.NewRequest(http.MethodGet, "/apk/corp/"+branch+"/main/x86_64/hello-1.0-r0.apk", nil)
	req.SetBasicAuth("token", tokenMember)
	req.Header.Set("Range", "bytes=0-9")
	part := serve(e.router, req)
	requireStatus(t, part, http.StatusPartialContent)
	if !bytes.Equal(part.Body.Bytes(), data[:10]) {
		t.Fatal("range body differs")
	}

	// The index carries a validator and is revalidated, not cached.
	idxRec := e.get(e.hosted, branch+"/main/x86_64/APKINDEX.tar.gz", tokenMember)
	if !strings.Contains(idxRec.Header().Get("Cache-Control"), "no-cache") || idxRec.Header().Get("ETag") == "" {
		t.Fatalf("index headers: %v", idxRec.Header())
	}
	req = httptest.NewRequest(http.MethodGet, "/apk/corp/"+branch+"/main/x86_64/APKINDEX.tar.gz", nil)
	req.SetBasicAuth("token", tokenMember)
	req.Header.Set("If-None-Match", idxRec.Header().Get("ETag"))
	requireStatus(t, serve(e.router, req), http.StatusNotModified)
}

func TestServe_UnknownIsNotFound(t *testing.T) {
	e := newEnv(t)
	e.publish(t, e.hosted, pkg{name: "hello", version: "1.0-r0", arch: "x86_64"})
	for _, rest := range []string{
		branch + "/main/aarch64/APKINDEX.tar.gz",     // no package in that architecture yet
		"v3.19/main/x86_64/APKINDEX.tar.gz",          // other branch
		branch + "/community/x86_64/APKINDEX.tar.gz", // other repository
		branch + "/main/x86_64/other-1.0-r0.apk",     // not published
		branch + "/main/x86_64/hello-1.0-r1.apk",     // other version
		branch + "/main/aarch64/hello-1.0-r0.apk",    // listed under another architecture
		branch + "/main/x86_64/hello-1.0-r0.txt",
		"keys.pem", // no key registered
	} {
		if rec := e.get(e.hosted, rest, tokenMember); rec.Code != http.StatusNotFound {
			t.Errorf("%s: status = %d", rest, rec.Code)
		}
	}
	// Nothing is served without a token.
	if rec := e.get(e.hosted, branch+"/main/x86_64/APKINDEX.tar.gz", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("anonymous: status = %d", rec.Code)
	}
}

func TestUpload_Validation(t *testing.T) {
	e := newEnv(t)
	good := pkg{name: "hello", version: "1.0-r0", arch: "x86_64"}
	cases := []struct {
		name string
		form uploadForm
		want int
	}{
		{"no file", uploadForm{branch: branch}, http.StatusBadRequest},
		{"no branch", uploadForm{data: good.bytes(), filename: good.filename()}, http.StatusBadRequest},
		{"bad branch", uploadForm{data: good.bytes(), filename: good.filename(), branch: "../etc"}, http.StatusUnprocessableEntity},
		{"not an apk", uploadForm{data: []byte("not an apk"), filename: "x.apk", branch: branch}, http.StatusUnprocessableEntity},
		{"file name mismatch", uploadForm{data: good.bytes(), filename: "hello-2.0-r0.apk", branch: branch}, http.StatusUnprocessableEntity},
		{"unknown repository", uploadForm{data: good.bytes(), filename: good.filename(), branch: branch, repositories: "testing"}, http.StatusUnprocessableEntity},
		{"architecture not accepted", uploadForm{data: pkg{name: "hello", version: "1.0-r0", arch: "riscv64"}.bytes(), filename: good.filename(), branch: branch}, http.StatusUnprocessableEntity},
	}
	for _, tc := range cases {
		if rec := e.upload(t, e.hosted, tc.form); rec.Code != tc.want {
			t.Errorf("%s: status = %d, want %d (%s)", tc.name, rec.Code, tc.want, rec.Body.String())
		}
	}
	if rec := e.uploadAs(t, tokenReader, e.hosted, uploadForm{data: good.bytes(), filename: good.filename(), branch: branch}); rec.Code != http.StatusForbidden {
		t.Errorf("reader: status = %d", rec.Code)
	}
	if rec := e.upload(t, e.mirror, uploadForm{data: good.bytes(), filename: good.filename(), branch: branch}); rec.Code != http.StatusConflict {
		t.Errorf("mirror: status = %d", rec.Code)
	}
}

func TestUpload_RawBody(t *testing.T) {
	e := newEnv(t)
	p := pkg{name: "rawpkg", version: "2.1-r3", arch: "aarch64"}
	req := httptest.NewRequest(http.MethodPost, e.adminPath(e.hosted, "/apk-packages")+"?branch="+branch+"&filename="+p.filename(), bytes.NewReader(p.bytes()))
	req.Header.Set("Content-Type", "application/vnd.apk")
	req.Header.Set("Authorization", "Bearer "+tokenMember)
	requireStatus(t, serve(e.router, req), http.StatusCreated)
	if names := e.indexNames(t, e.hosted, "aarch64"); !slices.Equal(names, []string{"rawpkg-2.1-r3"}) {
		t.Fatalf("index = %v", names)
	}
}

func TestUpload_SizeCap(t *testing.T) {
	e := newEnv(t)
	e.handler.MaxUploadBytes = 64
	p := pkg{name: "hello", version: "1.0-r0", arch: "x86_64"}
	if rec := e.upload(t, e.hosted, uploadForm{data: p.bytes(), filename: p.filename(), branch: branch}); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestUpload_ConflictsAndPromotion(t *testing.T) {
	e := newEnv(t)
	reg := e.create(t, "multi", map[string]any{"repositories": []string{"main", "community"}})
	p := pkg{name: "hello", version: "1.0-r0", arch: "x86_64"}

	e.publish(t, reg, p)
	if rec := e.upload(t, reg, uploadForm{data: p.bytes(), filename: p.filename(), branch: branch}); rec.Code != http.StatusConflict {
		t.Fatalf("same package again: %d", rec.Code)
	}
	// Same name, version and architecture with other content.
	other := pkg{name: "hello", version: "1.0-r0", arch: "x86_64"}
	otherData := apkBytesWithFile(other, "different")
	if rec := e.upload(t, reg, uploadForm{data: otherData, filename: p.filename(), branch: branch, repositories: "community"}); rec.Code != http.StatusConflict {
		t.Fatalf("other content: %d", rec.Code)
	}
	// The same content in another repository is a promotion.
	rec := e.upload(t, reg, uploadForm{data: p.bytes(), filename: p.filename(), branch: branch, repositories: "community"})
	requireStatus(t, rec, http.StatusCreated)
	if names := e.indexNamesOf(t, reg, "community", "x86_64"); !slices.Equal(names, []string{"hello-1.0-r0"}) {
		t.Fatalf("community index = %v", names)
	}
}

func TestUpload_NoarchGoesIntoEveryArchitecture(t *testing.T) {
	e := newEnv(t)
	e.publish(t, e.hosted, pkg{name: "docs", version: "1.0-r0", arch: "noarch"})
	for _, arch := range []string{"x86_64", "aarch64"} {
		if names := e.indexNames(t, e.hosted, arch); !slices.Equal(names, []string{"docs-1.0-r0"}) {
			t.Fatalf("%s index = %v", arch, names)
		}
		rec := e.get(e.hosted, branch+"/main/"+arch+"/docs-1.0-r0.apk", tokenMember)
		requireStatus(t, rec, http.StatusOK)
	}
}

func TestServe_NoarchPackageIsAlsoAskedUnderNoarch(t *testing.T) {
	e := newEnv(t)
	docs := pkg{name: "docs", version: "1.0-r0", arch: "noarch"}
	e.publish(t, e.hosted, docs)
	e.publish(t, e.hosted, pkg{name: "tool", version: "1.0-r0", arch: "x86_64"})

	// apk-tools asks for a noarch package under noarch/.
	rec := e.get(e.hosted, branch+"/main/noarch/docs-1.0-r0.apk", tokenMember)
	requireStatus(t, rec, http.StatusOK)
	if !bytes.Equal(rec.Body.Bytes(), docs.bytes()) {
		t.Fatal("noarch/ served other bytes than the upload")
	}
	// It names a package, not a repository: an architecture-specific package and
	// an index are not served there.
	for _, rest := range []string{
		branch + "/main/noarch/tool-1.0-r0.apk",
		branch + "/main/noarch/docs-1.0-r1.apk",
		branch + "/main/noarch/APKINDEX.tar.gz",
	} {
		if rec := e.get(e.hosted, rest, tokenMember); rec.Code != http.StatusNotFound {
			t.Errorf("%s: status = %d", rest, rec.Code)
		}
	}
}

func TestRepositoryMembership(t *testing.T) {
	e := newEnv(t)
	reg := e.create(t, "members", map[string]any{"repositories": []string{"main", "community"}})
	p := pkg{name: "hello", version: "1.0-r0", arch: "x86_64"}
	e.publish(t, reg, p)

	body := `{"name":"hello","version":"1.0-r0","arch":"x86_64","branch":"` + branch + `","repositories":["community"]}`
	path := e.adminPath(reg, "/apk-packages/repositories/")
	requireStatus(t, e.admin(http.MethodPost, path+"add", tokenMember, []byte(body)), http.StatusOK)
	if names := e.indexNamesOf(t, reg, "community", "x86_64"); !slices.Equal(names, []string{"hello-1.0-r0"}) {
		t.Fatalf("community index = %v", names)
	}
	requireStatus(t, e.admin(http.MethodPost, path+"add", tokenMember, []byte(body)), http.StatusConflict)

	// Unlisting from a repository needs apk:delete, which publishing does not
	// imply.
	requireStatus(t, e.admin(http.MethodPost, path+"remove", tokenMember, []byte(body)), http.StatusForbidden)
	requireStatus(t, e.admin(http.MethodPost, path+"remove", tokenDeleter, []byte(body)), http.StatusOK)
	if names := e.indexNamesOf(t, reg, "community", "x86_64"); len(names) != 0 {
		t.Fatalf("community index after removal = %v", names)
	}
	requireStatus(t, e.get(reg, branch+"/main/x86_64/hello-1.0-r0.apk", tokenMember), http.StatusOK)
	if rec := e.get(reg, branch+"/community/x86_64/hello-1.0-r0.apk", tokenMember); rec.Code != http.StatusNotFound {
		t.Fatalf("download from the repository it left: %d", rec.Code)
	}
	requireStatus(t, e.admin(http.MethodPost, path+"remove", tokenAdmin, []byte(body)), http.StatusNotFound)
}

// A promotion runs the checks an upload runs: the name's reservation and the
// package's signature against the registry's current keys.
func TestPromotionRunsTheUploadChecks(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	reg := e.create(t, "promote", map[string]any{"repositories": []string{"main", "community"}})
	trusted, other := newSigner(t), newSigner(t)
	other.name = "other@example.test.rsa.pub"
	e.register(t, reg, trusted)
	e.register(t, reg, other)
	p := pkg{name: "hello", version: "1.0-r0", arch: "x86_64", key: trusted.key, keyName: trusted.name}
	e.publish(t, reg, p)

	body := []byte(`{"name":"hello","version":"1.0-r0","arch":"x86_64","branch":"` + branch + `","repositories":["community"]}`)
	path := e.adminPath(reg, "/apk-packages/repositories/add")

	// Strict mode with no reservation covering the name refuses the promotion.
	on := true
	if _, err := e.regs.Update(ctx, e.tenant, reg.ID, registries.Update{StrictMode: &on}); err != nil {
		t.Fatal(err)
	}
	requireStatus(t, e.admin(http.MethodPost, path, tokenMember, body), http.StatusForbidden)
	off := false
	if _, err := e.regs.Update(ctx, e.tenant, reg.ID, registries.Update{StrictMode: &off}); err != nil {
		t.Fatal(err)
	}

	// A package signed by a key that has since been revoked is refused.
	keys, err := e.keys.List(ctx, e.tenant, reg.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		if k.Label == trusted.name {
			if _, err := e.keys.Revoke(ctx, e.tenant, reg.ID, k.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	requireStatus(t, e.admin(http.MethodPost, path, tokenMember, body), http.StatusUnprocessableEntity)
	if rec := e.get(reg, branch+"/community/x86_64/APKINDEX.tar.gz", tokenMember); rec.Code != http.StatusNotFound {
		t.Fatalf("community index after refused promotions: %d", rec.Code)
	}
}

func TestIndexIsByteStableAcrossRegeneration(t *testing.T) {
	e := newEnv(t)
	e.publish(t, e.hosted, pkg{name: "alpha", version: "1.0-r0", arch: "x86_64"})
	e.publish(t, e.hosted, pkg{name: "beta", version: "2.0-r1", arch: "x86_64"})
	before := e.readIndex(t, e.hosted, "x86_64")

	// Unlisting and listing the package again changes the repository's counter
	// but not what it lists: the regenerated index is the same bytes.
	ref := apkpackage.RepoRef{Branch: branch, Repo: "main", Arch: "x86_64"}
	pr := apkpackage.PackageRef{Name: "beta", Version: "2.0-r1", Arch: "x86_64"}
	ctx := context.Background()
	if err := e.store.RemoveFromRepo(ctx, e.tenant, e.hosted.ID, pr, ref); err != nil {
		t.Fatal(err)
	}
	if err := e.store.AddToRepo(ctx, e.tenant, e.hosted.ID, pr, ref); err != nil {
		t.Fatal(err)
	}
	after := e.readIndex(t, e.hosted, "x86_64")
	if !bytes.Equal(before, after) {
		t.Fatal("regenerating an unchanged repository changed the served index")
	}
	latest, err := e.store.LatestSnapshot(ctx, e.tenant, e.hosted.ID, ref)
	if err != nil {
		t.Fatal(err)
	}
	if latest.Revision < 3 {
		t.Fatalf("expected a regeneration to have happened, latest revision = %d", latest.Revision)
	}
}

func TestStrictModeRefusesUnreservedName(t *testing.T) {
	e := newEnv(t)
	strict, err := e.regs.Create(context.Background(), registries.Registry{
		TenantID: e.tenant, Ecosystem: ecosystem.Apk, Kind: registries.KindHosted, Slug: "strict", DisplayName: "strict",
	})
	if err != nil {
		t.Fatal(err)
	}
	p := pkg{name: "hello", version: "1.0-r0", arch: "x86_64"}
	rec := e.upload(t, strict, uploadForm{data: p.bytes(), filename: p.filename(), branch: branch})
	requireStatus(t, rec, http.StatusForbidden)
	if !strings.Contains(rec.Body.String(), "strict mode") {
		t.Fatalf("body = %s", rec.Body.String())
	}
	// Nothing was listed.
	if rec := e.get(strict, branch+"/main/x86_64/APKINDEX.tar.gz", tokenMember); rec.Code != http.StatusNotFound {
		t.Fatalf("index after refusal: %d", rec.Code)
	}
}

func TestPackageSignatureIsCheckedAgainstRegisteredKeys(t *testing.T) {
	e := newEnv(t)
	reg := e.create(t, "keyed", nil)
	trusted, stranger := newSigner(t), newSigner(t)
	stranger.name = "stranger@example.test.rsa.pub"

	// No key registered: nothing to check, signed or not.
	e.publish(t, reg, pkg{name: "early", version: "1.0-r0", arch: "x86_64", key: stranger.key, keyName: stranger.name})

	e.register(t, reg, trusted)
	cases := []struct {
		name string
		p    pkg
		want int
	}{
		{"unsigned", pkg{name: "one", version: "1.0-r0", arch: "x86_64"}, http.StatusUnprocessableEntity},
		{"unknown key", pkg{name: "two", version: "1.0-r0", arch: "x86_64", key: stranger.key, keyName: stranger.name}, http.StatusUnprocessableEntity},
		{"name of a trusted key, other key", pkg{name: "three", version: "1.0-r0", arch: "x86_64", key: stranger.key, keyName: trusted.name}, http.StatusUnprocessableEntity},
		{"trusted key", pkg{name: "four", version: "1.0-r0", arch: "x86_64", key: trusted.key, keyName: trusted.name}, http.StatusCreated},
		{"trusted key, other name", pkg{name: "five", version: "1.0-r0", arch: "x86_64", key: trusted.key, keyName: "renamed.rsa.pub"}, http.StatusCreated},
	}
	for _, tc := range cases {
		rec := e.upload(t, reg, uploadForm{data: tc.p.bytes(), filename: tc.p.filename(), branch: branch})
		if rec.Code != tc.want {
			t.Errorf("%s: status = %d, want %d (%s)", tc.name, rec.Code, tc.want, rec.Body.String())
		}
	}

	// The registered keys are served for clients, together and by name.
	all := e.get(reg, "keys.pem", tokenMember)
	requireStatus(t, all, http.StatusOK)
	if !strings.Contains(all.Body.String(), "BEGIN PUBLIC KEY") {
		t.Fatalf("keys.pem = %s", all.Body.String())
	}
	one := e.get(reg, "keys/"+trusted.name, tokenMember)
	requireStatus(t, one, http.StatusOK)
	if one.Body.String() != strings.TrimSpace(trusted.publicPEM(t))+"\n" {
		t.Fatalf("keys/%s = %q", trusted.name, one.Body.String())
	}
	if rec := e.get(reg, "keys/nobody.rsa.pub", tokenMember); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown key name: %d", rec.Code)
	}
}

// A published package keeps what its publish found, for package detail.
func TestPublishKeepsThePackageSignatureVerdict(t *testing.T) {
	e := newEnv(t)
	e.gateway.Signatures = signature.New(nil)
	reg := e.create(t, "verdicts", nil)
	trusted, stranger := newSigner(t), newSigner(t)
	stranger.name = "stranger@example.test.rsa.pub"

	verdict := func(p pkg) signature.Record {
		t.Helper()
		sum := sha256.Sum256(p.bytes())
		rec, ok, err := e.gateway.HostedVerification(context.Background(), e.tenant, apkpackage.PoolKey(reg.ID, hex.EncodeToString(sum[:])))
		if err != nil || !ok {
			t.Fatalf("%s: no record kept (ok %v, err %v)", p.name, ok, err)
		}
		return rec
	}

	// No key registered: a signed package cannot be checked, an unsigned one has nothing to check.
	unchecked := pkg{name: "unchecked", version: "1.0-r0", arch: "x86_64", key: stranger.key, keyName: stranger.name}
	plain := pkg{name: "plain", version: "1.0-r0", arch: "x86_64"}
	e.publish(t, reg, unchecked)
	e.publish(t, reg, plain)
	if rec := verdict(unchecked); rec.State != signature.StateUnverifiable || rec.KeyID != "" || rec.Reason == "" {
		t.Errorf("signed, no key registered: %+v", rec)
	}
	if rec := verdict(plain); rec.State != signature.StateUnsigned || rec.KeyID != "" {
		t.Errorf("unsigned: %+v", rec)
	}

	e.register(t, reg, trusted)
	checked := pkg{name: "checked", version: "1.0-r0", arch: "x86_64", key: trusted.key, keyName: trusted.name}
	e.publish(t, reg, checked)
	if rec := verdict(checked); rec.State != signature.StateVerified || rec.KeyID != trusted.name || rec.Scheme != "signature" {
		t.Errorf("signed by a registered key: %+v", rec)
	}
}

func TestListings(t *testing.T) {
	e := newEnv(t)
	e.publish(t, e.hosted, pkg{name: "hello", version: "1.0-r0", arch: "x86_64"})

	rec := e.admin(http.MethodGet, e.adminPath(e.hosted, "/apk/repositories"), tokenMember, nil)
	requireStatus(t, rec, http.StatusOK)
	var repos struct {
		Repositories []struct {
			Branch, Repo, Arch string
			Active             *struct{ Revision int64 }
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &repos); err != nil || len(repos.Repositories) != 1 ||
		repos.Repositories[0].Active == nil || repos.Repositories[0].Repo != "main" {
		t.Fatalf("repositories = %s (%v)", rec.Body.String(), err)
	}

	rec = e.admin(http.MethodGet, e.repoPath(e.hosted, "main", "x86_64", "packages"), tokenMember, nil)
	requireStatus(t, rec, http.StatusOK)
	var pk struct {
		Packages []struct{ Name, Filename string }
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &pk); err != nil || len(pk.Packages) != 1 || pk.Packages[0].Filename != "hello-1.0-r0.apk" {
		t.Fatalf("packages = %s (%v)", rec.Body.String(), err)
	}
	requireStatus(t, e.admin(http.MethodGet, e.repoPath(e.hosted, "main", "aarch64", "packages"), tokenMember, nil), http.StatusNotFound)
	requireStatus(t, e.admin(http.MethodGet, e.repoPath(e.hosted, "main", "x86_64", "packages"), tokenReader, nil), http.StatusForbidden)
}
