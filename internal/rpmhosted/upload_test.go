package rpmhosted_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"runtime"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/rpmheader/rpmheadertest"
	"github.com/kurra-dev/kurra/internal/rpmpackage"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

func TestUpload_ThenRepodataAndPackageFile(t *testing.T) {
	e := newEnv(t)
	rpmBytes := testRPM(t)

	rec := e.upload(t, e.hosted, rpmBytes)
	requireStatus(t, rec, http.StatusCreated)
	var created map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created["filename"] != "kurra-test-1.0.0-1.noarch.rpm" || created["sha256"] != sha256Hex(rpmBytes) || created["snapshot_state"] != "active" {
		t.Fatalf("upload response = %v", created)
	}

	rec = e.getMember("/rpm/corp/repodata/repomd.xml")
	requireStatus(t, rec, http.StatusOK)
	repomd := rec.Body.String()
	for _, want := range []string{`type="primary"`, `type="filelists"`, `type="other"`, "-primary.xml.gz", "<revision>"} {
		if !strings.Contains(repomd, want) {
			t.Fatalf("repomd.xml lacks %q: %s", want, repomd)
		}
	}
	if strings.Contains(repomd, "repodata/primary.xml.gz") {
		t.Fatalf("repomd.xml names a metadata file that is not checksum-named: %s", repomd)
	}

	primaryName := metadataName(t, repomd, "primary")
	rec = e.getMember("/rpm/corp/repodata/" + primaryName)
	requireStatus(t, rec, http.StatusOK)
	if got := sha256Hex(rec.Body.Bytes()); !strings.HasPrefix(primaryName, got) {
		t.Fatalf("primary.xml.gz is named %s but hashes to %s", primaryName, got)
	}
	primary := string(gunzip(t, rec.Body.Bytes()))
	for _, want := range []string{"<name>kurra-test</name>", `ver="1.0.0"`, "Packages/kurra-test-1.0.0-1.noarch.rpm", sha256Hex(rpmBytes)} {
		if !strings.Contains(primary, want) {
			t.Fatalf("primary.xml lacks %q: %s", want, primary)
		}
	}
	for _, typ := range []string{"filelists", "other"} {
		requireStatus(t, e.getMember("/rpm/corp/repodata/"+metadataName(t, repomd, typ)), http.StatusOK)
	}

	rec = e.getMember("/rpm/corp/Packages/kurra-test-1.0.0-1.noarch.rpm")
	requireStatus(t, rec, http.StatusOK)
	if !bytes.Equal(rec.Body.Bytes(), rpmBytes) {
		t.Fatalf("package bytes differ: got %d, want %d", rec.Body.Len(), len(rpmBytes))
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/x-rpm" {
		t.Errorf("package Content-Type = %q", ct)
	}
}

// metadataName finds the file name repomd.xml gives the metadata file of a type.
func metadataName(t *testing.T, repomd, typ string) string {
	t.Helper()
	_, after, ok := strings.Cut(repomd, `<data type="`+typ+`">`)
	if !ok {
		t.Fatalf("repomd.xml has no %s entry: %s", typ, repomd)
	}
	_, href, ok := strings.Cut(after, `<location href="repodata/`)
	if !ok {
		t.Fatalf("no location for %s: %s", typ, repomd)
	}
	name, _, _ := strings.Cut(href, `"`)
	return name
}

func TestUpload_DuplicateIsRefusedWhateverTheBytes(t *testing.T) {
	e := newEnv(t)
	rpmBytes := testRPM(t)
	e.mustUpload(t, e.hosted, rpmBytes)

	requireStatus(t, e.upload(t, e.hosted, rpmBytes), http.StatusConflict)
	requireStatus(t, e.upload(t, e.hosted, append(bytes.Clone(rpmBytes), "other bytes"...)), http.StatusConflict)

	rec := e.getMember("/rpm/corp/Packages/kurra-test-1.0.0-1.noarch.rpm")
	requireStatus(t, rec, http.StatusOK)
	if !bytes.Equal(rec.Body.Bytes(), rpmBytes) {
		t.Fatal("a refused re-upload disturbed the published package")
	}
}

// The same file name with a different epoch is the same package: dnf's file
// name carries no epoch.
func TestUpload_SameNameVersionReleaseArchIsOnePackageWhateverTheFormat(t *testing.T) {
	e := newEnv(t)
	e.mustUpload(t, e.hosted, headerFixture(t, "unsigned-v4.vfy-rich-2.5_git1-7.fc44.noarch.rpm"))
	requireStatus(t, e.upload(t, e.hosted, headerFixture(t, "unsigned-v6.vfy-rich-2.5_git1-7.fc44.noarch.rpm")), http.StatusConflict)
}

func TestUpload_SamePackageInTwoRegistriesAndTwoTenantsIsIndependent(t *testing.T) {
	e := newEnv(t)
	rpmBytes := testRPM(t)
	e.mustUpload(t, e.hosted, rpmBytes)
	// Another registry of the same tenant, and the same slug of another tenant.
	e.mustUpload(t, e.signed, rpmBytes)
	rec := serve(e.router, uploadRequest(t, tokenOther, e.uploadPath(e.otherTenant, e.otherHosted.ID), rpmBytes))
	requireStatus(t, rec, http.StatusCreated)

	// The second tenant's "corp" has its package; a package only the first
	// tenant's "corp" holds is not visible there.
	other := headerFixture(t, "unsigned-v4.vfy-sup-1.0-1.noarch.rpm")
	e.mustUpload(t, e.hosted, other)
	requireStatus(t, e.get("/rpm/corp/Packages/vfy-sup-1.0-1.noarch.rpm", tokenOther), http.StatusNotFound)
	requireStatus(t, e.get("/rpm/corp/Packages/kurra-test-1.0.0-1.noarch.rpm", tokenOther), http.StatusOK)
}

func TestUpload_Validation(t *testing.T) {
	e := newEnv(t)
	for _, tc := range []struct {
		name string
		body []byte
		want int
	}{
		{"not an rpm", []byte("not an rpm file"), http.StatusUnprocessableEntity},
		{"empty file", []byte{}, http.StatusUnprocessableEntity},
		{"no rpm field", nil, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := e.upload(t, e.hosted, tc.body)
			requireStatus(t, rec, tc.want)
			if tc.want == http.StatusUnprocessableEntity && !strings.Contains(rec.Body.String(), "validation_error") {
				t.Errorf("body = %s, want the validation_error envelope", rec.Body.String())
			}
		})
	}
	// Nothing was published.
	rec := e.getMember("/rpm/corp/repodata/repomd.xml")
	requireStatus(t, rec, http.StatusOK)
	if !strings.Contains(string(gunzip(t, e.getMember("/rpm/corp/repodata/"+metadataName(t, rec.Body.String(), "primary")).Body.Bytes())), `packages="0"`) {
		t.Fatal("a rejected upload was published")
	}
}

// Hostile headers from the parser probes: the library the parser wraps
// panics on some and allocates gigabytes on others. Each must be a cheap 422.
func TestUpload_HostileHeadersRejected(t *testing.T) {
	e := newEnv(t)
	corpus := rpmheadertest.Hostile()
	for _, name := range []string{"C", "C2", "D", "D2", "E", "H", "J", "K2", "P"} {
		t.Run(name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			rec := e.upload(t, e.hosted, corpus[name])
			runtime.ReadMemStats(&after)
			requireStatus(t, rec, http.StatusUnprocessableEntity)
			if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 16<<20 {
				t.Errorf("upload of a %d-byte file allocated %d bytes", len(corpus[name]), alloc)
			}
		})
	}
}

// Real packages that trip naive parsers: a file over 4 GiB (LONGFILESIZES),
// weak dependencies, v6.
func TestUpload_RealPackagesPublishAndAppearInRepodata(t *testing.T) {
	for _, tc := range []struct{ fixture, file string }{
		{"unsigned-v4.vfy-big-1.0-1.noarch.hdr.rpm", "vfy-big-1.0-1.noarch.rpm"},
		{"unsigned-v4.vfy-sup-1.0-1.noarch.rpm", "vfy-sup-1.0-1.noarch.rpm"},
		{"unsigned-v6.vfy-big-1.0-1.noarch.hdr.rpm", "vfy-big-1.0-1.noarch.rpm"},
		{"unsigned-v6.vfy-rich-2.5_git1-7.fc44.noarch.rpm", "vfy-rich-2.5^git1-7.fc44.noarch.rpm"},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			e := newEnv(t)
			b := headerFixture(t, tc.fixture)
			e.mustUpload(t, e.hosted, b)
			rec := e.getMember("/rpm/corp/Packages/" + tc.file)
			requireStatus(t, rec, http.StatusOK)
			if !bytes.Equal(rec.Body.Bytes(), b) {
				t.Fatal("package bytes differ")
			}
		})
	}
}

func TestUpload_MirrorUnknownRegistryAndPermissions(t *testing.T) {
	e := newEnv(t)
	rpmBytes := testRPM(t)

	requireStatus(t, e.upload(t, e.mirror, rpmBytes), http.StatusConflict)
	missing := e.hosted
	missing.ID = "00000000-0000-4000-8000-000000000001"
	requireStatus(t, e.upload(t, missing, rpmBytes), http.StatusNotFound)
	notUUID := e.hosted
	notUUID.ID = "nope"
	requireStatus(t, e.upload(t, notUUID, rpmBytes), http.StatusNotFound)

	// A reader may read but not upload.
	rec := serve(e.router, uploadRequest(t, tokenReader, e.uploadPath(e.tenant, e.hosted.ID), rpmBytes))
	requireStatus(t, rec, http.StatusForbidden)
	// Another tenant cannot upload to this tenant's registry.
	rec = serve(e.router, uploadRequest(t, tokenOther, e.uploadPath(e.tenant, e.hosted.ID), rpmBytes))
	if rec.Code != http.StatusForbidden && rec.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant upload: status = %d, want 403 or 404", rec.Code)
	}
	if rec := serve(e.router, uploadRequest(t, "", e.uploadPath(e.tenant, e.hosted.ID), rpmBytes)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated upload: status = %d, want 401", rec.Code)
	}
}

func TestUpload_UnlicensedOrganizationIsForbidden(t *testing.T) {
	e := newEnv(t)
	e.ent.licensed.Store(false)
	requireStatus(t, e.upload(t, e.hosted, testRPM(t)), http.StatusForbidden)
}

// A license that lapses after publishing stops new uploads but never reads: the
// repository keeps serving what it already holds.
func TestLapsedLicenseStillServesReads(t *testing.T) {
	e := newEnv(t)
	rpmBytes := testRPM(t)
	e.mustUpload(t, e.hosted, rpmBytes)
	e.ent.licensed.Store(false)

	requireStatus(t, e.upload(t, e.hosted, headerFixture(t, "unsigned-v4.vfy-sup-1.0-1.noarch.rpm")), http.StatusForbidden)
	rec := e.getMember("/rpm/corp/repodata/repomd.xml")
	requireStatus(t, rec, http.StatusOK)
	requireStatus(t, e.getMember("/rpm/corp/repodata/"+metadataName(t, rec.Body.String(), "primary")), http.StatusOK)
	rec = e.getMember("/rpm/corp/Packages/kurra-test-1.0.0-1.noarch.rpm")
	requireStatus(t, rec, http.StatusOK)
	if !bytes.Equal(rec.Body.Bytes(), rpmBytes) {
		t.Fatal("package bytes differ after the license lapsed")
	}
}

type noBucketResolver struct{}

func (noBucketResolver) ResolveStore(context.Context, string) (storage.Store, bool, error) {
	return nil, false, nil
}

func TestUpload_NoBucketIs424(t *testing.T) {
	e := newEnv(t)
	e.gateway.Buckets = noBucketResolver{}
	rec := e.upload(t, e.hosted, testRPM(t))
	if rec.Code != http.StatusFailedDependency || !strings.Contains(rec.Body.String(), "no storage configured") {
		t.Fatalf("upload without a bucket: status = %d, body = %q, want 424 naming the missing bucket", rec.Code, rec.Body.String())
	}
	// The failed upload left nothing claiming the name.
	e.gateway.Buckets = storagetest.Shared{Store: e.blobs}
	e.mustUpload(t, e.hosted, testRPM(t))
}

func TestUpload_TooLargeIs413(t *testing.T) {
	e := newEnv(t)
	// The upload route reads the limit when it is registered.
	e.handler.MaxUploadBytes = 1 << 10
	router := api.NewRouter(e.deps)
	body := bytes.Repeat([]byte("x"), 4<<10)
	requireStatus(t, serve(router, uploadRequest(t, tokenMember, e.uploadPath(e.tenant, e.hosted.ID), body)), http.StatusRequestEntityTooLarge)
	// Nothing was left behind: a package under the limit uploads.
	e.handler.MaxUploadBytes = 0
	e.mustUpload(t, e.hosted, testRPM(t))
}

// A storage failure while serving a ready package is a 502, never a 404 the
// client would read as "not here".
func TestServePackage_StorageDamageIs502(t *testing.T) {
	e := newEnv(t)
	e.mustUpload(t, e.hosted, testRPM(t))
	if n, err := e.blobs.DeletePrefix(context.Background(), rpmpackage.BlobPrefix(e.hosted.ID)); err != nil || n != 1 {
		t.Fatalf("delete blobs: n = %d, err = %v", n, err)
	}
	requireStatus(t, e.getMember("/rpm/corp/Packages/kurra-test-1.0.0-1.noarch.rpm"), http.StatusBadGateway)
}

func TestServe_RoutesAndAuth(t *testing.T) {
	e := newEnv(t)
	e.mustUpload(t, e.hosted, testRPM(t))

	requireStatus(t, e.get("/rpm/corp/repodata/repomd.xml", ""), http.StatusUnauthorized)
	rec := e.get("/rpm/corp/repodata/repomd.xml", "")
	if got := rec.Header().Get("WWW-Authenticate"); got != `Basic realm="kurra"` {
		t.Errorf("WWW-Authenticate = %q", got)
	}
	requireStatus(t, e.get("/rpm/corp/repodata/repomd.xml", "wrong"), http.StatusUnauthorized)
	requireStatus(t, e.get("/rpm/nope/repodata/repomd.xml", tokenMember), http.StatusNotFound)
	// The other tenant's token resolves its own "corp", not this tenant's.
	requireStatus(t, e.get("/rpm/corp/Packages/kurra-test-1.0.0-1.noarch.rpm", tokenOther), http.StatusNotFound)
	// A mirror's slug is not a hosted registry's, and the reverse.
	requireStatus(t, e.getMember("/rpm/corp/repodata/unknown.xml"), http.StatusNotFound)
	requireStatus(t, e.getMember("/rpm/corp/Packages/nonsense.rpm"), http.StatusNotFound)
	requireStatus(t, e.getMember("/rpm/corp/Packages/kurra-test-9.9-1.noarch.rpm"), http.StatusNotFound)
	requireStatus(t, e.getMember("/rpm/corp/"), http.StatusBadRequest)
	requireStatus(t, e.getMember("/rpm/corp"), http.StatusBadRequest)

	// ETag: the repomd.xml answers a conditional request.
	rec = e.getMember("/rpm/corp/repodata/repomd.xml")
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("repomd.xml has no ETag")
	}
	req, _ := http.NewRequest(http.MethodGet, "/rpm/corp/repodata/repomd.xml", nil)
	req.SetBasicAuth("t", tokenMember)
	req.Header.Set("If-None-Match", etag)
	requireStatus(t, serve(e.router, req), http.StatusNotModified)
}

func TestServe_EmptyRegistryServesEmptyRepodata(t *testing.T) {
	e := newEnv(t)
	rec := e.getMember("/rpm/corp/repodata/repomd.xml")
	requireStatus(t, rec, http.StatusOK)
	primary := gunzip(t, e.getMember("/rpm/corp/repodata/"+metadataName(t, rec.Body.String(), "primary")).Body.Bytes())
	if !strings.Contains(string(primary), `packages="0"`) {
		t.Fatalf("empty registry's primary.xml = %s", primary)
	}
}

func TestPackageFilenameParsing(t *testing.T) {
	// A package whose name has hyphens is found again under its file name.
	e := newEnv(t)
	e.mustUpload(t, e.hosted, headerFixture(t, "unsigned-v4.vfy-big-1.0-1.noarch.hdr.rpm"))
	requireStatus(t, e.getMember("/rpm/corp/Packages/vfy-big-1.0-1.noarch.rpm"), http.StatusOK)
	requireStatus(t, e.getMember("/rpm/corp/Packages/vfy-1.0-1.noarch.rpm"), http.StatusNotFound)
}
