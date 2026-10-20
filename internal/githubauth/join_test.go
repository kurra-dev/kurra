package githubauth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/tenancy"
)

// joinGitHub fakes GitHub for one account: the token exchange, /user,
// /user/emails (404 when emails is nil) and the organization memberships.
type joinGitHub struct {
	id          int64
	login       string
	publicEmail string
	emails      []githubEmail
	// memberships is the listing per page (1-based); orgStatus, when set,
	// replaces the listing with that status.
	memberships map[int][]githubMembership
	orgStatus   int

	orgCalls int32 // accessed atomically
}

func mem(state, role string, orgID int64, orgLogin string) githubMembership {
	m := githubMembership{State: state, Role: role}
	m.Organization.ID, m.Organization.Login = orgID, orgLogin
	return m
}

func (g *joinGitHub) server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login/oauth/access_token":
			_ = json.NewEncoder(w).Encode(githubTokenResponse{AccessToken: "gh-token"}) //nolint:gosec // test fixture
		case "/user":
			u := githubUser{ID: g.id, Login: g.login}
			if g.publicEmail != "" {
				u.Email = &g.publicEmail
			}
			_ = json.NewEncoder(w).Encode(u)
		case "/user/emails":
			if g.emails == nil {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(g.emails)
		case "/user/memberships/orgs":
			atomic.AddInt32(&g.orgCalls, 1)
			if g.orgStatus != 0 {
				w.WriteHeader(g.orgStatus)
				return
			}
			page, _ := strconv.Atoi(r.URL.Query().Get("page"))
			_ = json.NewEncoder(w).Encode(g.memberships[page])
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// joinTenancy records the users and memberships created, and can fail the
// invite lookup.
type joinTenancy struct {
	fakeTenancy
	emails      []string
	memberships int
	inviteErr   error
}

func (s *joinTenancy) CreateUser(ctx context.Context, organizationID, email string) (tenancy.User, error) {
	s.emails = append(s.emails, email)
	return tenancy.User{ID: "u", OrganizationID: organizationID, Email: email}, nil
}

func (s *joinTenancy) AddMembership(ctx context.Context, userID, tenantID string, role tenancy.Role) (tenancy.Membership, error) {
	s.memberships++
	return tenancy.Membership{UserID: userID, TenantID: tenantID, Role: role}, nil
}

func (s *joinTenancy) FindPendingInviteByLogin(ctx context.Context, githubLogin string) (tenancy.Invite, error) {
	if s.inviteErr != nil {
		return tenancy.Invite{}, s.inviteErr
	}
	return s.fakeTenancy.FindPendingInviteByLogin(ctx, githubLogin)
}

func runJoin(t *testing.T, gh *joinGitHub, mutate func(*Handler), ts *joinTenancy) *httptest.ResponseRecorder {
	t.Helper()
	h := &Handler{
		Store: fakeStore{}, Tenancy: ts, Org: fakeOrg{}, Sessions: fakeSessions{},
		Config: Config{
			ClientID: "gh-id", ClientSecret: "gh-secret", DefaultTenantID: "t1", DefaultRole: tenancy.RoleReader,
			SessionMaxLifetime: time.Hour, SessionIdleTimeout: time.Hour,
		},
	}
	mutate(h)
	h.httpClient = githubTestClient(gh.server(t).URL)
	return doCallback(t, h)
}

func mustPolicy(t *testing.T, joinAny bool, orgs, domains, users []string) JoinPolicy {
	t.Helper()
	p, err := ParseJoinPolicy(joinAny, orgs, domains, users)
	if err != nil {
		t.Fatalf("ParseJoinPolicy: %v", err)
	}
	return p
}

func wantAdmitted(t *testing.T, rec *httptest.ResponseRecorder, ts *joinTenancy) {
	t.Helper()
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/dashboard/" {
		t.Fatalf("status=%d location=%q, want a sign-in redirect (body: %s)", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	if ts.memberships != 1 {
		t.Fatalf("memberships = %d, want 1", ts.memberships)
	}
}

func wantRefused(t *testing.T, rec *httptest.ResponseRecorder, ts *joinTenancy) {
	t.Helper()
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
	}
	if len(ts.emails) != 0 || ts.memberships != 0 {
		t.Fatalf("created users %v and %d memberships for a refused account", ts.emails, ts.memberships)
	}
}

func TestJoin_ZeroPolicyAdmitsNobody(t *testing.T) {
	ts := &joinTenancy{}
	gh := &joinGitHub{id: 42, login: "octocat", publicEmail: "o@acme.com", emails: []githubEmail{{Email: "o@acme.com", Verified: true, Primary: true}}}
	wantRefused(t, runJoin(t, gh, func(*Handler) {}, ts), ts)
}

func TestJoin_ZeroPolicyWithSignupGoesToOnboardingNotTheTenant(t *testing.T) {
	ts := &joinTenancy{}
	gh := &joinGitHub{id: 42, login: "octocat", publicEmail: "o@acme.com"}
	rec := runJoin(t, gh, func(h *Handler) { h.Config.AllowSignup = true }, ts)
	if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), "/dashboard/onboarding") {
		t.Fatalf("status=%d location=%q, want onboarding", rec.Code, rec.Header().Get("Location"))
	}
	if len(ts.emails) != 0 || ts.memberships != 0 {
		t.Fatal("a not-admitted account was provisioned")
	}
}

func TestJoin_InviteBoundToTheAccountReachesOnboarding(t *testing.T) {
	invite := &tenancy.Invite{ID: "i1", GitHubLogin: "octocat", GitHubUserID: "42", TenantID: "t1"}
	gh := &joinGitHub{id: 42, login: "octocat", publicEmail: "o@acme.com"}

	ts := &joinTenancy{fakeTenancy: fakeTenancy{invite: invite}}
	rec := runJoin(t, gh, func(*Handler) {}, ts)
	if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), "/dashboard/onboarding") {
		t.Fatalf("status=%d location=%q, want onboarding for the invitee", rec.Code, rec.Header().Get("Location"))
	}
	if ts.memberships != 0 {
		t.Fatal("an invite joined without an explicit accept")
	}

	// Same login, different numeric id: the login was re-registered.
	stranger := &joinGitHub{id: 43, login: "octocat", publicEmail: "o@acme.com"}
	ts = &joinTenancy{fakeTenancy: fakeTenancy{invite: invite}}
	wantRefused(t, runJoin(t, stranger, func(*Handler) {}, ts), ts)
}

func TestJoin_InviteStoreErrorIsNotADeny(t *testing.T) {
	ts := &joinTenancy{inviteErr: errors.New("db down")}
	gh := &joinGitHub{id: 42, login: "octocat", publicEmail: "o@acme.com"}
	rec := runJoin(t, gh, func(*Handler) {}, ts)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 so the invitee can retry", rec.Code)
	}
}

func TestJoin_Users(t *testing.T) {
	tests := map[string]struct {
		entries []string
		id      int64
		login   string
		admit   bool
	}{
		"login":                     {[]string{"octocat"}, 42, "octocat", true},
		"login case-insensitive":    {[]string{"OctoCat"}, 42, "OCTOCAT", true},
		"other login":               {[]string{"octocat"}, 42, "someone", false},
		"id":                        {[]string{"id:42"}, 42, "octocat", true},
		"id after rename":           {[]string{"id:42"}, 42, "renamed", true},
		"id entry, login re-used":   {[]string{"id:42"}, 99, "octocat", false},
		"login entry, other person": {[]string{"octocat"}, 99, "other", false},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			ts := &joinTenancy{}
			gh := &joinGitHub{id: tc.id, login: tc.login, publicEmail: "o@acme.com"}
			rec := runJoin(t, gh, func(h *Handler) { h.Config.Join = mustPolicy(t, false, nil, nil, tc.entries) }, ts)
			if tc.admit {
				wantAdmitted(t, rec, ts)
			} else {
				wantRefused(t, rec, ts)
			}
		})
	}
}

func TestJoin_EmailDomains(t *testing.T) {
	v := func(addr string) githubEmail { return githubEmail{Email: addr, Verified: true} }
	tests := map[string]struct {
		emails    []githubEmail
		public    string
		admit     bool
		wantEmail string
	}{
		"verified at domain":         {[]githubEmail{{Email: "a@acme.com", Verified: true, Primary: true}}, "", true, "a@acme.com"},
		"secondary verified address": {[]githubEmail{{Email: "me@gmail.com", Verified: true, Primary: true}, v("a@acme.com")}, "", true, "a@acme.com"},
		"upper-case":                 {[]githubEmail{v("A@ACME.COM")}, "", true, "A@ACME.COM"},
		"unverified at domain":       {[]githubEmail{{Email: "a@acme.com"}, v("me@gmail.com")}, "", false, ""},
		"subdomain":                  {[]githubEmail{v("a@evil.acme.com")}, "", false, ""},
		"suffix lookalike":           {[]githubEmail{v("a@notacme.com")}, "", false, ""},
		"domain as local part":       {[]githubEmail{v("a@acme.com.evil.io")}, "", false, ""},
		"two at signs":               {[]githubEmail{v("a@acme.com@evil.io")}, "", false, ""},
		"public address not verified": {
			[]githubEmail{v("me@gmail.com")}, "a@acme.com", false, "",
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			ts := &joinTenancy{}
			gh := &joinGitHub{id: 42, login: "octocat", publicEmail: tc.public, emails: tc.emails}
			rec := runJoin(t, gh, func(h *Handler) { h.Config.Join = mustPolicy(t, false, nil, []string{"acme.com"}, nil) }, ts)
			if !tc.admit {
				wantRefused(t, rec, ts)
				return
			}
			wantAdmitted(t, rec, ts)
			if len(ts.emails) != 1 || ts.emails[0] != tc.wantEmail {
				t.Fatalf("provisioned with %v, want %q", ts.emails, tc.wantEmail)
			}
		})
	}
}

func TestJoin_EmailListingFailureIsNotADeny(t *testing.T) {
	ts := &joinTenancy{}
	gh := &joinGitHub{id: 42, login: "octocat", publicEmail: "a@acme.com"} // /user/emails answers 404
	rec := runJoin(t, gh, func(h *Handler) { h.Config.Join = mustPolicy(t, false, nil, []string{"acme.com"}, nil) }, ts)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 so the sign-in can be retried", rec.Code)
	}
	if ts.memberships != 0 {
		t.Fatal("provisioned without a verified address")
	}
}

func TestFetchIdentity_UnverifiedPublicEmailIsIgnored(t *testing.T) {
	gh := &joinGitHub{id: 42, login: "octocat", publicEmail: "admin@acme.com", emails: []githubEmail{
		{Email: "me@example.org", Verified: true, Primary: true},
		{Email: "admin@acme.com"},
	}}
	h := &Handler{}
	h.httpClient = githubTestClient(gh.server(t).URL)
	acct, err := h.fetchIdentity(context.Background(), "tok")
	if err != nil {
		t.Fatal(err)
	}
	if acct.Email != "me@example.org" {
		t.Fatalf("Email = %q, want the verified primary address", acct.Email)
	}
}

func TestJoin_Orgs(t *testing.T) {
	full := make([]githubMembership, membershipPageSize)
	for i := range full {
		full[i] = mem("active", "member", int64(1000+i), "filler"+strconv.Itoa(i))
	}
	tests := map[string]struct {
		entries []string
		gh      joinGitHub
		admit   bool
		status  int // when not admitted and non-zero, the expected status
	}{
		"active member":        {[]string{"acme"}, joinGitHub{memberships: map[int][]githubMembership{1: {mem("active", "member", 7, "acme")}}}, true, 0},
		"active admin":         {[]string{"acme"}, joinGitHub{memberships: map[int][]githubMembership{1: {mem("active", "admin", 7, "Acme")}}}, true, 0},
		"by id after rename":   {[]string{"id:7"}, joinGitHub{memberships: map[int][]githubMembership{1: {mem("active", "member", 7, "acme-renamed")}}}, true, 0},
		"login entry renamed":  {[]string{"acme"}, joinGitHub{memberships: map[int][]githubMembership{1: {mem("active", "member", 7, "other")}}}, false, 0},
		"pending invitation":   {[]string{"acme"}, joinGitHub{memberships: map[int][]githubMembership{1: {mem("pending", "member", 7, "acme")}}}, false, 0},
		"billing manager":      {[]string{"acme"}, joinGitHub{memberships: map[int][]githubMembership{1: {mem("active", "billing_manager", 7, "acme")}}}, false, 0},
		"not a member":         {[]string{"acme"}, joinGitHub{memberships: map[int][]githubMembership{1: {mem("active", "member", 8, "elsewhere")}}}, false, 0},
		"match on second page": {[]string{"acme"}, joinGitHub{memberships: map[int][]githubMembership{1: full, 2: {mem("active", "member", 7, "acme")}}}, true, 0},
		"unreadable (403)":     {[]string{"acme"}, joinGitHub{orgStatus: http.StatusForbidden}, false, 0},
		"unreadable (404)":     {[]string{"acme"}, joinGitHub{orgStatus: http.StatusNotFound}, false, 0},
		"github error (500)":   {[]string{"acme"}, joinGitHub{orgStatus: http.StatusInternalServerError}, false, http.StatusInternalServerError},
		"rate limited (429)":   {[]string{"acme"}, joinGitHub{orgStatus: http.StatusTooManyRequests}, false, http.StatusInternalServerError},
		"too many pages":       {[]string{"acme"}, joinGitHub{memberships: map[int][]githubMembership{1: full, 2: full, 3: full, 4: full, 5: full}}, false, http.StatusInternalServerError},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			ts := &joinTenancy{}
			gh := tc.gh
			gh.id, gh.login, gh.publicEmail = 42, "octocat", "o@example.org"
			rec := runJoin(t, &gh, func(h *Handler) { h.Config.Join = mustPolicy(t, false, tc.entries, nil, nil) }, ts)
			switch {
			case tc.admit:
				wantAdmitted(t, rec, ts)
			case tc.status != 0:
				if rec.Code != tc.status || ts.memberships != 0 {
					t.Fatalf("status=%d memberships=%d, want %d and none", rec.Code, ts.memberships, tc.status)
				}
			default:
				wantRefused(t, rec, ts)
			}
		})
	}
}

func TestJoin_OrgScopeOnlyWhenNeeded(t *testing.T) {
	scope := func(p JoinPolicy) string {
		h := &Handler{Config: Config{ClientID: "id", BaseURL: "https://kurra.example", Join: p}}
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/oauth/github/login", nil)
		h.LoginHandler()(c)
		u, err := url.Parse(rec.Header().Get("Location"))
		if err != nil {
			t.Fatal(err)
		}
		return u.Query().Get("scope")
	}
	if got := scope(mustPolicy(t, false, nil, []string{"acme.com"}, []string{"octocat"})); got != "read:user user:email" {
		t.Fatalf("scope without an org rule = %q", got)
	}
	if got := scope(mustPolicy(t, false, []string{"acme"}, nil, nil)); got != "read:user user:email read:org" {
		t.Fatalf("scope with an org rule = %q", got)
	}
}

func TestJoin_Any(t *testing.T) {
	ts := &joinTenancy{}
	gh := &joinGitHub{id: 42, login: "octocat", publicEmail: "o@example.org"}
	wantAdmitted(t, runJoin(t, gh, func(h *Handler) { h.Config.Join = JoinPolicy{Any: true} }, ts), ts)

	// No usable email: refused before the policy is consulted.
	ts = &joinTenancy{}
	gh = &joinGitHub{id: 42, login: "octocat"}
	wantRefused(t, runJoin(t, gh, func(h *Handler) { h.Config.Join = JoinPolicy{Any: true} }, ts), ts)
}

func TestJoin_EmailRequiredPrecedesAnyGitHubOrgCall(t *testing.T) {
	ts := &joinTenancy{}
	gh := &joinGitHub{id: 42, login: "octocat", memberships: map[int][]githubMembership{1: {mem("active", "member", 7, "acme")}}}
	wantRefused(t, runJoin(t, gh, func(h *Handler) { h.Config.Join = mustPolicy(t, false, []string{"acme"}, nil, nil) }, ts), ts)
	if atomic.LoadInt32(&gh.orgCalls) != 0 {
		t.Fatal("memberships were fetched for an account with no email")
	}
}

// existingStore reports one identity for every subject.
type existingStore struct{ fakeStore }

func (existingStore) ListIdentitiesBySubject(ctx context.Context, subject string) ([]Identity, error) {
	return []Identity{{ExternalSubject: subject, TenancyUserID: "u1", OrganizationID: "org1"}}, nil
}

func TestJoin_ReturningIdentitySignsInWithoutAPolicy(t *testing.T) {
	ts := &joinTenancy{}
	gh := &joinGitHub{id: 42, login: "octocat", publicEmail: "o@example.org"}
	rec := runJoin(t, gh, func(h *Handler) { h.Store = existingStore{} }, ts)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/dashboard/" {
		t.Fatalf("status=%d location=%q, want a sign-in redirect", rec.Code, rec.Header().Get("Location"))
	}
}

func TestParseJoinPolicy(t *testing.T) {
	p, err := ParseJoinPolicy(false, []string{"Acme", "id:7"}, []string{"Acme.COM", " acme.com "}, []string{"octocat", "OctoCat", "id:583231"})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Orgs) != 2 || len(p.Users) != 2 || len(p.EmailDomains) != 1 || p.EmailDomains[0] != "acme.com" {
		t.Fatalf("policy = %+v", p)
	}
	if !p.Configured() || (JoinPolicy{}).Configured() {
		t.Fatal("Configured wrong")
	}
	orgs, users := p.LoginEntries()
	if len(orgs) != 1 || orgs[0] != "acme" || len(users) != 1 || users[0] != "octocat" {
		t.Fatalf("LoginEntries = %v, %v", orgs, users)
	}

	badRefs := []string{"", " ", "id:0", "id:007", "id:+7", "id:-1", "id:99999999999999999999", "id: 5", "acme.com", "@octocat", "-bad", "bad-", "bad--name", "nameK", "ｏctocat"}
	for _, bad := range badRefs {
		if _, err := ParseJoinPolicy(false, nil, nil, []string{bad}); err == nil {
			t.Errorf("user entry %q accepted", bad)
		}
		if _, err := ParseJoinPolicy(false, []string{bad}, nil, nil); err == nil {
			t.Errorf("org entry %q accepted", bad)
		}
	}
	badDomains := []string{"", "@acme.com", "*.acme.com", "acme", ".acme.com", "acme..com", "acme.com.", "a@acme.com", "аcme.com", "acme.com/x",
		"users.noreply.github.com", "gmail.com", "GitHub.com"}
	for _, bad := range badDomains {
		if _, err := ParseJoinPolicy(false, nil, []string{bad}, nil); err == nil {
			t.Errorf("domain %q accepted", bad)
		}
	}
	_, err = ParseJoinPolicy(false, []string{"-x"}, []string{"gmail.com"}, []string{"id:0"})
	if err == nil || !strings.Contains(err.Error(), "KURRA_GITHUB_JOIN_ORGS") || !strings.Contains(err.Error(), "KURRA_GITHUB_JOIN_EMAIL_DOMAINS") || !strings.Contains(err.Error(), "KURRA_GITHUB_JOIN_USERS") {
		t.Fatalf("err = %v, want every bad setting named", err)
	}
}

func TestDomainAllowed(t *testing.T) {
	allowed := []string{"acme.com", "kurra.dev"}
	for email, want := range map[string]bool{
		"a@acme.com":         true,
		"A@ACME.COM":         true,
		" a@acme.com ":       true,
		"a@b@acme.com":       true,
		"a@evil.acme.com":    false,
		"a@notacme.com":      false,
		"a@acme.com.evil.io": false,
		"a@acme.com.":        false,
		"acme.com":           false,
		"@acme.com":          false,
		"a@":                 false,
		"a@Kurra.dev":        false, // Kelvin sign, not an ASCII k
	} {
		if got := domainAllowed(allowed, email); got != want {
			t.Errorf("domainAllowed(%q) = %v, want %v", email, got, want)
		}
	}
}

func TestGHRefMatches(t *testing.T) {
	login := ghRef{Login: "octocat"}
	id := ghRef{ID: "7"}
	if !login.matches("1", "OctoCat") || login.matches("1", "octocat2") || login.matches("1", "") {
		t.Error("login match wrong")
	}
	if !id.matches("7", "anything") || id.matches("8", "anything") {
		t.Error("id match wrong")
	}
	if (ghRef{}).matches("", "") || (ghRef{}).matches("7", "octocat") {
		t.Error("zero ref must match nothing")
	}
}

func TestGitHubGet_StatusErrorIsTyped(t *testing.T) {
	gh := &joinGitHub{orgStatus: http.StatusForbidden}
	h := &Handler{}
	h.httpClient = githubTestClient(gh.server(t).URL)
	var out []githubMembership
	err := h.githubGet(context.Background(), "tok", "https://api.github.com/user/memberships/orgs", &out)
	var statusErr *githubStatusError
	if !errors.As(err, &statusErr) || statusErr.Status != http.StatusForbidden {
		t.Fatalf("err = %v, want *githubStatusError with 403", err)
	}
}
