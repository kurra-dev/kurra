package apthosted_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/clearsign"
	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/apthosted"
	"github.com/kurra-dev/kurra/internal/aptpackage"
	aptpackagepg "github.com/kurra-dev/kurra/internal/aptpackage/postgres"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/debfile/debfiletest"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/hosted"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	"github.com/kurra-dev/kurra/internal/registry"
	reservationspg "github.com/kurra-dev/kurra/internal/reservations/postgres"
	"github.com/kurra-dev/kurra/internal/signingkeys"
	signingkeyspg "github.com/kurra-dev/kurra/internal/signingkeys/postgres"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
	"github.com/kurra-dev/kurra/internal/usage"
)

const (
	hostedSlug   = "corp"
	signedSlug   = "signed"
	expiringSlug = "expiring"
	mirrorSlug   = "debian"
	tokenMember  = "kurra_member" // a publisher in the env's tenant
	tokenAdmin   = "kurra_admin"  // an administrator of the env's tenant
	tokenReader  = "kurra_reader" // a reader in the env's tenant
	tokenOther   = "kurra_other"  // a publisher in a second tenant that has its own "corp" registry
	// tokenDeleter holds apt:pull and apt:delete in the env's tenant, not
	// apt:publish or registries:admin.
	tokenDeleter = "kurra_deleter"
)

type fakeTokenStore struct {
	principals map[string]auth.Principal
}

func (f *fakeTokenStore) CreateToken(context.Context, string, string, tenancy.Role, string) (auth.Token, error) {
	return auth.Token{}, nil
}
func (f *fakeTokenStore) VerifyToken(_ context.Context, plaintext string) (auth.Principal, error) {
	p, ok := f.principals[plaintext]
	if !ok {
		return auth.Principal{}, auth.ErrInvalidToken
	}
	return p, nil
}
func (f *fakeTokenStore) RevokeToken(context.Context, string, string) error { return nil }
func (f *fakeTokenStore) ListTokens(context.Context, string, auth.TokenListFilter) (auth.TokenPage, error) {
	return auth.TokenPage{}, nil
}
func (f *fakeTokenStore) LastUsedForUsers(context.Context, string, []string) (map[string]time.Time, error) {
	return nil, nil
}

type fakeUsageStore struct{}

func (f *fakeUsageStore) RecordRequest(context.Context, string, string, int64, bool) error {
	return nil
}
func (f *fakeUsageStore) TenantUsage(context.Context, string) ([]usage.Counters, error) {
	return nil, nil
}

// fakeEntitlement grants only entitlement.FeatureHostedRegistry, and only
// while licensed is set, so a test can lapse the license mid-run.
type fakeEntitlement struct{ licensed atomic.Bool }

func (f *fakeEntitlement) LimitsFor(context.Context, string) (entitlement.Limits, error) {
	return entitlement.Limits{}, nil
}
func (f *fakeEntitlement) HasFeature(_ context.Context, _ string, feature entitlement.Feature) (bool, error) {
	return f.licensed.Load() && feature == entitlement.FeatureHostedRegistry, nil
}

// recordingAudit keeps the audit events the handler records.
type recordingAudit struct {
	mu     sync.Mutex
	events []audit.Event
}

func (r *recordingAudit) Record(_ context.Context, e audit.Event) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
	return nil
}

func (r *recordingAudit) take() []audit.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.events
	r.events = nil
	return out
}

// env is the wiring of the hosted apt tests against the real Postgres store: a
// fresh tenant with a hosted registry (hostedSlug), a hosted registry with
// tenant signing (signedSlug), one that signs and expires (expiringSlug) and a
// mirror (mirrorSlug) whose fake upstream counts its requests; plus a second
// tenant with its own hosted registry of the same slug.
type env struct {
	deps     api.Deps
	handler  *apthosted.Handler
	store    aptpackage.Store
	keys     signingkeys.Store
	blobs    *memstore.Store
	ent      *fakeEntitlement
	audits   *recordingAudit
	gateway  *cache.Gateway
	database *bun.DB
	router   http.Handler
	regs     *registriespg.Store

	tenant, org string
	hosted      registries.Registry
	signed      registries.Registry
	expiring    registries.Registry
	mirror      registries.Registry
	otherTenant string
	otherHosted registries.Registry

	upstreamHits atomic.Int64

	// namespace is set by enableNamespace.
	namespace *namespaceWiring

	clockMu sync.Mutex
	clock   time.Time
}

// now is the handler's clock, which tests move with advance.
func (e *env) now() time.Time {
	e.clockMu.Lock()
	defer e.clockMu.Unlock()
	return e.clock
}

func (e *env) advance(d time.Duration) {
	e.clockMu.Lock()
	defer e.clockMu.Unlock()
	e.clock = e.clock.Add(d)
}

// newEnv needs KURRA_TEST_DATABASE_URL and self-skips without it.
func newEnv(t *testing.T) *env {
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
	t.Cleanup(func() { database.Close() })
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	organization, err := orgpg.New(database).CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenants := tenancypg.New(database, rbacpg.New(database))
	suffix := strconv.FormatInt(time.Now().UnixNano(), 36)
	tenant, err := tenants.CreateTenant(ctx, organization.ID, "Acme", "apt-hosted-"+suffix)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	other, err := tenants.CreateTenant(ctx, organization.ID, "Other", "apt-hosted-other-"+suffix)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}

	e := &env{blobs: memstore.New(), ent: &fakeEntitlement{}, database: database, tenant: tenant.ID, org: organization.ID, otherTenant: other.ID}
	e.ent.licensed.Store(true)
	e.clock = time.Now().UTC().Truncate(time.Second)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.upstreamHits.Add(1)
		switch r.URL.Path {
		case "/dists/stable/InRelease":
			_, _ = w.Write([]byte("Suite: stable\n"))
		case "/pool/main/u/up/up_1.0_amd64.deb":
			_, _ = w.Write([]byte("upstream deb bytes"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(upstream.Close)

	regStore := registriespg.New(database, "")
	e.regs = regStore
	off := false
	create := func(tenantID string, kind registries.Kind, slug, upstreamURL string, settings map[string]any) registries.Registry {
		reg := registries.Registry{TenantID: tenantID, Ecosystem: registries.Apt, Kind: kind, Slug: slug, DisplayName: slug, UpstreamURL: upstreamURL, Settings: settings}
		if kind == registries.KindHosted {
			reg.StrictMode = &off
		}
		r, err := regStore.Create(ctx, reg)
		if err != nil {
			t.Fatalf("create %s registry %s: %v", kind, slug, err)
		}
		return r
	}
	e.hosted = create(tenant.ID, registries.KindHosted, hostedSlug, "", nil)
	e.signed = create(tenant.ID, registries.KindHosted, signedSlug, "", map[string]any{"signing": "tenant"})
	e.expiring = create(tenant.ID, registries.KindHosted, expiringSlug, "", map[string]any{"signing": "tenant", "valid_until_days": 4})
	e.mirror = create(tenant.ID, registries.KindMirror, mirrorSlug, upstream.URL, nil)
	e.otherHosted = create(other.ID, registries.KindHosted, hostedSlug, "", nil)

	e.store = aptpackagepg.New(database)
	e.keys = signingkeyspg.New(database)
	manager := registry.NewManager()
	e.gateway = cache.New(manager, storagetest.Shared{Store: e.blobs})
	e.audits = &recordingAudit{}
	e.handler = &apthosted.Handler{Store: e.store, Gateway: e.gateway, Usage: &fakeUsageStore{}, Keys: e.keys, Entitlement: e.ent,
		Governance: hosted.NewDefault(e.audits, nil, nil), Reservations: reservationspg.New(database), Now: e.now}
	roles := rbactest.NewStore()
	deleter, err := roles.CreateRole(ctx, tenant.ID, "deleter", "", rbactest.Keys(rbac.PermissionAptPull, rbac.PermissionAptDelete))
	if err != nil {
		t.Fatalf("CreateRole: %v", err)
	}
	e.deps = api.Deps{
		Registry: manager,
		Gateway:  e.gateway,
		Tokens: &fakeTokenStore{principals: map[string]auth.Principal{
			tokenMember:  {TenantID: tenant.ID, OrganizationID: organization.ID, UserID: "user-member", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
			tokenAdmin:   {TenantID: tenant.ID, OrganizationID: organization.ID, UserID: "user-admin", Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin)},
			tokenReader:  {TenantID: tenant.ID, OrganizationID: organization.ID, UserID: "user-reader", Role: tenancy.RoleReader, RoleID: string(tenancy.RoleReader)},
			tokenOther:   {TenantID: other.ID, OrganizationID: organization.ID, UserID: "user-other", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
			tokenDeleter: {TenantID: tenant.ID, OrganizationID: organization.ID, UserID: "user-deleter", Role: tenancy.RolePublisher, RoleID: deleter.ID},
		}},
		PermissionResolver:   api.NewPermissionResolver(roles, nil),
		RegistryResolver:     registries.NewResolver(regStore, registries.WithResolverTTL(0)),
		Registries:           regStore,
		BaseURL:              "https://kurra.example.com",
		AptHosted:            e.handler,
		Usage:                &fakeUsageStore{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		ExtendRoutes: func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
			e.handler.RegisterRoutes(admin, d.Registries)
		},
	}
	e.router = api.NewRouter(e.deps)
	return e
}

func registriesStore(e *env) *registriespg.Store { return e.regs }

// httptestGet sends an admin API GET with a bearer token.
func httptestGet(e *env, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	return serve(e.router, req)
}

func serve(router http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func requireStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, want, rec.Body.String())
	}
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (e *env) adminPath(reg registries.Registry, rest string) string {
	return "/api/v1/tenants/" + reg.TenantID + "/registries/" + reg.ID + rest
}

// deb is one .deb to upload.
type deb struct {
	name, version, arch string
	opts                debfiletest.Options
}

func (d deb) bytes() []byte {
	o := d.opts
	o.Package, o.Version, o.Arch = d.name, d.version, d.arch
	return debfiletest.Build(o)
}

// uploadForm is the form of an upload; empty fields are left out.
type uploadForm struct {
	data      []byte
	filename  string
	suite     string
	component string
}

func uploadRequest(t *testing.T, token, path string, f uploadForm) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if f.suite != "" {
		if err := mw.WriteField("suite", f.suite); err != nil {
			t.Fatal(err)
		}
	}
	if f.component != "" {
		if err := mw.WriteField("component", f.component); err != nil {
			t.Fatal(err)
		}
	}
	if f.data != nil {
		name := f.filename
		if name == "" {
			name = "package.deb"
		}
		part, err := mw.CreateFormFile("deb", name)
		if err != nil {
			t.Fatalf("create deb field: %v", err)
		}
		if _, err := part.Write(f.data); err != nil {
			t.Fatalf("write deb bytes: %v", err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, path, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	return req
}

// upload posts a package to a registry of the env's tenant as the publisher.
func (e *env) upload(t *testing.T, reg registries.Registry, f uploadForm) *httptest.ResponseRecorder {
	t.Helper()
	return serve(e.router, uploadRequest(t, tokenMember, e.adminPath(reg, "/apt-packages"), f))
}

// publish uploads d to suite/component, failing the test unless it is created.
func (e *env) publish(t *testing.T, reg registries.Registry, suite string, d deb) {
	t.Helper()
	if rec := e.upload(t, reg, uploadForm{data: d.bytes(), suite: suite}); rec.Code != http.StatusCreated {
		t.Fatalf("upload %s %s: status = %d, body = %s", d.name, d.version, rec.Code, rec.Body.String())
	}
}

// get sends a repository request the way apt does: Basic with the token as the
// password.
func (e *env) get(path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if token != "" {
		req.SetBasicAuth("token", token)
	}
	return serve(e.router, req)
}

func (e *env) getMember(path string) *httptest.ResponseRecorder { return e.get(path, tokenMember) }

func (e *env) readFile(t *testing.T, path string) []byte {
	t.Helper()
	rec := e.getMember(path)
	requireStatus(t, rec, http.StatusOK)
	return rec.Body.Bytes()
}

// pending fetches a suite's pending Release file as the admin.
func (e *env) pending(t *testing.T, reg registries.Registry, suite string) (revision string, release []byte) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, e.adminPath(reg, "/apt/suites/"+suite+"/pending-release"), nil)
	req.Header.Set("Authorization", "Bearer "+tokenAdmin)
	rec := serve(e.router, req)
	requireStatus(t, rec, http.StatusOK)
	return rec.Header().Get("X-Kurra-Snapshot-Revision"), rec.Body.Bytes()
}

// putSignatures uploads signature documents for a suite's pending Release
// file; either may be nil.
func (e *env) putSignatures(reg registries.Registry, suite, revision string, releaseGPG, inRelease []byte) *httptest.ResponseRecorder {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if releaseGPG != nil {
		part, _ := mw.CreateFormFile("release_gpg", "Release.gpg")
		_, _ = part.Write(releaseGPG)
	}
	if inRelease != nil {
		part, _ := mw.CreateFormFile("in_release", "InRelease")
		_, _ = part.Write(inRelease)
	}
	_ = mw.Close()
	path := e.adminPath(reg, "/apt/suites/"+suite+"/pending-release/signature")
	if revision != "" {
		path += "?revision=" + revision
	}
	req := httptest.NewRequest(http.MethodPut, path, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+tokenAdmin)
	return serve(e.router, req)
}

// registerKeys registers armored public keys on a registry as the tenant's
// admin would.
func (e *env) registerKeys(t *testing.T, reg registries.Registry, armoredKeys []byte) []signingkeys.Key {
	t.Helper()
	parsed, err := signingkeys.Parse(armoredKeys)
	if err != nil {
		t.Fatalf("parse keys: %v", err)
	}
	keys, err := e.keys.Add(context.Background(), reg.TenantID, reg.ID, "test", "user-admin", parsed)
	if err != nil {
		t.Fatalf("add keys: %v", err)
	}
	return keys
}

// signer is a tenant's OpenPGP key: the public half is registered on the
// registry, the private half signs Release the way the tenant would outside
// kurra.
type signer struct {
	entity *openpgp.Entity
}

func newSigner(t *testing.T) signer {
	t.Helper()
	e, err := openpgp.NewEntity("Tenant Signer", "", "signer@example.test", nil)
	if err != nil {
		t.Fatalf("NewEntity: %v", err)
	}
	return signer{entity: e}
}

func (s signer) public(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := armor.Encode(&buf, openpgp.PublicKeyType, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.entity.Serialize(w); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// detach returns the armored detached signature of data (a Release.gpg).
func (s signer) detach(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := openpgp.ArmoredDetachSign(&buf, s.entity, bytes.NewReader(data), nil); err != nil {
		t.Fatalf("sign: %v", err)
	}
	return buf.Bytes()
}

// detachBinary returns the binary detached signature of data.
func (s signer) detachBinary(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := openpgp.DetachSign(&buf, s.entity, bytes.NewReader(data), nil); err != nil {
		t.Fatalf("sign: %v", err)
	}
	return buf.Bytes()
}

// clearsign returns the cleartext signed form of data (an InRelease).
func (s signer) clearsign(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := clearsign.Encode(&buf, s.entity.PrivateKey, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(w, bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// signAndActivate signs a suite's pending Release file with both documents and
// uploads them, failing the test unless it is accepted. It returns the Release.
func (e *env) signAndActivate(t *testing.T, reg registries.Registry, suite string, s signer) []byte {
	t.Helper()
	revision, release := e.pending(t, reg, suite)
	rec := e.putSignatures(reg, suite, revision, s.detach(t, release), s.clearsign(t, release))
	requireStatus(t, rec, http.StatusOK)
	return release
}

// field returns the value of a Release or Packages field.
func field(doc, name string) string {
	for _, line := range strings.Split(doc, "\n") {
		if v, ok := strings.CutPrefix(line, name+":"); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
