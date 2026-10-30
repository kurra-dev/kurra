package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

func credentialBody(name string, limit any) map[string]any {
	return map[string]any{"name": name, "scheme": "bearer", "secret": testSecret, "upstream_rate_limit": limit}
}

func decodeCredential(t *testing.T, rec *httptest.ResponseRecorder) upstreamcred.Credential {
	t.Helper()
	var c upstreamcred.Credential
	if err := json.Unmarshal(rec.Body.Bytes(), &c); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	return c
}

func TestUpstreamCredentials_RateLimitCreate(t *testing.T) {
	e := newUpstreamCredEnv(t)
	for _, tc := range []struct {
		name  string
		limit map[string]any
		want  upstreamcred.RateLimit
	}{
		{"rate and burst", map[string]any{"requests_per_second": 5, "burst": 20}, upstreamcred.RateLimit{RequestsPerSecond: 5, Burst: 20}},
		{"burst defaults to the rate rounded up", map[string]any{"requests_per_second": 2.5}, upstreamcred.RateLimit{RequestsPerSecond: 2.5, Burst: 3}},
		{"burst is at least 1", map[string]any{"requests_per_second": 0.2}, upstreamcred.RateLimit{RequestsPerSecond: 0.2, Burst: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := e.do(http.MethodPost, credsPath, "tok-admin", credentialBody(tc.name, tc.limit))
			if rec.Code != http.StatusCreated {
				t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
			}
			created := decodeCredential(t, rec)
			if created.UpstreamRateLimit == nil || *created.UpstreamRateLimit != tc.want {
				t.Fatalf("created limit = %+v, want %+v", created.UpstreamRateLimit, tc.want)
			}
			rec = e.do(http.MethodGet, credsPath+"/"+created.ID, "tok-auditor", nil)
			if got := decodeCredential(t, rec); got.UpstreamRateLimit == nil || *got.UpstreamRateLimit != tc.want {
				t.Fatalf("read limit = %+v, want %+v", got.UpstreamRateLimit, tc.want)
			}
		})
	}

	rec := e.do(http.MethodPost, credsPath, "tok-admin", map[string]any{"name": "unlimited", "scheme": "bearer", "secret": testSecret})
	if rec.Code != http.StatusCreated || strings.Contains(rec.Body.String(), "upstream_rate_limit") {
		t.Fatalf("create without a limit: %d %s", rec.Code, rec.Body.String())
	}
}

func TestUpstreamCredentials_RateLimitValidation(t *testing.T) {
	e := newUpstreamCredEnv(t)
	c := e.mustCreate(t, "existing")

	for _, tc := range []struct {
		name  string
		limit any
		field string
	}{
		{"no rate", map[string]any{"burst": 2}, "upstream_rate_limit.requests_per_second"},
		{"zero rate", map[string]any{"requests_per_second": 0}, "upstream_rate_limit.requests_per_second"},
		{"negative rate", map[string]any{"requests_per_second": -1}, "upstream_rate_limit.requests_per_second"},
		{"rate over the maximum", map[string]any{"requests_per_second": upstreamcred.MaxRateLimit + 1}, "upstream_rate_limit.requests_per_second"},
		{"zero burst", map[string]any{"requests_per_second": 1, "burst": 0}, "upstream_rate_limit.burst"},
		{"burst over the maximum", map[string]any{"requests_per_second": 1, "burst": upstreamcred.MaxRateLimit + 1}, "upstream_rate_limit.burst"},
	} {
		t.Run("create "+tc.name, func(t *testing.T) {
			assertCredentialFieldError(t, e.do(http.MethodPost, credsPath, "tok-admin", credentialBody("bad", tc.limit)), tc.field)
		})
		t.Run("update "+tc.name, func(t *testing.T) {
			rec := e.do(http.MethodPatch, credsPath+"/"+c.ID, "tok-admin", map[string]any{"upstream_rate_limit": tc.limit})
			assertCredentialFieldError(t, rec, tc.field)
		})
	}
	t.Run("a fractional burst is not a number of calls", func(t *testing.T) {
		rec := e.do(http.MethodPatch, credsPath+"/"+c.ID, "tok-admin", map[string]any{"upstream_rate_limit": map[string]any{"requests_per_second": 1, "burst": 1.5}})
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status %d, want 400: %s", rec.Code, rec.Body.String())
		}
	})

	if got, _ := e.store.Get(t.Context(), "t1", c.ID); got.UpstreamRateLimit != nil {
		t.Fatalf("rejected updates set a limit: %+v", got.UpstreamRateLimit)
	}
}

func assertCredentialFieldError(t *testing.T, rec *httptest.ResponseRecorder, field string) {
	t.Helper()
	body := decodeErr(t, rec)
	if rec.Code != http.StatusUnprocessableEntity || body.Error.Code != CodeValidationError ||
		len(body.Error.Details) != 1 || body.Error.Details[0].Field != field {
		t.Fatalf("status %d, error %+v; want 422 on %s", rec.Code, body.Error, field)
	}
}

func TestUpstreamCredentials_RateLimitUpdate(t *testing.T) {
	e := newUpstreamCredEnv(t)
	c := e.mustCreate(t, "shared")
	p := credsPath + "/" + c.ID

	patch := func(t *testing.T, token string, body any) upstreamcred.Credential {
		t.Helper()
		rec := e.do(http.MethodPatch, p, token, body)
		if rec.Code != http.StatusOK {
			t.Fatalf("patch %v: %d %s", body, rec.Code, rec.Body.String())
		}
		return decodeCredential(t, rec)
	}

	got := patch(t, "tok-admin", map[string]any{"upstream_rate_limit": map[string]any{"requests_per_second": 3}})
	if want := (upstreamcred.RateLimit{RequestsPerSecond: 3, Burst: 3}); got.UpstreamRateLimit == nil || *got.UpstreamRateLimit != want {
		t.Fatalf("set: %+v, want %+v", got.UpstreamRateLimit, want)
	}
	// Another field leaves the limit as it is.
	if got = patch(t, "tok-admin", map[string]any{"description": "the team's account"}); got.UpstreamRateLimit == nil {
		t.Fatal("a description change cleared the limit")
	}
	got = patch(t, "tok-admin", map[string]any{"upstream_rate_limit": map[string]any{"requests_per_second": 1, "burst": 4}})
	if want := (upstreamcred.RateLimit{RequestsPerSecond: 1, Burst: 4}); got.UpstreamRateLimit == nil || *got.UpstreamRateLimit != want {
		t.Fatalf("replace: %+v, want %+v", got.UpstreamRateLimit, want)
	}
	// The same permission as the credential's other fields.
	for _, tok := range []string{"tok-publisher", "tok-reader", "tok-security_manager", "tok-auditor"} {
		if rec := e.do(http.MethodPatch, p, tok, map[string]any{"upstream_rate_limit": nil}); rec.Code != http.StatusForbidden {
			t.Errorf("%s: %d, want 403", tok, rec.Code)
		}
	}
	if got = patch(t, "tok-admin", map[string]any{"upstream_rate_limit": nil}); got.UpstreamRateLimit != nil {
		t.Fatalf("null left a limit: %+v", got.UpstreamRateLimit)
	}
	if stored, _ := e.store.Get(t.Context(), "t1", c.ID); stored.UpstreamRateLimit != nil {
		t.Fatalf("null left a stored limit: %+v", stored.UpstreamRateLimit)
	}

	var details []string
	for _, ev := range e.audit.events {
		if ev.Action == audit.ActionUpstreamCredentialUpdate {
			details = append(details, ev.Detail)
		}
	}
	want := []string{" upstream_rate_limit=3/s burst=3", "", " upstream_rate_limit=1/s burst=4", " upstream_rate_limit=none"}
	if len(details) != len(want) {
		t.Fatalf("update events = %q, want %d", details, len(want))
	}
	for i, w := range want {
		if w == "" {
			if strings.Contains(details[i], "upstream_rate_limit") {
				t.Errorf("event %d names the limit it did not change: %q", i, details[i])
			}
		} else if !strings.HasSuffix(details[i], w) {
			t.Errorf("event %d = %q, want it to end %q", i, details[i], w)
		}
	}
}
