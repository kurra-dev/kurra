package ocihosted_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/ociimage"
)

func (s *stack) tagNames(repo string, filter ociimage.TagListFilter) (names []string, page ociimage.TagPage) {
	s.t.Helper()
	page, err := s.images.ListTags(context.Background(), s.tenantID, "docker", repo, filter)
	if err != nil {
		s.t.Fatalf("ListTags: %v", err)
	}
	for _, tag := range page.Records {
		names = append(names, tag.Tag)
	}
	return names, page
}

// The tags, manifest and config of a hosted image are read from the registry,
// newest tag first, and only while the image is live.
func TestImages_AreReadFromTheRegistry(t *testing.T) {
	s := newStack(t)
	ctx := context.Background()
	img := newImage("v1")
	for _, tag := range []string{"v1", "v2", "v3"} {
		if rec := s.push(s.hostA, "member", "team/app", tag, img); rec.Code != http.StatusCreated {
			t.Fatalf("push %s = %d %s", tag, rec.Code, rec.Body)
		}
	}

	names, page := s.tagNames("team/app", ociimage.TagListFilter{})
	if len(names) != 3 || names[0] != "v3" || names[2] != "v1" || page.Records[0].ManifestDigest != sum(img.manifest) {
		t.Fatalf("tags = %v %+v", names, page.Records)
	}
	tags, err := s.images.TagsOf(ctx, s.tenantID, "docker", "team/app", sum(img.manifest))
	if err != nil || len(tags) != 3 {
		t.Fatalf("TagsOf = %v, %v", tags, err)
	}

	body, found, err := s.images.ManifestBody(ctx, s.tenantID, "docker", "team/app", sum(img.manifest))
	if err != nil || !found || string(body) != string(img.manifest) {
		t.Fatalf("ManifestBody = %q, %v, %v", body, found, err)
	}
	cfg, found, err := s.images.BlobBody(ctx, s.tenantID, "docker", "team/app", sum(img.config), 1<<20)
	if err != nil || !found || string(cfg) != string(img.config) {
		t.Fatalf("BlobBody = %q, %v, %v", cfg, found, err)
	}
	if _, found, _ := s.images.BlobBody(ctx, s.tenantID, "docker", "team/app", sum(img.config), 4); found {
		t.Fatal("a blob longer than the limit was returned")
	}
	// Another repository, ecosystem or tenant holds nothing of it.
	if _, found, _ := s.images.ManifestBody(ctx, s.tenantID, "docker", "team/other", sum(img.manifest)); found {
		t.Fatal("the manifest was found in another repository")
	}
	if _, found, _ := s.images.ManifestBody(ctx, s.tenantID, "helm", "team/app", sum(img.manifest)); found {
		t.Fatal("the manifest was found as a chart")
	}
	if names, _ := s.tagNames("team/app", ociimage.TagListFilter{}); len(names) != 3 {
		t.Fatal("tags changed")
	}
}

func TestImages_TagsPage(t *testing.T) {
	s := newStack(t)
	img := newImage("v1")
	for _, tag := range []string{"a", "b", "c"} {
		if rec := s.push(s.hostA, "member", "team/app", tag, img); rec.Code != http.StatusCreated {
			t.Fatalf("push %s = %d %s", tag, rec.Code, rec.Body)
		}
	}
	first, page := s.tagNames("team/app", ociimage.TagListFilter{Limit: 2})
	if len(first) != 2 || !page.HasMore || page.NextCursor == "" {
		t.Fatalf("first page = %v %+v", first, page)
	}
	rest, page := s.tagNames("team/app", ociimage.TagListFilter{Limit: 2, Cursor: page.NextCursor})
	if len(rest) != 1 || page.HasMore {
		t.Fatalf("second page = %v %+v", rest, page)
	}
	seen := map[string]bool{}
	for _, n := range append(first, rest...) {
		seen[n] = true
	}
	if len(seen) != 3 {
		t.Fatalf("pages overlap or miss a tag: %v %v", first, rest)
	}
}

// A removed image has no tags and no manifest, and a restored one has them
// again.
func TestImages_FollowRemovalAndRestore(t *testing.T) {
	s := newStack(t)
	ctx := context.Background()
	img := newImage("v1")
	if rec := s.push(s.hostA, "member", "team/app", "v1", img); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	if rec := s.adminDo("admin", "remove", s.regA.ID, map[string]string{"repository": "team/app", "reference": "v1"}); rec.Code != http.StatusOK {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}
	if names, _ := s.tagNames("team/app", ociimage.TagListFilter{}); len(names) != 0 {
		t.Fatalf("a removed image has tags %v", names)
	}
	if _, found, _ := s.images.ManifestBody(ctx, s.tenantID, "docker", "team/app", sum(img.manifest)); found {
		t.Fatal("a removed manifest was found")
	}
	if _, found, _ := s.images.BlobBody(ctx, s.tenantID, "docker", "team/app", sum(img.config), 1<<20); found {
		t.Fatal("a removed image's config was found")
	}

	if rec := s.adminDo("admin", "restore", s.regA.ID, map[string]string{"repository": "team/app", "digest": sum(img.manifest)}); rec.Code != http.StatusOK {
		t.Fatalf("restore = %d %s", rec.Code, rec.Body)
	}
	if names, _ := s.tagNames("team/app", ociimage.TagListFilter{}); len(names) != 1 {
		t.Fatalf("a restored image has tags %v", names)
	}
	if _, found, _ := s.images.ManifestBody(ctx, s.tenantID, "docker", "team/app", sum(img.manifest)); !found {
		t.Fatal("a restored manifest was not found")
	}
}
