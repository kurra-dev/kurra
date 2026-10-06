package githubauth

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestFromNewConsole(t *testing.T) {
	cases := []struct {
		next string
		want bool
	}{
		{"/dashboard-new/", true},
		{"/dashboard-new/packages?q=x", true},
		{"/dashboard-new", true},
		{"/dashboard-new?x=1", true},
		{"/dashboard/", false},
		{"/dashboard/access/tokens", false},
		{"/dashboard-newer/", false},
		{"/oauth/terraform/authz?state=x", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := fromNewConsole(tc.next); got != tc.want {
			t.Errorf("fromNewConsole(%q) = %v, want %v", tc.next, got, tc.want)
		}
	}
}

func TestFailureCodeForProviderError(t *testing.T) {
	if got := failureCodeForProviderError("access_denied"); got != failAccessDenied {
		t.Errorf("access_denied -> %q", got)
	}
	for _, raw := range []string{"redirect_uri_mismatch", "<script>alert(1)</script>", "server_error"} {
		if got := failureCodeForProviderError(raw); got != failProviderError {
			t.Errorf("%q -> %q, want %q", raw, got, failProviderError)
		}
	}
}

func callback(t *testing.T, h *Handler, query, next string, withState bool) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/oauth/github/callback?"+query, nil)
	if withState {
		req.AddCookie(&http.Cookie{Name: oauthStateCookie, Value: "the-state"}) //nolint:gosec
	}
	if next != "" {
		req.AddCookie(&http.Cookie{Name: oauthNextCookie, Value: url.QueryEscape(next)}) //nolint:gosec
	}
	c, _ := gin.CreateTestContext(rec)
	c.Request = req
	h.CallbackHandler()(c)
	return rec
}

func baseHandler() *Handler {
	return &Handler{
		Store: fakeStore{}, Tenancy: fakeTenancy{}, Org: fakeOrg{}, Sessions: fakeSessions{},
		Config: Config{
			ClientID: "gh-id", ClientSecret: "gh-secret", DefaultTenantID: "t1",
			SessionMaxLifetime: time.Hour, SessionIdleTimeout: time.Hour,
		},
	}
}

// A failure for a person who started in the new console goes back to its
// sign-in page with a fixed code and the return address; for anyone else the
// response is unchanged.
func TestCallbackFailures_RedirectByConsole(t *testing.T) {
	failingGitHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(githubTokenResponse{Error: "bad_verification_code"})
	}))
	defer failingGitHub.Close()

	cases := []struct {
		name      string
		query     string
		withState bool
		next      string
		wantCode  string // "" means a plain (non-redirect) response
		wantWant  int    // status when plain
	}{
		{"new console, bad state", "code=a&state=the-state", false, "/dashboard-new/packages", failInvalidState, 400},
		{"new console, denied", "error=access_denied&state=the-state", true, "/dashboard-new/", failAccessDenied, 400},
		{"new console, other provider error never echoed", "error=%3Cscript%3E&state=the-state", true, "/dashboard-new/", failProviderError, 400},
		{"new console, exchange failure", "code=a&state=the-state", true, "/dashboard-new/x?y=1", failExchange, 400},
		{"classic console, bad state", "code=a&state=the-state", false, "/dashboard/", "", 400},
		{"classic console, denied", "error=access_denied&state=the-state", true, "/dashboard/x", "", 400},
		{"no next, denied", "error=access_denied&state=the-state", true, "", "", 400},
		{"terraform bridge, denied", "error=access_denied&state=the-state", true, "/oauth/terraform/authz?state=s", "", 400},
		{"unsafe next is ignored", "error=access_denied&state=the-state", true, "//evil.example/dashboard-new/", "", 400},
		{"absolute next is ignored", "error=access_denied&state=the-state", true, "https://evil.example/dashboard-new/", "", 400},
		{"backslash next is ignored", "error=access_denied&state=the-state", true, "/dashboard-new/\\evil.example", "", 400},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := baseHandler()
			h.httpClient = githubTestClient(failingGitHub.URL)
			rec := callback(t, h, tc.query, tc.next, tc.withState)
			if tc.wantCode == "" {
				if rec.Code != tc.wantWant {
					t.Fatalf("status = %d, want %d", rec.Code, tc.wantWant)
				}
				return
			}
			if rec.Code != http.StatusFound {
				t.Fatalf("status = %d, want 302", rec.Code)
			}
			loc, err := url.Parse(rec.Header().Get("Location"))
			if err != nil {
				t.Fatal(err)
			}
			if loc.Host != "" || loc.Scheme != "" || loc.Path != "/dashboard-new/sign-in" {
				t.Fatalf("redirect = %q, want the new console's sign-in path only", loc.String())
			}
			if got := loc.Query().Get("error"); got != tc.wantCode {
				t.Errorf("error = %q, want %q", got, tc.wantCode)
			}
			if got := loc.Query().Get("next"); got != tc.next {
				t.Errorf("next = %q, want %q", got, tc.next)
			}
			if strings.Contains(loc.RawQuery, "script") {
				t.Errorf("provider value leaked into %q", loc.RawQuery)
			}
		})
	}
}

func TestCallbackProvisioningFailure_RedirectsNewConsoleWithoutCause(t *testing.T) {
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login/oauth/access_token":
			_ = json.NewEncoder(w).Encode(githubTokenResponse{AccessToken: "gh-token"}) //nolint:gosec // test fixture
		case "/user":
			_ = json.NewEncoder(w).Encode(githubUser{ID: 42, Email: strPtr("person@example.com")})
		default:
			http.NotFound(w, r)
		}
	}))
	defer github.Close()

	h := baseHandler()
	h.Tenancy = erroringTenancy{}
	h.httpClient = githubTestClient(github.URL)

	rec := callback(t, h, "code=a&state=the-state", "/dashboard-new/packages", true)
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", rec.Code)
	}
	loc := rec.Header().Get("Location")
	if !strings.HasPrefix(loc, "/dashboard-new/sign-in?error=internal") {
		t.Fatalf("redirect = %q", loc)
	}
	if strings.Contains(loc, "SQLSTATE") || strings.Contains(loc, "fkey") {
		t.Fatalf("cause leaked: %q", loc)
	}

	// The classic console still gets the fixed error page.
	rec = callback(t, h, "code=a&state=the-state", "/dashboard/", true)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("classic status = %d, want 500", rec.Code)
	}
}

func TestCallbackSuccess_ReturnsToNewConsolePath(t *testing.T) {
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login/oauth/access_token":
			_ = json.NewEncoder(w).Encode(githubTokenResponse{AccessToken: "gh-token"}) //nolint:gosec // test fixture
		case "/user":
			_ = json.NewEncoder(w).Encode(githubUser{ID: 42, Email: strPtr("person@example.com")})
		default:
			http.NotFound(w, r)
		}
	}))
	defer github.Close()

	h := baseHandler()
	h.httpClient = githubTestClient(github.URL)

	for _, next := range []string{"/dashboard-new/packages?q=x", "/dashboard/access/tokens"} {
		rec := callback(t, h, "code=a&state=the-state", next, true)
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != next {
			t.Errorf("next %q: status %d, location %q", next, rec.Code, rec.Header().Get("Location"))
		}
	}
	// An unsafe cookie falls back to the classic default, never to the value.
	rec := callback(t, h, "code=a&state=the-state", "//evil.example", true)
	if got := rec.Header().Get("Location"); got != "/dashboard/" {
		t.Errorf("unsafe next redirected to %q, want /dashboard/", got)
	}
}
