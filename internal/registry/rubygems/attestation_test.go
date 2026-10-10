package rubygems

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

const rakeGem = "rake-13.3.0.gem"

// rubygemsOrg serves the attestations API and counts requests.
type rubygemsOrg struct {
	srv    *httptest.Server
	status int
	body   []byte
	hits   atomic.Int32
	path   atomic.Value
}

func newRubygemsOrg(t *testing.T) *rubygemsOrg {
	t.Helper()
	body, err := os.ReadFile("testdata/rake-13.3.0.attestations.json")
	if err != nil {
		t.Fatal(err)
	}
	o := &rubygemsOrg{status: http.StatusOK, body: body}
	o.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		o.hits.Add(1)
		o.path.Store(r.URL.Path)
		if o.status != http.StatusOK {
			w.WriteHeader(o.status)
			return
		}
		_, _ = w.Write(o.body)
	}))
	t.Cleanup(o.srv.Close)
	return o
}

// adapter is a public-RubyGems adapter whose requests land on o.
func (o *rubygemsOrg) adapter() *Adapter {
	target, _ := url.Parse(o.srv.URL)
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.URL.Scheme, r.URL.Host = target.Scheme, target.Host
		return http.DefaultTransport.RoundTrip(r)
	})}
	return NewForUpstream("https://rubygems.org", client)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func rakeArt() registry.Artifact {
	return registry.Artifact{Ecosystem: "rubygems", Name: "rake", Path: "gems/" + rakeGem}
}

func rakeFile() registry.ContentFile { return registry.ContentFile{Path: "testdata/" + rakeGem} }

// rake's own release, attested by the workflow that built it.
func TestVerifyContent_RealRakeAttestation(t *testing.T) {
	o := newRubygemsOrg(t)
	v := o.adapter().VerifyContent(context.Background(), rakeArt(), rakeFile())
	if v.State != registry.VerificationVerified || v.Scheme != registry.SchemeAttestation {
		t.Fatalf("verify = %+v", v)
	}
	if !strings.Contains(v.KeyID, "ruby/rake") {
		t.Fatalf("publisher = %q, want rake's repository workflow", v.KeyID)
	}
	if got := o.path.Load(); got != "/api/v1/attestations/rake-13.3.0.json" {
		t.Fatalf("asked %v", got)
	}
}

func TestVerifyContent_ModifiedGemIsInvalid(t *testing.T) {
	b, err := os.ReadFile("testdata/" + rakeGem)
	if err != nil {
		t.Fatal(err)
	}
	b[len(b)/2] ^= 0xFF
	p := filepath.Join(t.TempDir(), rakeGem)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	v := newRubygemsOrg(t).adapter().VerifyContent(context.Background(), rakeArt(), registry.ContentFile{Path: p})
	if v.State != registry.VerificationInvalid || v.Reason == "" {
		t.Fatalf("verify = %+v, want invalid", v)
	}
}

func TestVerifyContent_NoAttestationPublished(t *testing.T) {
	o := newRubygemsOrg(t)
	o.body = []byte("[]") // rubygems.org answers an empty list for a gem with none
	if v := o.adapter().VerifyContent(context.Background(), rakeArt(), rakeFile()); v.State != registry.VerificationUnsigned {
		t.Fatalf("empty = %+v, want unsigned", v)
	}
	o.status = http.StatusNotFound
	if v := o.adapter().VerifyContent(context.Background(), rakeArt(), rakeFile()); v.State != registry.VerificationUnsigned {
		t.Fatalf("404 = %+v, want unsigned", v)
	}
}

// A source that is down has not said the gem is unattested.
func TestVerifyContent_SourceErrorIsNotAVerdict(t *testing.T) {
	for _, code := range []int{http.StatusInternalServerError, http.StatusTooManyRequests, http.StatusForbidden} {
		o := newRubygemsOrg(t)
		o.status = code
		if v := o.adapter().VerifyContent(context.Background(), rakeArt(), rakeFile()); v.State != registry.VerificationUnverifiable {
			t.Fatalf("status %d: verify = %+v", code, v)
		}
	}
	o := newRubygemsOrg(t)
	o.body = []byte("not json")
	if v := o.adapter().VerifyContent(context.Background(), rakeArt(), rakeFile()); v.State != registry.VerificationUnverifiable {
		t.Fatalf("garbled = %+v", v)
	}
}

// A private source's gem names are never sent to rubygems.org.
func TestVerifyContent_OnlyThePublicSourceIsAsked(t *testing.T) {
	o := newRubygemsOrg(t)
	private := NewForUpstream(o.srv.URL, o.srv.Client())
	if private.VerifiesContent(rakeArt()) {
		t.Fatal("a non-rubygems.org source is verified")
	}
	if v := private.VerifyContent(context.Background(), rakeArt(), rakeFile()); v.State != registry.VerificationNotApplicable || o.hits.Load() != 0 {
		t.Fatalf("verify = %+v, requests = %d", v, o.hits.Load())
	}
}

func TestVerifiesContent(t *testing.T) {
	a := NewForUpstream("https://rubygems.org/", nil)
	for path, want := range map[string]bool{
		"gems/" + rakeGem:                       true,
		"gems/nokogiri-1.18.0-x86_64-linux.gem": true,
		"versions":                              false,
		"info/rake":                             false,
		"gems/" + rakeGem + ".sig":              false,
	} {
		if got := a.VerifiesContent(registry.Artifact{Path: path}); got != want {
			t.Errorf("VerifiesContent(%q) = %v, want %v", path, got, want)
		}
	}
}
