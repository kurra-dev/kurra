package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/netguard"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

type verifyResult struct {
	OK        bool      `json:"ok"`
	Status    int       `json:"status"`
	Reachable bool      `json:"reachable"`
	Message   string    `json:"message"`
	CheckedAt time.Time `json:"checked_at"`
}

// allowHosts is a netguard allowlist resolver for one organisation.
type allowHosts struct {
	org   string
	hosts map[string]bool
}

func (a allowHosts) IsAllowed(_ context.Context, orgID, host string) (bool, error) {
	return orgID == a.org && a.hosts[host], nil
}

// seedMirror adds an active mirror of t1 pointing at upstreamURL.
func (e *upstreamCredEnv) seedMirror(id, upstreamURL string) {
	e.regs.mu.Lock()
	defer e.regs.mu.Unlock()
	e.regs.rows[id] = registries.Registry{
		ID: id, TenantID: "t1", Ecosystem: ecosystem.NPM, Kind: registries.KindMirror,
		Slug: id, DisplayName: id, UpstreamURL: upstreamURL, State: registries.StateActive,
	}
}

func (e *upstreamCredEnv) verify(token, credID, registryID string) (*httptest.ResponseRecorder, verifyResult) {
	rec := e.do(http.MethodPost, credsPath+"/"+credID+"/verify", token, map[string]any{"registry_id": registryID})
	var out verifyResult
	if rec.Code == http.StatusOK {
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
	}
	return rec, out
}

// resetNetguard restores the default posture (no private targets, no
// allowlist) after a test that changes it.
func resetNetguard(t *testing.T) {
	t.Helper()
	netguard.SetAllowPrivate(false)
	netguard.SetPrivateNetworkAllowlistResolver(nil)
	t.Cleanup(func() {
		netguard.SetAllowPrivate(false)
		netguard.SetPrivateNetworkAllowlistResolver(nil)
	})
}

func TestVerify_RefusesPrivateMirrorUnlessAllowlisted(t *testing.T) {
	resetNetguard(t)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	e := newUpstreamCredEnv(t)
	e.seedMirror("reg-loop", srv.URL)
	c := e.mustCreateBound(t, "private", srv.URL)

	rec, res := e.verify("tok-admin", c.ID, "reg-loop")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if res.OK || res.Reachable || res.Status != 0 || !strings.Contains(res.Message, "private or internal") {
		t.Fatalf("loopback mirror was not refused: %+v", res)
	}
	if hits.Load() != 0 {
		t.Fatalf("the loopback server received %d requests", hits.Load())
	}
	// The sanitised message does not echo the address.
	if strings.Contains(rec.Body.String(), "127.0.0.1") {
		t.Errorf("response leaks the target address: %s", rec.Body.String())
	}

	// Another organisation's allowlist does not help.
	netguard.SetPrivateNetworkAllowlistResolver(allowHosts{org: "other-org", hosts: map[string]bool{"127.0.0.1": true}})
	e2 := newUpstreamCredEnv(t)
	e2.seedMirror("reg-loop", srv.URL)
	c2 := e2.mustCreateBound(t, "private", srv.URL)
	if _, res := e2.verify("tok-admin", c2.ID, "reg-loop"); res.Reachable || hits.Load() != 0 {
		t.Fatalf("a foreign org's allowlist applied: %+v hits=%d", res, hits.Load())
	}

	// The caller's own organisation allowlists it: now it is reached.
	netguard.SetPrivateNetworkAllowlistResolver(allowHosts{org: "org1", hosts: map[string]bool{"127.0.0.1": true}})
	e3 := newUpstreamCredEnv(t)
	e3.seedMirror("reg-loop", srv.URL)
	c3 := e3.mustCreateBound(t, "private", srv.URL)
	if _, res := e3.verify("tok-admin", c3.ID, "reg-loop"); !res.OK || !res.Reachable || res.Status != 200 || hits.Load() != 1 {
		t.Fatalf("allowlisted mirror was not reached: %+v hits=%d", res, hits.Load())
	}
}

func TestVerify_AppliesCredentialAndNeverLeaksIt(t *testing.T) {
	resetNetguard(t)
	netguard.SetAllowPrivate(true)

	var gotAuth, gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotUA = r.Header.Get("Authorization"), r.UserAgent()
		// A hostile upstream echoing what it received must not reach the client.
		w.Header().Set("X-Echo", gotAuth)
		http.Error(w, "echo: "+gotAuth, http.StatusOK)
	}))
	defer srv.Close()

	e := newUpstreamCredEnv(t)
	e.seedMirror("reg-ok", srv.URL)
	bearer := e.mustCreateBound(t, "bearer-cred", srv.URL)

	rec, res := e.verify("tok-admin", bearer.ID, "reg-ok")
	if rec.Code != http.StatusOK || !res.OK || !res.Reachable || res.Status != 200 || res.CheckedAt.IsZero() {
		t.Fatalf("verify: %d %s", rec.Code, rec.Body.String())
	}
	if gotAuth != "Bearer "+testSecret || gotUA != "kurra-credential-verify" {
		t.Fatalf("upstream saw Authorization=%q User-Agent=%q", gotAuth, gotUA)
	}

	// basic and raw are applied the way a real fetch applies them.
	basic := e.do(http.MethodPost, credsPath, "tok-admin", map[string]any{"name": "basic-cred", "scheme": "basic", "username": "deploy", "secret": testSecret, "allowed_upstreams": []string{srv.URL}})
	var b upstreamcred.Credential
	_ = json.Unmarshal(basic.Body.Bytes(), &b)
	e.verify("tok-admin", b.ID, "reg-ok")
	if !strings.HasPrefix(gotAuth, "Basic ") {
		t.Fatalf("basic credential sent %q", gotAuth)
	}
	raw := e.do(http.MethodPost, credsPath, "tok-admin", map[string]any{"name": "raw-cred", "scheme": "raw", "secret": testSecret, "allowed_upstreams": []string{srv.URL}})
	var r upstreamcred.Credential
	_ = json.Unmarshal(raw.Body.Bytes(), &r)
	e.verify("tok-admin", r.ID, "reg-ok")
	if gotAuth != testSecret {
		t.Fatalf("raw credential sent %q", gotAuth)
	}

	// Nothing the client, the logs or the audit trail sees carries the secret
	// or the target URL.
	if strings.Contains(rec.Body.String(), testSecret) || strings.Contains(rec.Body.String(), "echo") {
		t.Errorf("response leaks upstream or secret: %s", rec.Body.String())
	}
	if strings.Contains(e.logs.String(), testSecret) {
		t.Errorf("logs contain the secret:\n%s", e.logs.String())
	}
	var verifyEvents int
	for _, ev := range e.audit.events {
		s, _ := json.Marshal(ev)
		// A credential's own allowed_upstreams is audited on create; a verify
		// event names ids and the outcome only.
		if strings.Contains(string(s), testSecret) ||
			(ev.Action == audit.ActionUpstreamCredentialVerify && strings.Contains(string(s), srv.URL)) {
			t.Errorf("audit event leaks: %s", s)
		}
		if ev.Action == audit.ActionUpstreamCredentialVerify {
			verifyEvents++
			if ev.TenantID != "t1" || ev.Actor != "u-admin" || !strings.Contains(ev.Detail, "registry_id=reg-ok") ||
				!strings.Contains(ev.Detail, "ok=true") || !strings.Contains(ev.Detail, "status=200") {
				t.Errorf("verify audit event = %+v", ev)
			}
		}
	}
	if verifyEvents != 3 {
		t.Errorf("verify audit events = %d, want 3", verifyEvents)
	}
}

func TestVerify_UpstreamOutcomes(t *testing.T) {
	resetNetguard(t)
	netguard.SetAllowPrivate(true)

	var redirectTargetHits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirectTargetHits.Add(1)
	}))
	defer target.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/denied":
			w.WriteHeader(http.StatusUnauthorized)
		case "/forbidden":
			w.WriteHeader(http.StatusForbidden)
		case "/missing":
			w.WriteHeader(http.StatusNotFound)
		case "/limited":
			w.WriteHeader(http.StatusTooManyRequests)
		case "/down":
			w.WriteHeader(http.StatusBadGateway)
		case "/moved":
			http.Redirect(w, r, target.URL, http.StatusFound)
		}
	}))
	defer srv.Close()

	cases := []struct {
		path          string
		ok, reachable bool
		status        int
		contains      string
	}{
		{"/denied", false, true, 401, "rejected the credential"},
		{"/forbidden", false, true, 403, "rejected the credential"},
		{"/missing", false, true, 404, "404"},
		{"/limited", false, true, 429, "rate limiting"},
		{"/down", false, true, 502, "server error"},
		{"/moved", true, true, 302, "redirect"},
	}
	e := newUpstreamCredEnv(t)
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			e.seedMirror("reg-x", srv.URL+tc.path)
			c := e.mustCreateBound(t, "c"+strings.ReplaceAll(tc.path, "/", "-"), srv.URL)
			rec, res := e.verify("tok-admin", c.ID, "reg-x")
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			if res.OK != tc.ok || res.Reachable != tc.reachable || res.Status != tc.status || !strings.Contains(res.Message, tc.contains) {
				t.Fatalf("result = %+v, want ok=%v status=%d message containing %q", res, tc.ok, tc.status, tc.contains)
			}
		})
	}
	if redirectTargetHits.Load() != 0 {
		t.Fatalf("a redirect was followed (%d hits)", redirectTargetHits.Load())
	}
}

func TestVerify_UnreachableUpstreamIsSanitised(t *testing.T) {
	resetNetguard(t)
	netguard.SetAllowPrivate(true)
	// A port nothing listens on.
	closed := httptest.NewServer(http.NotFoundHandler())
	url := closed.URL
	closed.Close()

	e := newUpstreamCredEnv(t)
	e.seedMirror("reg-down", url+"/secret-path")
	c := e.mustCreateBound(t, "down", url)
	rec, res := e.verify("tok-admin", c.ID, "reg-down")
	if rec.Code != http.StatusOK || res.OK || res.Reachable || res.Status != 0 || res.Message == "" {
		t.Fatalf("unreachable: %d %s", rec.Code, rec.Body.String())
	}
	for _, leak := range []string{"127.0.0.1", "secret-path", "dial", "tcp"} {
		if strings.Contains(rec.Body.String(), leak) {
			t.Errorf("response contains %q: %s", leak, rec.Body.String())
		}
	}
}

func TestDescribeProbeError(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{errors.New(`registry: dial to "127.0.0.1" blocked: not a safe fetch target`), "private or internal"},
		{context.DeadlineExceeded, "5 seconds"},
		{context.Canceled, "cancelled"},
		{errors.New("something with https://user:pw@example.com/x"), "could not be reached"},
	}
	for _, tc := range cases {
		got := describeProbeError(tc.err)
		if !strings.Contains(got, tc.want) || strings.Contains(got, "pw@") {
			t.Errorf("describeProbeError(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}

func TestVerify_Gating(t *testing.T) {
	resetNetguard(t)
	netguard.SetAllowPrivate(true)
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()

	e := newUpstreamCredEnv(t)
	e.seedMirror("reg-ok", srv.URL)
	e.regs.mu.Lock()
	e.regs.rows["reg-hosted"] = registries.Registry{ID: "reg-hosted", TenantID: "t1", Kind: registries.KindHosted, State: registries.StateActive}
	e.regs.rows["reg-ftp"] = registries.Registry{ID: "reg-ftp", TenantID: "t1", Kind: registries.KindMirror, UpstreamURL: "ftp://example.com", State: registries.StateActive}
	e.regs.rows["reg-other"] = registries.Registry{ID: "reg-other", TenantID: "t2", Kind: registries.KindMirror, UpstreamURL: srv.URL, State: registries.StateActive}
	e.regs.mu.Unlock()
	c := e.mustCreateBound(t, "gated", srv.URL)

	// credentials:write only: publisher, reader, security_manager and auditor are refused.
	for _, role := range []string{"publisher", "reader", "security_manager", "auditor"} {
		if rec, _ := e.verify("tok-"+role, c.ID, "reg-ok"); rec.Code != http.StatusForbidden {
			t.Errorf("%s: status %d, want 403", role, rec.Code)
		}
	}
	// An admin holds credentials:write.
	if rec, res := e.verify("tok-admin", c.ID, "reg-ok"); rec.Code != http.StatusOK || !res.OK {
		t.Errorf("admin: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(http.MethodPost, credsPath+"/"+c.ID+"/verify", "bogus", map[string]any{"registry_id": "reg-ok"}); rec.Code != http.StatusUnauthorized {
		t.Errorf("bad token: %d", rec.Code)
	}
	// Another tenant's admin on this tenant's path.
	if rec := e.do(http.MethodPost, credsPath+"/"+c.ID+"/verify", "tok-admin-t2", map[string]any{"registry_id": "reg-ok"}); rec.Code != http.StatusForbidden {
		t.Errorf("foreign tenant: %d, want 403", rec.Code)
	}

	for _, tc := range []struct {
		name, cred, reg string
		want            int
	}{
		{"missing registry_id", c.ID, "", http.StatusUnprocessableEntity},
		{"hosted registry", c.ID, "reg-hosted", http.StatusUnprocessableEntity},
		{"non-http upstream", c.ID, "reg-ftp", http.StatusUnprocessableEntity},
		{"unknown registry", c.ID, "reg-nope", http.StatusNotFound},
		{"another tenant's registry", c.ID, "reg-other", http.StatusNotFound},
		{"unknown credential", "cred-nope", "reg-ok", http.StatusNotFound},
	} {
		// Each case needs its own cooldown slot only when it reaches the probe.
		if rec, _ := e.verify("tok-admin", tc.cred, tc.reg); rec.Code != tc.want {
			t.Errorf("%s: status %d (%s), want %d", tc.name, rec.Code, rec.Body.String(), tc.want)
		}
	}
	if rec := e.do(http.MethodPost, credsPath+"/"+c.ID+"/verify", "tok-admin", nil); rec.Code != http.StatusBadRequest && rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("no body: %d", rec.Code)
	}
}

func TestVerify_CooldownPerCredential(t *testing.T) {
	resetNetguard(t)
	netguard.SetAllowPrivate(true)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer srv.Close()

	e := newUpstreamCredEnv(t)
	e.seedMirror("reg-ok", srv.URL)
	a, b := e.mustCreateBound(t, "a", srv.URL), e.mustCreateBound(t, "b", srv.URL)

	if rec, _ := e.verify("tok-admin", a.ID, "reg-ok"); rec.Code != http.StatusOK {
		t.Fatalf("first: %d", rec.Code)
	}
	rec, _ := e.verify("tok-admin", a.ID, "reg-ok")
	if rec.Code != http.StatusTooManyRequests || decodeErr(t, rec).Error.Code != CodeRateLimited || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("second: %d %s retry-after=%q", rec.Code, rec.Body.String(), rec.Header().Get("Retry-After"))
	}
	if rec, _ := e.verify("tok-admin", b.ID, "reg-ok"); rec.Code != http.StatusOK {
		t.Fatalf("another credential: %d", rec.Code)
	}
	if hits.Load() != 2 {
		t.Fatalf("upstream hits = %d, want 2 (the throttled call must not probe)", hits.Load())
	}
}

func TestVerify_RefusesUnboundMirrorWithoutContacting(t *testing.T) {
	resetNetguard(t)
	netguard.SetAllowPrivate(true)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer srv.Close()

	e := newUpstreamCredEnv(t)
	e.seedMirror("reg-evil", srv.URL)
	c := e.mustCreateBound(t, "elsewhere", "https://registry.example.com/repo-a")

	rec, _ := e.verify("tok-admin", c.ID, "reg-evil")
	if rec.Code != http.StatusUnprocessableEntity || decodeErr(t, rec).Error.Details[0].Field != "registry_id" {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if hits.Load() != 0 {
		t.Fatalf("the unbound mirror received %d requests", hits.Load())
	}
	// A refusal does not consume the cooldown.
	e.seedMirror("reg-ok", srv.URL)
	own := e.mustCreateBound(t, "own", srv.URL)
	if rec, res := e.verify("tok-admin", own.ID, "reg-ok"); rec.Code != http.StatusOK || !res.OK {
		t.Fatalf("bound verify: %d %s", rec.Code, rec.Body.String())
	}
	if rec, _ := e.verify("tok-admin", c.ID, "reg-evil"); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("second refusal: %d", rec.Code)
	}
}

func TestVerify_UnreferencedMirrorWithinBindingStillWorks(t *testing.T) {
	resetNetguard(t)
	netguard.SetAllowPrivate(true)
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()

	e := newUpstreamCredEnv(t)
	// The mirror does not reference the credential; verify-before-attach.
	e.seedMirror("reg-new", srv.URL+"/npm/team")
	c := e.mustCreateBound(t, "prefix", srv.URL+"/npm")
	if rec, res := e.verify("tok-admin", c.ID, "reg-new"); rec.Code != http.StatusOK || !res.OK {
		t.Fatalf("verify: %d %s", rec.Code, rec.Body.String())
	}
}

func TestCooldownGate(t *testing.T) {
	g := newCooldownGate(5 * time.Second)
	now := time.Now()
	if ok, _ := g.allow("k", now); !ok {
		t.Fatal("first call refused")
	}
	if ok, wait := g.allow("k", now.Add(time.Second)); ok || wait <= 0 || wait > 4*time.Second {
		t.Fatalf("second call: ok=%v wait=%v", ok, wait)
	}
	if ok, _ := g.allow("k", now.Add(6*time.Second)); !ok {
		t.Fatal("call after the interval refused")
	}
}
