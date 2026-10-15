package ocihosted_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/rbac"
)

// adminDo calls the admin API with a bearer token.
func (s *stack) adminDo(token, action, registryID string, body any) *httptest.ResponseRecorder {
	s.t.Helper()
	return s.adminDoIn(token, s.tenantID, action, registryID, body)
}

func (s *stack) adminDoIn(token, tenantID, action, registryID string, body any) *httptest.ResponseRecorder {
	s.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		s.t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tenants/"+tenantID+"/registries/"+registryID+"/docker-images/"+action, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	s.admin.ServeHTTP(rec, req)
	return rec
}

type adminResult struct {
	Repository string   `json:"repository"`
	State      string   `json:"state"`
	Digests    []string `json:"digests"`
}

func decodeResult(t *testing.T, rec *httptest.ResponseRecorder) adminResult {
	t.Helper()
	var out adminResult
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %q: %v", rec.Body, err)
	}
	return out
}

func TestAdminRemovalRestoreAndPurge(t *testing.T) {
	s := newStack(t)
	img := newImage("v1")
	md := sum(img.manifest)
	if rec := s.push(s.hostA, "member", "team/app", "v1", img); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}

	// Removal by tag takes the manifest and its tag and hides its layers at once.
	rec := s.adminDo("admin", "remove", s.regA.ID, map[string]string{"repository": "team/app", "reference": "v1", "reason": "bad image"})
	if rec.Code != http.StatusOK {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}
	if got := decodeResult(t, rec); got.Repository != "team/app" || got.State != "removed" || len(got.Digests) != 1 || got.Digests[0] != md {
		t.Fatalf("remove result = %+v", got)
	}
	for _, path := range []string{"/v2/team/app/manifests/v1", "/v2/team/app/manifests/" + md, "/v2/team/app/blobs/" + sum(img.layer)} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			if rec := s.do(s.hostA, method, path, "member", nil); rec.Code != http.StatusNotFound {
				t.Fatalf("%s %s after removal = %d", method, path, rec.Code)
			}
		}
	}
	var list struct{ Tags []string }
	_ = json.Unmarshal(s.do(s.hostA, http.MethodGet, "/v2/team/app/tags/list", "member", nil).Body.Bytes(), &list)
	if len(list.Tags) != 0 {
		t.Fatalf("tags after removal = %v", list.Tags)
	}
	// The digest cannot be pushed again, a different image can take the tag.
	if rec := s.push(s.hostA, "member", "team/app", "v1", img); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "DENIED") {
		t.Fatalf("push of a removed image = %d %s", rec.Code, rec.Body)
	}
	if rec := s.push(s.hostA, "member", "team/app", "v1", newImage("v1b")); rec.Code != http.StatusCreated {
		t.Fatalf("push of another image under the tag = %d %s", rec.Code, rec.Body)
	}
	// A purge needs the image removed; restore of a live image is refused.
	if rec := s.adminDo("admin", "restore", s.regA.ID, map[string]string{"repository": "team/app", "digest": sum(newImage("v1b").manifest)}); rec.Code != http.StatusConflict {
		t.Fatalf("restore of a live image = %d %s", rec.Code, rec.Body)
	}

	rec = s.adminDo("admin", "restore", s.regA.ID, map[string]string{"repository": "team/app", "digest": md})
	if rec.Code != http.StatusOK || decodeResult(t, rec).State != "ready" {
		t.Fatalf("restore = %d %s", rec.Code, rec.Body)
	}
	if rec := s.do(s.hostA, http.MethodGet, "/v2/team/app/manifests/"+md, "member", nil); rec.Code != http.StatusOK {
		t.Fatalf("manifest after restore = %d", rec.Code)
	}
	if rec := s.do(s.hostA, http.MethodGet, "/v2/team/app/blobs/"+sum(img.layer), "member", nil); rec.Code != http.StatusOK {
		t.Fatalf("layer after restore = %d", rec.Code)
	}
	// The restore cleared the tombstone, so the image pushes again.
	if rec := s.push(s.hostA, "member", "team/app", "again", img); rec.Code != http.StatusCreated {
		t.Fatalf("push after a restore = %d %s", rec.Code, rec.Body)
	}

	// Purge: only a removed image, for good.
	if rec := s.adminDo("admin", "purge", s.regA.ID, map[string]string{"repository": "team/app", "digest": md}); rec.Code != http.StatusConflict {
		t.Fatalf("purge of a live image = %d %s", rec.Code, rec.Body)
	}
	if rec := s.adminDo("admin", "remove", s.regA.ID, map[string]string{"repository": "team/app", "reference": md}); rec.Code != http.StatusOK {
		t.Fatalf("remove by digest = %d %s", rec.Code, rec.Body)
	}
	rec = s.adminDo("admin", "purge", s.regA.ID, map[string]string{"repository": "team/app", "digest": md})
	if rec.Code != http.StatusOK || decodeResult(t, rec).State != "purged" {
		t.Fatalf("purge = %d %s", rec.Code, rec.Body)
	}
	if rec := s.adminDo("admin", "restore", s.regA.ID, map[string]string{"repository": "team/app", "digest": md}); rec.Code != http.StatusConflict {
		t.Fatalf("restore after a purge = %d %s", rec.Code, rec.Body)
	}
	if rec := s.push(s.hostA, "member", "team/app", "v3", img); rec.Code != http.StatusConflict {
		t.Fatalf("push after a purge = %d %s", rec.Code, rec.Body)
	}
	if rec := s.adminDo("admin", "purge", s.regA.ID, map[string]string{"repository": "team/app", "digest": md}); rec.Code != http.StatusNotFound {
		t.Fatalf("purge of a purged image = %d %s", rec.Code, rec.Body)
	}

	want := map[string]bool{audit.ActionHostedDelete: false, audit.ActionHostedRestore: false, audit.ActionHostedPurge: false}
	for _, a := range s.audit.actions() {
		if _, ok := want[a]; ok {
			want[a] = true
		}
	}
	for a, seen := range want {
		if !seen {
			t.Errorf("no %s audit event; got %v", a, s.audit.actions())
		}
	}
}

func TestAdminRemovalNeedsThePermissionsAndTheTenant(t *testing.T) {
	s := newStack(t)
	img := newImage("v1")
	if rec := s.push(s.hostA, "member", "team/app", "v1", img); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	body := map[string]string{"repository": "team/app", "reference": "v1"}
	for _, action := range []string{"remove", "restore", "purge"} {
		for _, token := range []string{"", "readonly", "member"} {
			rec := s.adminDo(token, action, s.regA.ID, body)
			want := http.StatusForbidden
			if token == "" {
				want = http.StatusUnauthorized
			}
			if rec.Code != want {
				t.Errorf("%s as %q = %d %s, want %d", action, token, rec.Code, rec.Body, want)
			}
		}
		// Another tenant's administrator cannot act on this tenant's registry, by path or by id.
		if rec := s.adminDo("otheradmin", action, s.regA.ID, body); rec.Code != http.StatusForbidden {
			t.Errorf("%s by another tenant's admin = %d %s", action, rec.Code, rec.Body)
		}
		if rec := s.adminDoIn("otheradmin", "00000000-0000-4000-8000-000000000999", action, s.regA.ID, body); rec.Code != http.StatusNotFound {
			t.Errorf("%s through another tenant's path = %d %s", action, rec.Code, rec.Body)
		}
	}
	if rec := s.do(s.hostA, http.MethodGet, "/v2/team/app/manifests/v1", "member", nil); rec.Code != http.StatusOK {
		t.Fatalf("a refused removal removed the image: %d", rec.Code)
	}
	// An image of one registry is not reachable through another.
	if rec := s.adminDo("admin", "remove", s.regB.ID, body); rec.Code != http.StatusNotFound {
		t.Fatalf("remove through another registry = %d %s", rec.Code, rec.Body)
	}
	if rec := s.adminDo("admin", "remove", "not-a-uuid", body); rec.Code != http.StatusNotFound {
		t.Fatalf("remove in an unknown registry = %d %s", rec.Code, rec.Body)
	}
	// oci:delete is what removal needs; restoring stays registries:admin.
	if rec := s.adminDo("deleter", "remove", s.regA.ID, body); rec.Code != http.StatusOK {
		t.Fatalf("remove with %s = %d %s", rbac.PermissionOCIDelete, rec.Code, rec.Body)
	}
	restore := map[string]string{"repository": "team/app", "digest": sum(img.manifest)}
	if rec := s.adminDo("deleter", "restore", s.regA.ID, restore); rec.Code != http.StatusForbidden {
		t.Fatalf("restore with %s = %d %s", rbac.PermissionOCIDelete, rec.Code, rec.Body)
	}
	if rec := s.adminDo("admin", "restore", s.regA.ID, restore); rec.Code != http.StatusOK {
		t.Fatalf("restore = %d %s", rec.Code, rec.Body)
	}
}

func TestAdminRemovalValidatesItsBody(t *testing.T) {
	s := newStack(t)
	for _, c := range []struct {
		name, action string
		body         any
		want         int
	}{
		{"remove with a bad repository", "remove", map[string]string{"repository": "Bad Name"}, http.StatusUnprocessableEntity},
		{"remove with no repository", "remove", map[string]string{}, http.StatusUnprocessableEntity},
		{"remove with a bad reference", "remove", map[string]string{"repository": "app", "reference": "-bad"}, http.StatusUnprocessableEntity},
		{"remove of an unknown repository", "remove", map[string]string{"repository": "ghost"}, http.StatusNotFound},
		{"restore with no digest", "restore", map[string]string{"repository": "app"}, http.StatusUnprocessableEntity},
		{"restore with a tag", "restore", map[string]string{"repository": "app", "digest": "v1"}, http.StatusUnprocessableEntity},
		{"restore of an unknown image", "restore", map[string]string{"repository": "ghost", "digest": sum([]byte("x"))}, http.StatusNotFound},
		{"purge with a bad digest", "purge", map[string]string{"repository": "app", "digest": "sha256:short"}, http.StatusUnprocessableEntity},
		{"purge of nothing", "purge", map[string]string{"repository": "ghost"}, http.StatusNotFound},
		{"not an object", "remove", []string{"x"}, http.StatusBadRequest},
	} {
		t.Run(c.name, func(t *testing.T) {
			if rec := s.adminDo("admin", c.action, s.regA.ID, c.body); rec.Code != c.want {
				t.Fatalf("= %d %s, want %d", rec.Code, rec.Body, c.want)
			}
		})
	}
}

func TestAdminRemovalIsAllowedWithoutALicense(t *testing.T) {
	s := newStack(t)
	img := newImage("v1")
	md := sum(img.manifest)
	if rec := s.push(s.hostA, "member", "team/app", "v1", img); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	s.license.set(false)
	if rec := s.push(s.hostA, "member", "team/app", "v2", newImage("v2")); rec.Code != http.StatusForbidden {
		t.Fatalf("push without a license = %d", rec.Code)
	}
	if rec := s.adminDo("admin", "remove", s.regA.ID, map[string]string{"repository": "team/app"}); rec.Code != http.StatusOK {
		t.Fatalf("remove without a license = %d %s", rec.Code, rec.Body)
	}
	if rec := s.adminDo("admin", "restore", s.regA.ID, map[string]string{"repository": "team/app", "digest": md}); rec.Code != http.StatusOK {
		t.Fatalf("restore without a license = %d %s", rec.Code, rec.Body)
	}
	// Reads keep working under a lapsed license.
	if rec := s.do(s.hostA, http.MethodGet, "/v2/team/app/manifests/v1", "member", nil); rec.Code != http.StatusOK {
		t.Fatalf("read without a license = %d", rec.Code)
	}
	if rec := s.adminDo("admin", "remove", s.regA.ID, map[string]string{"repository": "team/app", "reference": md}); rec.Code != http.StatusOK {
		t.Fatalf("second remove = %d %s", rec.Code, rec.Body)
	}
	if rec := s.adminDo("admin", "purge", s.regA.ID, map[string]string{"repository": "team/app"}); rec.Code != http.StatusOK {
		t.Fatalf("purge without a license = %d %s", rec.Code, rec.Body)
	}
}

func TestProtocolDeleteIsAdminRestorable(t *testing.T) {
	s := newStack(t)
	img := newImage("v1")
	md := sum(img.manifest)
	if rec := s.push(s.hostA, "member", "team/app", "v1", img); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	if rec := s.do(s.hostA, http.MethodDelete, "/v2/team/app/manifests/"+md, "admin", nil); rec.Code != http.StatusAccepted {
		t.Fatalf("DELETE = %d %s", rec.Code, rec.Body)
	}
	if rec := s.do(s.hostA, http.MethodGet, "/v2/team/app/manifests/v1", "member", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("tag after DELETE by digest = %d", rec.Code)
	}
	if rec := s.push(s.hostA, "member", "team/app", "v1", img); rec.Code != http.StatusConflict {
		t.Fatalf("push of a deleted image = %d %s", rec.Code, rec.Body)
	}
	if rec := s.adminDo("admin", "restore", s.regA.ID, map[string]string{"repository": "team/app", "digest": md}); rec.Code != http.StatusOK {
		t.Fatalf("restore = %d %s", rec.Code, rec.Body)
	}
	if rec := s.do(s.hostA, http.MethodGet, "/v2/team/app/manifests/v1", "member", nil); rec.Code != http.StatusOK {
		t.Fatalf("tag after a restore = %d", rec.Code)
	}
	// Deleting only a tag leaves no tombstone: the same tag can point at the image again.
	if rec := s.do(s.hostA, http.MethodDelete, "/v2/team/app/manifests/v1", "admin", nil); rec.Code != http.StatusAccepted {
		t.Fatalf("DELETE by tag = %d", rec.Code)
	}
	if rec := s.push(s.hostA, "member", "team/app", "v1", img); rec.Code != http.StatusCreated {
		t.Fatalf("push after deleting a tag = %d %s", rec.Code, rec.Body)
	}
}

func TestAdminPurgeWorksOnARemovedRegistry(t *testing.T) {
	s := newStack(t)
	img := newImage("v1")
	if rec := s.push(s.hostA, "member", "team/app", "v1", img); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	if rec := s.adminDo("admin", "remove", s.regA.ID, map[string]string{"repository": "team/app"}); rec.Code != http.StatusOK {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}
	if _, err := s.regs.Remove(context.Background(), s.tenantID, s.regA.ID); err != nil {
		t.Fatal(err)
	}
	// A removed registry takes no more removals or restores, but its content can be purged.
	if rec := s.adminDo("admin", "restore", s.regA.ID, map[string]string{"repository": "team/app", "digest": sum(img.manifest)}); rec.Code != http.StatusNotFound {
		t.Fatalf("restore in a removed registry = %d %s", rec.Code, rec.Body)
	}
	if rec := s.adminDo("admin", "purge", s.regA.ID, map[string]string{"repository": "team/app"}); rec.Code != http.StatusOK {
		t.Fatalf("purge in a removed registry = %d %s", rec.Code, rec.Body)
	}
}
