package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// issueUserToken mints a user token with the default lifetime.
func issueUserToken(ctx context.Context, deps Deps, tenantID, name string, role tenancy.Role, createdBy string, scope *auth.TokenScope) (auth.Token, error) {
	return issueUserTokenWithLifetime(ctx, deps, tenantID, name, role, createdBy, tokenLifetime{}, scope)
}

type lifetimeTenants struct {
	tenancy.Store
	settings map[string]any
}

func (f lifetimeTenants) GetTenant(context.Context, string) (tenancy.Tenant, error) {
	return tenancy.Tenant{ID: "t1", OrganizationID: "o1", Settings: f.settings}, nil
}

type lifetimeOrgs struct {
	org.Store
	settings map[string]any
}

func (f lifetimeOrgs) GetOrganization(context.Context, string) (org.Organization, error) {
	return org.Organization{ID: "o1", Settings: f.settings}, nil
}

// plainTokenStore mints non-expiring tokens only (no auth.TokenExpirer).
type plainTokenStore struct{ fakeMyTokenStore }

// expiringTokenStore additionally implements auth.TokenExpirer.
type expiringTokenStore struct {
	fakeMyTokenStore
	expiresAt *time.Time
}

func (f *expiringTokenStore) CreateTokenWithExpiry(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string, expiresAt time.Time) (auth.Token, error) {
	f.expiresAt = &expiresAt
	tok, err := f.CreateToken(ctx, tenantID, name, role, createdBy)
	tok.ExpiresAt = &expiresAt
	return tok, err
}

func (f *expiringTokenStore) CreateScopedToken(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string, expiresAt *time.Time, scope auth.TokenScope) (auth.Token, error) {
	f.expiresAt = expiresAt
	return f.fakeMyTokenStore.CreateScopedToken(ctx, tenantID, name, role, createdBy, expiresAt, scope)
}

func lifetimeDeps(tokens auth.TokenStore, tenantSettings, orgSettings map[string]any) Deps {
	return Deps{
		Tokens:  tokens,
		Tenancy: lifetimeTenants{settings: tenantSettings},
		Org:     lifetimeOrgs{settings: orgSettings},
	}
}

func TestIssueUserToken_NoPolicy_DefaultsTo90Days(t *testing.T) {
	store := &expiringTokenStore{}
	before := time.Now()
	tok, err := issueUserToken(context.Background(), lifetimeDeps(store, nil, nil), "t1", "n", tenancy.RolePublisher, "u1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if tok.ExpiresAt == nil {
		t.Fatal("with no ceiling a token must still default to expiring")
	}
	want := before.Add(90 * 24 * time.Hour)
	if d := tok.ExpiresAt.Sub(want); d < 0 || d > time.Minute {
		t.Fatalf("expires_at off by %v from 90 days", d)
	}
}

func TestIssueUserToken_CeilingAboveDefaultKeepsTheDefault(t *testing.T) {
	store := &expiringTokenStore{}
	deps := lifetimeDeps(store, nil, map[string]any{tenancy.TokenMaxLifetimeDaysKey: 365.0})
	tok, err := issueUserToken(context.Background(), deps, "t1", "n", tenancy.RolePublisher, "u1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := days(time.Until(*tok.ExpiresAt).Round(time.Hour)); got != 90 {
		t.Fatalf("expiry in %d days, want 90: a higher ceiling must not raise the default", got)
	}
}

func TestIssueUserTokenWithLifetime(t *testing.T) {
	issue := func(life tokenLifetime, tenantSettings, orgSettings map[string]any) (auth.Token, error) {
		return issueUserTokenWithLifetime(context.Background(), lifetimeDeps(&expiringTokenStore{}, tenantSettings, orgSettings),
			"t1", "n", tenancy.RolePublisher, "u1", life, nil)
	}
	ceiling := map[string]any{tenancy.TokenMaxLifetimeDaysKey: 365.0}

	t.Run("longer than the default, up to the ceiling", func(t *testing.T) {
		tok, err := issue(tokenLifetime{Days: 200}, nil, ceiling)
		if err != nil {
			t.Fatal(err)
		}
		if got := days(time.Until(*tok.ExpiresAt).Round(time.Hour)); got != 200 {
			t.Fatalf("expiry in %d days, want 200", got)
		}
	})
	t.Run("above the ceiling", func(t *testing.T) {
		if _, err := issue(tokenLifetime{Days: 366}, nil, ceiling); !errors.As(err, &errTokenLifetimeAboveCeiling{}) {
			t.Fatalf("err = %v, want errTokenLifetimeAboveCeiling", err)
		}
	})
	t.Run("no ceiling allows any number of days", func(t *testing.T) {
		tok, err := issue(tokenLifetime{Days: 3650}, nil, nil)
		if err != nil || tok.ExpiresAt == nil {
			t.Fatalf("err = %v, token = %+v", err, tok)
		}
	})
	t.Run("never expires, with no ceiling", func(t *testing.T) {
		tok, err := issue(tokenLifetime{Never: true}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if tok.ExpiresAt != nil {
			t.Fatalf("expires_at = %v, want none", tok.ExpiresAt)
		}
	})
	t.Run("never expires is refused under any ceiling", func(t *testing.T) {
		store := &expiringTokenStore{}
		deps := lifetimeDeps(store, nil, ceiling)
		_, err := issueUserTokenWithLifetime(context.Background(), deps, "t1", "n", tenancy.RolePublisher, "u1", tokenLifetime{Never: true}, nil)
		if !errors.As(err, &errTokenNeverAboveCeiling{}) {
			t.Fatalf("err = %v, want errTokenNeverAboveCeiling", err)
		}
		if len(store.tokens) != 0 {
			t.Fatal("a token was minted")
		}
	})
}

func TestIssueUserToken_OrgPolicy_SetsExpiry(t *testing.T) {
	store := &expiringTokenStore{}
	deps := lifetimeDeps(store, nil, map[string]any{tenancy.TokenMaxLifetimeDaysKey: 30.0})
	before := time.Now()
	tok, err := issueUserToken(context.Background(), deps, "t1", "n", tenancy.RolePublisher, "u1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if tok.ExpiresAt == nil {
		t.Fatal("policy set: token must expire")
	}
	want := before.Add(30 * 24 * time.Hour)
	if d := tok.ExpiresAt.Sub(want); d < 0 || d > time.Minute {
		t.Fatalf("expires_at off by %v", d)
	}
}

func TestIssueUserToken_TenantLowerThanOrg(t *testing.T) {
	store := &expiringTokenStore{}
	deps := lifetimeDeps(store,
		map[string]any{tenancy.TokenMaxLifetimeDaysKey: 7.0},
		map[string]any{tenancy.TokenMaxLifetimeDaysKey: 30.0})
	tok, err := issueUserToken(context.Background(), deps, "t1", "n", tenancy.RolePublisher, "u1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if time.Until(*tok.ExpiresAt) > 7*24*time.Hour {
		t.Fatalf("tenant's lower value must win, expires %v", tok.ExpiresAt)
	}
}

func TestIssueUserToken_PolicyButStoreCannotExpire_FailsClosed(t *testing.T) {
	store := &plainTokenStore{}
	deps := lifetimeDeps(store, nil, map[string]any{tenancy.TokenMaxLifetimeDaysKey: 30.0})
	if _, err := issueUserToken(context.Background(), deps, "t1", "n", tenancy.RolePublisher, "u1", nil); err == nil {
		t.Fatal("must not mint a non-expiring token under a policy")
	}
	if len(store.tokens) != 0 {
		t.Fatal("no token may be created")
	}
}

func TestValidateTokenLifetimeSetting(t *testing.T) {
	k := tenancy.TokenMaxLifetimeDaysKey
	orgCeiling := map[string]any{k: 30.0}
	cases := []struct {
		name     string
		tenantID string
		settings map[string]any
		want     bool
	}{
		{"unset", "t1", map[string]any{}, true},
		{"tenant below ceiling", "t1", map[string]any{k: 14.0}, true},
		{"tenant at ceiling", "t1", map[string]any{k: 30.0}, true},
		{"tenant above ceiling", "t1", map[string]any{k: 60.0}, false},
		{"invalid value on tenant", "t1", map[string]any{k: "x"}, false},
		{"invalid value on org", "", map[string]any{k: -1.0}, false},
		{"org sets any positive value", "", map[string]any{k: 365.0}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPut, "/", nil)
			deps := lifetimeDeps(&expiringTokenStore{}, nil, orgCeiling)
			if got := validateTokenLifetimeSetting(c, deps, tc.tenantID, tc.settings); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			if !tc.want && rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422", rec.Code)
			}
		})
	}
}

func postMyToken(t *testing.T, deps Deps, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	if _, ok := body["permissions"]; !ok {
		body["permissions"] = rbactest.Keys(rbac.PermissionOCIPull)
	}
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/me/tokens", adminJSONBody(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "o1", UserID: "u1", Role: tenancy.RolePublisher,
		Permissions: rbactest.Set(rbac.PermissionOCIPull, rbac.PermissionTokensSelf)})
	createMyTokenHandler(deps)(c)
	return rec
}

func days(d time.Duration) time.Duration { return d / (24 * time.Hour) }

// A day count too large for a time.Duration is a 422, not an expiry that
// wrapped into the past or another century.
func TestCreateMyToken_ExpiresInDaysTooLarge(t *testing.T) {
	for _, d := range []float64{maxTokenLifetimeDays + 1, 1e8, 1e9} {
		store := &expiringTokenStore{}
		rec := postMyToken(t, lifetimeDeps(store, nil, nil), map[string]any{"name": "n", "expires_in_days": d})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("expires_in_days %v: status=%d body=%s", d, rec.Code, rec.Body.String())
		}
		var env ErrorEnvelope
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatal(err)
		}
		if env.Error.Code != CodeValidationError || len(env.Error.Details) != 1 || env.Error.Details[0].Field != "expires_in_days" {
			t.Fatalf("expires_in_days %v: envelope = %+v", d, env)
		}
		if len(store.tokens) != 0 {
			t.Fatal("token minted despite rejection")
		}
	}

	store := &expiringTokenStore{}
	rec := postMyToken(t, lifetimeDeps(store, nil, nil), map[string]any{"name": "n", "expires_in_days": maxTokenLifetimeDays})
	if rec.Code != http.StatusCreated || store.expiresAt == nil || !store.expiresAt.After(time.Now()) {
		t.Fatalf("the largest allowed value: status=%d expiresAt=%v body=%s", rec.Code, store.expiresAt, rec.Body.String())
	}
}

func TestCreateMyToken_ExpiresInDays(t *testing.T) {
	policy := map[string]any{tenancy.TokenMaxLifetimeDaysKey: float64(30)}

	t.Run("omitted uses the effective default", func(t *testing.T) {
		store := &expiringTokenStore{}
		rec := postMyToken(t, lifetimeDeps(store, policy, nil), map[string]any{"name": "n"})
		if rec.Code != http.StatusCreated || store.expiresAt == nil {
			t.Fatalf("status=%d expiresAt=%v body=%s", rec.Code, store.expiresAt, rec.Body.String())
		}
		if got := days(time.Until(*store.expiresAt).Round(time.Hour)); got != 30 {
			t.Fatalf("expiry in %d days, want 30", got)
		}
	})

	t.Run("within ceiling shortens the life", func(t *testing.T) {
		store := &expiringTokenStore{}
		rec := postMyToken(t, lifetimeDeps(store, policy, nil), map[string]any{"name": "n", "expires_in_days": 7})
		if rec.Code != http.StatusCreated || store.expiresAt == nil {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		if got := days(time.Until(*store.expiresAt).Round(time.Hour)); got != 7 {
			t.Fatalf("expiry in %d days, want 7", got)
		}
	})

	t.Run("exactly the ceiling is allowed", func(t *testing.T) {
		store := &expiringTokenStore{}
		rec := postMyToken(t, lifetimeDeps(store, policy, nil), map[string]any{"name": "n", "expires_in_days": 30})
		if rec.Code != http.StatusCreated {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("above the ceiling is a 422 naming the field and the ceiling", func(t *testing.T) {
		store := &expiringTokenStore{}
		rec := postMyToken(t, lifetimeDeps(store, policy, nil), map[string]any{"name": "n", "expires_in_days": 31})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		var env ErrorEnvelope
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatal(err)
		}
		if env.Error.Code != CodeValidationError || len(env.Error.Details) != 1 ||
			env.Error.Details[0].Field != "expires_in_days" || env.Error.Details[0].Message != "must be at most 30 days" {
			t.Fatalf("envelope = %+v", env)
		}
		if len(store.tokens) != 0 {
			t.Fatal("token minted despite rejection")
		}
	})

	t.Run("org ceiling caps a higher tenant value", func(t *testing.T) {
		store := &expiringTokenStore{}
		orgPolicy := map[string]any{tenancy.TokenMaxLifetimeDaysKey: float64(10)}
		rec := postMyToken(t, lifetimeDeps(store, policy, orgPolicy), map[string]any{"name": "n", "expires_in_days": 11})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	for name, v := range map[string]any{"zero": 0, "negative": -3, "fractional": 1.5} {
		t.Run("invalid "+name, func(t *testing.T) {
			store := &expiringTokenStore{}
			rec := postMyToken(t, lifetimeDeps(store, policy, nil), map[string]any{"name": "n", "expires_in_days": v})
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			var env ErrorEnvelope
			_ = json.Unmarshal(rec.Body.Bytes(), &env)
			if len(env.Error.Details) != 1 || env.Error.Details[0].Field != "expires_in_days" {
				t.Fatalf("envelope = %+v", env)
			}
		})
	}

	t.Run("no policy: omitted lives 90 days", func(t *testing.T) {
		store := &expiringTokenStore{}
		rec := postMyToken(t, lifetimeDeps(store, nil, nil), map[string]any{"name": "n"})
		if rec.Code != http.StatusCreated || store.expiresAt == nil {
			t.Fatalf("status=%d expiresAt=%v", rec.Code, store.expiresAt)
		}
		if got := days(time.Until(*store.expiresAt).Round(time.Hour)); got != 90 {
			t.Fatalf("expiry in %d days, want 90", got)
		}
	})

	t.Run("no policy: never_expires is honoured", func(t *testing.T) {
		store := &expiringTokenStore{}
		rec := postMyToken(t, lifetimeDeps(store, nil, nil), map[string]any{"name": "n", "never_expires": true})
		if rec.Code != http.StatusCreated || store.expiresAt != nil {
			t.Fatalf("status=%d expiresAt=%v body=%s", rec.Code, store.expiresAt, rec.Body.String())
		}
	})

	t.Run("a ceiling: never_expires is a 422 naming the field", func(t *testing.T) {
		store := &expiringTokenStore{}
		rec := postMyToken(t, lifetimeDeps(store, policy, nil), map[string]any{"name": "n", "never_expires": true})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		if details := decodeErr(t, rec).Error.Details; len(details) != 1 || details[0].Field != "never_expires" {
			t.Fatalf("details = %+v", details)
		}
		if len(store.tokens) != 0 {
			t.Fatal("token minted despite rejection")
		}
	})

	t.Run("never_expires cannot be combined with expires_in_days", func(t *testing.T) {
		store := &expiringTokenStore{}
		rec := postMyToken(t, lifetimeDeps(store, nil, nil), map[string]any{"name": "n", "never_expires": true, "expires_in_days": 7})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("no policy: any positive days is honoured", func(t *testing.T) {
		store := &expiringTokenStore{}
		rec := postMyToken(t, lifetimeDeps(store, nil, nil), map[string]any{"name": "n", "expires_in_days": 365})
		if rec.Code != http.StatusCreated || store.expiresAt == nil {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		if got := days(time.Until(*store.expiresAt).Round(time.Hour)); got != 365 {
			t.Fatalf("expiry in %d days, want 365", got)
		}
	})
}

func TestMeHandler_TokenLifetime(t *testing.T) {
	get := func(tenantSettings, orgSettings map[string]any) meResponse {
		deps := Deps{Tenancy: lifetimeTenants{settings: tenantSettings}, Org: lifetimeOrgs{settings: orgSettings}}
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "o1", UserID: "u1", Role: tenancy.RolePublisher})
		meHandler(deps)(c)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		var got meResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		return got
	}

	// No ceiling: the 90-day default, and no maximum.
	if got := get(nil, nil); got.TokenLifetime == nil || got.TokenLifetime.DefaultDays != 90 || got.TokenLifetime.MaxDays != nil {
		t.Fatalf("token_lifetime = %+v, want default 90 and no max", got.TokenLifetime)
	}
	// A ceiling below 90 is the default too.
	got := get(map[string]any{tenancy.TokenMaxLifetimeDaysKey: float64(30)}, map[string]any{tenancy.TokenMaxLifetimeDaysKey: float64(14)})
	if got.TokenLifetime == nil || got.TokenLifetime.DefaultDays != 14 || got.TokenLifetime.MaxDays == nil || *got.TokenLifetime.MaxDays != 14 {
		t.Fatalf("token_lifetime = %+v, want 14/14", got.TokenLifetime)
	}
	// A ceiling above 90 leaves the default at 90.
	got = get(nil, map[string]any{tenancy.TokenMaxLifetimeDaysKey: float64(365)})
	if got.TokenLifetime == nil || got.TokenLifetime.DefaultDays != 90 || got.TokenLifetime.MaxDays == nil || *got.TokenLifetime.MaxDays != 365 {
		t.Fatalf("token_lifetime = %+v, want default 90, max 365", got.TokenLifetime)
	}
}
