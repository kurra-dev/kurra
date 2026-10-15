package terraformhosted_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
)

// captured is the audit log and usage recorder behind the default governance,
// so a test sees the lines a real deployment would write.
type captured struct {
	mu     sync.Mutex
	events []audit.Event
	usage  []usageCall
}

type usageCall struct {
	tenant, ecosystem string
	bytes             int64
	hit               bool
}

func (c *captured) Record(_ context.Context, ev audit.Event) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, ev)
	return nil
}

func (c *captured) RecordRequest(_ context.Context, tenantID, ecosystem string, bytes int64, hit bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.usage = append(c.usage, usageCall{tenantID, ecosystem, bytes, hit})
	return nil
}

func (c *captured) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events, c.usage = nil, nil
}

// has reports whether an event of the action carries every fragment in its
// detail.
func (c *captured) has(action string, fragments ...string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
loop:
	for _, ev := range c.events {
		if ev.Action != action {
			continue
		}
		for _, f := range fragments {
			if !strings.Contains(ev.Detail, f) {
				continue loop
			}
		}
		return true
	}
	return false
}

func (c *captured) describe() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var b strings.Builder
	for _, ev := range c.events {
		b.WriteString(ev.Action + ": " + ev.Detail + "\n")
	}
	return b.String()
}

func (c *captured) usageCalls() []usageCall {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]usageCall(nil), c.usage...)
}

// withGovernance routes the env's handler through the default governance and
// returns what it records.
func (e *env) withGovernance() *captured {
	c := &captured{}
	e.handler.Governance = hosted.NewDefault(c, c, nil)
	return c
}

func (e *env) conditional(reg registries.Registry, method, path, token string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.Host = reg.Hostname
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	e.host.ServeHTTP(rec, req)
	return rec
}

func TestFidelity_ModuleVersionListValidators(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.0.0", moduleArchive(t, "one"))
		path := versionsPath(nsAcme, modVPC, sysAWS)

		first := e.get(e.hosted, path, tokenOwner)
		requireStatus(t, first, http.StatusOK)
		etag := first.Header().Get("ETag")
		if etag == "" || strings.HasPrefix(etag, "W/") {
			t.Fatalf("ETag = %q, want a strong tag", etag)
		}
		if got := first.Header().Get("Cache-Control"); got != "private, no-cache" {
			t.Errorf("Cache-Control = %q, want private, no-cache", got)
		}
		if first.Header().Get("Last-Modified") != "" {
			t.Errorf("Last-Modified = %q: a list changes with any version, no single time describes it", first.Header().Get("Last-Modified"))
		}

		same := e.get(e.hosted, path, tokenOwner)
		if same.Header().Get("ETag") != etag {
			t.Errorf("an unchanged list changed its ETag: %q then %q", etag, same.Header().Get("ETag"))
		}
		notModified := e.conditional(e.hosted, http.MethodGet, path, tokenOwner, map[string]string{"If-None-Match": etag})
		requireStatus(t, notModified, http.StatusNotModified)
		if notModified.Body.Len() != 0 {
			t.Errorf("304 carried a body: %s", notModified.Body.String())
		}

		head := e.request(e.hosted, http.MethodHead, path, tokenOwner)
		requireStatus(t, head, http.StatusOK)
		if head.Body.Len() != 0 || head.Header().Get("ETag") != etag || head.Header().Get("Content-Length") != strconv.Itoa(first.Body.Len()) {
			t.Errorf("HEAD: body %d bytes, headers %v; want the GET's tag and length and no body", head.Body.Len(), head.Header())
		}

		// A new version changes the tag, and the old tag no longer matches.
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.1.0", moduleArchive(t, "two"))
		after := e.conditional(e.hosted, http.MethodGet, path, tokenOwner, map[string]string{"If-None-Match": etag})
		requireStatus(t, after, http.StatusOK)
		if after.Header().Get("ETag") == etag {
			t.Error("publishing a version did not change the list's ETag")
		}
		// A refused duplicate changes nothing.
		tag := after.Header().Get("ETag")
		if rec := e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, "1.1.0", moduleArchive(t, "dup")); rec.Code != http.StatusConflict {
			t.Fatalf("duplicate: %s", describe(rec))
		}
		if got := e.get(e.hosted, path, tokenOwner).Header().Get("ETag"); got != tag {
			t.Errorf("a refused duplicate moved the ETag: %q then %q", tag, got)
		}
		// The tag is per module and per registry.
		e.mustUploadModule(t, nsAcme, "other", sysAWS, "1.1.0", moduleArchive(t, "two"))
		if got := e.get(e.hosted, versionsPath(nsAcme, "other", sysAWS), tokenOwner).Header().Get("ETag"); got == tag {
			t.Error("two different modules share an ETag")
		}
	})
}

func TestFidelity_ProviderVersionListValidators(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		s := newSigner(t, "release")
		e.registerKey(t, e.hosted.ID, s)
		e.mustUploadProvider(t, nsAcme, newRelease(t, s, "random", "1.0.0", "linux_amd64"), "5.0")
		path := providerVersionsPath(nsAcme, "random")

		first := e.get(e.hosted, path, tokenOwner)
		requireStatus(t, first, http.StatusOK)
		etag := first.Header().Get("ETag")
		if etag == "" {
			t.Fatal("no ETag on the provider version list")
		}
		requireStatus(t, e.conditional(e.hosted, http.MethodGet, path, tokenOwner, map[string]string{"If-None-Match": etag}), http.StatusNotModified)
		requireStatus(t, e.request(e.hosted, http.MethodHead, path, tokenOwner), http.StatusOK)

		e.mustUploadProvider(t, nsAcme, newRelease(t, s, "random", "1.1.0", "linux_amd64"), "5.0")
		after := e.conditional(e.hosted, http.MethodGet, path, tokenOwner, map[string]string{"If-None-Match": etag})
		requireStatus(t, after, http.StatusOK)
		if after.Header().Get("ETag") == etag {
			t.Error("publishing a version did not change the list's ETag")
		}
	})
}

// A download answer names a location with a token that expires, so a copy is
// never kept.
func TestFidelity_DownloadAnswersAreNotCacheable(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.0.0", moduleArchive(t, "one"))
		rec := e.get(e.hosted, downloadPath(nsAcme, modVPC, sysAWS, "1.0.0"), tokenOwner)
		requireStatus(t, rec, http.StatusNoContent)
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("module download Cache-Control = %q, want no-store", got)
		}
		if rec.Header().Get("ETag") != "" {
			t.Errorf("module download ETag = %q, want none", rec.Header().Get("ETag"))
		}
		head := e.request(e.hosted, http.MethodHead, downloadPath(nsAcme, modVPC, sysAWS, "1.0.0"), tokenOwner)
		requireStatus(t, head, http.StatusNoContent)
		if head.Header().Get("X-Terraform-Get") == "" {
			t.Error("HEAD of the module download carries no X-Terraform-Get")
		}

		s := newSigner(t, "release")
		e.registerKey(t, e.hosted.ID, s)
		e.mustUploadProvider(t, nsAcme, newRelease(t, s, "random", "1.0.0", "linux_amd64"), "5.0")
		meta := e.get(e.hosted, providerDownloadPath(nsAcme, "random", "1.0.0", "linux", "amd64"), tokenOwner)
		requireStatus(t, meta, http.StatusOK)
		if got := meta.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("provider download Cache-Control = %q, want no-store", got)
		}
	})
}

// blobCases are the routes that serve stored bytes, with the bytes they serve.
type blobCase struct {
	name, path string
	want       []byte
	digest     string
}

func moduleBlobCase(t *testing.T, e *env, archive []byte) blobCase {
	t.Helper()
	return blobCase{"module archive", archiveLocation(t, e, e.hosted, nsAcme, modVPC, sysAWS, "1.0.0"), archive, sha256Hex(archive)}
}

func providerBlobCases(t *testing.T, e *env, r release) []blobCase {
	t.Helper()
	doc := providerDownload(t, e, e.hosted, nsAcme, r.typ, r.version, "linux", "amd64")
	return []blobCase{
		{"provider zip", doc.DownloadURL, r.zips[0].data, sha256Hex(r.zips[0].data)},
		{"SHA256SUMS", doc.ShasumsURL, r.shasums, sha256Hex(r.shasums)},
		{"signature", doc.ShasumsSignatureURL, r.sig, sha256Hex(r.sig)},
	}
}

func checkBlobValidators(t *testing.T, e *env, bc blobCase) {
	t.Helper()
	full := e.get(e.hosted, bc.path, "")
	requireStatus(t, full, http.StatusOK)
	if !bytes.Equal(full.Body.Bytes(), bc.want) {
		t.Fatalf("%s: the served bytes are not the uploaded ones", bc.name)
	}
	etag := `"` + bc.digest + `"`
	if got := full.Header().Get("ETag"); got != etag {
		t.Errorf("%s: ETag = %q, want the content's sha256 %s", bc.name, got, etag)
	}
	if full.Header().Get("Accept-Ranges") != "bytes" || full.Header().Get("Last-Modified") == "" || full.Header().Get("Cache-Control") != "private" {
		t.Errorf("%s: headers = %v, want Accept-Ranges, Last-Modified and Cache-Control private", bc.name, full.Header())
	}
	if full.Header().Get("Content-Length") != strconv.Itoa(len(bc.want)) {
		t.Errorf("%s: Content-Length = %q, want %d", bc.name, full.Header().Get("Content-Length"), len(bc.want))
	}

	if rec := e.conditional(e.hosted, http.MethodGet, bc.path, "", map[string]string{"If-None-Match": etag}); rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
		t.Errorf("%s: If-None-Match: %s, want an empty 304", bc.name, describe(rec))
	}
	if rec := e.conditional(e.hosted, http.MethodGet, bc.path, "", map[string]string{"If-Modified-Since": full.Header().Get("Last-Modified")}); rec.Code != http.StatusNotModified {
		t.Errorf("%s: If-Modified-Since: status = %d, want 304", bc.name, rec.Code)
	}

	head := e.request(e.hosted, http.MethodHead, bc.path, "")
	requireStatus(t, head, http.StatusOK)
	if head.Body.Len() != 0 || head.Header().Get("Content-Length") != strconv.Itoa(len(bc.want)) || head.Header().Get("ETag") != etag {
		t.Errorf("%s: HEAD: body %d bytes, headers %v; want the length and tag and no body", bc.name, head.Body.Len(), head.Header())
	}

	// A range is served as a 206 with exactly those bytes.
	last := len(bc.want) - 1
	rec := e.conditional(e.hosted, http.MethodGet, bc.path, "", map[string]string{"Range": "bytes=2-6"})
	if rec.Code != http.StatusPartialContent || !bytes.Equal(rec.Body.Bytes(), bc.want[2:7]) {
		t.Errorf("%s: Range bytes=2-6: %s, want 206 with bytes 2-6", bc.name, describe(rec))
	}
	if got, want := rec.Header().Get("Content-Range"), "bytes 2-6/"+strconv.Itoa(len(bc.want)); got != want {
		t.Errorf("%s: Content-Range = %q, want %q", bc.name, got, want)
	}
	rec = e.conditional(e.hosted, http.MethodGet, bc.path, "", map[string]string{"Range": "bytes=-4"})
	if rec.Code != http.StatusPartialContent || !bytes.Equal(rec.Body.Bytes(), bc.want[last-3:]) {
		t.Errorf("%s: suffix range: %s, want the last 4 bytes", bc.name, describe(rec))
	}
	// If-Range with the current tag serves the range, a stale one the whole file.
	rec = e.conditional(e.hosted, http.MethodGet, bc.path, "", map[string]string{"Range": "bytes=0-1", "If-Range": etag})
	if rec.Code != http.StatusPartialContent {
		t.Errorf("%s: If-Range with the current tag: status = %d, want 206", bc.name, rec.Code)
	}
	rec = e.conditional(e.hosted, http.MethodGet, bc.path, "", map[string]string{"Range": "bytes=0-1", "If-Range": `"stale"`})
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), bc.want) {
		t.Errorf("%s: If-Range with a stale tag: status = %d, want the whole file", bc.name, rec.Code)
	}
	rec = e.conditional(e.hosted, http.MethodGet, bc.path, "", map[string]string{"Range": "bytes=" + strconv.Itoa(len(bc.want)+10) + "-"})
	if rec.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Errorf("%s: a range past the end: status = %d, want 416", bc.name, rec.Code)
	}
}

func TestFidelity_ModuleArchiveValidatorsHeadAndRange(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		archive := moduleArchive(t, "one")
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.0.0", archive)
		checkBlobValidators(t, e, moduleBlobCase(t, e, archive))
	})
}

func TestFidelity_ProviderFilesValidatorsHeadAndRange(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		s := newSigner(t, "release")
		e.registerKey(t, e.hosted.ID, s)
		r := newRelease(t, s, "random", "1.0.0", "linux_amd64")
		e.mustUploadProvider(t, nsAcme, r, "5.0")
		for _, bc := range providerBlobCases(t, e, r) {
			t.Run(bc.name, func(t *testing.T) { checkBlobValidators(t, e, bc) })
		}
	})
}

// A ready version whose object is gone is damage: a 502, for HEAD too, never
// the 404 that reads as "this release does not exist".
func TestFidelity_MissingObjectIs502NotAnAbsentRelease(t *testing.T) {
	e := newEnv(t)
	archive := moduleArchive(t, "one")
	e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.0.0", archive)
	bc := moduleBlobCase(t, e, archive)
	if err := e.blobs.Delete(context.Background(), terraformpackage.BlobKey(e.hosted.ID, bc.digest)); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		rec := e.request(e.hosted, method, bc.path, "")
		if rec.Code != http.StatusBadGateway {
			t.Errorf("%s: status = %d, want 502", method, rec.Code)
		}
		if rec.Header().Get("ETag") != "" {
			t.Errorf("%s: a 502 carries the validators of content that is not there", method)
		}
	}
	rec := e.conditional(e.hosted, http.MethodGet, bc.path, "", map[string]string{"Range": "bytes=0-3"})
	if rec.Code != http.StatusBadGateway {
		t.Errorf("Range: status = %d, want 502", rec.Code)
	}
}

func TestFidelity_DownloadsAreMeteredWithTheBytesServed(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		archive := moduleArchive(t, "one")
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.0.0", archive)
		s := newSigner(t, "release")
		e.registerKey(t, e.hosted.ID, s)
		r := newRelease(t, s, "random", "1.0.0", "linux_amd64")
		e.mustUploadProvider(t, nsAcme, r, "5.0")
		cap := e.withGovernance()
		mod := moduleBlobCase(t, e, archive)
		providers := providerBlobCases(t, e, r)
		cap.reset()

		// Version lists, download answers, HEAD, 304 and misses are not reads.
		e.get(e.hosted, versionsPath(nsAcme, modVPC, sysAWS), tokenOwner)
		e.request(e.hosted, http.MethodHead, mod.path, "")
		e.conditional(e.hosted, http.MethodGet, mod.path, "", map[string]string{"If-None-Match": `"` + mod.digest + `"`})
		e.get(e.hosted, "/terraform/modules/v1/archive/acme/vpc/aws/1.0.0/garbage", "")
		if got := cap.usageCalls(); len(got) != 0 {
			t.Fatalf("metered %+v for requests that served no bytes", got)
		}

		for _, bc := range append([]blobCase{mod}, providers...) {
			cap.reset()
			requireStatus(t, e.get(e.hosted, bc.path, ""), http.StatusOK)
			got := cap.usageCalls()
			if len(got) != 1 || got[0].bytes != int64(len(bc.want)) || !got[0].hit || got[0].tenant != e.tenant {
				t.Errorf("%s: usage = %+v, want one hit of %d bytes for the tenant", bc.name, got, len(bc.want))
			}
		}

		cap.reset()
		rec := e.conditional(e.hosted, http.MethodGet, mod.path, "", map[string]string{"Range": "bytes=0-9"})
		requireStatus(t, rec, http.StatusPartialContent)
		if got := cap.usageCalls(); len(got) != 1 || got[0].bytes != 10 {
			t.Errorf("a 10 byte range: usage = %+v, want one read of 10 bytes", got)
		}
	})
}

// Without governance a download is still metered through the usage store.
func TestFidelity_MeteringWithoutGovernance(t *testing.T) {
	e := newEnv(t)
	archive := moduleArchive(t, "one")
	e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.0.0", archive)
	e.handler.Governance = nil
	rec := e.get(e.hosted, moduleBlobCase(t, e, archive).path, "")
	requireStatus(t, rec, http.StatusOK)
}

func TestFidelity_UploadsAreAudited(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		cap := e.withGovernance()
		archive := moduleArchive(t, "one")
		name := terraformpackage.ModuleName(nsAcme, modVPC, sysAWS)

		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.0.0+build.7", archive)
		if !cap.has(audit.ActionHostedPublish, `name="`+name+`"`, `version="1.0.0+build.7"`, "outcome=success", "sha256="+sha256Hex(archive), "size="+strconv.Itoa(len(archive))) {
			t.Fatalf("no publish audit line with the module, display version, sha256 and size:\n%s", cap.describe())
		}

		refusals := []struct {
			name     string
			upload   func() *httptest.ResponseRecorder
			status   int
			fragment []string
		}{
			{"duplicate in another spelling", func() *httptest.ResponseRecorder {
				return e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, "v1.0.0", moduleArchive(t, "dup"))
			}, http.StatusConflict, []string{"outcome=conflict", `version="1.0.0"`}},
			{"bad version", func() *httptest.ResponseRecorder {
				return e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, "latest", archive)
			}, http.StatusBadRequest, []string{"outcome=refused", `version="latest"`, "status=400"}},
			{"not a module archive", func() *httptest.ResponseRecorder {
				return e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, "2.0.0", []byte("not an archive"))
			}, http.StatusBadRequest, []string{"outcome=refused", "invalid module archive"}},
			{"missing archive", func() *httptest.ResponseRecorder {
				return e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, "2.0.0", nil)
			}, http.StatusBadRequest, []string{"outcome=refused", "missing"}},
			{"no write permission", func() *httptest.ResponseRecorder {
				return e.post(t, tokenReader, e.moduleUploadPath(e.hosted.ID),
					[][2]string{{"namespace", nsAcme}, {"name", modVPC}, {"system", sysAWS}, {"version", "3.0.0"}}, []file{{"archive", "m.tar.gz", archive}})
			}, http.StatusForbidden, []string{"outcome=refused", string(rbac.PermissionTerraformPublish)}},
		}
		for _, tc := range refusals {
			cap.reset()
			rec := tc.upload()
			if rec.Code != tc.status {
				t.Fatalf("%s: %s, want %d", tc.name, describe(rec), tc.status)
			}
			if !cap.has(audit.ActionHostedRefused, tc.fragment...) {
				t.Errorf("%s: no refused audit line with %v:\n%s", tc.name, tc.fragment, cap.describe())
			}
		}

		cap.reset()
		e.ent.licensed.Store(false)
		if rec := e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, "4.0.0", archive); rec.Code != http.StatusForbidden {
			t.Fatalf("lapsed license: %s", describe(rec))
		}
		if !cap.has(audit.ActionHostedRefused, "outcome=refused", "not licensed") {
			t.Errorf("no audit line for the license refusal:\n%s", cap.describe())
		}
		e.ent.licensed.Store(true)

		// A mirror takes no upload and is not audited.
		cap.reset()
		requireStatus(t, e.post(t, tokenOwner, e.moduleUploadPath(e.mirror.ID),
			[][2]string{{"namespace", nsAcme}, {"name", modVPC}, {"system", sysAWS}, {"version", "5.0.0"}}, []file{{"archive", "m.tar.gz", archive}}), http.StatusConflict)
		if len(cap.events) != 0 {
			t.Errorf("a refused upload to a mirror was audited:\n%s", cap.describe())
		}
	})
}

func TestFidelity_ProviderUploadsAreAudited(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		cap := e.withGovernance()
		s := newSigner(t, "release")
		e.registerKey(t, e.hosted.ID, s)
		r := newRelease(t, s, "random", "1.0.0", "linux_amd64", "darwin_arm64")
		e.mustUploadProvider(t, nsAcme, r, "5.0")
		if !cap.has(audit.ActionHostedPublish, `name="acme/random"`, `version="1.0.0"`, "outcome=success", "platforms=2") {
			t.Fatalf("no publish audit line:\n%s", cap.describe())
		}

		// A repeat, an armored signature and a signature by an unknown key are
		// each refused and recorded.
		cap.reset()
		if rec := e.uploadProvider(t, e.hosted.ID, nsAcme, r, "5.0"); rec.Code != http.StatusConflict {
			t.Fatalf("repeat: %s", describe(rec))
		}
		if !cap.has(audit.ActionHostedRefused, "outcome=conflict", `name="acme/random"`) {
			t.Errorf("no audit line for the repeat:\n%s", cap.describe())
		}

		cap.reset()
		armored := newRelease(t, s, "random", "2.0.0", "linux_amd64")
		armored.sig = s.signArmored(t, armored.shasums)
		if rec := e.uploadProvider(t, e.hosted.ID, nsAcme, armored, "5.0"); rec.Code != http.StatusBadRequest {
			t.Fatalf("armored signature: %s", describe(rec))
		}
		if !cap.has(audit.ActionHostedRefused, "outcome=refused", "ASCII-armored") {
			t.Errorf("no audit line for the armored signature:\n%s", cap.describe())
		}

		cap.reset()
		stranger := newRelease(t, newSigner(t, "stranger"), "random", "3.0.0", "linux_amd64")
		if rec := e.uploadProvider(t, e.hosted.ID, nsAcme, stranger, "5.0"); rec.Code != http.StatusBadRequest {
			t.Fatalf("unknown signer: %s", describe(rec))
		}
		if !cap.has(audit.ActionHostedRefused, "outcome=refused", "not made by a key registered") {
			t.Errorf("no audit line for the unknown signer:\n%s", cap.describe())
		}

		cap.reset()
		e.ent.licensed.Store(false)
		if rec := e.uploadProvider(t, e.hosted.ID, nsAcme, newRelease(t, s, "random", "4.0.0", "linux_amd64"), "5.0"); rec.Code != http.StatusForbidden {
			t.Fatalf("lapsed license: %s", describe(rec))
		}
		if !cap.has(audit.ActionHostedRefused, "outcome=refused", "not licensed") {
			t.Errorf("no audit line for the license refusal:\n%s", cap.describe())
		}
	})
}

func TestFidelity_WriteMethodsOnProtocolRoutesAreRefusedAndAudited(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		cap := e.withGovernance()
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.0.0", moduleArchive(t, "one"))
		path := versionsPath(nsAcme, modVPC, sysAWS)

		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
			cap.reset()
			rec := e.request(e.hosted, method, path, tokenOwner)
			if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" {
				t.Fatalf("%s: status = %d, Allow = %q, want 405 with Allow: GET, HEAD", method, rec.Code, rec.Header().Get("Allow"))
			}
			if !strings.Contains(rec.Body.String(), "terraform-modules") || !strings.Contains(rec.Body.String(), `"errors"`) {
				t.Errorf("%s: body = %s, want an errors body that points at the admin upload endpoints", method, rec.Body.String())
			}
			if !cap.has(audit.ActionHostedRefused, "outcome=unsupported", "status=405", method) {
				t.Errorf("%s: no unsupported audit line:\n%s", method, cap.describe())
			}
		}
		// Nothing was deleted by a DELETE.
		if got := listVersions(t, e, e.hosted, nsAcme, modVPC, sysAWS); len(got) != 1 {
			t.Fatalf("versions after the refused writes = %v, want the published one", got)
		}

		// The attempt is attributed, so it needs a token; a mirror is not audited.
		cap.reset()
		requireStatus(t, e.request(e.hosted, http.MethodDelete, path, ""), http.StatusUnauthorized)
		rec := e.request(e.mirror, http.MethodPost, path, tokenOwner)
		requireStatus(t, rec, http.StatusMethodNotAllowed)
		if len(cap.events) != 0 {
			t.Errorf("unauthenticated and mirror attempts were audited:\n%s", cap.describe())
		}
	})
}

func TestFidelity_UnauthorizedReadsCarryAChallenge(t *testing.T) {
	e := newEnv(t)
	rec := e.get(e.hosted, versionsPath(nsAcme, modVPC, sysAWS), "")
	requireStatus(t, rec, http.StatusUnauthorized)
	if got := rec.Header().Get("WWW-Authenticate"); got != `Bearer realm="kurra"` {
		t.Errorf("WWW-Authenticate = %q, want a Bearer challenge", got)
	}
	if !strings.Contains(rec.Body.String(), `"errors"`) {
		t.Errorf("body = %s, want the registry protocols' errors shape", rec.Body.String())
	}
}

// A release published with build metadata is listed as it was published and
// found under every spelling; a second spelling is a duplicate.
func TestFidelity_BuildMetadataIsDisplayedAndNotIdentity(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.2.3+build.9", moduleArchive(t, "one"))
		if got := listVersions(t, e, e.hosted, nsAcme, modVPC, sysAWS); len(got) != 1 || got[0] != "1.2.3+build.9" {
			t.Fatalf("versions = %v, want the published spelling", got)
		}
		for _, spelling := range []string{"1.2.3+build.10", "1.2.3", "v1.2.3"} {
			rec := e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, spelling, moduleArchive(t, spelling))
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "build metadata") {
				t.Errorf("%s: %s, want a 409 that explains build metadata is ignored", spelling, describe(rec))
			}
		}
		requireStatus(t, e.get(e.hosted, downloadPath(nsAcme, modVPC, sysAWS, "1.2.3+build.9"), tokenOwner), http.StatusNoContent)
		requireStatus(t, e.get(e.hosted, downloadPath(nsAcme, modVPC, sysAWS, "1.2.3"), tokenOwner), http.StatusNoContent)
	})
}
