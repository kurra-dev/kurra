package rpmhosted_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kurra-dev/kurra/internal/registries"
)

// A mirror registry proxies its own upstream: repomd.xml is live (never
// cached), every other file is cached under the registry's own storage
// prefix, and the same slug of another tenant is another registry.
func TestMirrorServesItsOwnUpstream(t *testing.T) {
	e := newEnv(t)

	rec := e.getMember("/rpm/" + mirrorSlug + "/repodata/repomd.xml")
	requireStatus(t, rec, http.StatusOK)
	if !bytes.Equal(rec.Body.Bytes(), e.upstreamRepomd) {
		t.Fatalf("repomd.xml = %q", rec.Body.String())
	}
	requireStatus(t, e.getMember("/rpm/"+mirrorSlug+"/repodata/repomd.xml"), http.StatusOK)
	if got := e.upstreamHits.Load(); got != 2 {
		t.Fatalf("upstream requests after two repomd.xml reads = %d, want 2 (live proxy)", got)
	}

	for range 2 {
		rec = e.getMember("/rpm/" + mirrorSlug + "/Packages/up-1.0-1.noarch.rpm")
		requireStatus(t, rec, http.StatusOK)
		if !bytes.Equal(rec.Body.Bytes(), e.upstreamPackage) {
			t.Fatalf("package = %q", rec.Body.String())
		}
	}
	// The first read looks the package's checksum up in the repomd.xml and
	// primary.xml first, then fetches the package; the second is cached.
	if got := e.upstreamHits.Load(); got != 5 {
		t.Fatalf("upstream requests after two package reads = %d, want 5 (two repomd.xml, the checksum lookup's repomd.xml and primary.xml, one package)", got)
	}
	page, err := e.blobs.ListPrefix(context.Background(), registries.StoragePrefix(e.mirror.ID), "", 100)
	if err != nil || len(page.Objects) != 1 {
		t.Fatalf("objects under the mirror's prefix = %v, err %v, want the cached package", page.Objects, err)
	}

	// A file the upstream does not have is not served from anywhere else.
	if rec := e.getMember("/rpm/" + mirrorSlug + "/Packages/missing-1.0-1.noarch.rpm"); rec.Code != http.StatusBadGateway && rec.Code != http.StatusNotFound {
		t.Fatalf("missing upstream file: status = %d", rec.Code)
	}
	// A package is not fetched into the cache to answer a HEAD.
	req := httptest.NewRequest(http.MethodHead, "/rpm/"+mirrorSlug+"/Packages/up-1.0-1.noarch.rpm", nil)
	req.SetBasicAuth("t", tokenMember)
	requireStatus(t, serve(e.router, req), http.StatusMethodNotAllowed)
	// Another tenant has no such registry.
	requireStatus(t, e.get("/rpm/"+mirrorSlug+"/repodata/repomd.xml", tokenOther), http.StatusNotFound)
}

// A mirror attaches the shared credential its registry references on both
// the live and the cached path, and fails closed when it cannot resolve it.
func TestMirrorCredential(t *testing.T) {
	e := newEnv(t)

	rec := e.getMember("/rpm/" + privateMirrorSlug + "/repodata/repomd.xml")
	requireStatus(t, rec, http.StatusOK)
	if !bytes.Equal(rec.Body.Bytes(), e.upstreamRepomd) {
		t.Fatalf("repomd.xml = %q", rec.Body.String())
	}
	rec = e.getMember("/rpm/" + privateMirrorSlug + "/Packages/up-1.0-1.noarch.rpm")
	requireStatus(t, rec, http.StatusOK)
	if !bytes.Equal(rec.Body.Bytes(), e.upstreamPackage) {
		t.Fatalf("package = %q", rec.Body.String())
	}

	// Without the credential store the registry's credential cannot be
	// resolved, and kurra does not fall back to an anonymous fetch.
	hits := e.upstreamHits.Load()
	e.gateway.UpstreamCredentials = nil
	requireStatus(t, e.getMember("/rpm/"+privateMirrorSlug+"/repodata/repomd.xml"), http.StatusBadGateway)
	if got := e.upstreamHits.Load(); got != hits {
		t.Fatalf("an unresolvable credential still sent %d upstream requests", got-hits)
	}
}

// A hosted registry never answers from an upstream: a miss is a 404.
func TestHostedMissNeverReachesAnUpstream(t *testing.T) {
	e := newEnv(t)
	requireStatus(t, e.getMember("/rpm/corp/Packages/up-1.0-1.noarch.rpm"), http.StatusNotFound)
	if got := e.upstreamHits.Load(); got != 0 {
		t.Fatalf("upstream requests = %d, want 0", got)
	}
}
