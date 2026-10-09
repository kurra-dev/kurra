package fixture

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/internal/trace"
)

type packument struct {
	DistTags map[string]string `json:"dist-tags"`
	Versions map[string]struct {
		Dependencies map[string]string `json:"dependencies"`
		Dist         struct{ Tarball string }
	} `json:"versions"`
	Time map[string]string `json:"time"`
}

func fetchPackument(t *testing.T, base, name string) (packument, int) {
	t.Helper()
	resp, body := get(t, base+"/"+name)
	var p packument
	_ = json.Unmarshal(body, &p)
	return p, resp.StatusCode
}

func TestTaggedPackagesAreIndependentCopies(t *testing.T) {
	_, _, base := newTestServer(t)

	p, code := fetchPackument(t, base, "conf-transitive-t7")
	if code != 200 {
		t.Fatalf("tagged transitive = %d", code)
	}
	deps := p.Versions["1.0.0"].Dependencies
	if deps["conf-simple-t7"] == "" || deps["@conf/scoped-t7"] == "" {
		t.Fatalf("dependencies must carry the tag: %v", deps)
	}
	if !strings.Contains(p.Versions["1.0.0"].Dist.Tarball, "/conf-transitive-t7/-/conf-transitive-t7-1.0.0.tgz") {
		t.Fatalf("tarball = %q", p.Versions["1.0.0"].Dist.Tarball)
	}
	for _, name := range []string{"conf-simple-t7", "@conf/scoped-t7", "conf-simple-tabc"} {
		if _, code := fetchPackument(t, base, name); code != 200 {
			t.Errorf("%s = %d", name, code)
		}
	}
	for _, name := range []string{"conf-nothing-t7", "conf-simple-x7", "conf-simple-t"} {
		if _, code := fetchPackument(t, base, name); code != 404 {
			t.Errorf("%s = %d, want 404", name, code)
		}
	}
	_, tarball := get(t, base+"/conf-simple-t7/-/conf-simple-t7-1.0.0.tgz")
	_, other := get(t, base+"/conf-simple/-/conf-simple-1.0.0.tgz")
	if string(tarball) == string(other) {
		t.Error("a tagged copy must have its own bytes (its own MARKER)")
	}
}

func TestReleaseTimes(t *testing.T) {
	_, _, base := newTestServer(t)
	age := func(p packument, v string) time.Duration {
		ts, err := time.Parse(time.RFC3339Nano, p.Time[v])
		if err != nil {
			t.Fatalf("time[%s] = %q", v, p.Time[v])
		}
		return time.Since(ts)
	}

	old, _ := fetchPackument(t, base, "conf-simple")
	if a := age(old, "1.0.0"); a < 300*24*time.Hour {
		t.Errorf("conf-simple is %s old, want long ago", a)
	}
	fresh, _ := fetchPackument(t, base, "conf-fresh")
	if a := age(fresh, "1.0.0"); a > 2*time.Hour {
		t.Errorf("conf-fresh is %s old, want about an hour", a)
	}
	aged, _ := fetchPackument(t, base, "conf-aged")
	if a := age(aged, "1.0.0"); a < 2*24*time.Hour || a > 4*24*time.Hour {
		t.Errorf("conf-aged is %s old, want about 3 days", a)
	}

	multi, _ := fetchPackument(t, base, "conf-versions")
	if multi.DistTags["latest"] != "2.0.0" || len(multi.Versions) != 2 {
		t.Fatalf("conf-versions: latest=%s versions=%d", multi.DistTags["latest"], len(multi.Versions))
	}
	if age(multi, "1.0.0") < 300*24*time.Hour || age(multi, "2.0.0") > 2*time.Hour {
		t.Errorf("conf-versions times: 1.0.0=%s 2.0.0=%s", age(multi, "1.0.0"), age(multi, "2.0.0"))
	}
	for _, v := range []string{"1.0.0", "2.0.0"} {
		resp, _ := get(t, base+"/conf-versions/-/conf-versions-"+v+".tgz")
		if resp.StatusCode != 200 {
			t.Errorf("tarball %s = %d", v, resp.StatusCode)
		}
	}

	_, body := get(t, base+"/conf-notime")
	var raw map[string]json.RawMessage
	_ = json.Unmarshal(body, &raw)
	if _, has := raw["time"]; has {
		t.Error("conf-notime must have no time map")
	}
}

func TestPackumentETagAndConditionalRequest(t *testing.T) {
	_, _, base := newTestServer(t)
	resp, body := get(t, base+"/conf-simple")
	etag := resp.Header.Get("ETag")
	if etag == "" || len(body) == 0 {
		t.Fatalf("packument: etag %q, %d bytes", etag, len(body))
	}
	again, _ := get(t, base+"/conf-simple")
	if again.Header.Get("ETag") != etag {
		t.Errorf("the ETag must be stable: %q then %q", etag, again.Header.Get("ETag"))
	}

	cond, condBody := get(t, base+"/conf-simple", "If-None-Match", etag)
	if cond.StatusCode != http.StatusNotModified || len(condBody) != 0 {
		t.Errorf("matching If-None-Match: status %d with %d bytes, want a bodiless 304", cond.StatusCode, len(condBody))
	}
	stale, staleBody := get(t, base+"/conf-simple", "If-None-Match", `"other"`)
	if stale.StatusCode != http.StatusOK || len(staleBody) == 0 {
		t.Errorf("non-matching If-None-Match: status %d with %d bytes, want the document", stale.StatusCode, len(staleBody))
	}
	other, _ := get(t, base+"/conf-large")
	if other.Header.Get("ETag") == etag {
		t.Error("different packages must have different ETags")
	}
}

func TestAdvisoriesBulk(t *testing.T) {
	_, ctl, base := newTestServer(t)
	ctx := context.Background()
	query := func() map[string][]Advisory {
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, base+"/-/npm/v1/security/advisories/bulk",
			strings.NewReader(`{"conf-simple":["1.0.0"],"conf-large":["1.0.0"]}`))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		var out map[string][]Advisory
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return out
	}
	if got := query(); len(got) != 0 {
		t.Fatalf("no advisories configured, got %v", got)
	}
	err := ctl.SetConfig(ctx, Config{Advisories: map[string][]Advisory{
		"conf-simple": {{ID: 1, Title: "bad", Severity: "high", VulnerableVersions: "*"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	got := query()
	if len(got) != 1 || got["conf-simple"][0].Severity != "high" {
		t.Fatalf("advisories = %v", got)
	}
}

func TestStorageProxyKeepsHostAndMasksSignatures(t *testing.T) {
	var seenHost string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenHost = r.Host
		_, _ = w.Write([]byte("object-bytes"))
	}))
	defer backend.Close()
	target, _ := url.Parse(backend.URL)

	s := NewStorageProxy(target)
	ts := httptest.NewServer(s)
	defer ts.Close()

	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet,
		ts.URL+"/bucket/key?X-Amz-Signature=deadbeefdeadbeef&X-Amz-Expires=60", nil)
	req.Host = "storage.conf.test"
	req.Header.Set("Authorization", "Bearer kurra-token-123456")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if seenHost != "storage.conf.test" {
		t.Errorf("backend saw Host %q: presigned signatures would break", seenHost)
	}

	evs, _ := NewControl(ts.URL).Requests(context.Background())
	if len(evs) != 1 || evs[0].Source != trace.SourceStorage || evs[0].Path != "/bucket/key" {
		t.Fatalf("events = %+v", evs)
	}
	if strings.Contains(evs[0].Query, "deadbeef") || !strings.Contains(evs[0].Query, "X-Amz-Signature") || !strings.Contains(evs[0].Query, "X-Amz-Expires=60") {
		t.Errorf("query = %q: signature must be masked, other params kept", evs[0].Query)
	}
	if evs[0].Headers["Authorization"] != "[REDACTED]" {
		t.Errorf("authorization header logged as %q", evs[0].Headers["Authorization"])
	}
}

func TestLeakDetectsSecretInURL(t *testing.T) {
	s := NewServer(NPM(NPMDefaultPackages()))
	ts := httptest.NewServer(s)
	defer ts.Close()
	ctl := NewControl(ts.URL)
	_ = ctl.SetConfig(context.Background(), Config{Watch: []string{"s3cret-value-1"}})
	get(t, ts.URL+"/conf-simple?token=s3cret-value-1")
	evs, _ := ctl.Requests(context.Background())
	if len(evs) != 1 || !evs[0].Leak {
		t.Fatalf("a secret in the URL must be flagged: %+v", evs)
	}
}
