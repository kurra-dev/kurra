package cache

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
)

// tagUpstream is a registry.TagAdapter whose tags name manifests: a HEAD
// answers a tag's digest, unless the upstream sends none, and a GET its
// manifest.
type tagUpstream struct {
	fakeAdapter
	mu          sync.Mutex
	manifests   map[string]string // tag to manifest
	noDigest    bool
	heads, gets atomic.Int32
	etags       []string
}

func newTagUpstream() *tagUpstream {
	return &tagUpstream{fakeAdapter: fakeAdapter{name: "docker"}, manifests: map[string]string{"latest": "manifest-1"}}
}

func (u *tagUpstream) tagOf(art registry.Artifact) string {
	return strings.TrimPrefix(art.Path, "manifests/")
}

func (u *tagUpstream) IsTag(art registry.Artifact) bool {
	ref, ok := strings.CutPrefix(art.Path, "manifests/")
	return ok && !strings.Contains(ref, ":")
}

func (u *tagUpstream) ByDigest(art registry.Artifact, digest string) registry.Artifact {
	art.Path = "manifests/" + digest
	return art
}

func (u *tagUpstream) ResolveTag(_ context.Context, art registry.Artifact, _ *registry.Credential) (string, int64, error) {
	u.heads.Add(1)
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.noDigest {
		return "", -1, nil
	}
	m := u.manifests[u.tagOf(art)]
	return sha256Of([]byte(m)), int64(len(m)), nil
}

func (u *tagUpstream) FetchMetadata(_ context.Context, art registry.Artifact, _ *registry.Credential, etag string) (registry.MetadataResult, error) {
	u.gets.Add(1)
	u.mu.Lock()
	defer u.mu.Unlock()
	u.etags = append(u.etags, etag)
	m := u.manifests[u.tagOf(art)]
	return registry.MetadataResult{StatusCode: http.StatusOK, Body: []byte(m), ETag: `"` + m + `"`}, nil
}

func (u *tagUpstream) retag(tag, manifest string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.manifests[tag] = manifest
}

func (u *tagUpstream) counts() (heads, gets int32) { return u.heads.Load(), u.gets.Load() }

var tagArtifact = registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "manifests/latest", RegistryID: "reg"}

func readTag(t *testing.T, gw *Gateway, u *tagUpstream, fetch func(*Gateway) func(context.Context, auth.Principal, registry.Artifact, registry.Adapter) (MetadataResponse, error)) MetadataResponse {
	t.Helper()
	res, err := fetch(gw)(context.Background(), freshPrincipal, tagArtifact, u)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func throttledFetch(gw *Gateway) func(context.Context, auth.Principal, registry.Artifact, registry.Adapter) (MetadataResponse, error) {
	return gw.FetchMetadataLiveThrottled
}

// A tag held in memory and past its freshness is revalidated with one HEAD and
// no GET while its digest is unchanged, in the foreground and when asked
// directly to revalidate.
func TestFetchMetadataLive_ATagIsRevalidatedWithAHead(t *testing.T) {
	gw, _ := freshGateway(t, 0, 0)
	u := newTagUpstream()
	if res := readTag(t, gw, u, throttledFetch); string(res.Body) != "manifest-1" || res.Confirmed {
		t.Fatalf("first read = %q confirmed=%v", res.Body, res.Confirmed)
	}
	res := readTag(t, gw, u, throttledFetch)
	if heads, gets := u.counts(); heads != 1 || gets != 1 {
		t.Fatalf("after a revalidation: %d HEADs, %d GETs; want 1 and 1", heads, gets)
	}
	if string(res.Body) != "manifest-1" || !res.Confirmed {
		t.Fatalf("revalidated read = %q confirmed=%v, want the held manifest, confirmed", res.Body, res.Confirmed)
	}
	if _, err := gw.fetchMetadataRevalidated(context.Background(), freshPrincipal, tagArtifact, u); err != nil {
		t.Fatal(err)
	}
	if heads, gets := u.counts(); heads != 2 || gets != 1 {
		t.Fatalf("after fetchMetadataRevalidated: %d HEADs, %d GETs; want 2 and 1", heads, gets)
	}
}

// A copy served while it revalidates in the background is revalidated with a
// HEAD too.
func TestFetchMetadataLive_ABackgroundRevalidationOfATagIsAHead(t *testing.T) {
	gw, group := freshGateway(t, time.Minute, time.Minute)
	u := newTagUpstream()
	readTag(t, gw, u, throttledFetch)
	key := freshPrincipal.TenantID + ":" + tagArtifact.CacheKey()
	c, _ := gw.metaCache.get(key)
	c.fetchedAt = time.Now().Add(-90 * time.Second)
	gw.metaCache.set(key, c)
	if res := readTag(t, gw, u, throttledFetch); res.Source != MetadataRevalidating {
		t.Fatalf("source %v, want the copy served while it revalidates", res.Source)
	}
	waitIdle(t, group)
	if heads, gets := u.counts(); heads != 1 || gets != 1 {
		t.Fatalf("%d HEADs, %d GETs; want 1 and 1", heads, gets)
	}
}

// A tag moved to a manifest this tenant holds by digest is served from
// storage; one moved to a manifest it does not hold is fetched, without a
// condition.
func TestFetchMetadataLive_AMovedTagIsServedFromTheDigestHeld(t *testing.T) {
	gw, _ := freshGateway(t, 0, 0)
	u := newTagUpstream()
	readTag(t, gw, u, throttledFetch)

	held := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "manifests/" + sha256Of([]byte("manifest-2")), RegistryID: "reg"}
	if err := gw.PopulateFromBytes(context.Background(), freshPrincipal, held, []byte("manifest-2")); err != nil {
		t.Fatal(err)
	}
	u.retag("latest", "manifest-2")
	if res := readTag(t, gw, u, throttledFetch); string(res.Body) != "manifest-2" || !res.Confirmed {
		t.Fatalf("moved to a held manifest: %q confirmed=%v", res.Body, res.Confirmed)
	}
	if heads, gets := u.counts(); heads != 1 || gets != 1 {
		t.Fatalf("%d HEADs, %d GETs; want 1 and 1", heads, gets)
	}

	u.retag("latest", "manifest-3")
	if res := readTag(t, gw, u, throttledFetch); string(res.Body) != "manifest-3" || res.Confirmed {
		t.Fatalf("moved to a manifest not held: %q confirmed=%v", res.Body, res.Confirmed)
	}
	if heads, gets := u.counts(); heads != 2 || gets != 2 {
		t.Fatalf("%d HEADs, %d GETs; want 2 and 2", heads, gets)
	}
	if last := u.etags[len(u.etags)-1]; last != "" {
		t.Fatalf("the GET after a HEAD was conditional on %q", last)
	}
}

// Without a digest from the HEAD, the tag is fetched.
func TestFetchMetadataLive_ATagWithNoDigestIsFetched(t *testing.T) {
	gw, _ := freshGateway(t, 0, 0)
	u := newTagUpstream()
	readTag(t, gw, u, throttledFetch)
	u.noDigest = true
	if res := readTag(t, gw, u, throttledFetch); string(res.Body) != "manifest-1" || res.Confirmed {
		t.Fatalf("read = %q confirmed=%v", res.Body, res.Confirmed)
	}
	if heads, gets := u.counts(); heads != 1 || gets != 2 {
		t.Fatalf("%d HEADs, %d GETs; want 1 and 2", heads, gets)
	}
}

// A client's HEAD of a tag with nothing in memory resolves the tag, and is
// answered from the manifest held by digest without fetching it.
func TestFetchMetadataLiveHead_AnswersFromTheDigestHeld(t *testing.T) {
	gw, _ := freshGateway(t, 0, 0)
	u := newTagUpstream()
	held := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "manifests/" + sha256Of([]byte("manifest-1")), RegistryID: "reg"}
	if err := gw.PopulateFromBytes(context.Background(), freshPrincipal, held, []byte("manifest-1")); err != nil {
		t.Fatal(err)
	}
	res := readTag(t, gw, u, func(gw *Gateway) func(context.Context, auth.Principal, registry.Artifact, registry.Adapter) (MetadataResponse, error) {
		return gw.FetchMetadataLiveHead
	})
	if !bytes.Equal(res.Body, []byte("manifest-1")) || !res.Confirmed {
		t.Fatalf("HEAD read = %q confirmed=%v", res.Body, res.Confirmed)
	}
	if heads, gets := u.counts(); heads != 1 || gets != 0 {
		t.Fatalf("%d HEADs, %d GETs; want 1 and 0", heads, gets)
	}
}
