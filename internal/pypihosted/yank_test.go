package pypihosted_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/audit"
)

// A yanked release stays listed with the flag (the reason, or true), every
// file stays downloadable and ranged, and unyank clears it. Any spelling of
// the version selects the release.
func TestYank_FlagOnlyFilesStayDownloadable(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	mustUpload(t, router, uploadSpec{content: []byte(fileBody)})
	blobs := e.blobs.Len()

	rec := adminPost(router, releasePath(hostedID, "My_Package", "1.0", "yank"), tokenAdmin, `{"reason":"broke the build"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("yank: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Name, Version, Reason string
		Yanked                bool
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.Name != "my-package" || resp.Version != "1.0.0" || !resp.Yanked || resp.Reason != "broke the build" {
		t.Fatalf("yank response = %s (%v)", rec.Body.String(), err)
	}

	doc := getIndex(t, e, "/pypi/main/simple/my-package/", "kurra_test")
	if len(doc.Files) != 1 || doc.Files[0].Yanked != "broke the build" || len(doc.Versions) != 1 {
		t.Fatalf("index = %+v, want the file listed with the yank reason", doc)
	}
	file := "/pypi/main/files/my-package/my-package-1.0.0.tar.gz"
	if rec := get(router, file, "kurra_test"); rec.Code != http.StatusOK || rec.Body.String() != fileBody {
		t.Fatalf("yanked file GET: status = %d, body = %q, want the file", rec.Code, rec.Body.String())
	}
	if rec := send(router, http.MethodGet, file, map[string]string{"Range": "bytes=0-3"}); rec.Code != http.StatusPartialContent {
		t.Fatalf("yanked file Range: status = %d, want 206", rec.Code)
	}
	if e.blobs.Len() != blobs {
		t.Fatalf("objects = %d, want %d: yank touches no content", e.blobs.Len(), blobs)
	}

	// Yank is not removal: no tombstone, and the same version still takes
	// another file, which is yanked with its release.
	wheel := buildWheel(t, "my_package", "1.0.0", ">=3.9")
	mustUpload(t, router, uploadSpec{filetype: "bdist_wheel", content: wheel})
	doc = getIndex(t, e, "/pypi/main/simple/my-package/", "kurra_test")
	if len(doc.Files) != 2 || doc.Files[0].Yanked != "broke the build" || doc.Files[1].Yanked != "broke the build" {
		t.Fatalf("index = %+v, want both files yanked", doc.Files)
	}

	// Yanking again with the same reason changes nothing; unyank clears it.
	yank(t, e, "my-package", "1.0.0", "broke the build")
	unyank(t, e, "my-package", "v1.0")
	doc = getIndex(t, e, "/pypi/main/simple/my-package/", "kurra_test")
	if len(doc.Files) != 2 || doc.Files[0].Yanked != nil || doc.Files[1].Yanked != nil {
		t.Fatalf("index after unyank = %+v, want no yank flags", doc.Files)
	}
	if body := get(router, "/pypi/main/simple/my-package/", "kurra_test").Body.String(); strings.Contains(body, "yanked") {
		t.Fatalf("index after unyank still mentions yanked: %s", body)
	}
}

func TestYank_RouteErrors(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	mustUpload(t, router, uploadSpec{})
	removeRelease(t, e, "my-package", "1.0.0")
	mustUpload(t, router, uploadSpec{version: "2.0.0"})
	long := `{"reason":"` + strings.Repeat("x", 1025) + `"}`

	tests := []struct {
		name, path, token, body string
		want                    int
	}{
		{"unknown release", releasePath(hostedID, "my-package", "9.9", "yank"), tokenAdmin, "", http.StatusNotFound},
		{"unknown project", releasePath(hostedID, "nope", "1.0", "yank"), tokenAdmin, "", http.StatusNotFound},
		{"removed release", releasePath(hostedID, "my-package", "1.0.0", "yank"), tokenAdmin, "", http.StatusNotFound},
		{"removed release unyank", releasePath(hostedID, "my-package", "1.0.0", "unyank"), tokenAdmin, "", http.StatusNotFound},
		{"invalid version", releasePath(hostedID, "my-package", "not-a-version", "yank"), tokenAdmin, "", http.StatusNotFound},
		{"unknown registry", releasePath("reg-nope", "my-package", "2.0.0", "yank"), tokenAdmin, "", http.StatusNotFound},
		{"mirror", releasePath(mirrorID, "my-package", "2.0.0", "yank"), tokenAdmin, "", http.StatusConflict},
		{"mirror unyank", releasePath(mirrorID, "my-package", "2.0.0", "unyank"), tokenAdmin, "", http.StatusConflict},
		{"reader token", releasePath(hostedID, "my-package", "2.0.0", "yank"), tokenReader, "", http.StatusForbidden},
		{"reader token unyank", releasePath(hostedID, "my-package", "2.0.0", "unyank"), tokenReader, "", http.StatusForbidden},
		{"another tenant's token", releasePath(hostedID, "my-package", "2.0.0", "yank"), tokenOtherAdmin, "", http.StatusForbidden},
		{"publish-only token", releasePath(hostedID, "my-package", "2.0.0", "yank"), "kurra_test", "", http.StatusForbidden},
		{"publish-only token unyank", releasePath(hostedID, "my-package", "2.0.0", "unyank"), "kurra_test", "", http.StatusForbidden},
		{"reason too long", releasePath(hostedID, "my-package", "2.0.0", "yank"), tokenAdmin, long, http.StatusUnprocessableEntity},
		{"malformed body", releasePath(hostedID, "my-package", "2.0.0", "yank"), tokenAdmin, "{", http.StatusBadRequest},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if rec := adminPost(router, tc.path, tc.token, tc.body); rec.Code != tc.want {
				t.Fatalf("status = %d, want %d, body = %s", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
	// None of the refused calls changed anything.
	if doc := getIndex(t, e, "/pypi/main/simple/my-package/", "kurra_test"); len(doc.Files) != 1 || doc.Files[0].Yanked != nil {
		t.Fatalf("index = %+v, want one unyanked file", doc.Files)
	}
}

// Tenant isolation: another tenant's hosted registry of the same slug is a
// separate project that a yank on t1's registry never touches.
func TestYank_TenantIsolation(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	mustUpload(t, router, uploadSpec{})
	t2 := e.addHosted("t2", "main")

	// The other tenant's admin path names its own tenant and registry; t1's
	// registry id under t2's tenant is not found.
	req := adminPost(router, "/api/v1/tenants/t2/registries/"+hostedID+"/pypi-packages/my-package/1.0.0/yank", tokenOtherAdmin, "")
	if req.Code != http.StatusNotFound {
		t.Fatalf("t1's registry under t2: status = %d, want 404", req.Code)
	}
	rec := adminPost(router, "/api/v1/tenants/t2/registries/"+t2.ID+"/pypi-packages/my-package/1.0.0/yank", tokenOtherAdmin, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("t2's own registry has no such release: status = %d, want 404", rec.Code)
	}
	if doc := getIndex(t, e, "/pypi/main/simple/my-package/", "kurra_test"); doc.Files[0].Yanked != nil {
		t.Fatalf("t1's file was yanked: %+v", doc.Files[0])
	}
}

// Yank and unyank are metadata only: a lapsed license does not stop them.
func TestYank_AllowedDuringLicenseLapse(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	mustUpload(t, router, uploadSpec{})
	e.ent.licensed = false

	yank(t, e, "my-package", "1.0.0", "lapsed")
	if doc := getIndex(t, e, "/pypi/main/simple/my-package/", "kurra_test"); doc.Files[0].Yanked != "lapsed" {
		t.Fatalf("index = %+v, want the yank", doc.Files)
	}
	unyank(t, e, "my-package", "1.0.0")
	if doc := getIndex(t, e, "/pypi/main/simple/my-package/", "kurra_test"); doc.Files[0].Yanked != nil {
		t.Fatalf("index = %+v, want the yank cleared", doc.Files)
	}
}

// Uploads, yanks, unyanks and removals are audited through the governance
// seam; a yank that changes nothing is not.
func TestGovernance_AuditsUploadYankUnyankAndRemoval(t *testing.T) {
	e := newEnv(t)
	gov := &fakeGovernance{}
	e.handler.Governance = gov
	router := e.router()

	mustUpload(t, router, uploadSpec{content: []byte("abc")})
	if ev := gov.last(); ev.Kind != "publish" || ev.Name != "my-package" || ev.Version != "1.0.0" || ev.Actor != "user-t1" || ev.OrganizationID != "org1" || ev.Registry.ID != hostedID || ev.Bytes != 3 {
		t.Fatalf("publish event = %+v", ev)
	}
	mustUpload(t, router, uploadSpec{content: []byte("abc")}) // identical: nothing new published
	yank(t, e, "my-package", "1.0.0", "why")
	yank(t, e, "my-package", "1.0.0", "why") // no change
	unyank(t, e, "my-package", "1.0.0")
	unyank(t, e, "my-package", "1.0.0") // no change
	removeRelease(t, e, "my-package", "1.0.0")

	want := []string{"publish", "change:" + audit.ActionHostedYank, "change:" + audit.ActionHostedUnyank, "delete"}
	if got := gov.kinds(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("events = %v, want %v", got, want)
	}
	if ev := gov.events[1]; ev.Version != "1.0.0" || !strings.Contains(ev.Detail, `reason="why"`) {
		t.Fatalf("yank event = %+v", ev)
	}

	// A refused upload is audited as refused.
	e.ent.licensed = false
	if rec := upload(t, router, uploadSpec{version: "2.0.0"}); rec.Code != http.StatusForbidden {
		t.Fatalf("unlicensed upload: status = %d", rec.Code)
	}
	if ev := gov.last(); ev.Kind != "refused" || ev.Outcome != "refused" || !strings.Contains(ev.Detail, "status=403") {
		t.Fatalf("refusal event = %+v", ev)
	}
}
