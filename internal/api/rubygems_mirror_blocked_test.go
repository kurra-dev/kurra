package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

const (
	blockedFooInfo = "---\n1.0.0 |checksum:aa\n1.1.0 |checksum:bb\n1.1.0-java |checksum:cc\n"
	blockedVersion = "created_at: 2024-01-01T00:00:00Z\n---\nbar 1.0.0 aaaa\nfoo 1.0.0,1.1.0,1.1.0-java dddd\n"
)

// rubygemsListBlocklist blocks "<name> <version>" pairs and answers for the
// whole ecosystem, as the enterprise blocklist does.
type rubygemsListBlocklist map[string]bool

func (b rubygemsListBlocklist) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	if _, blocked := b.Blocked(art.Name, art.Version); blocked {
		return policy.Verdict{Decision: policy.Block, Gates: []string{policy.GateGovernance}, Reasons: []string{"bad release"}}, nil
	}
	return policy.Verdict{Decision: policy.Allow}, nil
}

func (b rubygemsListBlocklist) HostedBlocks(context.Context, auth.Principal, string, bool) (cache.HostedBlocks, error) {
	return b, nil
}

func (b rubygemsListBlocklist) Blocked(name, version string) (policy.Verdict, bool) {
	return policy.Verdict{Decision: policy.Block}, b[name+" "+version]
}

func (b rubygemsListBlocklist) Fingerprint() string {
	keys := make([]string, 0, len(b))
	for k := range b {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, ",")
}

func rubygemsBlockedEnv(t *testing.T) *rubygemsMirrorEnv {
	t.Helper()
	env := newRubyGemsMirrorEnv(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/versions":
			_, _ = w.Write([]byte(blockedVersion))
		case "/info/foo":
			_, _ = w.Write([]byte(blockedFooInfo))
		case "/info/bar":
			_, _ = w.Write([]byte("---\n1.0.0 |checksum:dd\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	if _, err := env.store.Create(context.Background(), registries.Registry{TenantID: "t1", Ecosystem: ecosystem.RubyGems, Kind: registries.KindMirror, Slug: "listed", DisplayName: "listed", UpstreamURL: srv.URL}); err != nil {
		t.Fatal(err)
	}
	return env
}

// With nothing blocked, the documents are the upstream's own.
func TestRubyGemsMirror_ListingsUnchangedWithoutBlocks(t *testing.T) {
	env := rubygemsBlockedEnv(t)
	env.deps.Gateway.Blocklist = rubygemsListBlocklist{"bar 9.9.9": true}

	if rec := env.get("/rubygems/listed/versions"); rec.Body.String() != blockedVersion {
		t.Fatalf("versions = %q", rec.Body.String())
	}
	if rec := env.get("/rubygems/listed/info/foo"); rec.Body.String() != blockedFooInfo {
		t.Fatalf("info = %q", rec.Body.String())
	}
}

// A blocked version is left out of the gem's info document, every platform of
// it, and versions yanks it with the checksum of the info document served.
func TestRubyGemsMirror_BlockedVersionIsYankedInTheListings(t *testing.T) {
	env := rubygemsBlockedEnv(t)
	env.deps.Gateway.Blocklist = rubygemsListBlocklist{"foo 1.1.0": true}

	info := env.get("/rubygems/listed/info/foo")
	if want := "---\n1.0.0 |checksum:aa\n"; info.Body.String() != want {
		t.Fatalf("info = %q, want %q", info.Body.String(), want)
	}
	if rec := env.get("/rubygems/listed/info/bar"); rec.Body.String() != "---\n1.0.0 |checksum:dd\n" {
		t.Fatalf("an unblocked gem's info = %q", rec.Body.String())
	}

	versions := env.get("/rubygems/listed/versions")
	sum := strings.Trim(quotedMD5(info.Body.String()), `"`)
	want := blockedVersion + "foo -1.1.0,-1.1.0-java " + sum + "\n"
	if versions.Body.String() != want {
		t.Fatalf("versions = %q, want %q", versions.Body.String(), want)
	}
	if versions.Header().Get("ETag") != quotedMD5(want) {
		t.Fatalf("ETag = %q, want the md5 of the body served", versions.Header().Get("ETag"))
	}

	// The upstream's lines are an untouched prefix, so a ranged refresh from
	// the upstream's length gets exactly the appended lines.
	rec := env.do(http.MethodGet, "/rubygems/listed/versions", "Range", "bytes="+strconv.Itoa(len(blockedVersion))+"-")
	if rec.Code != http.StatusPartialContent || rec.Body.String() != want[len(blockedVersion):] {
		t.Fatalf("range: status = %d, body = %q", rec.Code, rec.Body.String())
	}
}
