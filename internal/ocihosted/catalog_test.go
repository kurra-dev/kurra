package ocihosted_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ociregistry"
)

const catalogEcosystem = "docker-published"

// tagRow returns the catalog row of a tag of the repository, if it has one.
func (s *stack) tagRow(repo, tag string) (catalog.Record, bool) {
	s.t.Helper()
	rec, err := s.catalog.Get(context.Background(), s.tenantID, catalogEcosystem, repo, tag, "manifests/"+tag)
	if err != nil {
		return catalog.Record{}, false
	}
	return rec, true
}

func (s *stack) wantRow(repo, tag string, img image) {
	s.t.Helper()
	row, ok := s.tagRow(repo, tag)
	if !ok {
		s.t.Fatalf("%s:%s has no catalog row", repo, tag)
	}
	if want := strings.TrimPrefix(sum(img.manifest), "sha256:"); row.SHA256 != want {
		s.t.Fatalf("%s:%s row holds %s, want the manifest %s", repo, tag, row.SHA256, want)
	}
}

func (s *stack) wantNoRow(repo, tag string) {
	s.t.Helper()
	if _, ok := s.tagRow(repo, tag); ok {
		s.t.Fatalf("%s:%s is still listed", repo, tag)
	}
}

// Each tag of a pushed image is listed under the repository, with the manifest
// it points at; a push by digest alone is not a tag and is not listed.
func TestCatalog_EachTagIsListed(t *testing.T) {
	s := newStack(t)
	img := newImage("v1")
	if rec := s.push(s.hostA, "member", "team/app", "v1", img); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	if rec := s.do(s.hostA, http.MethodPut, "/v2/team/app/manifests/latest", "member", img.manifest, "Content-Type", ociregistry.MediaTypeOCIManifest); rec.Code != http.StatusCreated {
		t.Fatalf("second tag = %d %s", rec.Code, rec.Body)
	}
	s.wantRow("team/app", "v1", img)
	s.wantRow("team/app", "latest", img)

	byDigest := newImage("untagged")
	for _, blob := range [][]byte{byDigest.layer, byDigest.config} {
		start := s.do(s.hostA, http.MethodPost, "/v2/team/other/blobs/uploads/", "member", nil)
		s.do(s.hostA, http.MethodPut, start.Header().Get("Location")+"?digest="+sum(blob), "member", blob)
	}
	if rec := s.do(s.hostA, http.MethodPut, "/v2/team/other/manifests/"+sum(byDigest.manifest), "member", byDigest.manifest, "Content-Type", ociregistry.MediaTypeOCIManifest); rec.Code != http.StatusCreated {
		t.Fatalf("push by digest = %d %s", rec.Code, rec.Body)
	}
	page, err := s.catalog.ListPackages(context.Background(), s.tenantID, catalog.ListFilter{Ecosystem: catalogEcosystem, Name: "team/other"})
	if err != nil || len(page.Records) != 0 {
		t.Fatalf("an untagged image is listed: %+v, %v", page, err)
	}
}

// Moving a tag to another image updates its row; deleting it drops the row and
// leaves the repository's other tags.
func TestCatalog_ATagMovesAndIsDeleted(t *testing.T) {
	s := newStack(t)
	first, second := newImage("v1"), newImage("v2")
	if rec := s.push(s.hostA, "member", "team/app", "stable", first); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	if rec := s.push(s.hostA, "member", "team/app", "keep", first); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	if rec := s.push(s.hostA, "member", "team/app", "stable", second); rec.Code != http.StatusCreated {
		t.Fatalf("move = %d %s", rec.Code, rec.Body)
	}
	s.wantRow("team/app", "stable", second)
	s.wantRow("team/app", "keep", first)

	if rec := s.do(s.hostA, http.MethodDelete, "/v2/team/app/manifests/stable", "admin", nil); rec.Code != http.StatusAccepted {
		t.Fatalf("delete tag = %d %s", rec.Code, rec.Body)
	}
	s.wantNoRow("team/app", "stable")
	s.wantRow("team/app", "keep", first)
}

// Removing an image drops the rows of every tag that pointed at it, and
// restoring it brings them back.
func TestCatalog_FollowsRemovalAndRestore(t *testing.T) {
	s := newStack(t)
	img, other := newImage("v1"), newImage("v2")
	for tag, i := range map[string]image{"v1": img, "alias": img, "v2": other} {
		if rec := s.push(s.hostA, "member", "team/app", tag, i); rec.Code != http.StatusCreated {
			t.Fatalf("push %s = %d %s", tag, rec.Code, rec.Body)
		}
	}

	if rec := s.adminDo("admin", "remove", s.regA.ID, map[string]string{"repository": "team/app", "reference": "v1"}); rec.Code != http.StatusOK {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}
	s.wantNoRow("team/app", "v1")
	s.wantNoRow("team/app", "alias")
	s.wantRow("team/app", "v2", other)

	if rec := s.adminDo("admin", "restore", s.regA.ID, map[string]string{"repository": "team/app", "digest": sum(img.manifest)}); rec.Code != http.StatusOK {
		t.Fatalf("restore = %d %s", rec.Code, rec.Body)
	}
	s.wantRow("team/app", "v1", img)
	s.wantRow("team/app", "alias", img)
	s.wantRow("team/app", "v2", other)
}

// Deleting an image by digest through the registry API drops its tag rows too.
func TestCatalog_ADigestDeleteDropsTheTagRows(t *testing.T) {
	s := newStack(t)
	img := newImage("v1")
	if rec := s.push(s.hostA, "member", "team/app", "v1", img); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	if rec := s.do(s.hostA, http.MethodDelete, "/v2/team/app/manifests/"+sum(img.manifest), "admin", nil); rec.Code != http.StatusAccepted {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body)
	}
	s.wantNoRow("team/app", "v1")
}
