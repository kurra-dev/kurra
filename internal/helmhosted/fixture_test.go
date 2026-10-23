package helmhosted_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/goccy/go-yaml"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	catalogpg "github.com/kurra-dev/kurra/internal/catalog/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/helmhosted"
	helmpg "github.com/kurra-dev/kurra/internal/helmhosted/postgres"
	"github.com/kurra-dev/kurra/internal/hosted"
	ociimagehostedpg "github.com/kurra-dev/kurra/internal/ociimage/hostedpg"
	"github.com/kurra-dev/kurra/internal/ociregistry"
	ocipg "github.com/kurra-dev/kurra/internal/ociregistry/postgres"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registries/hostlistener"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/reservations"
	reservationspg "github.com/kurra-dev/kurra/internal/reservations/postgres"
	"github.com/kurra-dev/kurra/internal/signature"
	signaturepg "github.com/kurra-dev/kurra/internal/signature/postgres"
	"github.com/kurra-dev/kurra/internal/signingkeys"
	signingkeyspg "github.com/kurra-dev/kurra/internal/signingkeys/postgres"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
	tombstonespg "github.com/kurra-dev/kurra/internal/tombstones/postgres"
	"github.com/kurra-dev/kurra/internal/usage"
)

const baseDomain = "helm.test"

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

func (a *auditLog) count(action string) int {
	n := 0
	for _, got := range a.actions() {
		if got == action {
			n++
		}
	}
	return n
}

type meter struct {
	mu         sync.Mutex
	bytes      int64
	redirected int64 // bytes of reads redirected to storage
}

func (m *meter) RecordRedirect(_ context.Context, _, _ string, bytes int64, _ bool) error {
	m.mu.Lock()
	m.redirected += bytes
	m.mu.Unlock()
	return nil
}

func (m *meter) RecordRequest(_ context.Context, _, _ string, bytes int64, _ bool) error {
	m.mu.Lock()
	m.bytes += bytes
	m.mu.Unlock()
	return nil
}

func (m *meter) TenantUsage(context.Context, string) ([]usage.Counters, error) { return nil, nil }

// auditSink forwards the audit logger's writes to the test's recorder.
type auditSink struct {
	audit.Store
	rec *auditLog
}

func (a auditSink) Record(ctx context.Context, e audit.Event) error { return a.rec.Record(ctx, e) }

// stack is the registry hostname listener and the API router over hosted Helm
// registries in a real database and an in-memory bucket.
type stack struct {
	t        *testing.T
	oci      http.Handler // the registry hostname listener
	router   http.Handler // the API router: classic repositories and the admin API
	license  *license
	audit    *auditLog
	meter    *meter
	bucket   *storagetest.PresignStore
	tenantID string
	database *bun.DB
	handler  *helmhosted.Handler
	charts   helmhosted.Store
	keys     signingkeys.Store
	regs     *registriespg.Store
	resolver *registries.Resolver
	meta     *ocipg.Store

	// gateway supplies the read policy; tenantSettings are what its
	// settings resolver answers.
	gateway        *cache.Gateway
	catalog        *catalogpg.Store
	images         *ociimagehostedpg.Store
	tenantSettings map[string]any

	// regA and regB are OCI registries (on a hostname, with the classic
	// repository at /helm/<slug>/ too); regC is a classic-only registry.
	regA, regB, regC registries.Registry
	stranger         string

	reservations reservations.Store
	everHosted   reservations.EverHostedStore
	denier       *reservations.Denier
	recorder     *flakyRecorder
	apiAudit     *auditLog
}

func (s *stack) setStrict(reg *registries.Registry, on bool) {
	s.t.Helper()
	updated, err := s.regs.Update(context.Background(), s.tenantID, reg.ID, registries.Update{StrictMode: &on})
	if err != nil {
		s.t.Fatalf("set strict mode: %v", err)
	}
	*reg = updated
	s.resolver.Invalidate(updated)
}

// newStack builds a fresh tenant with its registries. KURRA_TEST_DATABASE_URL
// unset skips the test.
func newStack(t *testing.T) *stack { return newStackWith(t, nil) }

// newStackWith is newStack with tweak applied to the handler's configuration
// before the handler is built, when it is not nil.
func newStackWith(t *testing.T, tweak func(s *stack, cfg *helmhosted.Config)) *stack {
	t.Helper()
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	organization, err := orgpg.New(database).CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	suffix := strconv.FormatInt(time.Now().UnixNano(), 36)
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", "helm-test-"+suffix)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	regs := registriespg.New(database, baseDomain)
	create := func(slug string, settings map[string]any) registries.Registry {
		r, err := regs.Create(ctx, registries.Registry{TenantID: tenant.ID, Ecosystem: registries.Helm, Kind: registries.KindHosted,
			Slug: slug, DisplayName: slug, Settings: settings})
		if err != nil {
			t.Fatalf("create registry %s: %v", slug, err)
		}
		return r
	}
	base, err := registries.ParseBaseDomain(baseDomain)
	if err != nil {
		t.Fatal(err)
	}

	s := &stack{t: t, license: &license{has: true}, audit: &auditLog{}, meter: &meter{}, bucket: storagetest.NewPresignStore(), database: database,
		tenantID: tenant.ID, regs: regs, resolver: registries.NewResolver(regs), apiAudit: &auditLog{}}
	s.regA = create("ha-"+suffix, map[string]any{registries.SettingHelmOCI: true})
	s.regB = create("hb-"+suffix, map[string]any{registries.SettingHelmOCI: true})
	s.regC = create("hc-"+suffix, nil)
	// New registries are in strict mode; the tests that do not exercise it
	// push without reservations.
	for _, r := range []*registries.Registry{&s.regA, &s.regB, &s.regC} {
		s.setStrict(r, false)
	}

	roles := rbactest.NewStore()
	custom := func(name string, keys ...rbac.Permission) string {
		k := make([]string, len(keys))
		for i, p := range keys {
			k[i] = string(p)
		}
		role, err := roles.CreateRole(ctx, tenant.ID, name, name, k)
		if err != nil {
			t.Fatal(err)
		}
		return role.ID
	}
	principal := func(role tenancy.Role, user string) auth.Principal {
		return auth.Principal{TenantID: tenant.ID, OrganizationID: organization.ID, UserID: user, Role: role, RoleID: string(role)}
	}
	withRole := func(id, user string) auth.Principal {
		p := principal(tenancy.RolePublisher, user)
		p.RoleID = id
		return p
	}
	stranger := principal(tenancy.RoleAdmin, "user-9")
	stranger.TenantID = "00000000-0000-4000-8000-000000000999"
	s.stranger = "stranger"
	toks := tokens{
		"member": principal(tenancy.RolePublisher, "user-1"), "readonly": principal(tenancy.RoleReader, "user-2"),
		"admin": principal(tenancy.RoleAdmin, "user-3"), "stranger": stranger,
		// A token that can pull Docker images and push charts but not read them,
		// and one that reads charts but cannot push, and one that can push Docker
		// images only.
		"ocipull":   withRole(custom("oci-pull", rbac.PermissionOCIPull), "user-4"),
		"helmread":  withRole(custom("helm-read", rbac.PermissionHelmPull), "user-5"),
		"ocipush":   withRole(custom("oci-push", rbac.PermissionOCIPublish, rbac.PermissionHelmPull), "user-6"),
		"helmpush":  withRole(custom("helm-push", rbac.PermissionHelmPublish), "user-7"),
		"hardlimit": withRole(custom("helm-all", rbac.PermissionHelmPull, rbac.PermissionHelmPublish), "user-8"),
		// A token that may delete charts but not publish them or restore them.
		"helmdelete": withRole(custom("helm-delete", rbac.PermissionHelmPull, rbac.PermissionHelmDelete), "user-10"),
	}

	s.reservations = reservationspg.New(database)
	s.everHosted = reservationspg.NewEverHosted(database)
	overrides := reservationspg.NewOverrides(database)
	denier := reservations.NewDenier(s.reservations, s.everHosted, reservations.WithDenyTTL(0))
	s.denier = denier
	s.recorder = &flakyRecorder{inner: denier}
	s.meta = ocipg.New(database)
	s.charts = helmpg.New(database)
	s.keys = signingkeyspg.New(database)
	storageOf := func(context.Context, string) (storage.Store, error) { return s.bucket, nil }
	manager := registry.NewManager()
	s.gateway = cache.New(manager, storagetest.Shared{Store: s.bucket})
	s.gateway.Settings = stackSettings{s}
	s.catalog = catalogpg.New(database)
	s.images = ociimagehostedpg.New(database, storageOf)
	s.gateway.Catalog = s.catalog
	s.gateway.Signatures = signature.New(signaturepg.New(database))
	s.gateway.Delivery = cache.DeliveryConfig{RedirectMinBytes: 1, PresignTTL: time.Minute}
	cfg := helmhosted.Config{
		Meta: s.meta, Charts: s.charts, Tombstones: tombstonespg.New(database), Storage: storageOf,
		Governance: hosted.NewDefault(s.audit, s.meter, nil), Entitlement: s.license,
		Reservations: s.reservations, EverHosted: s.recorder, Registries: regs,
		Gateway: s.gateway, SigningKeys: s.keys,
	}
	if tweak != nil {
		tweak(s, &cfg)
	}
	s.handler = helmhosted.New(cfg)

	deps := api.Deps{
		Registry:             manager,
		Gateway:              s.gateway,
		Tokens:               toks,
		PermissionResolver:   api.NewPermissionResolver(roles, nil),
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		Usage:                s.meter,
		HelmHosted:           s.handler,
		Registries:           regs,
		RegistryResolver:     s.resolver,
		RegistryInvalidator:  s.resolver,
		Entitlement:          s.license,
		Reservations:         s.reservations,
		EverHosted:           s.everHosted,
		ShadowOverrides:      overrides,
		Guardrail: &reservations.Guardrail{
			Probers:    map[string]reservations.Prober{registries.Helm: reservations.NoProbe{}},
			Overrides:  overrides,
			EverHosted: s.everHosted,
		},
		MirrorDenier:         denier,
		DenyInvalidator:      denier,
		EverHostedPurgeCheck: reservations.PurgeCheckers{registries.Helm: s.handler},
		HostedNameFinders:    reservations.HostedNameFinders{registries.Helm: s.handler},
		Audit:                audit.NewLogger(slog.New(slog.NewTextHandler(io.Discard, nil)), auditSink{rec: s.apiAudit}),
		ExtendRoutes: func(_ *gin.Engine, adminGroup *gin.RouterGroup, _ api.Deps) {
			s.handler.RegisterRoutes(adminGroup)
		},
	}
	s.router = api.NewRouter(deps)
	s.oci = hostlistener.NewHandler(hostlistener.Config{
		BaseDomain: base, Resolver: s.resolver,
		Factories: map[string]hostlistener.HandlerFactory{
			registries.Helm: func(hostlistener.Env) http.Handler { return api.NewOCIHostHandler(deps) },
		},
	})
	return s
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(h[:])
}

// do sends a request to the registry hostname listener, with HTTP Basic as
// `helm registry login` stores it.
func (s *stack) do(host, method, path, token string, body []byte, hdr ...string) *httptest.ResponseRecorder {
	s.t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.Host = host
	if token != "" {
		req.SetBasicAuth("helm", token)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	s.oci.ServeHTTP(rec, req)
	return rec
}

// classic sends a request to the API host, where the classic repository is
// served under /helm/<slug>/, with HTTP Basic as `helm repo add` sends it.
func (s *stack) classic(method, path, token string, body []byte, hdr ...string) *httptest.ResponseRecorder {
	s.t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if token != "" {
		req.SetBasicAuth("helm", token)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	s.router.ServeHTTP(rec, req)
	return rec
}

// api calls the admin API of the stack's tenant.
func (s *stack) api(method, path, token string, body any) *httptest.ResponseRecorder {
	s.t.Helper()
	var raw []byte
	if body != nil {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			s.t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, "/api/v1/tenants/"+s.tenantID+path, bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.router.ServeHTTP(rec, req)
	return rec
}

// upload posts a multipart form with a chart and optionally a provenance file.
func (s *stack) upload(path, token string, chart, prov []byte, bearer bool) *httptest.ResponseRecorder {
	s.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if chart != nil {
		part, _ := mw.CreateFormFile("chart", "chart.tgz")
		_, _ = part.Write(chart)
	}
	if prov != nil {
		part, _ := mw.CreateFormFile("prov", "chart.tgz.prov")
		_, _ = part.Write(prov)
	}
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, path, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if bearer {
		req.Header.Set("Authorization", "Bearer "+token)
	} else {
		req.SetBasicAuth("helm", token)
	}
	rec := httptest.NewRecorder()
	s.router.ServeHTTP(rec, req)
	return rec
}

func (s *stack) adminUpload(reg registries.Registry, token string, chart, prov []byte) *httptest.ResponseRecorder {
	return s.upload("/api/v1/tenants/"+s.tenantID+"/registries/"+reg.ID+"/helm-charts", token, chart, prov, true)
}

func (s *stack) chartMuseumUpload(reg registries.Registry, token string, chart, prov []byte) *httptest.ResponseRecorder {
	return s.upload("/helm/"+reg.Slug+"/api/charts", token, chart, prov, false)
}

// chart is a chart as `helm package` and `helm push` make it.
type chart struct {
	name, version string
	archive       []byte
	config        []byte
	prov          []byte
}

// newChart builds a chart archive; salt makes archives of one name and version
// differ.
func newChart(t testing.TB, name, version, salt string) chart {
	t.Helper()
	meta := map[string]any{"apiVersion": "v2", "name": name, "version": version, "description": "a test chart", "keywords": []string{"test"}}
	config, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	yaml := fmt.Sprintf("apiVersion: v2\nname: %s\nversion: %s\ndescription: a test chart\nkeywords:\n  - test\n", name, version)
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range [][2]string{{name + "/Chart.yaml", yaml}, {name + "/values.yaml", "salt: " + salt + "\n"}} {
		if err := tw.WriteHeader(&tar.Header{Name: f[0], Mode: 0o644, Size: int64(len(f[1])), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(f[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return chart{name: name, version: version, archive: buf.Bytes(), config: config}
}

func (c chart) withProv(text string) chart {
	c.prov = []byte(text)
	return c
}

// manifest is the manifest `helm push` makes; created is the annotation that
// follows the file's modification time and so changes the manifest of an
// unchanged chart.
func (c chart) manifest(created string) []byte {
	layers := []map[string]any{}
	if c.prov != nil {
		layers = append(layers, map[string]any{"mediaType": helmhosted.MediaTypeProv, "digest": sum(c.prov), "size": len(c.prov)})
	}
	layers = append(layers, map[string]any{"mediaType": helmhosted.MediaTypeChart, "digest": sum(c.archive), "size": len(c.archive)})
	m, _ := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"config":        map[string]any{"mediaType": helmhosted.MediaTypeConfig, "digest": sum(c.config), "size": len(c.config)},
		"layers":        layers,
		"annotations":   map[string]string{"org.opencontainers.image.created": created, "org.opencontainers.image.title": c.name, "org.opencontainers.image.version": c.version},
	})
	return m
}

// push does what `helm push` does: monolithic blob uploads, the manifest by
// digest, then under the tag. It returns the first response that is not a
// success, or the last one.
func (s *stack) push(host, token, repo string, c chart, created string) *httptest.ResponseRecorder {
	s.t.Helper()
	if failed := s.pushBeforeTag(host, token, repo, c, created); failed != nil {
		return failed
	}
	m := c.manifest(created)
	return s.do(host, http.MethodPut, "/v2/"+repo+"/manifests/"+helmhosted.TagFor(c.version), token, m, "Content-Type", ociregistry.MediaTypeOCIManifest)
}

// pushBeforeTag does what a push does before the manifest goes in under the
// version tag: it uploads the blobs and puts the manifest by digest. It
// returns the first response that was not a success, or nil.
func (s *stack) pushBeforeTag(host, token, repo string, c chart, created string) *httptest.ResponseRecorder {
	s.t.Helper()
	blobs := [][]byte{c.config, c.archive}
	if c.prov != nil {
		blobs = append(blobs, c.prov)
	}
	for _, blob := range blobs {
		start := s.do(host, http.MethodPost, "/v2/"+repo+"/blobs/uploads/", token, nil)
		if start.Code != http.StatusAccepted {
			return start
		}
		loc := start.Header().Get("Location")
		sep := "?"
		if strings.Contains(loc, "?") {
			sep = "&"
		}
		if put := s.do(host, http.MethodPut, loc+sep+"digest="+sum(blob), token, blob); put.Code != http.StatusCreated {
			return put
		}
	}
	m := c.manifest(created)
	if byDigest := s.do(host, http.MethodPut, "/v2/"+repo+"/manifests/"+sum(m), token, m, "Content-Type", ociregistry.MediaTypeOCIManifest); byDigest.Code != http.StatusCreated {
		return byDigest
	}
	return nil
}

// ociErrors is the body the registry protocol answers errors with.
type ociErrors struct {
	Errors []struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"errors"`
}

func decodeOCIError(t *testing.T, rec *httptest.ResponseRecorder) (code, message string) {
	t.Helper()
	var body ociErrors
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || len(body.Errors) != 1 {
		t.Fatalf("body %q is not a one-error registry error: %v", rec.Body, err)
	}
	return body.Errors[0].Code, body.Errors[0].Message
}

// wantOCIError checks a refused push: status, code and a word of the message.
func wantOCIError(t *testing.T, rec *httptest.ResponseRecorder, status int, code, contains string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d %s, want %d", rec.Code, rec.Body, status)
	}
	got, msg := decodeOCIError(t, rec)
	if got != code || !strings.Contains(msg, contains) {
		t.Fatalf("error = %s: %s, want %s mentioning %q", got, msg, code, contains)
	}
}

// indexEntries returns the live versions the classic index lists, by chart name.
func (s *stack) indexVersions(reg registries.Registry, token string) (map[string][]string, *httptest.ResponseRecorder) {
	s.t.Helper()
	rec := s.classic(http.MethodGet, "/helm/"+reg.Slug+"/index.yaml", token, nil)
	if rec.Code != http.StatusOK {
		return nil, rec
	}
	var idx struct {
		APIVersion string `yaml:"apiVersion"`
		Entries    map[string][]struct {
			Version string   `yaml:"version"`
			Digest  string   `yaml:"digest"`
			URLs    []string `yaml:"urls"`
		} `yaml:"entries"`
	}
	if err := yaml.Unmarshal(rec.Body.Bytes(), &idx); err != nil {
		s.t.Fatalf("index.yaml: %v\n%s", err, rec.Body)
	}
	out := map[string][]string{}
	for name, es := range idx.Entries {
		for _, e := range es {
			out[name] = append(out[name], e.Version)
		}
	}
	return out, rec
}
