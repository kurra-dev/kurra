package apkhosted_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/apkfile"
	"github.com/kurra-dev/kurra/internal/apkfile/apkfiletest"
	"github.com/kurra-dev/kurra/internal/apkhosted"
	"github.com/kurra-dev/kurra/internal/apkpackage"
	apkpackagepg "github.com/kurra-dev/kurra/internal/apkpackage/postgres"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/db"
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
	hostedSlug  = "corp"
	signedSlug  = "signed"
	mirrorSlug  = "alpine"
	tokenMember = "kurra_member" // a publisher in the env's tenant
	tokenAdmin  = "kurra_admin"  // an administrator of the env's tenant
	tokenReader = "kurra_reader" // a reader in the env's tenant
	// tokenDeleter holds apk:pull and apk:delete in the env's tenant, not
	// apk:publish or registries:admin.
	tokenDeleter = "kurra_deleter"
	keyName      = "corp@example.test-5f3a9c10.rsa.pub"
	branch       = "v3.20"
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

// env is the wiring of the hosted apk tests against the real Postgres store: a
// fresh tenant with a hosted registry (hostedSlug), a hosted registry with
// tenant signing (signedSlug) and a mirror (mirrorSlug).
type env struct {
	handler  *apkhosted.Handler
	store    apkpackage.Store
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
	mirror      registries.Registry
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
	tenant, err := tenants.CreateTenant(ctx, organization.ID, "Acme", "apk-hosted-"+suffix)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}

	e := &env{blobs: memstore.New(), ent: &fakeEntitlement{}, database: database, tenant: tenant.ID, org: organization.ID}
	e.ent.licensed.Store(true)

	regStore := registriespg.New(database, "")
	e.regs = regStore
	off := false
	create := func(kind registries.Kind, slug, upstreamURL string, settings map[string]any) registries.Registry {
		reg := registries.Registry{TenantID: tenant.ID, Ecosystem: registries.Apk, Kind: kind, Slug: slug, DisplayName: slug, UpstreamURL: upstreamURL, Settings: settings}
		if kind == registries.KindHosted {
			reg.StrictMode = &off
		}
		r, err := regStore.Create(ctx, reg)
		if err != nil {
			t.Fatalf("create %s registry %s: %v", kind, slug, err)
		}
		return r
	}
	e.hosted = create(registries.KindHosted, hostedSlug, "", nil)
	e.signed = create(registries.KindHosted, signedSlug, "", map[string]any{"signing": "tenant"})
	e.mirror = create(registries.KindMirror, mirrorSlug, "https://dl-cdn.alpinelinux.org/alpine", nil)

	e.store = apkpackagepg.New(database)
	e.keys = signingkeyspg.New(database)
	manager := registry.NewManager()
	e.gateway = cache.New(manager, storagetest.Shared{Store: e.blobs})
	e.audits = &recordingAudit{}
	e.handler = &apkhosted.Handler{Store: e.store, Gateway: e.gateway, Usage: &fakeUsageStore{}, Keys: e.keys, Entitlement: e.ent,
		Governance: hosted.NewDefault(e.audits, nil, nil), Reservations: reservationspg.New(database)}
	roles := rbactest.NewStore()
	deleter, err := roles.CreateRole(ctx, tenant.ID, "deleter", "", rbactest.Keys(rbac.PermissionApkPull, rbac.PermissionApkDelete))
	if err != nil {
		t.Fatalf("CreateRole: %v", err)
	}
	deps := api.Deps{
		Registry: manager,
		Gateway:  e.gateway,
		Tokens: &fakeTokenStore{principals: map[string]auth.Principal{
			tokenMember:  {TenantID: tenant.ID, OrganizationID: organization.ID, UserID: "user-member", Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher)},
			tokenAdmin:   {TenantID: tenant.ID, OrganizationID: organization.ID, UserID: "user-admin", Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin)},
			tokenReader:  {TenantID: tenant.ID, OrganizationID: organization.ID, UserID: "user-reader", Role: tenancy.RoleReader, RoleID: string(tenancy.RoleReader)},
			tokenDeleter: {TenantID: tenant.ID, OrganizationID: organization.ID, UserID: "user-deleter", Role: tenancy.RolePublisher, RoleID: deleter.ID},
		}},
		PermissionResolver:   api.NewPermissionResolver(roles, nil),
		RegistryResolver:     registries.NewResolver(regStore, registries.WithResolverTTL(0)),
		Registries:           regStore,
		BaseURL:              "https://kurra.example.com",
		ApkHosted:            e.handler,
		Usage:                &fakeUsageStore{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		ExtendRoutes: func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
			e.handler.RegisterRoutes(admin, d.Registries)
		},
	}
	e.router = api.NewRouter(deps)
	return e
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

func (e *env) adminPath(reg registries.Registry, rest string) string {
	return "/api/v1/tenants/" + reg.TenantID + "/registries/" + reg.ID + rest
}

// pkg is one .apk to upload.
type pkg struct {
	name, version, arch string
	key                 *rsa.PrivateKey
	keyName             string
}

func (p pkg) bytes() []byte {
	return apkfiletest.Build(apkfiletest.Options{
		Name: p.name, Version: p.version, Arch: p.arch, SignKey: p.key, KeyName: p.keyName,
		Files: map[string]string{"usr/bin/" + p.name: p.name + " " + p.version},
	})
}

func (p pkg) filename() string { return p.name + "-" + p.version + ".apk" }

// apkBytesWithFile builds p with a different payload, so same name, version and
// architecture with other content.
func apkBytesWithFile(p pkg, payload string) []byte {
	return apkfiletest.Build(apkfiletest.Options{
		Name: p.name, Version: p.version, Arch: p.arch, SignKey: p.key, KeyName: p.keyName,
		Files: map[string]string{"usr/share/" + p.name: payload},
	})
}

// create makes another hosted registry of the env's tenant, strict mode off.
func (e *env) create(t *testing.T, slug string, settings map[string]any) registries.Registry {
	t.Helper()
	off := false
	r, err := e.regs.Create(context.Background(), registries.Registry{
		TenantID: e.tenant, Ecosystem: registries.Apk, Kind: registries.KindHosted, Slug: slug, DisplayName: slug,
		StrictMode: &off, Settings: settings,
	})
	if err != nil {
		t.Fatalf("create registry %s: %v", slug, err)
	}
	return r
}

// uploadForm is the form of an upload; empty fields are left out.
type uploadForm struct {
	data         []byte
	filename     string
	branch       string
	repositories string
}

func (e *env) uploadAs(t *testing.T, token string, reg registries.Registry, f uploadForm) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if f.branch != "" {
		_ = mw.WriteField("branch", f.branch)
	}
	if f.repositories != "" {
		_ = mw.WriteField("repositories", f.repositories)
	}
	if f.data != nil {
		name := f.filename
		if name == "" {
			name = "package.apk"
		}
		part, err := mw.CreateFormFile("apk", name)
		if err != nil {
			t.Fatalf("create apk field: %v", err)
		}
		_, _ = part.Write(f.data)
	}
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, e.adminPath(reg, "/apk-packages"), &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	return serve(e.router, req)
}

func (e *env) upload(t *testing.T, reg registries.Registry, f uploadForm) *httptest.ResponseRecorder {
	t.Helper()
	return e.uploadAs(t, tokenMember, reg, f)
}

// publish uploads p to the branch's main repository, failing the test unless it
// is created.
func (e *env) publish(t *testing.T, reg registries.Registry, p pkg) {
	t.Helper()
	rec := e.upload(t, reg, uploadForm{data: p.bytes(), filename: p.filename(), branch: branch})
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload %s: status = %d, body = %s", p.filename(), rec.Code, rec.Body.String())
	}
}

// get sends a repository request the way apk does: Basic with the token as the
// password.
func (e *env) get(reg registries.Registry, rest, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/apk/"+reg.Slug+"/"+rest, nil)
	if token != "" {
		req.SetBasicAuth("token", token)
	}
	return serve(e.router, req)
}

func (e *env) readIndex(t *testing.T, reg registries.Registry, arch string) []byte {
	t.Helper()
	return e.readIndexOf(t, reg, "main", arch)
}

func (e *env) readIndexOf(t *testing.T, reg registries.Registry, repo, arch string) []byte {
	t.Helper()
	rec := e.get(reg, branch+"/"+repo+"/"+arch+"/APKINDEX.tar.gz", tokenMember)
	requireStatus(t, rec, http.StatusOK)
	return rec.Body.Bytes()
}

func (e *env) indexNames(t *testing.T, reg registries.Registry, arch string) []string {
	t.Helper()
	return e.indexNamesOf(t, reg, "main", arch)
}

// indexNamesOf lists name-version of the packages the served index of
// branch/repo/arch lists.
func (e *env) indexNamesOf(t *testing.T, reg registries.Registry, repo, arch string) []string {
	t.Helper()
	idx, err := apkfile.ParseIndex(bytes.NewReader(e.readIndexOf(t, reg, repo, arch)))
	if err != nil {
		t.Fatalf("parse served index: %v", err)
	}
	var out []string
	for _, en := range idx.Entries {
		out = append(out, en.Name+"-"+en.Version)
	}
	return out
}

func (e *env) admin(method, path, token string, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return serve(e.router, req)
}

// signer is a tenant's RSA key: the public half is registered on the
// registry, the private half signs outside kurra.
type signer struct {
	key  *rsa.PrivateKey
	name string
}

func newSigner(t *testing.T) signer {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return signer{key: k, name: keyName}
}

// pkg is an x86_64 package signed by the key, as abuild would sign it.
func (s signer) pkg(name, version string) pkg {
	return pkg{name: name, version: version, arch: "x86_64", key: s.key, keyName: s.name}
}

func (s signer) publicPEM(t *testing.T) string {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(&s.key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

// register adds the public key to the registry, labelled with its key name.
func (e *env) register(t *testing.T, reg registries.Registry, s signer) {
	t.Helper()
	parsed, err := signingkeys.ParseRSA([]byte(s.publicPEM(t)))
	if err != nil {
		t.Fatalf("parse key: %v", err)
	}
	if _, err := e.keys.Add(context.Background(), reg.TenantID, reg.ID, s.name, "user-admin", []signingkeys.ParsedKey{parsed}); err != nil {
		t.Fatalf("add key: %v", err)
	}
}

// sign makes the raw signature of data, as openssl would.
func (s signer) sign(t *testing.T, algo apkfile.HashAlgo, data []byte) []byte {
	t.Helper()
	sig, err := rsa.SignPKCS1v15(rand.Reader, s.key, algo.Hash(), algo.Sum(data))
	if err != nil {
		t.Fatal(err)
	}
	return sig
}

func (e *env) repoPath(reg registries.Registry, repo, arch, rest string) string {
	return e.adminPath(reg, "/apk/repositories/"+branch+"/"+repo+"/"+arch+"/"+rest)
}

// pending fetches the pending index content of branch/main/arch as the admin.
func (e *env) pending(t *testing.T, reg registries.Registry, arch string) (revision string, content []byte) {
	t.Helper()
	rec := e.admin(http.MethodGet, e.repoPath(reg, "main", arch, "pending-index"), tokenAdmin, nil)
	requireStatus(t, rec, http.StatusOK)
	return rec.Header().Get("X-Kurra-Snapshot-Revision"), rec.Body.Bytes()
}

// putSignature uploads the raw signature of a pending index.
func (e *env) putSignature(reg registries.Registry, arch, query string, sig []byte) *httptest.ResponseRecorder {
	return e.adminRaw(http.MethodPut, e.repoPath(reg, "main", arch, "pending-index/signature")+"?"+query, tokenAdmin, sig)
}

func (e *env) adminRaw(method, path, token string, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/octet-stream")
	return serve(e.router, req)
}

func sigQuery(s signer, revision string) string {
	q := "key_name=" + s.name + "&hash=sha256"
	if revision != "" {
		q += "&revision=" + revision
	}
	return q
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
