package api

import (
	"context"
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// digestBlocklist blocks one manifest by its digest, and keeps the paths it
// was asked about.
type digestBlocklist struct {
	digest string
	asked  []registry.Artifact
}

func (b *digestBlocklist) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	b.asked = append(b.asked, art)
	if b.digest != "" && art.Path == "manifests/"+b.digest {
		return policy.Verdict{Decision: policy.Block, Reasons: []string{"blocked"}}, nil
	}
	return policy.Verdict{Decision: policy.Allow}, nil
}

func (e *cosignMirrorEnv) head(path string) int {
	req := ociGet(path, "kurra_test")
	req.Method = http.MethodHead
	req.Host = "gcr.registry.test"
	return serveOCIHost(e.deps, e.reg, req).Code
}

// A client that pulls an image by tag never asks for its manifest by digest, so
// a manifest blocked by digest is refused under a tag that names it as well.
func TestOCIMirror_AManifestBlockedByDigestIsRefusedByTag(t *testing.T) {
	const byTag = "/v2/distroless/static/manifests/unsigned"
	env := newCosignMirrorEnv(t)
	blocklist := &digestBlocklist{}
	env.deps.Gateway.Blocklist = blocklist
	if rec := env.get(byTag); rec.Code != http.StatusOK {
		t.Fatalf("before the block: status %d, want 200", rec.Code)
	}
	if n := len(blocklist.asked); n != 2 || blocklist.asked[1].Path != "manifests/"+cosignChildDigest || blocklist.asked[1].Version != "" {
		t.Fatalf("the blocklist was asked about %+v, want the tag, then the manifest as a pull by digest names it", blocklist.asked)
	}

	// Now the copy held is only confirmed by the upstream.
	blocklist.digest = cosignChildDigest
	if rec := env.get("/v2/distroless/static/manifests/" + cosignChildDigest); rec.Code != http.StatusUnavailableForLegalReasons {
		t.Fatalf("by digest: status %d, want 451", rec.Code)
	}
	env.up.sent()
	rec := env.get(byTag)
	if rec.Code != http.StatusUnavailableForLegalReasons || rec.Header().Get("Docker-Content-Digest") != "" {
		t.Errorf("by a confirmed tag: status %d, digest %q, want 451 and none", rec.Code, rec.Header().Get("Docker-Content-Digest"))
	}
	if sent := env.up.sent(); len(sent) != 1 || sent[0] != "HEAD manifests/unsigned" {
		t.Errorf("the upstream was sent %v, want one HEAD of the tag", sent)
	}
	if code := env.head(byTag); code != http.StatusUnavailableForLegalReasons {
		t.Errorf("HEAD by tag: status %d, want 451", code)
	}
	if rec := env.get("/v2/distroless/static/manifests/latest"); rec.Code != http.StatusOK {
		t.Errorf("another manifest by tag: status %d, want 200", rec.Code)
	}

	// The upstream is down, and the copy held is all there is.
	env.up.srv.Close()
	if rec := env.get(byTag); rec.Code != http.StatusUnavailableForLegalReasons {
		t.Errorf("by tag from a stale copy: status %d, want 451", rec.Code)
	}

	// Nothing was held before.
	fresh := newCosignMirrorEnv(t)
	fresh.deps.Gateway.Blocklist = &digestBlocklist{digest: cosignChildDigest}
	if code := fresh.head(byTag); code != http.StatusUnavailableForLegalReasons {
		t.Errorf("a first HEAD by tag: status %d, want 451", code)
	}
	if rec := fresh.get(byTag); rec.Code != http.StatusUnavailableForLegalReasons {
		t.Errorf("a first pull by tag: status %d, want 451", rec.Code)
	}
}
