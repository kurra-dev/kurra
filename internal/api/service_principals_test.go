package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// spWorld is an in-memory auth.TokenStore and auth.ServicePrincipalStore with
// the Postgres store's semantics: a user token dies with its owner's
// membership, and a service principal's token is bounded by, and dies with,
// the live principal.
type spWorld struct {
	mu      sync.Mutex
	members map[string]string // user id -> role id
	sps     map[string]*spRecord
	tokens  map[string]*spToken // by plaintext
}

type spRecord struct {
	sp      auth.ServicePrincipal
	deleted bool
}

type spToken struct {
	token     auth.Token
	principal auth.Principal
	revoked   bool
}

func newSPWorld() *spWorld {
	return &spWorld{members: map[string]string{}, sps: map[string]*spRecord{}, tokens: map[string]*spToken{}}
}

// addMember gives userID a membership with roleID and returns a token that
// acts with the role's full permissions, like a session.
func (w *spWorld) addMember(userID, roleID string) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.members[userID] = roleID
	plaintext := "kurra_user_" + userID
	w.tokens[plaintext] = &spToken{
		token:     auth.Token{ID: uuid.NewString(), TenantID: walkTenant, CreatedBy: userID},
		principal: auth.Principal{TenantID: walkTenant, OrganizationID: walkOrg, UserID: userID, Role: tenancy.Role(roleID), RoleID: roleID},
	}
	return plaintext
}

func (w *spWorld) removeMember(userID string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.members, userID)
}

func (w *spWorld) CreateToken(context.Context, string, string, tenancy.Role, string) (auth.Token, error) {
	panic("not used")
}

func (w *spWorld) VerifyToken(_ context.Context, plaintext string) (auth.Principal, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	t, ok := w.tokens[plaintext]
	if !ok || t.revoked {
		return auth.Principal{}, auth.ErrInvalidToken
	}
	p := t.principal
	p.TokenID = t.token.ID
	switch {
	case p.ServicePrincipalID != "":
		r, ok := w.sps[p.ServicePrincipalID]
		if !ok || r.deleted || r.sp.Disabled {
			return auth.Principal{}, auth.ErrInvalidToken
		}
		p.OwnerRoleID = r.sp.RoleID
	case p.UserID != "":
		role, ok := w.members[p.UserID]
		if !ok {
			return auth.Principal{}, auth.ErrInvalidToken
		}
		p.OwnerRoleID = role
	}
	return p, nil
}

func (w *spWorld) RevokeToken(_ context.Context, tenantID, id string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, t := range w.tokens {
		if t.token.ID == id && t.token.TenantID == tenantID {
			t.revoked = true
			return nil
		}
	}
	return tenancy.ErrNotFound
}

func (w *spWorld) ListTokens(_ context.Context, tenantID string, filter auth.TokenListFilter) (auth.TokenPage, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var page auth.TokenPage
	for _, t := range w.tokens {
		if t.revoked || t.token.TenantID != tenantID ||
			filter.ServicePrincipalID != "" && t.token.ServicePrincipalID != filter.ServicePrincipalID ||
			filter.CreatedBy != "" && t.token.CreatedBy != filter.CreatedBy {
			continue
		}
		page.Records = append(page.Records, t.token)
	}
	return page, nil
}

func (w *spWorld) LastUsedForUsers(context.Context, string, []string) (map[string]time.Time, error) {
	return nil, nil
}

func (w *spWorld) live(tenantID, id string) (*spRecord, error) {
	r, ok := w.sps[id]
	if !ok || r.deleted || r.sp.TenantID != tenantID {
		return nil, tenancy.ErrNotFound
	}
	return r, nil
}

func (w *spWorld) nameTaken(tenantID, name, except string) bool {
	for id, r := range w.sps {
		if id != except && !r.deleted && r.sp.TenantID == tenantID && strings.EqualFold(r.sp.Name, name) {
			return true
		}
	}
	return false
}

func (w *spWorld) CreateServicePrincipal(_ context.Context, tenantID, name, description, roleID, createdBy string) (auth.ServicePrincipal, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.nameTaken(tenantID, name, "") {
		return auth.ServicePrincipal{}, auth.ErrServicePrincipalNameTaken
	}
	now := time.Now()
	sp := auth.ServicePrincipal{
		ID: uuid.NewString(), TenantID: tenantID, Name: name, Description: description,
		Role: tenancy.Role(roleID), RoleID: roleID, CreatedBy: createdBy, CreatedAt: now, UpdatedAt: now,
	}
	w.sps[sp.ID] = &spRecord{sp: sp}
	return sp, nil
}

func (w *spWorld) GetServicePrincipal(_ context.Context, tenantID, id string) (auth.ServicePrincipal, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	r, err := w.live(tenantID, id)
	if err != nil {
		return auth.ServicePrincipal{}, err
	}
	return r.sp, nil
}

func (w *spWorld) ListServicePrincipals(_ context.Context, tenantID string, _ auth.ServicePrincipalListFilter) (auth.ServicePrincipalPage, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var page auth.ServicePrincipalPage
	for _, r := range w.sps {
		if !r.deleted && r.sp.TenantID == tenantID {
			page.Records = append(page.Records, r.sp)
		}
	}
	return page, nil
}

func (w *spWorld) UpdateServicePrincipal(_ context.Context, tenantID, id string, u auth.ServicePrincipalUpdate) (auth.ServicePrincipal, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	r, err := w.live(tenantID, id)
	if err != nil {
		return auth.ServicePrincipal{}, err
	}
	if u.Name != nil {
		if w.nameTaken(tenantID, *u.Name, id) {
			return auth.ServicePrincipal{}, auth.ErrServicePrincipalNameTaken
		}
		r.sp.Name = *u.Name
	}
	if u.Description != nil {
		r.sp.Description = *u.Description
	}
	if u.RoleID != nil {
		r.sp.RoleID, r.sp.Role = *u.RoleID, tenancy.Role(*u.RoleID)
	}
	if u.Disabled != nil {
		r.sp.Disabled = *u.Disabled
	}
	return r.sp, nil
}

func (w *spWorld) DeleteServicePrincipal(_ context.Context, tenantID, id string) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	r, err := w.live(tenantID, id)
	if err != nil {
		return 0, err
	}
	r.deleted = true
	n := 0
	for _, t := range w.tokens {
		if t.token.ServicePrincipalID == id && !t.revoked {
			t.revoked = true
			n++
		}
	}
	return n, nil
}

func (w *spWorld) CreateServicePrincipalToken(_ context.Context, tenantID, spID, name string, expiresAt *time.Time, scope auth.TokenScope) (auth.Token, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	r, err := w.live(tenantID, spID)
	if err != nil {
		return auth.Token{}, err
	}
	if r.sp.Disabled {
		return auth.Token{}, auth.ErrServicePrincipalDisabled
	}
	plaintext := "kurra_sp_" + uuid.NewString()
	perms := map[string]struct{}{}
	for _, p := range scope.Permissions {
		perms[p] = struct{}{}
	}
	regs := map[string]struct{}{}
	for _, id := range scope.RegistryIDs {
		regs[id] = struct{}{}
	}
	stored := auth.Token{
		ID: uuid.NewString(), TenantID: tenantID, Name: name, Role: r.sp.Role,
		CreatedAt: time.Now(), ExpiresAt: expiresAt, ServicePrincipalID: spID, Scope: scope,
	}
	w.tokens[plaintext] = &spToken{token: stored, principal: auth.Principal{
		TenantID: tenantID, OrganizationID: walkOrg, Role: r.sp.Role, RoleID: r.sp.RoleID,
		TokenPermissions: perms, RegistryScope: scope.RegistryScope, RegistryIDs: regs, ServicePrincipalID: spID,
	}}
	minted := stored
	minted.Plaintext = plaintext
	return minted, nil
}

func (w *spWorld) RevokeServicePrincipalToken(_ context.Context, tenantID, spID, tokenID string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, t := range w.tokens {
		if t.token.ID == tokenID && t.token.TenantID == tenantID && t.token.ServicePrincipalID == spID {
			t.revoked = true
			return nil
		}
	}
	return tenancy.ErrNotFound
}

var (
	_ auth.TokenStore            = (*spWorld)(nil)
	_ auth.ServicePrincipalStore = (*spWorld)(nil)
)

// spEnv is the full router over spWorld, with a mirror and a hosted registry
// of every path ecosystem.
type spEnv struct {
	t      *testing.T
	engine *gin.Engine
	world  *spWorld
	rbac   *rbactest.Store
	audit  *recordingAuditStore
	admin  string            // a token of the admin who creates principals
	npmA   string            // the npm mirror registry
	npmB   string            // the npm hosted registry
	custom map[string]string // custom role name -> id
}

func newSPEnv(t *testing.T) *spEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)
	world := newSPWorld()
	rbacStore := rbactest.NewStore()
	regs := newFakeRegistryStore()
	deps := routeWalkDeps(t, world, NewPermissionResolver(rbacStore, nil), regs)
	logger, recorded := newRecordingAudit()
	deps.Audit = logger
	deps.RBAC = rbacStore
	deps.ServicePrincipals = world
	deps.Tenancy = &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{walkTenant: {ID: walkTenant, OrganizationID: walkOrg, Name: "Main"}}}
	deps.Org = &fakeAdminOrgStore{organizations: map[string]org.Organization{walkOrg: {ID: walkOrg, Name: "Acme"}}}

	env := &spEnv{t: t, world: world, rbac: rbacStore, audit: recorded, custom: map[string]string{}}
	env.npmA = rekeyRegistry(t, regs, ecosystem.NPM, string(registries.KindMirror))
	env.npmB = rekeyRegistry(t, regs, ecosystem.NPM, string(registries.KindHosted))
	engine, ok := NewRouter(deps).(*gin.Engine)
	if !ok {
		t.Fatal("NewRouter did not return a *gin.Engine")
	}
	env.engine = engine
	env.admin = world.addMember("u-admin", "admin")
	return env
}

// rekeyRegistry gives the registry a UUID id, as token registry scopes need.
func rekeyRegistry(t *testing.T, store *fakeRegistryStore, ecosystem ecosystem.Ecosystem, slug string) string {
	t.Helper()
	store.mu.Lock()
	defer store.mu.Unlock()
	for id, r := range store.rows {
		if string(r.Ecosystem) != string(ecosystem) || r.Slug != slug {
			continue
		}
		delete(store.rows, id)
		r.ID = uuid.NewString()
		store.rows[r.ID] = r
		for i, o := range store.order {
			if o == id {
				store.order[i] = r.ID
			}
		}
		return r.ID
	}
	t.Fatalf("no %s registry %q", ecosystem, slug)
	return ""
}

func (e *spEnv) customRole(name string, keys ...rbac.Permission) {
	e.t.Helper()
	role, err := e.rbac.CreateRole(context.Background(), walkTenant, name, "", rbactest.Keys(keys...))
	if err != nil {
		e.t.Fatalf("create role %s: %v", name, err)
	}
	e.custom[name] = role.ID
}

func (e *spEnv) do(method, path, token string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	var r *http.Request
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			e.t.Fatal(err)
		}
		r = httptest.NewRequest(method, path, bytes.NewReader(raw))
		r.Header.Set("Content-Type", "application/json")
	} else {
		r = httptest.NewRequest(method, path, nil)
	}
	r.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	e.engine.ServeHTTP(rec, r)
	return rec
}

const spBase = "/api/v1/tenants/" + walkTenant + "/service-principals"

func (e *spEnv) create(token, name, role string) (auth.ServicePrincipal, *httptest.ResponseRecorder) {
	e.t.Helper()
	rec := e.do(http.MethodPost, spBase, token, map[string]any{"name": name, "role": role})
	var sp auth.ServicePrincipal
	if rec.Code == http.StatusCreated {
		if err := json.Unmarshal(rec.Body.Bytes(), &sp); err != nil {
			e.t.Fatal(err)
		}
	}
	return sp, rec
}

func (e *spEnv) mustCreate(name, role string) auth.ServicePrincipal {
	e.t.Helper()
	sp, rec := e.create(e.admin, name, role)
	if rec.Code != http.StatusCreated {
		e.t.Fatalf("create %s: status = %d, want 201 (%s)", name, rec.Code, rec.Body)
	}
	return sp
}

func (e *spEnv) mint(token, spID string, body map[string]any) (auth.Token, *httptest.ResponseRecorder) {
	e.t.Helper()
	rec := e.do(http.MethodPost, spBase+"/"+spID+"/tokens", token, body)
	var tok auth.Token
	if rec.Code == http.StatusCreated {
		if err := json.Unmarshal(rec.Body.Bytes(), &tok); err != nil {
			e.t.Fatal(err)
		}
	}
	return tok, rec
}

func (e *spEnv) mustMint(spID string, body map[string]any) auth.Token {
	e.t.Helper()
	tok, rec := e.mint(e.admin, spID, body)
	if rec.Code != http.StatusCreated {
		e.t.Fatalf("mint: status = %d, want 201 (%s)", rec.Code, rec.Body)
	}
	return tok
}

func (e *spEnv) events(action string) []audit.Event {
	var out []audit.Event
	for _, ev := range e.audit.events {
		if ev.Action == action {
			out = append(out, ev)
		}
	}
	return out
}

func wantStatus(t *testing.T, what string, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("%s: status = %d, want %d (%s)", what, rec.Code, want, strings.TrimSpace(rec.Body.String()))
	}
}

func wantCode(t *testing.T, what string, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	wantStatus(t, what, rec, status)
	if !strings.Contains(rec.Body.String(), `"code":"`+code+`"`) {
		t.Fatalf("%s: body %s, want code %s", what, rec.Body, code)
	}
}

func TestServicePrincipals_CRUDAndValidation(t *testing.T) {
	e := newSPEnv(t)
	e.customRole("ci-pull", rbac.PermissionNPMPull, rbac.PermissionPyPIPull)
	e.customRole("ci-settings", rbac.PermissionNPMPull, rbac.PermissionSettingsRead)
	e.customRole("empty")

	sp := e.mustCreate("ci-deployer", "publisher")
	if sp.Role != "publisher" || sp.CreatedBy != "u-admin" || sp.Disabled {
		t.Fatalf("created = %+v", sp)
	}
	if ev := e.events(audit.ActionServicePrincipalCreate); len(ev) != 1 || ev[0].Actor != "u-admin" || ev[0].TenantID != walkTenant {
		t.Fatalf("create events = %+v", ev)
	}

	t.Run("names are unique per tenant, ignoring case", func(t *testing.T) {
		_, rec := e.create(e.admin, "CI-Deployer", "reader")
		wantCode(t, "duplicate", rec, http.StatusConflict, CodeConflict)
		_, rec = e.create(e.admin, "  ", "reader")
		wantCode(t, "blank name", rec, http.StatusUnprocessableEntity, CodeValidationError)
	})

	t.Run("the ceiling holds only registry permissions", func(t *testing.T) {
		for _, role := range []string{"admin", "auditor", "security_manager", "ci-settings", "empty", "no-such-role"} {
			_, rec := e.create(e.admin, "bad-"+role, role)
			wantCode(t, role, rec, http.StatusUnprocessableEntity, CodeValidationError)
		}
		for _, role := range []string{"reader", "ci-pull"} {
			e.mustCreate("ok-"+role, role)
		}
		rec := e.do(http.MethodPatch, spBase+"/"+sp.ID, e.admin, map[string]any{"role": "admin"})
		wantCode(t, "patch to admin", rec, http.StatusUnprocessableEntity, CodeValidationError)
	})

	t.Run("read, update and delete", func(t *testing.T) {
		rec := e.do(http.MethodGet, spBase+"/"+sp.ID, e.admin, nil)
		wantStatus(t, "get", rec, http.StatusOK)
		rec = e.do(http.MethodGet, spBase, e.admin, nil)
		wantStatus(t, "list", rec, http.StatusOK)
		var list struct {
			Data []auth.ServicePrincipal `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Data) != 3 {
			t.Fatalf("list = %s (%v), want 3 principals", rec.Body, err)
		}

		rec = e.do(http.MethodPatch, spBase+"/"+sp.ID, e.admin, map[string]any{"description": "deploys", "role": "reader"})
		wantStatus(t, "patch", rec, http.StatusOK)
		rec = e.do(http.MethodPatch, spBase+"/"+sp.ID, e.admin, map[string]any{})
		wantCode(t, "empty patch", rec, http.StatusUnprocessableEntity, CodeValidationError)
		ev := e.events(audit.ActionServicePrincipalUpdate)
		if len(ev) != 1 {
			t.Fatalf("update events = %+v", ev)
		}
		changes, _ := ev[0].Metadata[audit.MetaChanges].(map[string]any)
		role, _ := changes["role"].(map[string]any)
		desc, _ := changes["description"].(map[string]any)
		if role["new"] != "reader" || desc["new"] != "deploys" || changes["name"] != nil || ev[0].Detail != "" {
			t.Fatalf("update changes = %+v", changes)
		}

		wantStatus(t, "delete", e.do(http.MethodDelete, spBase+"/"+sp.ID, e.admin, nil), http.StatusNoContent)
		wantCode(t, "get deleted", e.do(http.MethodGet, spBase+"/"+sp.ID, e.admin, nil), http.StatusNotFound, CodeNotFound)
		wantCode(t, "delete again", e.do(http.MethodDelete, spBase+"/"+sp.ID, e.admin, nil), http.StatusNotFound, CodeNotFound)
		wantCode(t, "not an id", e.do(http.MethodGet, spBase+"/nope", e.admin, nil), http.StatusNotFound, CodeNotFound)
		if ev := e.events(audit.ActionServicePrincipalDelete); len(ev) != 1 {
			t.Fatalf("delete events = %+v", ev)
		}
		e.mustCreate("ci-deployer", "publisher") // the name is free again
	})

	t.Run("permissions gate every route", func(t *testing.T) {
		auditor := e.world.addMember("u-auditor", "auditor")
		publisher := e.world.addMember("u-publisher", "publisher")
		wantStatus(t, "auditor list", e.do(http.MethodGet, spBase, auditor, nil), http.StatusOK)
		_, rec := e.create(auditor, "by-auditor", "reader")
		wantCode(t, "auditor create", rec, http.StatusForbidden, CodeForbidden)
		wantCode(t, "publisher list", e.do(http.MethodGet, spBase, publisher, nil), http.StatusForbidden, CodeForbidden)
	})

	t.Run("a custom role cannot hand a principal registry permissions it lacks", func(t *testing.T) {
		e.customRole("sp-manager", rbac.PermissionServicePrincipalsWrite, rbac.PermissionServicePrincipalsRead, rbac.PermissionNPMPull)
		e.world.addMember("u-manager", e.custom["sp-manager"])
		manager := "kurra_user_u-manager"
		_, rec := e.create(manager, "too-strong", "publisher")
		wantCode(t, "escalation", rec, http.StatusForbidden, CodePermissionEscalation)
		e.customRole("npm-only", rbac.PermissionNPMPull)
		if _, rec := e.create(manager, "npm-puller", "npm-only"); rec.Code != http.StatusCreated {
			t.Fatalf("within the caller's permissions: status = %d (%s)", rec.Code, rec.Body)
		}
	})
}

func TestServicePrincipalToken_Lifecycle(t *testing.T) {
	e := newSPEnv(t)
	e.world.addMember("u-bob", "admin")
	bob := "kurra_user_u-bob"
	sp, rec := e.create(bob, "ci", "publisher")
	wantStatus(t, "create as bob", rec, http.StatusCreated)

	tok, rec := e.mint(bob, sp.ID, map[string]any{
		"name": "ci-pull", "permissions": rbactest.Keys(rbac.PermissionNPMPull),
		"registry_scope": "selected", "registry_ids": []string{e.npmB},
	})
	wantStatus(t, "mint", rec, http.StatusCreated)
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("mint Cache-Control = %q, want no-store on a response carrying a token", cc)
	}
	if tok.ServicePrincipalID != sp.ID || tok.CreatedBy != "" || tok.Plaintext == "" || tok.ExpiresAt == nil {
		t.Fatalf("token = %+v, want owned by the principal, unattributed to a user, with the default expiry", tok)
	}
	pull := tok.Plaintext
	// No hosted npm handler is wired, so a pull that passes every check is
	// a 404.
	const inScope, outOfScope = "/npm/hosted/left-pad", "/npm/mirror/left-pad"
	pullStatus := func(token string) *httptest.ResponseRecorder { return e.do(http.MethodGet, inScope, token, nil) }

	wantStatus(t, "pull within the subset and registries", pullStatus(pull), http.StatusNotFound)
	wantStatus(t, "pull outside the registries", e.do(http.MethodGet, outOfScope, pull, nil), http.StatusForbidden)
	if ev := e.events(audit.ActionTokenRegistryDenied); len(ev) != 1 || ev[0].Actor != auth.ServicePrincipalActorPrefix+sp.ID ||
		ev[0].Metadata["service_principal_id"] != sp.ID {
		t.Fatalf("registry denial events = %+v, want one naming the principal", ev)
	}

	t.Run("cannot publish beyond its subset", func(t *testing.T) {
		all := e.mustMint(sp.ID, map[string]any{"name": "all-pull", "permissions": rbactest.Keys(rbac.PermissionNPMPull), "registry_scope": "all"}).Plaintext
		wantStatus(t, "publish", e.do(http.MethodPut, inScope, all, map[string]any{"name": "left-pad"}), http.StatusForbidden)
		wantStatus(t, "pull with an all-registries token", pullStatus(all), http.StatusNotFound)
	})

	t.Run("cannot use tokens, /me, org or admin routes", func(t *testing.T) {
		for _, r := range []struct{ method, path string }{
			{http.MethodGet, "/api/v1/me/tokens"},
			{http.MethodPost, "/api/v1/me/tokens"},
			{http.MethodGet, "/api/v1/me/sessions"},
			{http.MethodDelete, "/api/v1/me/sessions"},
			{http.MethodDelete, "/api/v1/me/sessions/" + uuid.NewString()},
			{http.MethodGet, "/api/v1/me/invites"},
			{http.MethodGet, "/api/v1/me/activity"},
			{http.MethodPost, "/api/v1/me/organizations/onboarding-token"},
			{http.MethodGet, "/api/v1/tenants/" + walkTenant + "/users"},
			{http.MethodGet, "/api/v1/tenants/" + walkTenant + "/registries"},
			{http.MethodGet, "/api/v1/tenants/" + walkTenant + "/settings"},
			{http.MethodGet, spBase},
			{http.MethodPost, spBase + "/" + sp.ID + "/tokens"},
			{http.MethodGet, "/api/v1/organizations/" + walkOrg},
			{http.MethodGet, "/api/v1/organizations/" + walkOrg + "/tenants"},
		} {
			rec := e.do(r.method, r.path, pull, map[string]any{"name": "x", "permissions": rbactest.Keys(rbac.PermissionNPMPull)})
			wantStatus(t, r.method+" "+r.path, rec, http.StatusForbidden)
		}
		rec := e.do(http.MethodGet, "/api/v1/me", pull, nil)
		wantStatus(t, "GET /me", rec, http.StatusOK)
		var me meResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &me); err != nil || me.UserID != "" || me.ServicePrincipalID != sp.ID ||
			len(me.Permissions) != 1 || me.Permissions[0] != string(rbac.PermissionNPMPull) {
			t.Fatalf("/me = %s, want the principal, no user and only the npm pull permission", rec.Body)
		}
	})

	t.Run("survives the removal of the member who created it", func(t *testing.T) {
		e.world.removeMember("u-bob")
		wantStatus(t, "bob after removal", e.do(http.MethodGet, spBase, bob, nil), http.StatusUnauthorized)
		wantStatus(t, "pull after the creator left", pullStatus(pull), http.StatusNotFound)
	})

	t.Run("narrowing the role applies to the next request", func(t *testing.T) {
		e.customRole("publish-only", rbac.PermissionNPMPublish)
		wantStatus(t, "narrow", e.do(http.MethodPatch, spBase+"/"+sp.ID, e.admin, map[string]any{"role": "publish-only"}), http.StatusOK)
		wantStatus(t, "pull after narrowing", pullStatus(pull), http.StatusForbidden)
		wantStatus(t, "widen back", e.do(http.MethodPatch, spBase+"/"+sp.ID, e.admin, map[string]any{"role": "publisher"}), http.StatusOK)
		wantStatus(t, "pull after restoring the role", pullStatus(pull), http.StatusNotFound)
	})

	t.Run("disabling applies to the next request", func(t *testing.T) {
		wantStatus(t, "disable", e.do(http.MethodPatch, spBase+"/"+sp.ID, e.admin, map[string]any{"disabled": true}), http.StatusOK)
		wantStatus(t, "pull while disabled", pullStatus(pull), http.StatusUnauthorized)
		_, rec := e.mint(e.admin, sp.ID, map[string]any{"name": "x", "permissions": rbactest.Keys(rbac.PermissionNPMPull), "registry_scope": "all"})
		wantCode(t, "mint while disabled", rec, http.StatusConflict, CodeConflict)
		wantStatus(t, "enable", e.do(http.MethodPatch, spBase+"/"+sp.ID, e.admin, map[string]any{"disabled": false}), http.StatusOK)
		wantStatus(t, "pull after enabling", pullStatus(pull), http.StatusNotFound)
	})

	t.Run("tokens are listed and revoked through the principal", func(t *testing.T) {
		rec := e.do(http.MethodGet, spBase+"/"+sp.ID+"/tokens", e.admin, nil)
		wantStatus(t, "list tokens", rec, http.StatusOK)
		var list struct {
			Data []auth.Token `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Data) != 2 {
			t.Fatalf("tokens = %s, want 2", rec.Body)
		}
		extra := e.mustMint(sp.ID, map[string]any{"name": "extra", "permissions": rbactest.Keys(rbac.PermissionNPMPull), "registry_scope": "all"})
		other := e.mustCreate("other", "reader")
		wantCode(t, "revoke through another principal", e.do(http.MethodDelete, spBase+"/"+other.ID+"/tokens/"+extra.ID, e.admin, nil), http.StatusNotFound, CodeNotFound)
		wantStatus(t, "revoke", e.do(http.MethodDelete, spBase+"/"+sp.ID+"/tokens/"+extra.ID, e.admin, nil), http.StatusNoContent)
		wantStatus(t, "revoked token", pullStatus(extra.Plaintext), http.StatusUnauthorized)
	})

	t.Run("deleting revokes every token", func(t *testing.T) {
		wantStatus(t, "delete", e.do(http.MethodDelete, spBase+"/"+sp.ID, e.admin, nil), http.StatusNoContent)
		wantStatus(t, "pull after delete", pullStatus(pull), http.StatusUnauthorized)
		wantCode(t, "tokens of a deleted principal", e.do(http.MethodGet, spBase+"/"+sp.ID+"/tokens", e.admin, nil), http.StatusNotFound, CodeNotFound)
		ev := e.events(audit.ActionServicePrincipalDelete)
		if len(ev) != 1 || ev[0].Metadata["tokens_revoked"] != float64(2) {
			t.Fatalf("delete events = %+v, want 2 revoked tokens", ev)
		}
	})

	creates := e.events(audit.ActionTokenCreate)
	if len(creates) == 0 || creates[0].Actor != "u-bob" || creates[0].Metadata["target_service_principal_id"] != sp.ID {
		t.Fatalf("token.create events = %+v", creates)
	}
}

func TestServicePrincipalToken_MintRefusals(t *testing.T) {
	e := newSPEnv(t)
	sp := e.mustCreate("ci", "publisher")
	e.customRole("sp-puller", rbac.PermissionServicePrincipalsWrite, rbac.PermissionNPMPull)
	puller := e.world.addMember("u-puller", e.custom["sp-puller"])
	auditor := e.world.addMember("u-auditor", "auditor")

	valid := func() map[string]any {
		return map[string]any{"name": "t", "permissions": rbactest.Keys(rbac.PermissionNPMPull), "registry_scope": "all"}
	}
	with := func(k string, v any) map[string]any {
		b := valid()
		if v == nil {
			delete(b, k)
		} else {
			b[k] = v
		}
		return b
	}

	cases := []struct {
		name   string
		caller string
		body   map[string]any
		status int
		code   string
		reason string
	}{
		{"no service_principals write", auditor, valid(), http.StatusForbidden, CodeForbidden, "service_principals_write_required"},
		{"a permission the caller lacks", puller, with("permissions", rbactest.Keys(rbac.PermissionNPMPublish)), http.StatusForbidden, CodePermissionEscalation, "permissions_not_held"},
		{"outside the principal's role", e.admin, with("permissions", rbactest.Keys(rbac.PermissionNPMDelete)), http.StatusUnprocessableEntity, CodeValidationError, "outside_role"},
		{"not a registry permission", e.admin, with("permissions", rbactest.Keys(rbac.PermissionSettingsRead)), http.StatusUnprocessableEntity, CodeValidationError, "not_registry_permission"},
		{"tokens write", e.admin, with("permissions", rbactest.Keys(rbac.PermissionTokensWrite, rbac.PermissionNPMPull)), http.StatusUnprocessableEntity, CodeValidationError, "not_registry_permission"},
		{"no permissions", e.admin, with("permissions", nil), http.StatusUnprocessableEntity, CodeValidationError, "invalid_request"},
		{"no registry scope", e.admin, with("registry_scope", nil), http.StatusUnprocessableEntity, CodeValidationError, "invalid_request"},
		{"selected without registries", e.admin, with("registry_scope", "selected"), http.StatusUnprocessableEntity, CodeValidationError, "invalid_request"},
		{"all with registries", e.admin, with("registry_ids", []string{e.npmA}), http.StatusUnprocessableEntity, CodeValidationError, "invalid_request"},
		{"unknown registry", e.admin, with("registry_scope", "selected"), http.StatusUnprocessableEntity, CodeValidationError, "invalid_scope"},
		{"reserved name", e.admin, with("name", auth.BootstrapTokenName), http.StatusUnprocessableEntity, CodeValidationError, "invalid_request"},
		{"bad lifetime", e.admin, with("expires_in_days", 0.5), http.StatusUnprocessableEntity, CodeValidationError, "invalid_lifetime"},
		{"lifetime too large for a duration", e.admin, with("expires_in_days", 1e9), http.StatusUnprocessableEntity, CodeValidationError, "invalid_lifetime"},
		{"reserved name in another case", e.admin, with("name", " Bootstrap-Admin "), http.StatusUnprocessableEntity, CodeValidationError, "invalid_request"},
	}
	cases[9].body["registry_ids"] = []string{uuid.NewString()}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := len(e.events(audit.ActionTokenCreateRefused))
			_, rec := e.mint(tc.caller, sp.ID, tc.body)
			wantCode(t, tc.name, rec, tc.status, tc.code)
			refused := e.events(audit.ActionTokenCreateRefused)
			if len(refused) != before+1 || refused[len(refused)-1].Metadata["reason"] != tc.reason {
				t.Fatalf("refusal events = %+v, want one more with reason %s", refused[before:], tc.reason)
			}
		})
	}

	t.Run("an oversized body is refused and audited", func(t *testing.T) {
		before := len(e.events(audit.ActionTokenCreateRefused))
		_, rec := e.mint(e.admin, sp.ID, with("name", strings.Repeat("a", DefaultJSONBodyLimit)))
		wantCode(t, "oversized", rec, http.StatusRequestEntityTooLarge, CodeBadRequest)
		refused := e.events(audit.ActionTokenCreateRefused)
		if len(refused) != before+1 || refused[len(refused)-1].Metadata["reason"] != "invalid_request" {
			t.Fatalf("refusal events = %+v, want one more with reason invalid_request", refused[before:])
		}
	})

	t.Run("an unknown principal", func(t *testing.T) {
		_, rec := e.mint(e.admin, uuid.NewString(), valid())
		wantCode(t, "unknown", rec, http.StatusNotFound, CodeNotFound)
	})

	t.Run("within the caller and the ceiling", func(t *testing.T) {
		if _, rec := e.mint(puller, sp.ID, valid()); rec.Code != http.StatusCreated {
			t.Fatalf("status = %d (%s), want 201", rec.Code, rec.Body)
		}
		if len(e.world.tokens) == 0 {
			t.Fatal("no token minted")
		}
	})
}

// MintServicePrincipalToken checks the principal's live state and role, not
// the caller, and mints exactly the scope it is given.
func TestMintServicePrincipalToken(t *testing.T) {
	ctx := context.Background()
	world := newSPWorld()
	deps := Deps{ServicePrincipals: world, RBAC: rbactest.NewStore()}
	sp, err := world.CreateServicePrincipal(ctx, walkTenant, "ci", "", "reader", "")
	if err != nil {
		t.Fatal(err)
	}
	pull := auth.TokenScope{Permissions: rbactest.Keys(rbac.PermissionNPMPull), RegistryScope: auth.RegistryScopeAll}
	expires := time.Now().Add(time.Hour)

	tok, got, err := MintServicePrincipalToken(ctx, deps, walkTenant, sp.ID, "ci", &expires, pull)
	if err != nil || tok.ServicePrincipalID != sp.ID || got.ID != sp.ID || tok.Scope.Permissions[0] != string(rbac.PermissionNPMPull) || tok.ExpiresAt == nil {
		t.Fatalf("mint = %+v, %v", tok, err)
	}

	refusal := func(what, reason string, tenantID, id string, scope auth.TokenScope) {
		t.Helper()
		_, _, err := MintServicePrincipalToken(ctx, deps, tenantID, id, "ci", &expires, scope)
		var r *ServicePrincipalMintRefusal
		if !errors.As(err, &r) || r.Reason != reason {
			t.Fatalf("%s: err = %v, want refusal %s", what, err, reason)
		}
	}
	refusal("outside the role", SPRefusalOutsideRole, walkTenant, sp.ID, auth.TokenScope{Permissions: rbactest.Keys(rbac.PermissionNPMPublish), RegistryScope: auth.RegistryScopeAll})
	refusal("a tenant permission", SPRefusalNotRegistry, walkTenant, sp.ID, auth.TokenScope{Permissions: rbactest.Keys(rbac.PermissionSettingsRead), RegistryScope: auth.RegistryScopeAll})
	refusal("no permissions", SPRefusalNoPermissions, walkTenant, sp.ID, auth.TokenScope{RegistryScope: auth.RegistryScopeAll})
	refusal("selected without registries", SPRefusalNoRegistries, walkTenant, sp.ID, auth.TokenScope{Permissions: rbactest.Keys(rbac.PermissionNPMPull), RegistryScope: auth.RegistryScopeSelected})
	refusal("another tenant", SPRefusalNotFound, "other-tenant", sp.ID, pull)

	disabled := true
	if _, err := world.UpdateServicePrincipal(ctx, walkTenant, sp.ID, auth.ServicePrincipalUpdate{Disabled: &disabled}); err != nil {
		t.Fatal(err)
	}
	refusal("disabled", SPRefusalDisabled, walkTenant, sp.ID, pull)
	if _, err := world.DeleteServicePrincipal(ctx, walkTenant, sp.ID); err != nil {
		t.Fatal(err)
	}
	refusal("deleted", SPRefusalNotFound, walkTenant, sp.ID, pull)
}

func TestResolvePrincipalPermissions_ServicePrincipal(t *testing.T) {
	store := rbactest.NewStore()
	role, err := store.CreateRole(t.Context(), walkTenant, "wide", "", rbactest.Keys(rbac.PermissionNPMPull, rbac.PermissionNPMPublish, rbac.PermissionSettingsRead))
	if err != nil {
		t.Fatal(err)
	}
	p := auth.Principal{
		TenantID: walkTenant, OrganizationID: walkOrg, RoleID: role.ID, OwnerRoleID: role.ID,
		ServicePrincipalID: uuid.NewString(), TokenID: "tok",
		TokenPermissions: rbactest.Set(rbac.PermissionNPMPull, rbac.PermissionSettingsRead, rbac.PermissionOrgSettingsRead),
		RegistryScope:    auth.RegistryScopeAll,
	}
	resolvePrincipalPermissions(t.Context(), NewPermissionResolver(store, nil, WithOrgMemberships(newFakeOrgMemberships())), &p)
	if len(p.Permissions) != 1 || !HasPermission(p, rbac.PermissionNPMPull) {
		t.Fatalf("permissions = %v, want only npm pull", p.Permissions)
	}
	if got := p.Actor(); got != auth.ServicePrincipalActorPrefix+p.ServicePrincipalID {
		t.Fatalf("actor = %q", got)
	}
}

// A service principal's token holding every registry permission reaches no
// admin route except those that act on one registry and those any caller
// may use.
func TestRouteWalk_ServicePrincipalReachesOnlyRegistryRoutes(t *testing.T) {
	e := newSPEnv(t)
	perms := rbac.RegistryScopedPermissions()
	keys := rbactest.Keys(perms...)
	e.customRole("every-registry-permission", perms...)
	sp := e.mustCreate("ci", "every-registry-permission")
	tok := e.mustMint(sp.ID, map[string]any{"name": "ci", "permissions": keys, "registry_scope": "all"})

	walked := 0
	for _, r := range e.engine.Routes() {
		if !strings.HasPrefix(r.Path, "/api/v1") || strings.Contains(r.Path, "/registries/:registry_id/") {
			continue
		}
		if _, anyone := adminRoutesWithoutPermission[routeKey(r)]; anyone {
			continue
		}
		walked++
		rec := e.do(r.Method, fillParams(r.Path, "", "x"), tok.Plaintext, nil)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s answered %d, want 403 (body: %s)", routeKey(r), rec.Code, strings.TrimSpace(rec.Body.String()))
		}
	}
	if walked == 0 {
		t.Fatal("walked no admin routes")
	}
}
