package fakeup

import (
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestBlobDigestMatchesContent(t *testing.T) {
	for _, size := range []int64{0, 1, 31, 32, 33, midstateStep - 1, midstateStep + tailSize, 3*midstateStep + 17, chunkSize + 5, 2*chunkSize + midstateStep + 40} {
		b, err := NewBlob("seed", size)
		if err != nil {
			t.Fatal(err)
		}
		h := sha256.New()
		n, err := io.Copy(h, b.Reader())
		if err != nil || n != size {
			t.Fatalf("size %d: read %d, %v", size, n, err)
		}
		want := "sha256:" + hex.EncodeToString(h.Sum(nil))
		if got := b.Digest(); got != want {
			t.Errorf("size %d: digest %s, content hashes to %s", size, got, want)
		}
	}
}

func TestBlobsDifferBySeedAndChunk(t *testing.T) {
	a, _ := NewBlob("a", 3*chunkSize)
	b, _ := NewBlob("b", 3*chunkSize)
	if a.Digest() == b.Digest() {
		t.Fatal("two seeds gave one digest")
	}
	c0 := make([]byte, 64)
	c1 := make([]byte, 64)
	_, _ = a.ReadAt(c0, 0)
	_, _ = a.ReadAt(c1, chunkSize)
	if string(c0) == string(c1) {
		t.Fatal("chunks repeat")
	}
	// A read across the stream/tail boundary returns the tail's bytes.
	p := make([]byte, 40)
	n, _ := a.ReadAt(p, 3*chunkSize-40)
	if n != 40 || hex.EncodeToString(p[8:]) != hex.EncodeToString(a.tail[:]) {
		t.Fatalf("tail read wrong: n=%d", n)
	}
}

func TestSeriesOpenSecondsAndMax(t *testing.T) {
	now := time.Unix(1000, 0)
	r := NewRecorder(func() time.Time { return now })
	end1 := r.Open("h", "ci", GroupBlob)
	now = now.Add(500 * time.Millisecond)
	end2 := r.Open("h", "ci", GroupBlob)
	now = now.Add(1000 * time.Millisecond) // 1001.5
	end1()
	now = now.Add(1500 * time.Millisecond) // 1003.0
	end2()
	series, _ := r.Export(0)
	var ci SeriesExport
	for _, s := range series {
		if s.Identity == "ci" {
			ci = s
		}
	}
	got := map[int64][2]float64{}
	for _, b := range ci.Seconds {
		got[b.T] = [2]float64{float64(b.Max[GroupBlob]), b.Sum[GroupBlob]}
	}
	want := map[int64][2]float64{1000: {2, 1.5}, 1001: {2, 1.5}, 1002: {1, 1}}
	for sec, w := range want {
		g := got[sec]
		if g[0] != w[0] || abs(g[1]-w[1]) > 1e-9 {
			t.Errorf("second %d: max/sum %v, want %v", sec, g, w)
		}
	}
	if len(ci.Open) != 0 {
		t.Errorf("open after both ended: %v", ci.Open)
	}
}

func abs(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}

func TestRuleMatching(t *testing.T) {
	now := time.Unix(0, 0)
	r := &Rule{Identities: []string{"ci"}}
	if !r.matches("ci", ClassBlobGet, now) || r.matches("ci", ClassToken, now) || r.matches("dev", ClassBlobGet, now) {
		t.Fatal("identity/class matching wrong")
	}
	r = &Rule{Classes: []string{ClassToken}, expires: now.Add(time.Second)}
	if !r.matches("x", ClassToken, now) || r.matches("x", ClassToken, now.Add(time.Second)) {
		t.Fatal("class list or expiry wrong")
	}
}

func TestPullWindow(t *testing.T) {
	now := time.Unix(0, 0)
	s := NewState(func() time.Time { return now }, nil)
	rl := RateLimit{Limit: 2, WindowS: 10, Enforce: true}
	if rem, ref := s.pull("hub", "anon", rl, true); rem != 1 || ref != 0 {
		t.Fatalf("first pull: %d %v", rem, ref)
	}
	now = now.Add(4 * time.Second)
	if rem, _ := s.pull("hub", "anon", rl, false); rem != 1 {
		t.Fatalf("a HEAD counted: %d", rem)
	}
	s.pull("hub", "anon", rl, true)
	if _, ref := s.pull("hub", "anon", rl, true); ref != 6*time.Second {
		t.Fatalf("third pull refused for %v, want 6s", ref)
	}
	now = now.Add(6 * time.Second)
	if rem, ref := s.pull("hub", "anon", rl, true); ref != 0 || rem != 0 {
		t.Fatalf("after the oldest aged out: %d %v", rem, ref)
	}
}

func TestOCIPath(t *testing.T) {
	for _, c := range []struct{ in, name, kind, ref string }{
		{"/v2/a/b/manifests/v1", "a/b", "manifests", "v1"},
		{"/v2/a/blobs/sha256:x", "a", "blobs", "sha256:x"},
		{"/v2/a/b/tags/list", "a/b", "tags", ""},
	} {
		name, kind, ref, ok := ociPath(c.in)
		if !ok || name != c.name || kind != c.kind || ref != c.ref {
			t.Errorf("%s: %q %q %q %v", c.in, name, kind, ref, ok)
		}
	}
}

func newTestServer(t *testing.T) (*Server, *httptest.Server, *httptest.Server) {
	t.Helper()
	s := New(DefaultHosts(), t.TempDir())
	up := httptest.NewServer(s)
	admin := httptest.NewServer(s.Admin())
	t.Cleanup(func() { up.Close(); admin.Close() })
	return s, up, admin
}

func get(t *testing.T, method, url, host string, hdr map[string]string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(method, url, nil)
	req.Host = host
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func token(t *testing.T, up, host, user string) string {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, up+"/token?scope=x", nil)
	req.Host = host
	if user != "" {
		req.SetBasicAuth(user, "pw")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var tr struct {
		Token     string `json:"token"`
		ExpiresIn int    `json:"expires_in"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tr); err != nil || tr.Token == "" || tr.ExpiresIn != 300 {
		t.Fatalf("token: %+v %v", tr, err)
	}
	return tr.Token
}

func TestOCIFlow(t *testing.T) {
	s, up, _ := newTestServer(t)
	infos, err := s.State.Register([]ImageSpec{{Host: "oci-a", Repo: "kfq/x", Tag: "v1", Layers: []LayerSpec{{Seed: "l0", Size: 100000}}}})
	if err != nil {
		t.Fatal(err)
	}
	info := infos[0]
	host := "oci-a.kindfq.svc:5000"

	resp := get(t, http.MethodGet, up.URL+"/v2/kfq/x/manifests/v1", host, map[string]string{"Authorization": "Basic Y2k6cHc="})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(resp.Header.Get("WWW-Authenticate"), `realm="http://`+host+`/token"`) {
		t.Fatalf("no challenge: %d %q", resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
	}
	tok := token(t, up.URL, host, "ci")
	auth := map[string]string{"Authorization": "Bearer " + tok}

	resp = get(t, http.MethodHead, up.URL+"/v2/kfq/x/manifests/v1", host, auth)
	_ = resp.Body.Close()
	if resp.Header.Get("Docker-Content-Digest") != info.ManifestDigest {
		t.Fatalf("HEAD digest %q", resp.Header.Get("Docker-Content-Digest"))
	}
	resp = get(t, http.MethodGet, up.URL+"/v2/kfq/x/blobs/"+info.Layers[0].Digest, host, auth)
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if digestOf(body) != info.Layers[0].Digest {
		t.Fatal("served blob does not match its digest")
	}
	var objs []ObjectStat
	for _, o := range s.State.Objects() {
		if o.Key == info.Layers[0].Digest {
			objs = append(objs, o)
		}
	}
	if len(objs) != 1 || objs[0].Gets != 1 || objs[0].Completed != 1 || objs[0].Identities["ci"] != 1 {
		t.Fatalf("object stats %+v", objs)
	}
}

func TestHubRateLimitAndWaitTracking(t *testing.T) {
	s, up, _ := newTestServer(t)
	_ = s.State.SetHost("hub", HostConfig{Kind: "oci", RateLimit: &RateLimit{Limit: 1, WindowS: 60, Enforce: true}})
	if _, err := s.State.Register([]ImageSpec{{Host: "hub", Repo: "library/x", Tag: "1", Layers: nil}}); err != nil {
		t.Fatal(err)
	}
	host := "hub.kindfq"
	auth := map[string]string{"Authorization": "Bearer " + token(t, up.URL, host, "")}
	resp := get(t, http.MethodGet, up.URL+"/v2/library/x/manifests/1", host, auth)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("RateLimit-Remaining") != "0;w=60" {
		t.Fatalf("first pull: %d %q", resp.StatusCode, resp.Header.Get("RateLimit-Remaining"))
	}
	resp = get(t, http.MethodHead, up.URL+"/v2/library/x/manifests/1", host, auth)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("HEAD refused: %d", resp.StatusCode)
	}
	resp = get(t, http.MethodGet, up.URL+"/v2/library/x/manifests/1", host, auth)
	_ = resp.Body.Close()
	if resp.StatusCode != 429 || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("over the limit: %d", resp.StatusCode)
	}
	resp = get(t, http.MethodHead, up.URL+"/v2/library/x/manifests/1", host, auth)
	_ = resp.Body.Close()
	var waiting int
	for _, e := range s.State.Events(0) {
		if e.Kind == "while_waiting" && e.Identity == "anon" {
			waiting++
			if e.RemainMS <= 0 {
				t.Fatalf("while_waiting without the wait left: %+v", e)
			}
		}
	}
	if waiting != 1 {
		t.Fatalf("while_waiting events %d, want 1", waiting)
	}
	objs := s.State.Objects()
	if len(objs) != 1 || objs[0].Gets != 1 || objs[0].Heads != 2 {
		t.Fatalf("manifest stats %+v, want 1 GET and 2 HEADs", objs)
	}
}

func TestFaultRuleRefusesOneIdentity(t *testing.T) {
	s, up, admin := newTestServer(t)
	_, _ = s.State.Register([]ImageSpec{{Host: "oci-a", Repo: "r", Tag: "t"}})
	req, _ := http.NewRequest(http.MethodPut, admin.URL+"/admin/hosts/oci-a/rules", strings.NewReader(`[{"identities":["ci"],"status":429,"retry_after_s":7}]`))
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusNoContent {
		t.Fatalf("set rules: %v %v", err, resp)
	}
	host := "oci-a.x"
	ci := get(t, http.MethodGet, up.URL+"/v2/r/manifests/t", host, map[string]string{"Authorization": "Bearer " + token(t, up.URL, host, "ci")})
	_ = ci.Body.Close()
	ci2 := get(t, http.MethodGet, up.URL+"/v2/r/manifests/t", host, map[string]string{"Authorization": "Bearer " + token(t, up.URL, host, "ci2")})
	_ = ci2.Body.Close()
	if ci.StatusCode != 429 || ci.Header.Get("Retry-After") != "7" || ci2.StatusCode != 200 {
		t.Fatalf("ci %d %q, ci2 %d", ci.StatusCode, ci.Header.Get("Retry-After"), ci2.StatusCode)
	}
}

func TestNpmIntegrity(t *testing.T) {
	_, up, _ := newTestServer(t)
	host := "npm.kindfq"
	resp := get(t, http.MethodGet, up.URL+"/kfq-pkg-s5000", host, map[string]string{"Authorization": "Bearer mid"})
	var doc struct {
		Versions map[string]struct {
			Dist struct {
				Tarball   string `json:"tarball"`
				Integrity string `json:"integrity"`
			} `json:"dist"`
		} `json:"versions"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	v := doc.Versions["1.0.0"]
	if !strings.HasPrefix(v.Dist.Tarball, "http://"+host+"/kfq-pkg-s5000/-/kfq-pkg-s5000-1.0.0.tgz") {
		t.Fatalf("tarball URL %q", v.Dist.Tarball)
	}
	resp = get(t, http.MethodGet, up.URL+"/kfq-pkg-s5000/-/kfq-pkg-s5000-1.0.0.tgz", host, nil)
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	sum := sha512.Sum512(body)
	if "sha512-"+base64.StdEncoding.EncodeToString(sum[:]) != v.Dist.Integrity || len(body) < 5000 {
		t.Fatalf("tarball (%d bytes) does not match its integrity", len(body))
	}
}

func TestPacedWriterRate(t *testing.T) {
	s, up, _ := newTestServer(t)
	_ = s.State.SetHost("oci-a", HostConfig{Kind: "oci", ByteRate: 200 << 10})
	infos, _ := s.State.Register([]ImageSpec{{Host: "oci-a", Repo: "r", Tag: "t", Layers: []LayerSpec{{Seed: "p", Size: 100 << 10}}}})
	host := "oci-a.x"
	start := time.Now()
	resp := get(t, http.MethodGet, up.URL+"/v2/r/blobs/"+infos[0].Layers[0].Digest, host, map[string]string{"Authorization": "Bearer " + token(t, up.URL, host, "ci")})
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if d := time.Since(start); d < 400*time.Millisecond || d > 2*time.Second {
		t.Fatalf("100 KiB at 200 KiB/s took %v", d)
	}
}
