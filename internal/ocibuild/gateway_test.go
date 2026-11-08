package ocibuild

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/ocimirror"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

type registryMap map[string]registries.Registry

func (m registryMap) Get(_ context.Context, tenantID, id string) (registries.Registry, error) {
	reg, ok := m[tenantID+"/"+id]
	if !ok {
		return registries.Registry{}, registries.ErrNotFound
	}
	return reg, nil
}

type tenantsWithOrg struct{}

func (tenantsWithOrg) GetTenant(_ context.Context, id string) (tenancy.Tenant, error) {
	return tenancy.Tenant{ID: id, OrganizationID: "o1"}, nil
}

type credentials map[string]string

func (c credentials) Resolve(_ context.Context, _, id string) (upstreamcred.Resolved, error) {
	secret, ok := c[id]
	if !ok {
		return upstreamcred.Resolved{}, errors.New("credential not found")
	}
	return upstreamcred.Resolved{Credential: upstreamcred.Credential{ID: id, Scheme: "bearer"}, Secret: secret}, nil
}

// upstreamRegistry serves content by path under /v2/<repo>/ to a caller with
// the mirror's credential, and counts what it was asked for.
type upstreamRegistry struct {
	mu       sync.Mutex
	content  map[string][]byte
	requests []string
	status   int
}

func (u *upstreamRegistry) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer mirror-secret" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/v2/library/nginx/")
	u.requests = append(u.requests, path)
	if u.status != 0 {
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(u.status)
		return
	}
	b, ok := u.content[path]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if strings.HasPrefix(path, "manifests/") {
		w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
		w.Header().Set("Docker-Content-Digest", strings.TrimPrefix(path, "manifests/"))
	}
	_, _ = w.Write(b)
}

func (u *upstreamRegistry) seen() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.requests...)
}

func gatewaySource(t *testing.T, up *upstreamRegistry) (*GatewaySource, ocimirror.Mirror) {
	t.Helper()
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	gateway := cache.New(storagetest.Shared{Store: memstore.New()})
	gateway.UpstreamCredentials = credentials{"c1": "mirror-secret"}
	reg := registries.Registry{
		ID: "r1", TenantID: "t1", Ecosystem: ecosystem.Docker, Kind: registries.KindMirror, State: registries.StateActive,
		UpstreamURL: srv.URL, UpstreamCredentialID: "c1",
	}
	src := &GatewaySource{Gateway: gateway, Registries: registryMap{"t1/r1": reg}, Tenants: tenantsWithOrg{}, Client: srv.Client()}
	m, err := src.Mirror(context.Background(), nginxKey)
	if err != nil {
		t.Fatalf("Mirror: %v", err)
	}
	if m.Host != u.Host || m.CredentialID != "c1" {
		t.Fatalf("mirror = %+v", m)
	}
	return src, m
}

func TestGatewaySource_Mirror(t *testing.T) {
	src := &GatewaySource{Registries: registryMap{
		"t1/hosted":  {ID: "hosted", TenantID: "t1", Ecosystem: ecosystem.Docker, Kind: registries.KindHosted, State: registries.StateActive},
		"t1/helm":    {ID: "helm", TenantID: "t1", Ecosystem: ecosystem.Helm, Kind: registries.KindMirror, State: registries.StateActive, UpstreamURL: "https://ghcr.io"},
		"t1/removed": {ID: "removed", TenantID: "t1", Ecosystem: ecosystem.Docker, Kind: registries.KindMirror, State: registries.StateRemoved, UpstreamURL: "https://ghcr.io"},
		"t2/r1":      {ID: "r1", TenantID: "t2", Ecosystem: ecosystem.Docker, Kind: registries.KindMirror, State: registries.StateActive, UpstreamURL: "https://ghcr.io"},
	}}
	for _, id := range []string{"hosted", "helm", "removed", "r1"} {
		k := nginxKey
		k.RegistryID = id
		if _, err := src.Mirror(context.Background(), k); !errors.Is(err, ErrNoMirror) {
			t.Errorf("registry %s of tenant t1: err %v, want ErrNoMirror", id, err)
		}
	}
}

func TestGatewaySource_CacheOnlyNeverCallsTheUpstream(t *testing.T) {
	up := &upstreamRegistry{content: nginxContent(t)}
	src, m := gatewaySource(t, up)
	for path := range up.content {
		if _, err := src.Read(context.Background(), nginxKey, m, path, MaxStatementBytes, false); !errors.Is(err, ErrNotCached) {
			t.Fatalf("Read(%s) err %v, want ErrNotCached", path, err)
		}
	}
	if got := up.seen(); len(got) != 0 {
		t.Fatalf("upstream asked for %v", got)
	}

	// What a client's pull cached under the mirror's key is read back.
	principal := auth.Principal{TenantID: "t1", OrganizationID: "o1"}
	path := "blobs/" + nginxStatement
	art := m.Scope(registry.Artifact{Ecosystem: "docker", Name: nginxKey.Name, Path: path, UpstreamID: m.RegistryID})
	if _, err := src.Gateway.PutDirect(context.Background(), principal, art, bytes.NewReader(up.content[path])); err != nil {
		t.Fatal(err)
	}
	if b, err := src.Read(context.Background(), nginxKey, m, path, MaxStatementBytes, false); err != nil || !bytes.Equal(b, up.content[path]) {
		t.Fatalf("cached read: %d bytes, %v", len(b), err)
	}
}

func TestGatewaySource_FetchesWithTheMirrorsCredential(t *testing.T) {
	up := &upstreamRegistry{content: nginxContent(t)}
	src, m := gatewaySource(t, up)
	var counted []string
	src.Fetched = func(_ context.Context, kind string) { counted = append(counted, kind) }
	r := &Reader{Store: &memStore{link: Link{ParentSeen: true, AttestationDigest: nginxAttestation}}, Source: src}
	m.BuildInfo = registries.BuildInfoFetch

	out, err := r.Read(context.Background(), Record{Key: nginxKey})
	if err != nil || out.State != StateFetched {
		t.Fatalf("Read = %+v, %v", out, err)
	}
	if got := up.seen(); len(got) != 2 {
		t.Fatalf("upstream asked for %v, want the manifest and the statement", got)
	}
	if len(counted) != 2 || counted[0] != "manifest" || counted[1] != "statement" {
		t.Fatalf("counted %v", counted)
	}

	// The statement is now cached under the mirror's key; the attestation
	// manifest is not, so it is never offered as an image.
	if _, err := src.Read(context.Background(), nginxKey, m, "blobs/"+nginxStatement, MaxStatementBytes, false); err != nil {
		t.Errorf("statement not cached after the fetch: %v", err)
	}
	if _, err := src.Read(context.Background(), nginxKey, m, "manifests/"+nginxAttestation, maxManifestBytes, false); !errors.Is(err, ErrNotCached) {
		t.Errorf("attestation manifest cached after the fetch: %v", err)
	}
}

func TestGatewaySource_UpstreamRefusals(t *testing.T) {
	up := &upstreamRegistry{content: nginxContent(t)}
	src, m := gatewaySource(t, up)
	if _, err := src.Read(context.Background(), nginxKey, m, "manifests/sha256:"+strings.Repeat("0", 64), maxManifestBytes, true); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing manifest: err %v, want ErrNotFound", err)
	}

	up.status = http.StatusTooManyRequests
	for _, path := range []string{"manifests/" + nginxAttestation, "blobs/" + nginxStatement} {
		_, err := src.Read(context.Background(), nginxKey, m, path, MaxStatementBytes, true)
		var throttled *ThrottledError
		if !errors.As(err, &throttled) || throttled.RetryAfter <= 0 {
			t.Errorf("429 on %s: err %v, want a ThrottledError", path, err)
		}
	}
}
