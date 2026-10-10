package nuget

import (
	"context"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

var (
	t0      = time.Date(2024, 6, 1, 12, 0, 0, 0, time.UTC)
	longAgo = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
)

func openPath(t *testing.T, path string) *signedPackage {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	st, _ := f.Stat()
	p, err := openSignedPackage(f, st.Size())
	if err != nil {
		t.Fatalf("%v", err)
	}
	return p
}

func pins(cs ...*testCert) map[string]bool {
	m := map[string]bool{}
	for _, c := range cs {
		m[c.fingerprint()] = true
	}
	return m
}

func expectJudgement(t *testing.T, got judgement, state registry.VerificationState, reasonContains string) {
	t.Helper()
	if got.state != state || (reasonContains != "" && !strings.Contains(got.reason, reasonContains)) {
		t.Fatalf("judgement = %+v, want %s with a reason containing %q", got, state, reasonContains)
	}
}

// validity windows for the synthetic repository certificate
func currentCert(t *testing.T) *testCert {
	return newTestCert(t, "Repo", t0.Add(-24*time.Hour), t0.Add(24*time.Hour), nil, false)
}

func TestJudgePackage_RepositoryOnlySignature(t *testing.T) {
	repo := currentCert(t)
	p := openPath(t, buildSignedPackage(t, packageSpec{repo: repo}))
	j := judgePackage(p, pins(repo), t0, nil)
	expectJudgement(t, j, registry.VerificationVerified, "")
	if j.keyID != "sha256:"+repo.fingerprint() {
		t.Fatalf("key id = %q", j.keyID)
	}
}

func TestJudgePackage_AuthorSignatureWithARepositoryCountersignature(t *testing.T) {
	repo := currentCert(t)
	author := newTestCert(t, "Author", t0.Add(-24*time.Hour), t0.Add(24*time.Hour), nil, false)
	p := openPath(t, buildSignedPackage(t, packageSpec{repo: repo, author: author}))

	j := judgePackage(p, pins(repo), t0, nil)
	expectJudgement(t, j, registry.VerificationVerified, "")
	// The repository vouches, not the author: the key named is the repository's.
	if j.keyID != "sha256:"+repo.fingerprint() {
		t.Fatalf("key id = %q, want the repository's certificate", j.keyID)
	}
	// The author's certificate is not trusted for that, even if the list had it.
	expectJudgement(t, judgePackage(p, pins(author), t0, nil), registry.VerificationInvalid, "does not publish")
}

func TestJudgePackage_AuthorSignedButNeverCountersignedIsUnsigned(t *testing.T) {
	author := newTestCert(t, "Author", t0.Add(-24*time.Hour), t0.Add(24*time.Hour), nil, false)
	p := openPath(t, buildSignedPackage(t, packageSpec{author: author}))
	expectJudgement(t, judgePackage(p, pins(author), t0, nil), registry.VerificationUnsigned, "no repository signature")
}

func TestJudgePackage_ACertificateTheFeedDoesNotPublishIsRefused(t *testing.T) {
	repo, stranger := currentCert(t), currentCert(t)
	p := openPath(t, buildSignedPackage(t, packageSpec{repo: stranger}))
	expectJudgement(t, judgePackage(p, pins(repo), t0, nil), registry.VerificationInvalid, "does not publish")
	expectJudgement(t, judgePackage(p, map[string]bool{}, t0, nil), registry.VerificationInvalid, "does not publish")
}

// The attack: a package whose bytes changed after it was signed.
func TestJudgePackage_ChangedBytesDoNotMatchWhatWasSigned(t *testing.T) {
	repo := currentCert(t)
	path := buildSignedPackage(t, packageSpec{repo: repo})
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	b[45] ^= 0xFF // inside the first entry's data
	tampered := filepath.Join(t.TempDir(), "tampered.nupkg")
	if err := os.WriteFile(tampered, b, 0o600); err != nil {
		t.Fatal(err)
	}
	expectJudgement(t, judgePackage(openPath(t, tampered), pins(repo), t0, nil), registry.VerificationInvalid, "differs from what was signed")
}

func TestJudgePackage_ASignatureThatStatesAnotherHashIsRefused(t *testing.T) {
	repo := currentCert(t)
	p := openPath(t, buildSignedPackage(t, packageSpec{repo: repo, hashed: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="}))
	expectJudgement(t, judgePackage(p, pins(repo), t0, nil), registry.VerificationInvalid, "differs from what was signed")
}

func TestJudgePackage_ACorruptedSignatureValueIsRefused(t *testing.T) {
	repo := currentCert(t)
	path := buildSignedPackage(t, packageSpec{repo: repo})
	p := openPath(t, path)
	b, _ := os.ReadFile(path)
	// The RSA signature value is the last bytes of the CMS, before the central directory.
	end := int(p.cdOff) - 8
	b[end] ^= 0xFF
	broken := filepath.Join(t.TempDir(), "broken.nupkg")
	if err := os.WriteFile(broken, b, 0o600); err != nil {
		t.Fatal(err)
	}
	expectJudgement(t, judgePackage(openPath(t, broken), pins(repo), t0, nil), registry.VerificationInvalid, "")
}

// A signature by a certificate that has since expired is good only with a
// timestamp that is checked all the way.
func TestJudgePackage_ExpiredCertificate(t *testing.T) {
	from, to := longAgo, longAgo.Add(365*24*time.Hour)
	repo := newTestCert(t, "Old Repo", from, to, nil, false)
	tsa := newTestTSA(t, from, to.Add(5*365*24*time.Hour))
	signedAt := from.Add(30 * 24 * time.Hour)

	t.Run("with a valid timestamp", func(t *testing.T) {
		p := openPath(t, buildSignedPackage(t, packageSpec{repo: repo, tsa: tsa, stamp: signedAt}))
		expectJudgement(t, judgePackage(p, pins(repo), t0, tsa.pool()), registry.VerificationVerified, "")
	})
	t.Run("as a countersignature on an author's", func(t *testing.T) {
		author := newTestCert(t, "Author", from, to, nil, false)
		p := openPath(t, buildSignedPackage(t, packageSpec{repo: repo, author: author, tsa: tsa, stamp: signedAt}))
		expectJudgement(t, judgePackage(p, pins(repo), t0, tsa.pool()), registry.VerificationVerified, "")
	})
	t.Run("without a timestamp", func(t *testing.T) {
		p := openPath(t, buildSignedPackage(t, packageSpec{repo: repo}))
		expectJudgement(t, judgePackage(p, pins(repo), t0, tsa.pool()), registry.VerificationInvalid, "no timestamp")
	})
	t.Run("timestamped after the certificate expired", func(t *testing.T) {
		p := openPath(t, buildSignedPackage(t, packageSpec{repo: repo, tsa: tsa, stamp: to.Add(24 * time.Hour)}))
		expectJudgement(t, judgePackage(p, pins(repo), t0, tsa.pool()), registry.VerificationInvalid, "outside its certificate's validity")
	})
	t.Run("timestamped before the certificate existed", func(t *testing.T) {
		p := openPath(t, buildSignedPackage(t, packageSpec{repo: repo, tsa: tsa, stamp: from.Add(-24 * time.Hour)}))
		expectJudgement(t, judgePackage(p, pins(repo), t0, tsa.pool()), registry.VerificationInvalid, "outside its certificate's validity")
	})
	t.Run("a timestamp over some other signature", func(t *testing.T) {
		p := openPath(t, buildSignedPackage(t, packageSpec{repo: repo, tsa: tsa, stamp: signedAt, stampOver: []byte("another signature")}))
		expectJudgement(t, judgePackage(p, pins(repo), t0, tsa.pool()), registry.VerificationInvalid, "does not cover this signature")
	})
	t.Run("an authority whose root is not trusted", func(t *testing.T) {
		p := openPath(t, buildSignedPackage(t, packageSpec{repo: repo, tsa: tsa, stamp: signedAt}))
		expectJudgement(t, judgePackage(p, pins(repo), t0, x509.NewCertPool()), registry.VerificationInvalid, "does not chain to a trusted root")
		other := newTestTSA(t, from, to.Add(5*365*24*time.Hour))
		expectJudgement(t, judgePackage(p, pins(repo), t0, other.pool()), registry.VerificationInvalid, "does not chain to a trusted root")
	})
	t.Run("an authority's certificate that was not valid when it stamped", func(t *testing.T) {
		late := newTestTSA(t, to.Add(24*time.Hour), to.Add(2*365*24*time.Hour))
		p := openPath(t, buildSignedPackage(t, packageSpec{repo: repo, tsa: late, stamp: signedAt}))
		expectJudgement(t, judgePackage(p, pins(repo), t0, late.pool()), registry.VerificationInvalid, "does not chain to a trusted root")
	})
}

// Judged while its certificate was valid, a signature needs no timestamp.
func TestJudgePackage_ValidityIsJudgedAtTheTimeGiven(t *testing.T) {
	from, to := longAgo, longAgo.Add(365*24*time.Hour)
	repo := newTestCert(t, "Old Repo", from, to, nil, false)
	p := openPath(t, buildSignedPackage(t, packageSpec{repo: repo}))
	expectJudgement(t, judgePackage(p, pins(repo), from.Add(time.Hour), x509.NewCertPool()), registry.VerificationVerified, "")
	expectJudgement(t, judgePackage(p, pins(repo), to.Add(time.Hour), x509.NewCertPool()), registry.VerificationInvalid, "no timestamp")
}

// What nuget.org itself signed, checked against what it itself publishes.
func TestJudgePackage_RealNuGetOrgPackages(t *testing.T) {
	body, err := os.ReadFile("testdata/repository-signatures-5.0.0.json")
	if err != nil {
		t.Fatal(err)
	}
	certs, err := parseRepoCerts(body)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{fixtureAuthorSigned, fixtureRepoOnly} {
		t.Run(name, func(t *testing.T) {
			p := openPath(t, name)
			j := judgePackage(p, certs.fingerprints, time.Now(), nil)
			expectJudgement(t, j, registry.VerificationVerified, "")
			if !strings.HasPrefix(j.keyID, "sha256:") || !certs.fingerprints[strings.TrimPrefix(j.keyID, "sha256:")] {
				t.Fatalf("key id %q is not one the feed publishes", j.keyID)
			}
			// The certificates have expired, so this rests on the timestamp, which
			// chains to roots that no operating system trusts any more.
			expectJudgement(t, judgePackage(p, certs.fingerprints, time.Now(), x509.NewCertPool()), registry.VerificationInvalid, "does not chain")
			expectJudgement(t, judgePackage(p, map[string]bool{"00": true}, time.Now(), nil), registry.VerificationInvalid, "does not publish")
		})
	}
}

func TestJudgePackage_ARealPackageWithAChangedByteIsRefused(t *testing.T) {
	body, _ := os.ReadFile("testdata/repository-signatures-5.0.0.json")
	certs, _ := parseRepoCerts(body)
	b, err := os.ReadFile(fixtureRepoOnly)
	if err != nil {
		t.Fatal(err)
	}
	b[200] ^= 0x01
	path := filepath.Join(t.TempDir(), "x.nupkg")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	expectJudgement(t, judgePackage(openPath(t, path), certs.fingerprints, time.Now(), nil), registry.VerificationInvalid, "differs from what was signed")
}

func TestEmbeddedTimestampRoots(t *testing.T) {
	entries, err := tsaRootFiles.ReadDir("tsaroots")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(tsaRootFingerprints) {
		t.Fatalf("%d embedded roots, %d pinned: every embedded file must be pinned and every pin embedded", len(entries), len(tsaRootFingerprints))
	}
	// Every embedded file is parsed into the pool; a root that is the signer of
	// itself verifies against a pool of just that root.
	pool := embeddedTimestampRoots()
	if pool == nil {
		t.Fatal("no pool")
	}
	for _, e := range entries {
		der, _ := tsaRootFiles.ReadFile("tsaroots/" + e.Name())
		cert, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatalf("%s: %v", e.Name(), err)
		}
		if _, err := cert.Verify(x509.VerifyOptions{Roots: pool, CurrentTime: time.Date(2022, 1, 1, 0, 0, 0, 0, time.UTC), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}}); err != nil {
			t.Errorf("%s is embedded but not in the pool: %v", e.Name(), err)
		}
	}
}

// --- VerifyContent: the feed, the certificate list and the file together.

type feed struct {
	srv   *httptest.Server
	hits  atomic.Int32
	body  atomic.Value // string
	state atomic.Int32 // status to answer; 0 means 200
}

func newFeed(t *testing.T, body string) *feed {
	t.Helper()
	f := &feed{}
	f.body.Store(body)
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)
		if s := int(f.state.Load()); s != 0 {
			http.Error(w, "down", s)
			return
		}
		_, _ = w.Write([]byte(f.body.Load().(string)))
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func certsJSON(cs ...*testCert) string {
	var parts []string
	for _, c := range cs {
		parts = append(parts, `{"fingerprints":{"2.16.840.1.101.3.4.2.1":"`+c.fingerprint()+`"}}`)
	}
	return `{"allRepositorySigned":true,"signingCertificates":[` + strings.Join(parts, ",") + `]}`
}

func adapterFor(f *feed, signatures string) *Adapter {
	return &Adapter{
		Client: f.srv.Client(),
		Now:    func() time.Time { return t0 },
		Discover: func(context.Context) (Resources, error) {
			return Resources{PackageBase: "https://x/", RepositorySignatures: signatures}, nil
		},
	}
}

func nupkgArt() registry.Artifact {
	return registry.Artifact{Ecosystem: "nuget", Name: "a", Path: "1.0.0/a.1.0.0.nupkg"}
}

func TestVerifyContent(t *testing.T) {
	repo := currentCert(t)
	good := buildSignedPackage(t, packageSpec{repo: repo})
	f := newFeed(t, certsJSON(repo))
	a := adapterFor(f, f.srv.URL+"/certs.json")
	ctx := context.Background()

	v := a.VerifyContent(ctx, nupkgArt(), registry.ContentFile{Path: good})
	if v.State != registry.VerificationVerified || v.Scheme != registry.SchemeSignature || v.KeyID != "sha256:"+repo.fingerprint() {
		t.Fatalf("verify = %+v", v)
	}

	t.Run("a package nobody signed", func(t *testing.T) {
		plain := filepath.Join(t.TempDir(), "plain.nupkg")
		fh, _ := os.Create(plain)
		writePlainZip(t, fh)
		_ = fh.Close()
		if v := a.VerifyContent(ctx, nupkgArt(), registry.ContentFile{Path: plain}); v.State != registry.VerificationUnsigned || v.Reason == "" {
			t.Fatalf("verify = %+v", v)
		}
	})
	t.Run("not a package at all", func(t *testing.T) {
		junk := filepath.Join(t.TempDir(), "junk.nupkg")
		_ = os.WriteFile(junk, []byte(strings.Repeat("x", 500)), 0o600)
		if v := a.VerifyContent(ctx, nupkgArt(), registry.ContentFile{Path: junk}); v.State != registry.VerificationUnverifiable {
			t.Fatalf("verify = %+v", v)
		}
	})
	t.Run("a file that cannot be read", func(t *testing.T) {
		if v := a.VerifyContent(ctx, nupkgArt(), registry.ContentFile{Path: filepath.Join(t.TempDir(), "gone")}); v.State != registry.VerificationUnverifiable {
			t.Fatalf("verify = %+v", v)
		}
	})
	t.Run("a feed that publishes no repository signatures", func(t *testing.T) {
		none := adapterFor(f, "")
		if v := none.VerifyContent(ctx, nupkgArt(), registry.ContentFile{Path: good}); v.State != registry.VerificationNotApplicable {
			t.Fatalf("verify = %+v, want not applicable", v)
		}
	})
	t.Run("a feed whose service index cannot be read", func(t *testing.T) {
		broken := adapterFor(f, "x")
		broken.Discover = func(context.Context) (Resources, error) { return Resources{}, context.DeadlineExceeded }
		if v := broken.VerifyContent(ctx, nupkgArt(), registry.ContentFile{Path: good}); v.State != registry.VerificationUnverifiable {
			t.Fatalf("verify = %+v", v)
		}
	})
	t.Run("a certificate list that cannot be read", func(t *testing.T) {
		down := newFeed(t, "")
		down.state.Store(http.StatusBadGateway)
		if v := adapterFor(down, down.srv.URL+"/certs.json").VerifyContent(ctx, nupkgArt(), registry.ContentFile{Path: good}); v.State != registry.VerificationUnverifiable {
			t.Fatalf("verify = %+v, want unverifiable, not a verdict on the package", v)
		}
	})
	t.Run("only .nupkg files are judged", func(t *testing.T) {
		for path, want := range map[string]bool{"1.0.0/a.1.0.0.nupkg": true, "1.0.0/A.1.0.0.NUPKG": true, "1.0.0/a.nuspec": false, "index.json": false} {
			if got := a.VerifiesContent(registry.Artifact{Path: path}); got != want {
				t.Errorf("VerifiesContent(%q) = %v, want %v", path, got, want)
			}
		}
	})
}

func TestRepositoryCerts_AreKeptAndSurviveAnOutage(t *testing.T) {
	repo := currentCert(t)
	good := buildSignedPackage(t, packageSpec{repo: repo})
	f := newFeed(t, certsJSON(repo))
	url := f.srv.URL + "/kept.json"
	a := adapterFor(f, url)
	ctx := context.Background()

	for range 3 {
		if v := a.VerifyContent(ctx, nupkgArt(), registry.ContentFile{Path: good}); v.State != registry.VerificationVerified {
			t.Fatalf("verify = %+v", v)
		}
	}
	if n := f.hits.Load(); n != 1 {
		t.Fatalf("the certificate list was fetched %d times, want once", n)
	}

	// Past its hour, a failed refresh falls back to the list already held.
	repoCertsMu.Lock()
	e := repoCertsStore[url]
	e.at = time.Now().Add(-2 * repoCertsTTL)
	repoCertsStore[url] = e
	repoCertsMu.Unlock()
	f.state.Store(http.StatusServiceUnavailable)
	if v := a.VerifyContent(ctx, nupkgArt(), registry.ContentFile{Path: good}); v.State != registry.VerificationVerified {
		t.Fatalf("verify = %+v: an outage must not lose a list already held", v)
	}

	// But not for ever.
	repoCertsMu.Lock()
	e.at = time.Now().Add(-2 * repoCertsKeep)
	repoCertsStore[url] = e
	repoCertsMu.Unlock()
	if v := a.VerifyContent(ctx, nupkgArt(), registry.ContentFile{Path: good}); v.State != registry.VerificationUnverifiable {
		t.Fatalf("verify = %+v: a list this old must not be trusted", v)
	}
}

func TestParseRepoCerts(t *testing.T) {
	real, _ := os.ReadFile("testdata/repository-signatures-5.0.0.json")
	got, err := parseRepoCerts(real)
	if err != nil || !got.allSigned || len(got.fingerprints) != 3 {
		t.Fatalf("real document = %+v, %v", got, err)
	}
	for _, bad := range []string{``, `{`, `{"signingCertificates":[]}`, `{"signingCertificates":[{"fingerprints":{"1.2.3":"abc"}}]}`} {
		if _, err := parseRepoCerts([]byte(bad)); err == nil {
			t.Errorf("parseRepoCerts(%q) accepted a document that names no usable certificate", bad)
		}
	}
	upper, err := parseRepoCerts([]byte(`{"signingCertificates":[{"fingerprints":{"2.16.840.1.101.3.4.2.1":"  ABCDEF  "}}]}`))
	if err != nil || !upper.fingerprints["abcdef"] {
		t.Fatalf("fingerprints are compared lowercase: %+v, %v", upper, err)
	}
}

func TestParseServiceIndexFindsTheRepositorySignaturesResource(t *testing.T) {
	doc := `{"resources":[
	  {"@id":"https://x/flat/","@type":"PackageBaseAddress/3.0.0"},
	  {"@id":"https://x/sig/4.7.0.json","@type":"RepositorySignatures/4.7.0"},
	  {"@id":"https://x/sig/5.0.0.json","@type":"RepositorySignatures/5.0.0"}]}`
	res, err := ParseServiceIndex([]byte(doc))
	if err != nil || res.RepositorySignatures != "https://x/sig/5.0.0.json" {
		t.Fatalf("resources = %+v, %v: want the newest version of the resource", res, err)
	}
	res, _ = ParseServiceIndex([]byte(`{"resources":[{"@id":"https://x/flat/","@type":"PackageBaseAddress/3.0.0"}]}`))
	if res.RepositorySignatures != "" {
		t.Fatalf("resources = %+v, want none for a feed that signs nothing", res)
	}
}
