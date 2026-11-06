package homebrew

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
	ociregistry "github.com/kurra-dev/kurra/internal/registry/oci"
)

// Every exported interface in package registry, and whether a homebrew
// adapter implements it. A new interface there fails this test until it is
// decided: implementing a verifier would switch on a control homebrew does not
// cover, and forgetting a forwarding one sends requests to the wrong place.
var interfaces = map[string]struct {
	typ  reflect.Type
	want bool
}{
	"Adapter":              {reflect.TypeFor[registry.Adapter](), true},
	"CredentialedAdapter":  {reflect.TypeFor[registry.CredentialedAdapter](), true},
	"MetadataAdapter":      {reflect.TypeFor[registry.MetadataAdapter](), true},
	"TagAdapter":           {reflect.TypeFor[registry.TagAdapter](), true},
	"ClientVerifier":       {reflect.TypeFor[registry.ClientVerifier](), true},
	"ExistenceAdapter":     {reflect.TypeFor[registry.ExistenceAdapter](), false},
	"HeadAdapter":          {reflect.TypeFor[registry.HeadAdapter](), false},
	"DigestAdapter":        {reflect.TypeFor[registry.DigestAdapter](), false},
	"ListingDigestAdapter": {reflect.TypeFor[registry.ListingDigestAdapter](), false},
	"DigestLookupAdapter":  {reflect.TypeFor[registry.DigestLookupAdapter](), false},
	"SelfThrottledLookup":  {reflect.TypeFor[registry.SelfThrottledLookup](), false},
	"ContentDescriber":     {reflect.TypeFor[registry.ContentDescriber](), false},
	"SignatureAdapter":     {reflect.TypeFor[registry.SignatureAdapter](), false},
	"ReleaseTimeAdapter":   {reflect.TypeFor[registry.ReleaseTimeAdapter](), false},
	"AttestationVerifier":  {reflect.TypeFor[registry.AttestationVerifier](), false},
	"ContentVerifier":      {reflect.TypeFor[registry.ContentVerifier](), false},
	// Not adapter interfaces: a quota observer is carried on the context, a
	// ticket is what reserving returns, and a sized body is a response body.
	"QuotaObserver": {reflect.TypeFor[registry.QuotaObserver](), false},
	"QuotaReserver": {reflect.TypeFor[registry.QuotaReserver](), false},
	"QuotaTicket":   {reflect.TypeFor[registry.QuotaTicket](), false},
	"SizedBody":     {reflect.TypeFor[registry.SizedBody](), false},
}

func TestAdapter_ImplementsExactlyTheDecidedInterfaces(t *testing.T) {
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, "..", func(fi fs.FileInfo) bool {
		return !strings.HasSuffix(fi.Name(), "_test.go")
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, f := range pkgs["registry"].Files {
		ast.Inspect(f, func(n ast.Node) bool {
			if ts, ok := n.(*ast.TypeSpec); ok && ts.Name.IsExported() {
				if _, ok := ts.Type.(*ast.InterfaceType); ok {
					found = append(found, ts.Name.Name)
				}
			}
			return true
		})
	}
	slices.Sort(found)
	var listed []string
	for name := range interfaces {
		listed = append(listed, name)
	}
	slices.Sort(listed)
	if !slices.Equal(found, listed) {
		t.Fatalf("package registry's interfaces are %v; this test decides %v", found, listed)
	}

	a := reflect.TypeFor[*Adapter]()
	for name, i := range interfaces {
		if got := a.Implements(i.typ); got != i.want {
			t.Errorf("*Adapter implements %s = %v, want %v", name, got, i.want)
		}
	}
	// The gateway keys rate limits by this method, through an unexported
	// interface of its own.
	if _, ok := reflect.TypeFor[*Adapter]().MethodByName("UpstreamHost"); !ok {
		t.Error("*Adapter has no UpstreamHost")
	}
}

const bottle = "sha256:d67a00e578f6684163660fed1accb56ef87b01651e37dec737d362d09ece9eab"

func newAdapter(t *testing.T, handler http.HandlerFunc) (*Adapter, *[]string) {
	t.Helper()
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	inner := ociregistry.New(Ecosystem, strings.TrimPrefix(srv.URL, "http://"))
	inner.Scheme, inner.Client = "http", srv.Client()
	return New(inner, "homebrew/core/openssl/3"), &paths
}

func TestAdapter_SendsTheRepositoryUpstream(t *testing.T) {
	a, paths := newAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/manifests/") {
			w.Header().Set("Content-Type", "application/vnd.oci.image.index.v1+json")
		}
		_, _ = w.Write([]byte("{}"))
	})
	art := registry.Artifact{Ecosystem: Ecosystem, Name: "openssl@3", Version: "3.6.0_2", Path: "blobs/" + bottle}

	rc, err := a.Fetch(context.Background(), art)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, rc)
	_ = rc.Close()
	rc, err = a.FetchWithCredential(context.Background(), art, registry.Credential{Scheme: "bearer", Token: "t"})
	if err != nil {
		t.Fatal(err)
	}
	_ = rc.Close()
	idx := art
	idx.Path = "manifests/3.6.0_2"
	if _, err := a.FetchMetadata(context.Background(), idx, nil, ""); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"/v2/homebrew/core/openssl/3/blobs/" + bottle,
		"/v2/homebrew/core/openssl/3/blobs/" + bottle,
		"/v2/homebrew/core/openssl/3/manifests/3.6.0_2",
	}
	if !slices.Equal(*paths, want) {
		t.Errorf("upstream saw %v, want %v", *paths, want)
	}
	if art.Name != "openssl@3" {
		t.Error("the caller's artifact was changed")
	}
}

func TestAdapter_ByDigestKeepsTheFormula(t *testing.T) {
	a, _ := newAdapter(t, func(http.ResponseWriter, *http.Request) {})
	art := registry.Artifact{Ecosystem: Ecosystem, Name: "openssl@3", Path: "manifests/3.6.0_2"}
	if !a.IsTag(art) {
		t.Fatal("a tag manifest is not a tag")
	}
	got := a.ByDigest(art, bottle)
	if got.Name != "openssl@3" || got.Path != "manifests/"+bottle {
		t.Errorf("ByDigest = %+v", got)
	}
}

func TestAdapter_ClientVerifiesBottlesWithADigest(t *testing.T) {
	a, _ := newAdapter(t, func(http.ResponseWriter, *http.Request) {})
	art := registry.Artifact{Ecosystem: Ecosystem, Name: "openssl@3", Path: "blobs/" + bottle}
	if a.ClientVerifies(art) {
		t.Error("a bottle without ExpectedSHA256 counts as client-verified")
	}
	art.ExpectedSHA256 = strings.TrimPrefix(bottle, "sha256:")
	if !a.ClientVerifies(art) {
		t.Error("a bottle with ExpectedSHA256 is not client-verified")
	}
	if a.Name() != Ecosystem || a.Repository() != "homebrew/core/openssl/3" {
		t.Errorf("Name %q, Repository %q", a.Name(), a.Repository())
	}
}
