package cache

import (
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

// A hosted file and a mirrored one of the same name are judged on different
// terms, so they never share a cached verdict; the flag does not change where
// either is stored.
func TestBlocklistCacheKey_SeparatesHostedFromMirrored(t *testing.T) {
	mirrored := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Path: "left-pad-1.3.0.tgz"}
	hosted := mirrored
	hosted.Hosted = true

	if blocklistCacheKey("t1", mirrored) == blocklistCacheKey("t1", hosted) {
		t.Fatal("hosted and mirrored artifacts share a verdict cache key")
	}
	if mirrored.CacheKey() != hosted.CacheKey() {
		t.Fatal("the Hosted flag must not change the storage key")
	}
}
