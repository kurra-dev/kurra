package fixture

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/internal/trace"
)

func newTestServer(t *testing.T) (*Server, *Control, string) {
	t.Helper()
	s := NewServer(NPM(NPMDefaultPackages()))
	ts := httptest.NewServer(s)
	t.Cleanup(ts.Close)
	return s, NewControl(ts.URL), ts.URL
}

func get(t *testing.T, url string, hdr ...string) (*http.Response, []byte) {
	t.Helper()
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

func TestNPMPackumentAndTarball(t *testing.T) {
	_, _, base := newTestServer(t)

	resp, body := get(t, base+"/conf-transitive")
	if resp.StatusCode != 200 {
		t.Fatalf("packument status = %d", resp.StatusCode)
	}
	var doc struct {
		Versions map[string]struct {
			Dependencies map[string]string `json:"dependencies"`
			Dist         struct {
				Tarball, Integrity string
			} `json:"dist"`
		} `json:"versions"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatal(err)
	}
	v := doc.Versions["1.0.0"]
	if v.Dependencies["conf-simple"] == "" || v.Dependencies["@conf/scoped"] == "" {
		t.Fatalf("deps = %v", v.Dependencies)
	}
	if !strings.HasPrefix(v.Dist.Tarball, base+"/conf-transitive/-/") {
		t.Fatalf("tarball url = %q", v.Dist.Tarball)
	}

	resp, tgz := get(t, v.Dist.Tarball)
	if resp.StatusCode != 200 {
		t.Fatalf("tarball status = %d", resp.StatusCode)
	}
	sum := sha512.Sum512(tgz)
	if want := "sha512-" + base64.StdEncoding.EncodeToString(sum[:]); v.Dist.Integrity != want {
		t.Fatalf("integrity %q != %q", v.Dist.Integrity, want)
	}
	gz, err := gzip.NewReader(strings.NewReader(string(tgz)))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	found := false
	for {
		h, err := tr.Next()
		if err != nil {
			break
		}
		if h.Name == "package/MARKER" {
			b, _ := io.ReadAll(tr)
			found = string(b) == NPMMarker("conf-transitive", "1.0.0")
		}
	}
	if !found {
		t.Fatal("MARKER missing or wrong")
	}
}

func TestNPMScopedAndMissing(t *testing.T) {
	_, _, base := newTestServer(t)
	for _, p := range []string{"/@conf%2Fscoped", "/@conf/scoped"} {
		if resp, _ := get(t, base+p); resp.StatusCode != 200 {
			t.Errorf("%s status = %d", p, resp.StatusCode)
		}
	}
	if resp, _ := get(t, base+"/nope"); resp.StatusCode != 404 {
		t.Errorf("missing status = %d", resp.StatusCode)
	}
}

func TestNPMInvalidIntegrityMismatches(t *testing.T) {
	_, _, base := newTestServer(t)
	_, body := get(t, base+"/conf-invalid-integrity")
	var doc struct {
		Versions map[string]struct {
			Dist struct{ Tarball, Integrity string } `json:"dist"`
		} `json:"versions"`
	}
	_ = json.Unmarshal(body, &doc)
	d := doc.Versions["1.0.0"].Dist
	_, tgz := get(t, d.Tarball)
	sum := sha512.Sum512(tgz)
	if d.Integrity == "sha512-"+base64.StdEncoding.EncodeToString(sum[:]) {
		t.Fatal("integrity unexpectedly matches")
	}
}

func TestFaultStatusCountAndLog(t *testing.T) {
	_, ctl, base := newTestServer(t)
	ctx := context.Background()
	if err := ctl.SetRules(ctx, Rule{Path: "/conf-simple", Fault: "status:503", Count: 1}); err != nil {
		t.Fatal(err)
	}
	if resp, _ := get(t, base+"/conf-simple"); resp.StatusCode != 503 {
		t.Fatalf("first = %d, want 503", resp.StatusCode)
	}
	if resp, _ := get(t, base+"/conf-simple"); resp.StatusCode != 200 {
		t.Fatalf("second = %d, want 200 (rule expired)", resp.StatusCode)
	}
	evs, err := ctl.Requests(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 2 || evs[0].Fault != "status:503" || evs[0].Status != 503 || evs[1].Fault != "" {
		t.Fatalf("events = %+v", evs)
	}
	if evs[0].Source != trace.SourceUpstream {
		t.Fatalf("source = %q", evs[0].Source)
	}
}

func TestFault429HasRetryAfter(t *testing.T) {
	_, ctl, base := newTestServer(t)
	_ = ctl.SetRules(context.Background(), Rule{Path: "/**", Fault: "status:429"})
	resp, _ := get(t, base+"/conf-simple")
	if resp.StatusCode != 429 || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("status=%d retry-after=%q", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
}

func TestFaultResetAndTruncateBreakTheClient(t *testing.T) {
	for _, fault := range []string{"reset", "truncate"} {
		t.Run(fault, func(t *testing.T) {
			_, ctl, base := newTestServer(t)
			_ = ctl.SetRules(context.Background(), Rule{Path: "/**", Fault: fault})
			resp, err := http.Get(base + "/conf-large") //nolint:noctx // test
			if err == nil {
				_, err = io.ReadAll(resp.Body)
				_ = resp.Body.Close()
			}
			if err == nil {
				t.Fatalf("%s: client saw a clean response", fault)
			}
		})
	}
}

func TestFaultCorruptKeepsLengthChangesBytes(t *testing.T) {
	_, ctl, base := newTestServer(t)
	_, clean := get(t, base+"/conf-simple/-/conf-simple-1.0.0.tgz")
	_ = ctl.SetRules(context.Background(), Rule{Path: "/**/*.tgz", Fault: "corrupt"})
	_, bad := get(t, base+"/conf-simple/-/conf-simple-1.0.0.tgz")
	if len(bad) != len(clean) || string(bad) == string(clean) {
		t.Fatalf("len %d/%d equal=%v", len(bad), len(clean), string(bad) == string(clean))
	}
}

func TestFaultBadJSONAndRedirect(t *testing.T) {
	_, ctl, base := newTestServer(t)
	_ = ctl.SetRules(context.Background(), Rule{Path: "/conf-simple", Fault: "badjson"})
	_, body := get(t, base+"/conf-simple")
	if json.Valid(body) {
		t.Fatalf("body is valid JSON: %s", body)
	}
	_ = ctl.SetRules(context.Background(), Rule{Path: "/conf-simple", Fault: "redirect:http://registry.npmjs.org/conf-simple"})
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(base + "/conf-simple") //nolint:noctx // test
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 302 || resp.Header.Get("Location") != "http://registry.npmjs.org/conf-simple" {
		t.Fatalf("status=%d location=%q", resp.StatusCode, resp.Header.Get("Location"))
	}
}

func TestFaultSlowAndTimeout(t *testing.T) {
	_, ctl, base := newTestServer(t)
	_ = ctl.SetRules(context.Background(), Rule{Path: "/conf-simple", Fault: "slow", Delay: 150 * time.Millisecond})
	start := time.Now()
	if resp, _ := get(t, base+"/conf-simple"); resp.StatusCode != 200 || time.Since(start) < 150*time.Millisecond {
		t.Fatalf("slow: status=%d after %s", resp.StatusCode, time.Since(start))
	}
	_ = ctl.SetRules(context.Background(), Rule{Path: "/conf-simple", Fault: "timeout"})
	client := &http.Client{Timeout: 200 * time.Millisecond}
	if _, err := client.Get(base + "/conf-simple"); err == nil { //nolint:noctx,bodyclose // test
		t.Fatal("timeout fault answered")
	}
}

func TestRequireAuthAndLeakDetection(t *testing.T) {
	_, ctl, base := newTestServer(t)
	ctx := context.Background()
	_ = ctl.SetConfig(ctx, Config{RequireAuth: "upstream-secret", Watch: []string{"client-secret-token"}})
	if resp, _ := get(t, base+"/conf-simple"); resp.StatusCode != 401 {
		t.Fatalf("no auth = %d, want 401", resp.StatusCode)
	}
	if resp, _ := get(t, base+"/conf-simple", "Authorization", "Bearer upstream-secret"); resp.StatusCode != 200 {
		t.Fatalf("good auth = %d", resp.StatusCode)
	}
	get(t, base+"/conf-simple", "Authorization", "Bearer client-secret-token")
	evs, _ := ctl.Requests(ctx)
	if len(evs) != 3 || evs[0].Leak || evs[1].Leak || !evs[2].Leak {
		t.Fatalf("leak flags wrong: %+v", evs)
	}
	for _, e := range evs {
		if strings.Contains(e.Headers["Authorization"], "secret") {
			t.Fatalf("authorization header not redacted in log: %q", e.Headers["Authorization"])
		}
	}
}

func TestResetClearsEverything(t *testing.T) {
	_, ctl, base := newTestServer(t)
	ctx := context.Background()
	_ = ctl.SetRules(ctx, Rule{Path: "/**", Fault: "status:500"})
	get(t, base+"/conf-simple")
	if err := ctl.Reset(ctx); err != nil {
		t.Fatal(err)
	}
	evs, _ := ctl.Requests(ctx)
	if len(evs) != 0 {
		t.Fatalf("events after reset: %+v", evs)
	}
	if resp, _ := get(t, base+"/conf-simple"); resp.StatusCode != 200 {
		t.Fatalf("status after reset = %d", resp.StatusCode)
	}
}

func TestInvalidRuleRejected(t *testing.T) {
	_, ctl, _ := newTestServer(t)
	if err := ctl.SetRules(context.Background(), Rule{Path: "/**", Fault: "explode"}); err == nil {
		t.Fatal("expected an error for an unknown fault")
	}
}

func TestCanaryRecordsAndRefuses(t *testing.T) {
	s := NewCanary()
	ts := httptest.NewServer(s)
	defer ts.Close()
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, ts.URL+"/lodash", nil)
	req.Host = "registry.npmjs.org"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	evs, _ := NewControl(ts.URL).Requests(context.Background())
	if len(evs) != 1 || evs[0].Source != trace.SourceCanary || evs[0].Host != "registry.npmjs.org" {
		t.Fatalf("events = %+v", evs)
	}
}
