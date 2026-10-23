package apthosted_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kurra-dev/kurra/internal/aptpackage"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/debfile/debfiletest"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

func decode(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not JSON: %v\n%s", err, rec.Body.String())
	}
	return out
}

func TestUpload_ListsThePackageAndReportsIt(t *testing.T) {
	e := newEnv(t)
	d := deb{name: "hello", version: "1:2.10-3+b1", arch: "amd64"}
	data := d.bytes()

	rec := e.upload(t, e.hosted, uploadForm{data: data, suite: "stable", component: "contrib"})
	requireStatus(t, rec, http.StatusCreated)
	body := decode(t, rec)
	if body["name"] != "hello" || body["version"] != "1:2.10-3+b1" || body["arch"] != "amd64" || body["suite"] != "stable" || body["component"] != "contrib" ||
		body["filename"] != "hello_2.10-3+b1_amd64.deb" || body["pool_path"] != "pool/h/hello/hello_2.10-3+b1_amd64.deb" || body["sha256"] != sha256Hex(data) {
		t.Fatalf("body = %v", body)
	}
	if sup, ok := body["superseded"].([]any); !ok || len(sup) != 0 {
		t.Errorf("superseded = %v, want an empty list", body["superseded"])
	}
	if body["snapshot_state"] != "active" || body["snapshot_revision"] != float64(1) {
		t.Errorf("snapshot = %v %v", body["snapshot_revision"], body["snapshot_state"])
	}

	// The package is stored under its digest in the registry's own prefix.
	if _, err := e.blobs.Stat(t.Context(), aptpackage.PoolKey(e.hosted.ID, sha256Hex(data))); err != nil {
		t.Errorf("the file is not stored under the registry's prefix: %v", err)
	}
	// The default component is main.
	e.publish(t, e.hosted, "stable", deb{name: "other", version: "1.0", arch: "amd64"})
	packages := string(e.readFile(t, "/apt/corp/dists/stable/main/binary-amd64/Packages"))
	if !strings.Contains(packages, "Package: other") || strings.Contains(packages, "Package: hello") {
		t.Errorf("main/binary-amd64/Packages:\n%s", packages)
	}

	var published []string
	for _, ev := range e.audits.take() {
		if ev.Action == audit.ActionHostedPublish {
			published = append(published, ev.Detail)
		}
	}
	if len(published) != 2 || !strings.Contains(published[0], `suite="stable"`) || !strings.Contains(published[0], `component="contrib"`) {
		t.Errorf("publish audit events = %v", published)
	}
}

func TestUpload_Validation(t *testing.T) {
	e := newEnv(t)
	good := deb{name: "hello", version: "1.0", arch: "amd64"}.bytes()
	udeb := deb{name: "inst", version: "1.0", arch: "amd64", opts: debfiletest.Options{ExtraFields: []string{"Package-Type: udeb"}}}.bytes()
	tests := []struct {
		name   string
		form   uploadForm
		status int
		want   string
	}{
		{"no deb field", uploadForm{suite: "stable"}, http.StatusBadRequest, `missing \"deb\"`},
		{"no suite field", uploadForm{data: good}, http.StatusBadRequest, `missing \"suite\"`},
		{"suite with a slash", uploadForm{data: good, suite: "a/b"}, http.StatusUnprocessableEntity, "suite must be"},
		{"suite with dots up", uploadForm{data: good, suite: ".."}, http.StatusUnprocessableEntity, "suite must be"},
		{"empty suite", uploadForm{data: good, suite: " "}, http.StatusUnprocessableEntity, "suite must be"},
		{"component in capitals", uploadForm{data: good, suite: "stable", component: "Main"}, http.StatusUnprocessableEntity, "component must be"},
		{"component with a slash", uploadForm{data: good, suite: "stable", component: "a/b"}, http.StatusUnprocessableEntity, "component must be"},
		{"a source package", uploadForm{data: good, suite: "stable", filename: "hello_1.0.dsc"}, http.StatusUnprocessableEntity, "source packages, .udeb and .ddeb"},
		{"a udeb file name", uploadForm{data: good, suite: "stable", filename: "hello_1.0_amd64.udeb"}, http.StatusUnprocessableEntity, ".udeb"},
		{"a udeb package", uploadForm{data: udeb, suite: "stable"}, http.StatusUnprocessableEntity, "udeb packages are not hosted"},
		{"not a deb", uploadForm{data: []byte("plain text"), suite: "stable"}, http.StatusUnprocessableEntity, "valid .deb"},
		{"source architecture", uploadForm{data: deb{name: "hello", version: "1.0", arch: "source"}.bytes(), suite: "stable"}, http.StatusUnprocessableEntity, "valid .deb"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := e.upload(t, e.hosted, tt.form)
			requireStatus(t, rec, tt.status)
			if !strings.Contains(rec.Body.String(), tt.want) {
				t.Errorf("body = %s, want it to contain %q", rec.Body.String(), tt.want)
			}
		})
	}
	// Nothing was listed by any refused upload.
	if suites, _ := e.store.ListSuites(t.Context(), e.tenant, e.hosted.ID); len(suites) != 0 {
		t.Errorf("refused uploads created suites: %v", suites)
	}
}

func TestUpload_Authorization(t *testing.T) {
	e := newEnv(t)
	d := deb{name: "hello", version: "1.0", arch: "amd64"}.bytes()
	path := e.adminPath(e.hosted, "/apt-packages")

	t.Run("no token", func(t *testing.T) {
		req := uploadRequest(t, "", path, uploadForm{data: d, suite: "stable"})
		req.Header.Del("Authorization")
		requireStatus(t, serve(e.router, req), http.StatusUnauthorized)
	})
	t.Run("reader lacks the permission", func(t *testing.T) {
		requireStatus(t, serve(e.router, uploadRequest(t, tokenReader, path, uploadForm{data: d, suite: "stable"})), http.StatusForbidden)
	})
	t.Run("another tenant cannot upload to this registry", func(t *testing.T) {
		rec := serve(e.router, uploadRequest(t, tokenOther, path, uploadForm{data: d, suite: "stable"}))
		if rec.Code != http.StatusForbidden && rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 403 or 404", rec.Code)
		}
	})
	t.Run("unknown registry", func(t *testing.T) {
		bad := "/api/v1/tenants/" + e.tenant + "/registries/00000000-0000-0000-0000-000000000000/apt-packages"
		requireStatus(t, serve(e.router, uploadRequest(t, tokenMember, bad, uploadForm{data: d, suite: "stable"})), http.StatusNotFound)
	})
	t.Run("a mirror takes no uploads", func(t *testing.T) {
		requireStatus(t, e.upload(t, e.mirror, uploadForm{data: d, suite: "stable"}), http.StatusConflict)
	})
	t.Run("a registry of another ecosystem", func(t *testing.T) {
		off := false
		npm, err := registriesStore(e).Create(t.Context(), registries.Registry{TenantID: e.tenant, Ecosystem: ecosystem.NPM, Kind: registries.KindHosted, Slug: "wrong", DisplayName: "wrong", StrictMode: &off})
		if err != nil {
			t.Fatal(err)
		}
		requireStatus(t, e.upload(t, npm, uploadForm{data: d, suite: "stable"}), http.StatusNotFound)
	})
	if suites, _ := e.store.ListSuites(t.Context(), e.tenant, e.hosted.ID); len(suites) != 0 {
		t.Errorf("refused uploads created suites: %v", suites)
	}
}

func TestUpload_NeedsTheHostedRegistryLicenseButReadsDoNot(t *testing.T) {
	e := newEnv(t)
	e.publish(t, e.hosted, "stable", deb{name: "hello", version: "1.0", arch: "amd64"})

	e.ent.licensed.Store(false)
	rec := e.upload(t, e.hosted, uploadForm{data: deb{name: "hello", version: "2.0", arch: "amd64"}.bytes(), suite: "stable"})
	requireStatus(t, rec, http.StatusForbidden)
	if !strings.Contains(rec.Body.String(), "not licensed") {
		t.Errorf("body = %s", rec.Body.String())
	}
	// A lapsed license keeps what was published readable.
	requireStatus(t, e.getMember("/apt/corp/dists/stable/Release"), http.StatusOK)
	requireStatus(t, e.getMember("/apt/corp/pool/h/hello/hello_1.0_amd64.deb"), http.StatusOK)
	requireStatus(t, e.getMember("/apt/corp/dists/stable/main/binary-amd64/Packages.xz"), http.StatusOK)
}

func TestUpload_StrictModeRefusesAnUnreservedName(t *testing.T) {
	e := newEnv(t)
	on := true
	strict, err := registriesStore(e).Create(t.Context(), registries.Registry{TenantID: e.tenant, Ecosystem: ecosystem.Apt, Kind: registries.KindHosted, Slug: "strict", DisplayName: "strict", StrictMode: &on})
	if err != nil {
		t.Fatal(err)
	}
	rec := e.upload(t, strict, uploadForm{data: deb{name: "hello", version: "1.0", arch: "amd64"}.bytes(), suite: "stable"})
	requireStatus(t, rec, http.StatusForbidden)
	if !strings.Contains(rec.Body.String(), "strict mode") {
		t.Errorf("body = %s", rec.Body.String())
	}
	if suites, _ := e.store.ListSuites(t.Context(), e.tenant, strict.ID); len(suites) != 0 {
		t.Errorf("a refused upload created suites: %v", suites)
	}
	var refused bool
	for _, ev := range e.audits.take() {
		refused = refused || ev.Action == audit.ActionHostedRefused
	}
	if !refused {
		t.Error("the refusal was not audited")
	}
}

func TestUpload_DuplicatesAndOlderVersionsAreConflicts(t *testing.T) {
	e := newEnv(t)
	e.publish(t, e.hosted, "stable", deb{name: "hello", version: "1.0-1", arch: "amd64"})

	t.Run("the same package again", func(t *testing.T) {
		requireStatus(t, e.upload(t, e.hosted, uploadForm{data: deb{name: "hello", version: "1.0-1", arch: "amd64"}.bytes(), suite: "stable"}), http.StatusConflict)
	})
	t.Run("same name and version with other content", func(t *testing.T) {
		other := deb{name: "hello", version: "1.0-1", arch: "amd64", opts: debfiletest.Options{DataPayload: "different"}}
		rec := e.upload(t, e.hosted, uploadForm{data: other.bytes(), suite: "stable"})
		requireStatus(t, rec, http.StatusConflict)
		if !strings.Contains(rec.Body.String(), "cannot publish over") {
			t.Errorf("body = %s", rec.Body.String())
		}
	})
	t.Run("the same package under another epoch", func(t *testing.T) {
		requireStatus(t, e.upload(t, e.hosted, uploadForm{data: deb{name: "hello", version: "3:1.0-1", arch: "amd64"}.bytes(), suite: "stable"}), http.StatusConflict)
	})
	t.Run("an older version than the suite lists", func(t *testing.T) {
		e.publish(t, e.hosted, "stable", deb{name: "hello", version: "1.1-1", arch: "amd64"})
		rec := e.upload(t, e.hosted, uploadForm{data: deb{name: "hello", version: "1.0-2", arch: "amd64"}.bytes(), suite: "stable"})
		requireStatus(t, rec, http.StatusConflict)
		if !strings.Contains(rec.Body.String(), "1.1-1") {
			t.Errorf("body = %s, want it to name the listed version", rec.Body.String())
		}
	})
	t.Run("an older version is fine in another suite", func(t *testing.T) {
		requireStatus(t, e.upload(t, e.hosted, uploadForm{data: deb{name: "hello", version: "1.0-2", arch: "amd64"}.bytes(), suite: "oldstable"}), http.StatusCreated)
	})
}

func TestUpload_ConcurrentUploadsOfOnePackageCreateOneListing(t *testing.T) {
	e := newEnv(t)
	data := deb{name: "hello", version: "1.0", arch: "amd64"}.bytes()
	var created, conflicts atomic.Int32
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := e.upload(t, e.hosted, uploadForm{data: data, suite: "stable"})
			switch rec.Code {
			case http.StatusCreated:
				created.Add(1)
			case http.StatusConflict:
				conflicts.Add(1)
			default:
				t.Errorf("status = %d, body = %s", rec.Code, rec.Body.String())
			}
		}()
	}
	wg.Wait()
	if created.Load() != 1 || conflicts.Load() != 5 {
		t.Fatalf("created = %d, conflicts = %d, want 1 and 5", created.Load(), conflicts.Load())
	}
	packages := string(e.readFile(t, "/apt/corp/dists/stable/main/binary-amd64/Packages"))
	if strings.Count(packages, "Package: hello") != 1 {
		t.Errorf("the index lists the package %d times", strings.Count(packages, "Package: hello"))
	}
}

func TestUpload_TooLargeIsRefusedBeforeItIsStored(t *testing.T) {
	e := newEnv(t)
	e.handler.MaxUploadBytes = 200
	rec := e.upload(t, e.hosted, uploadForm{data: deb{name: "hello", version: "1.0", arch: "amd64", opts: debfiletest.Options{DataPayload: strings.Repeat("x", 4096)}}.bytes(), suite: "stable"})
	requireStatus(t, rec, http.StatusRequestEntityTooLarge)
}

func TestUpload_PromotionListsTheSamePackageInAnotherSuite(t *testing.T) {
	e := newEnv(t)
	d := deb{name: "hello", version: "1.0", arch: "amd64"}
	e.publish(t, e.hosted, "testing", d)
	requireStatus(t, e.upload(t, e.hosted, uploadForm{data: d.bytes(), suite: "stable", component: "main"}), http.StatusCreated)
	for _, suite := range []string{"testing", "stable"} {
		packages := string(e.readFile(t, "/apt/corp/dists/"+suite+"/main/binary-amd64/Packages"))
		if !strings.Contains(packages, "Package: hello") {
			t.Errorf("suite %s does not list the package:\n%s", suite, packages)
		}
	}
	// One stored file serves both.
	requireStatus(t, e.getMember("/apt/corp/pool/h/hello/hello_1.0_amd64.deb"), http.StatusOK)
}
