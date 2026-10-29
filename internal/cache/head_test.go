package cache

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

// headAdapter answers HEAD with size, or with err when set, and counts the
// requests.
type headAdapter struct {
	registry.Adapter
	size  int64
	err   error
	heads atomic.Int32
}

func (h *headAdapter) Head(context.Context, registry.Artifact, *registry.Credential) (registry.Head, error) {
	h.heads.Add(1)
	if h.err != nil {
		return registry.Head{}, h.err
	}
	return registry.Head{ContentLength: h.size}, nil
}

// verifiedHeadAdapter is a headAdapter whose files a policy can judge.
type verifiedHeadAdapter struct{ *headAdapter }

func (verifiedHeadAdapter) VerifiesContent(registry.Artifact) bool { return true }
func (verifiedHeadAdapter) VerificationScheme() string             { return registry.SchemeSignature }
func (verifiedHeadAdapter) VerifyContent(context.Context, registry.Artifact, registry.ContentFile) registry.Verification {
	return registry.Verification{State: registry.VerificationVerified}
}

// lookupSignatureChecker reads the record when on, as a policy in force does,
// and decides without it when off.
type lookupSignatureChecker struct{ on bool }

func (c lookupSignatureChecker) CheckSignature(ctx context.Context, _ auth.Principal, _ registry.Artifact, lookup SignatureLookup) (SignatureVerdict, error) {
	if !c.on {
		return SignatureVerdict{}, nil
	}
	if _, ok, _ := lookup.Stored(ctx); !ok {
		lookup.Verify(ctx)
	}
	return SignatureVerdict{Blocked: true, Reason: "no record"}, nil
}

var headArtifact = registry.Artifact{Ecosystem: "maven", Name: "org.acme:lib", Version: "1.0", Path: "org/acme/lib/1.0/lib-1.0.jar", RegistryID: "reg-1"}

// An uncached file is answered from one upstream HEAD: nothing is fetched or
// stored.
func TestHeadUpstream_AsksTheUpstreamOnly(t *testing.T) {
	fake := &fakeAdapter{name: "maven", body: "jar"}
	adapter := &headAdapter{Adapter: fake, size: 1234}
	store := memstore.New()
	gw := robustnessGateway(t, store, adapter)

	head, err := gw.HeadUpstream(context.Background(), robustnessPrincipal, headArtifact, adapter)
	if err != nil || head.ContentLength != 1234 {
		t.Fatalf("head = %+v, err = %v", head, err)
	}
	if adapter.heads.Load() != 1 || fake.calls != 0 || store.Len() != 0 {
		t.Fatalf("heads = %d, fetches = %d, stored = %d; want one HEAD and nothing else", adapter.heads.Load(), fake.calls, store.Len())
	}
}

// An upstream status is returned as it is, so the caller answers it as a GET
// would.
func TestHeadUpstream_ReturnsTheUpstreamStatus(t *testing.T) {
	adapter := &headAdapter{Adapter: &fakeAdapter{name: "maven"}, err: &registry.ErrUpstreamStatus{Artifact: headArtifact, StatusCode: http.StatusNotFound}}
	gw := robustnessGateway(t, memstore.New(), adapter)
	_, err := gw.HeadUpstream(context.Background(), robustnessPrincipal, headArtifact, adapter)
	var st *registry.ErrUpstreamStatus
	if !errors.As(err, &st) || st.StatusCode != http.StatusNotFound {
		t.Fatalf("err = %v, want the upstream's 404", err)
	}
}

// What cannot answer HEAD is fetched instead.
func TestHeadUpstream_NeedsFetchWithoutHead(t *testing.T) {
	gw := robustnessGateway(t, memstore.New(), nil)
	plain := &fakeAdapter{name: "maven"}
	if _, err := gw.HeadUpstream(context.Background(), robustnessPrincipal, headArtifact, plain); !errors.Is(err, ErrHeadNeedsFetch) {
		t.Fatalf("adapter without HEAD: err = %v", err)
	}
	refusing := &headAdapter{Adapter: plain, err: registry.ErrHeadUnsupported}
	if _, err := gw.HeadUpstream(context.Background(), robustnessPrincipal, headArtifact, refusing); !errors.Is(err, ErrHeadNeedsFetch) {
		t.Fatalf("upstream without HEAD: err = %v", err)
	}
}

// A signature policy in force judges the file's bytes, which a HEAD does not
// have: the file is fetched instead, and the upstream is not asked first. A
// policy that is off leaves the HEAD to the upstream.
func TestHeadUpstream_PolicyInForceNeedsFetch(t *testing.T) {
	for _, on := range []bool{false, true} {
		adapter := verifiedHeadAdapter{&headAdapter{Adapter: &fakeAdapter{name: "maven"}, size: 1}}
		gw := robustnessGateway(t, memstore.New(), adapter)
		gw.Signatures = signature.New(nil)
		gw.Signature = lookupSignatureChecker{on: on}
		_, err := gw.HeadUpstream(context.Background(), robustnessPrincipal, headArtifact, adapter)
		switch {
		case on && (!errors.Is(err, ErrHeadNeedsFetch) || adapter.heads.Load() != 0):
			t.Fatalf("policy on: err = %v, heads = %d; want ErrHeadNeedsFetch before any HEAD", err, adapter.heads.Load())
		case !on && (err != nil || adapter.heads.Load() != 1):
			t.Fatalf("policy off: err = %v, heads = %d; want one HEAD", err, adapter.heads.Load())
		}
	}
}
