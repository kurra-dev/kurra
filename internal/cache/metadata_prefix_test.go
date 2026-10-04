package cache

import (
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
)

// CachedMetadataUnder lists only the calling tenant's documents under the
// prefix, with their path relative to it, and honours the limit.
func TestCachedMetadataUnder_ScopesToTenantAndPrefix(t *testing.T) {
	gw := New(nil, nil)
	gw.metaCache.set("t1:apt/reg1/dists/stable/InRelease", cachedMetadata{body: []byte("a")})
	gw.metaCache.set("t1:apt/reg1/dists/stable/main/binary-amd64/Packages", cachedMetadata{body: []byte("b")})
	gw.metaCache.set("t1:apt/reg2/dists/stable/InRelease", cachedMetadata{body: []byte("c")})
	gw.metaCache.set("t2:apt/reg1/dists/stable/InRelease", cachedMetadata{body: []byte("d")})

	docs := gw.CachedMetadataUnder(auth.Principal{TenantID: "t1"}, "apt/reg1/", 10)
	if len(docs) != 2 || docs[0].Path != "dists/stable/InRelease" || string(docs[0].Body) != "a" ||
		docs[1].Path != "dists/stable/main/binary-amd64/Packages" || string(docs[1].Body) != "b" {
		t.Fatalf("docs = %+v", docs)
	}
	if got := gw.CachedMetadataUnder(auth.Principal{TenantID: "t1"}, "apt/reg1/", 1); len(got) != 1 {
		t.Fatalf("limit 1 returned %d documents", len(got))
	}
	if got := gw.CachedMetadataUnder(auth.Principal{TenantID: "t3"}, "apt/reg1/", 10); len(got) != 0 {
		t.Fatalf("another tenant sees %+v", got)
	}
}
