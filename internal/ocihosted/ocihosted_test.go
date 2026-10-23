package ocihosted_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	catalogpg "github.com/kurra-dev/kurra/internal/catalog/postgres"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/ocihosted"
	ociimagehostedpg "github.com/kurra-dev/kurra/internal/ociimage/hostedpg"
	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/ociregistry/pgtest"
	ocipg "github.com/kurra-dev/kurra/internal/ociregistry/postgres"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registries/hostlistener"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/reservations"
	reservationspg "github.com/kurra-dev/kurra/internal/reservations/postgres"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/usage"
)

const baseDomain = "oci.test"

// tokens maps a plaintext token to its principal.
type tokens map[string]auth.Principal

func (t tokens) VerifyToken(_ context.Context, plaintext string) (auth.Principal, error) {
	p, ok := t[plaintext]
	if !ok {
		return auth.Principal{}, auth.ErrInvalidToken
	}
	return p, nil
}

func (tokens) CreateToken(context.Context, string, string, tenancy.Role, string) (auth.Token, error) {
	return auth.Token{}, nil
}
func (tokens) RevokeToken(context.Context, string, string) error { return nil }
func (tokens) ListTokens(context.Context, string, auth.TokenListFilter) (auth.TokenPage, error) {
	return auth.TokenPage{}, nil
}
func (tokens) LastUsedForUsers(context.Context, string, []string) (map[string]time.Time, error) {
	return nil, nil
}

// license answers HasFeature from a switch the test flips.
type license struct {
	mu  sync.Mutex
	has bool
}

func (l *license) set(v bool) { l.mu.Lock(); l.has = v; l.mu.Unlock() }
func (l *license) HasFeature(context.Context, string, entitlement.Feature) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.has, nil
}
func (l *license) LimitsFor(context.Context, string) (entitlement.Limits, error) {
	return entitlement.Limits{}, nil
}

type auditLog struct {
	mu     sync.Mutex
	events []audit.Event
}

func (a *auditLog) Record(_ context.Context, e audit.Event) error {
	a.mu.Lock()
	a.events = append(a.events, e)
	a.mu.Unlock()
	return nil
}

func (a *auditLog) actions() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []string
	for _, e := range a.events {
		out = append(out, e.Action)
	}
	return out
}

type meter struct {
	mu         sync.Mutex
	bytes      int64
	calls      int
	redirected int64 // bytes of reads redirected to storage
}

func (m *meter) RecordRedirect(_ context.Context, _, _ string, bytes int64, _ bool) error {
	m.mu.Lock()
	m.redirected += bytes
	m.calls++
	m.mu.Unlock()
	return nil
}

func (m *meter) RecordRequest(_ context.Context, _, _ string, bytes int64, _ bool) error {
	m.mu.Lock()
	m.bytes += bytes
	m.calls++
	m.mu.Unlock()
	return nil
}

func (m *meter) TenantUsage(context.Context, string) ([]usage.Counters, error) { return nil, nil }

// stack is the registry hostname listener over hosted Docker registries in a
// real database and an in-memory bucket.
type stack struct {
	t        *testing.T
	handler  http.Handler
	admin    http.Handler // the admin API router
	license  *license
	audit    *auditLog
	meter    *meter
	bucket   *storagetest.PresignStore
	tenantID string
	hostA    string
	hostB    string
	regA     registries.Registry
	regB     registries.Registry
	regs     *registriespg.Store
	resolver *registries.Resolver

	// gateway supplies the read policy: settings (tenantSettings), the
	// blocklist and the delivery configuration.
	gateway        *cache.Gateway
	catalog        *catalogpg.Store
	images         *ociimagehostedpg.Store
	tenantSettings map[string]any

	// What the namespace rules read: the reservation, ever-hosted and
	// override stores over the database, the mirror denier on top of them,
	// and the events the admin API audits.
	reservations reservations.Store
	everHosted   reservations.EverHostedStore
	denier       *reservations.Denier
	recorder     *flakyRecorder
	apiAudit     *auditLog

	// published is what Handler.Published heard.
	published []ocihosted.Publication
	// hostedHandler is the handler the registries are served by.
	hostedHandler *ocihosted.Handler
}

// auditSink forwards the audit logger's writes to the test's recorder.
type auditSink struct {
	audit.Store
	rec *auditLog
}

func (a auditSink) Record(ctx context.Context, e audit.Event) error { return a.rec.Record(ctx, e) }

// setStrict turns strict mode of a hosted registry on or off.
func (s *stack) setStrict(reg *registries.Registry, on bool) {
	s.t.Helper()
	updated, err := s.regs.Update(context.Background(), s.tenantID, reg.ID, registries.Update{StrictMode: &on})
	if err != nil {
		s.t.Fatalf("set strict mode: %v", err)
	}
	*reg = updated
	s.resolver.Invalidate(updated)
}

func newStack(t *testing.T) *stack { return newStackWith(t, nil) }

// newStackWith is newStack with tweak applied to the handler before it is
// built, when it is not nil.
func newStackWith(t *testing.T, tweak func(s *stack, h *ocihosted.Handler)) *stack {
	t.Helper()
	f := pgtest.New(t)
	regs := registriespg.New(f.DB, baseDomain)
	ctx := context.Background()
	regA, err := regs.Get(ctx, f.A.TenantID, f.A.RegistryID)
	if err != nil {
		t.Fatal(err)
	}
	regB, err := regs.Get(ctx, f.B.TenantID, f.B.RegistryID)
	if err != nil {
		t.Fatal(err)
	}
	base, err := registries.ParseBaseDomain(baseDomain)
	if err != nil {
		t.Fatal(err)
	}

	s := &stack{t: t, license: &license{has: true}, audit: &auditLog{}, meter: &meter{}, bucket: storagetest.NewPresignStore(),
		tenantID: f.A.TenantID, hostA: regA.Hostname, hostB: regB.Hostname, regA: regA, regB: regB, regs: regs,
		resolver: registries.NewResolver(regs)}
	publisher := auth.Principal{TenantID: f.A.TenantID, OrganizationID: "org-1", UserID: "user-1", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)}
	reader := auth.Principal{TenantID: f.A.TenantID, OrganizationID: "org-1", UserID: "user-2", Role: tenancy.RoleReader, RoleID: string(tenancy.RoleReader)}
	stranger := publisher
	stranger.TenantID = "00000000-0000-4000-8000-000000000999"
	admin := auth.Principal{TenantID: f.A.TenantID, OrganizationID: "org-1", UserID: "user-3", Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin)}
	otherAdmin := admin
	otherAdmin.TenantID = stranger.TenantID
	roles := rbactest.NewStore()
	deleterRole, err := roles.CreateRole(context.Background(), f.A.TenantID, "deleter", "", rbactest.Keys(rbac.PermissionOCIPull, rbac.PermissionOCIDelete))
	if err != nil {
		t.Fatal(err)
	}
	deleter := auth.Principal{TenantID: f.A.TenantID, OrganizationID: "org-1", UserID: "user-4", Role: tenancy.RolePublisher, RoleID: deleterRole.ID}

	// New registries are in strict mode; the tests that do not exercise it
	// push without reservations.
	s.setStrict(&s.regA, false)
	s.setStrict(&s.regB, false)
	s.reservations, s.everHosted = reservationspg.New(f.DB), reservationspg.NewEverHosted(f.DB)
	overrides := reservationspg.NewOverrides(f.DB)
	s.denier = reservations.NewDenier(s.reservations, s.everHosted, reservations.WithDenyTTL(0))
	s.apiAudit = &auditLog{}
	s.recorder = &flakyRecorder{inner: s.denier}

	manager := registry.NewManager()
	meta := ocipg.New(f.DB)
	s.gateway = cache.New(manager, storagetest.Shared{Store: s.bucket})
	s.gateway.Settings = stackSettings{s}
	s.catalog = catalogpg.New(f.DB)
	s.images = ociimagehostedpg.New(f.DB, func(context.Context, string) (storage.Store, error) { return s.bucket, nil })
	s.gateway.Catalog = s.catalog
	s.gateway.Delivery = cache.DeliveryConfig{RedirectMinBytes: 1, PresignTTL: time.Minute}
	handler := ocihosted.Handler{
		Gateway:      s.gateway,
		Meta:         meta,
		Storage:      func(context.Context, string) (storage.Store, error) { return s.bucket, nil },
		Governance:   hosted.NewDefault(s.audit, s.meter, nil),
		Entitlement:  s.license,
		Reservations: s.reservations,
		EverHosted:   s.recorder,
		Names:        meta,
		Published:    func(_ context.Context, p ocihosted.Publication) { s.published = append(s.published, p) },
	}
	if tweak != nil {
		tweak(s, &handler)
	}
	hostedHandler := ocihosted.New(handler)
	s.hostedHandler = hostedHandler
	deps := api.Deps{
		Registry:             manager,
		Gateway:              s.gateway,
		Tokens:               tokens{"member": publisher, "readonly": reader, "stranger": stranger, "admin": admin, "otheradmin": otherAdmin, "deleter": deleter},
		PermissionResolver:   api.NewPermissionResolver(roles, nil),
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		Usage:                s.meter,
		OCIHosted:            hostedHandler,
		Registries:           regs,
		RegistryResolver:     s.resolver,
		Entitlement:          s.license,
		Reservations:         s.reservations,
		EverHosted:           s.everHosted,
		ShadowOverrides:      overrides,
		Guardrail: &reservations.Guardrail{
			Probers:    map[string]reservations.Prober{registries.Docker: reservations.NoProbe{}},
			Overrides:  overrides,
			EverHosted: s.everHosted,
		},
		MirrorDenier:         s.denier,
		DenyInvalidator:      s.denier,
		EverHostedPurgeCheck: reservations.PurgeCheckers{registries.Docker: hostedHandler},
		HostedNameFinders:    reservations.HostedNameFinders{registries.Docker: hostedHandler},
		Audit:                audit.NewLogger(slog.New(slog.NewTextHandler(io.Discard, nil)), auditSink{rec: s.apiAudit}),
		ExtendRoutes: func(_ *gin.Engine, adminGroup *gin.RouterGroup, d api.Deps) {
			hostedHandler.RegisterRoutes(adminGroup, d.Registries)
		},
	}
	s.admin = api.NewRouter(deps)
	s.handler = hostlistener.NewHandler(hostlistener.Config{
		BaseDomain: base, Resolver: s.resolver,
		Factories: map[string]hostlistener.HandlerFactory{
			registries.Docker: func(hostlistener.Env) http.Handler { return api.NewOCIHostHandler(deps) },
		},
	})
	return s
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(h[:])
}

func (s *stack) do(host, method, path, token string, body []byte, hdr ...string) *httptest.ResponseRecorder {
	s.t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.Host = host
	if token != "" {
		req.SetBasicAuth("docker", token)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	s.handler.ServeHTTP(rec, req)
	return rec
}

// image is a one-layer image.
type image struct {
	layer, config, manifest []byte
}

func newImage(tag string) image {
	layer := []byte("layer bytes of " + tag)
	config := []byte(`{"architecture":"amd64","os":"linux","rootfs":{"type":"layers","diff_ids":[]}}`)
	m := fmt.Sprintf(`{"schemaVersion":2,"mediaType":%q,"config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":%q,"size":%d},"layers":[{"mediaType":"application/vnd.oci.image.layer.v1.tar+gzip","digest":%q,"size":%d}]}`,
		ociregistry.MediaTypeOCIManifest, sum(config), len(config), sum(layer), len(layer))
	return image{layer: layer, config: config, manifest: []byte(m)}
}

// push uploads the image the way crane does: a POST then a monolithic PUT per
// blob, then the manifest.
func (s *stack) push(host, token, repo, tag string, img image) *httptest.ResponseRecorder {
	s.t.Helper()
	if failed := s.pushBlobs(host, token, repo, img); failed != nil {
		return failed
	}
	return s.do(host, http.MethodPut, "/v2/"+repo+"/manifests/"+tag, token, img.manifest, "Content-Type", ociregistry.MediaTypeOCIManifest)
}

// pushBlobs uploads the image's blobs. It returns the first response that was
// not a success, or nil.
func (s *stack) pushBlobs(host, token, repo string, img image) *httptest.ResponseRecorder {
	s.t.Helper()
	for _, blob := range [][]byte{img.layer, img.config} {
		start := s.do(host, http.MethodPost, "/v2/"+repo+"/blobs/uploads/", token, nil)
		if start.Code != http.StatusAccepted {
			return start
		}
		loc := start.Header().Get("Location")
		sep := "?"
		if strings.Contains(loc, "?") {
			sep = "&"
		}
		put := s.do(host, http.MethodPut, loc+sep+"digest="+sum(blob), token, blob)
		if put.Code != http.StatusCreated {
			return put
		}
	}
	return nil
}

func TestPushAndPullThroughRegistryHostname(t *testing.T) {
	s := newStack(t)
	img := newImage("v1")

	if rec := s.push(s.hostA, "member", "team/app", "v1", img); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}

	rec := s.do(s.hostA, http.MethodGet, "/v2/team/app/manifests/v1", "member", nil)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), img.manifest) {
		t.Fatalf("manifest = %d %s", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Docker-Content-Digest"); got != sum(img.manifest) {
		t.Fatalf("digest header = %q", got)
	}
	if rec := s.do(s.hostA, http.MethodGet, "/v2/team/app/blobs/"+sum(img.layer), "member", nil); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), img.layer) {
		t.Fatalf("blob = %d %s", rec.Code, rec.Body)
	}
	tags := s.do(s.hostA, http.MethodGet, "/v2/team/app/tags/list", "member", nil)
	var list struct{ Tags []string }
	if err := json.Unmarshal(tags.Body.Bytes(), &list); err != nil || len(list.Tags) != 1 || list.Tags[0] != "v1" {
		t.Fatalf("tags = %d %s", tags.Code, tags.Body)
	}

	// A reader token pulls what a publisher pushed.
	if rec := s.do(s.hostA, http.MethodGet, "/v2/team/app/manifests/v1", "readonly", nil); rec.Code != http.StatusOK {
		t.Fatalf("reader pull = %d %s", rec.Code, rec.Body)
	}

	// The push is audited and the downloads are metered.
	if actions := s.audit.actions(); len(actions) != 1 || actions[0] != audit.ActionHostedPublish {
		t.Fatalf("audit actions = %v, want one %s", actions, audit.ActionHostedPublish)
	}
	e := s.audit.events[0]
	if e.TenantID != s.tenantID || e.Actor != "user-1" || !strings.Contains(e.Artifact, "team/app@v1") {
		t.Fatalf("audit event = %+v", e)
	}
	want := int64(len(img.manifest)*2 + len(img.layer))
	if s.meter.bytes != want {
		t.Fatalf("metered %d bytes, want %d", s.meter.bytes, want)
	}
}

// A manifest pushed under a tag is reported to Published; one pushed by
// digest is not.
func TestPushUnderATagIsPublished(t *testing.T) {
	s := newStack(t)
	img := newImage("v1")

	if rec := s.push(s.hostA, "member", "team/app", "v1", img); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	if rec := s.push(s.hostA, "member", "team/app", sum(img.manifest), img); rec.Code != http.StatusCreated {
		t.Fatalf("push by digest = %d %s", rec.Code, rec.Body)
	}

	if len(s.published) != 1 {
		t.Fatalf("published = %+v, want one", s.published)
	}
	p := s.published[0]
	if p.Registry.ID != s.regA.ID || p.Repo != "team/app" || p.Name != "team/app" || p.Tag != "v1" ||
		p.Digest != sum(img.manifest) || p.MediaType != ociregistry.MediaTypeOCIManifest {
		t.Fatalf("published = %+v", p)
	}
}

func TestLoginFlowOnTheRegistryHostname(t *testing.T) {
	s := newStack(t)

	probe := s.do(s.hostA, http.MethodGet, "/v2/", "", nil)
	challenge := probe.Header().Get("WWW-Authenticate")
	if probe.Code != http.StatusUnauthorized || !strings.Contains(challenge, `realm="http://`+s.hostA+`/v2/token"`) || !strings.Contains(challenge, `service="`+s.hostA+`"`) {
		t.Fatalf("probe = %d, challenge %q", probe.Code, challenge)
	}
	tok := s.do(s.hostA, http.MethodGet, "/v2/token?service="+s.hostA+"&scope=repository:team/app:pull,push", "member", nil)
	var body struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(tok.Body.Bytes(), &body); err != nil || body.Token != "member" {
		t.Fatalf("token = %d %s", tok.Code, tok.Body)
	}
	// The bearer token the client got is accepted on the next request.
	req := httptest.NewRequest(http.MethodGet, "/v2/", nil)
	req.Host = s.hostA
	req.Header.Set("Authorization", "Bearer "+body.Token)
	rec := httptest.NewRecorder()
	s.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Docker-Distribution-API-Version") != "registry/2.0" {
		t.Fatalf("authenticated probe = %d %v", rec.Code, rec.Header())
	}
	if rec := s.do(s.hostA, http.MethodGet, "/v2/", "wrong", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token = %d", rec.Code)
	}
}

func TestPushNeedsThePushPermission(t *testing.T) {
	s := newStack(t)
	rec := s.do(s.hostA, http.MethodPost, "/v2/team/app/blobs/uploads/", "readonly", nil)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"DENIED"`) {
		t.Fatalf("reader push = %d %s", rec.Code, rec.Body)
	}
	actions := s.audit.actions()
	if len(actions) != 1 || actions[0] != audit.ActionHostedRefused {
		t.Fatalf("audit actions = %v, want one refused attempt", actions)
	}
	if n := s.bucket.Len(); n != 0 {
		t.Fatalf("a refused push wrote %d objects", n)
	}
}

func TestLapsedLicenseKeepsReadsAndRefusesPushes(t *testing.T) {
	s := newStack(t)
	img := newImage("v1")
	if rec := s.push(s.hostA, "member", "team/app", "v1", img); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}

	s.license.set(false)
	for _, rec := range []*httptest.ResponseRecorder{
		s.do(s.hostA, http.MethodPost, "/v2/team/app/blobs/uploads/", "member", nil),
		s.do(s.hostA, http.MethodPut, "/v2/team/app/manifests/v2", "member", img.manifest, "Content-Type", ociregistry.MediaTypeOCIManifest),
	} {
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "not licensed") {
			t.Fatalf("push without a license = %d %s", rec.Code, rec.Body)
		}
	}
	if rec := s.do(s.hostA, http.MethodGet, "/v2/team/app/manifests/v1", "member", nil); rec.Code != http.StatusOK {
		t.Fatalf("pull without a license = %d %s", rec.Code, rec.Body)
	}
	if rec := s.do(s.hostA, http.MethodGet, "/v2/team/app/tags/list", "member", nil); rec.Code != http.StatusOK {
		t.Fatalf("tag list without a license = %d", rec.Code)
	}
	// Cancelling an upload session is not publishing.
	s.license.set(true)
	start := s.do(s.hostA, http.MethodPost, "/v2/team/app/blobs/uploads/", "member", nil)
	s.license.set(false)
	if rec := s.do(s.hostA, http.MethodDelete, start.Header().Get("Location"), "member", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("cancel without a license = %d %s", rec.Code, rec.Body)
	}
}

// A protocol delete needs oci:delete, which oci:publish does not imply, and
// not the license; a refused delete is audited.
func TestProtocolDeleteNeedsDeleteAndNotTheLicense(t *testing.T) {
	s := newStack(t)
	img := newImage("v1")
	if rec := s.push(s.hostA, "member", "team/app", "v1", img); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	md := sum(img.manifest)

	if rec := s.do(s.hostA, http.MethodDelete, "/v2/team/app/manifests/v1", "readonly", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("reader delete = %d %s", rec.Code, rec.Body)
	}
	for _, path := range []string{"/v2/team/app/manifests/" + md, "/v2/team/app/blobs/" + sum(img.layer)} {
		rec := s.do(s.hostA, http.MethodDelete, path, "member", nil)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), string(rbac.PermissionOCIDelete)) {
			t.Fatalf("delete of %s by a publisher that may push = %d %s", path, rec.Code, rec.Body)
		}
	}
	if rec := s.do(s.hostA, http.MethodGet, "/v2/team/app/manifests/v1", "member", nil); rec.Code != http.StatusOK {
		t.Fatalf("manifest after a refused delete = %d", rec.Code)
	}

	// A lapsed license keeps removal available.
	s.license.set(false)
	if rec := s.do(s.hostA, http.MethodDelete, "/v2/team/app/blobs/"+sum(img.layer), "admin", nil); rec.Code != http.StatusConflict {
		t.Fatalf("delete of a referenced blob = %d %s", rec.Code, rec.Body)
	}
	if rec := s.do(s.hostA, http.MethodDelete, "/v2/team/app/manifests/"+md, "admin", nil); rec.Code != http.StatusAccepted {
		t.Fatalf("delete without a license = %d %s", rec.Code, rec.Body)
	}
	if rec := s.do(s.hostA, http.MethodDelete, "/v2/team/app/blobs/"+sum(img.layer), "admin", nil); rec.Code != http.StatusAccepted {
		t.Fatalf("blob delete after the manifest = %d %s", rec.Code, rec.Body)
	}
	if rec := s.do(s.hostA, http.MethodGet, "/v2/team/app/manifests/v1", "member", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("deleted manifest = %d", rec.Code)
	}
	// Another registry of the same stack holds none of it.
	if rec := s.do(s.hostB, http.MethodDelete, "/v2/team/app/manifests/"+md, "stranger", nil); rec.Code != http.StatusNotFound && rec.Code != http.StatusForbidden && rec.Code != http.StatusUnauthorized {
		t.Fatalf("delete in another tenant's registry = %d", rec.Code)
	}

	want := []string{audit.ActionHostedPublish, audit.ActionHostedRefused, audit.ActionHostedRefused, audit.ActionHostedRefused,
		audit.ActionHostedRefused, audit.ActionHostedDelete, audit.ActionHostedDelete}
	if got := s.audit.actions(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("audit actions = %v, want %v", got, want)
	}
}

func TestRegistriesAreIsolatedAndTokensAreTenantBound(t *testing.T) {
	s := newStack(t)
	img := newImage("v1")
	if rec := s.push(s.hostA, "member", "team/app", "v1", img); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}

	// The other registry of the same tenant has neither repository nor blob.
	if rec := s.do(s.hostB, http.MethodGet, "/v2/team/app/manifests/v1", "member", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("other registry manifest = %d, want 404", rec.Code)
	}
	if rec := s.do(s.hostB, http.MethodHead, "/v2/team/app/blobs/"+sum(img.layer), "member", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("other registry blob = %d, want 404", rec.Code)
	}
	// A valid token of another tenant is not enough, on any route.
	for _, path := range []string{"/v2/", "/v2/token", "/v2/team/app/manifests/v1"} {
		if rec := s.do(s.hostA, http.MethodGet, path, "stranger", nil); rec.Code != http.StatusForbidden {
			t.Fatalf("%s with another tenant's token = %d, want 403", path, rec.Code)
		}
	}
	if rec := s.push(s.hostA, "stranger", "team/app", "v9", newImage("v9")); rec.Code != http.StatusForbidden {
		t.Fatalf("push with another tenant's token = %d, want 403", rec.Code)
	}
	// Unknown hosts are not registries.
	if rec := s.do("nobody."+baseDomain, http.MethodGet, "/v2/", "member", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown registry = %d, want 404", rec.Code)
	}
	if rec := s.do("localhost", http.MethodGet, "/v2/", "member", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("host outside the base domain = %d, want 404", rec.Code)
	}
}

func TestRemovedRegistryIsGoneUntilRestored(t *testing.T) {
	s := newStack(t)
	if rec := s.push(s.hostA, "member", "team/app", "v1", newImage("v1")); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	ctx := context.Background()
	if _, err := s.regs.Remove(ctx, s.tenantID, s.regA.ID); err != nil {
		t.Fatal(err)
	}
	s.resolver.Invalidate(s.regA)
	for _, path := range []string{"/v2/", "/v2/team/app/manifests/v1"} {
		if rec := s.do(s.hostA, http.MethodGet, path, "member", nil); rec.Code != http.StatusNotFound {
			t.Fatalf("%s of a removed registry = %d, want 404", path, rec.Code)
		}
	}
	if _, err := s.regs.Restore(ctx, s.tenantID, s.regA.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	s.resolver.Invalidate(s.regA)
	if rec := s.do(s.hostA, http.MethodGet, "/v2/team/app/manifests/v1", "member", nil); rec.Code != http.StatusOK {
		t.Fatalf("restored registry = %d %s", rec.Code, rec.Body)
	}
}
