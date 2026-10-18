package sigstoreverify

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestVerify_MalformedBundleIsInvalid(t *testing.T) {
	for _, bundle := range []string{"", "not json", `{}`, `{"mediaType":"application/vnd.dev.sigstore.bundle.v0.3+json"}`} {
		_, err := Verify(Input{Bundle: []byte(bundle), Algorithm: "sha256", Digest: make([]byte, 32)})
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("bundle %q: err = %v, want ErrInvalid", bundle, err)
		}
	}
}

// An unusable trust root is a failure to verify, not a verdict on the bundle.
func TestVerify_UnusableTrustRootIsNotAVerdict(t *testing.T) {
	_, err := Verify(Input{Bundle: []byte("{}"), Algorithm: "sha256", Digest: make([]byte, 32), TrustedRoot: []byte("nope")})
	if err == nil || errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want a non-ErrInvalid error", err)
	}
}

// A second trust root only ever widens what is trusted: one that cannot be used,
// or that does not vouch either, leaves the verdict as the first root gave it.
func TestVerify_AnExtraTrustRootNeverChangesAVerdictItDoesNotRescue(t *testing.T) {
	for name, extra := range map[string][]byte{
		"unusable":     []byte("nope"),
		"public good":  publicGoodTrustedRoot,
		"none at all":  nil,
		"empty object": []byte("{}"),
	} {
		_, err := Verify(Input{Bundle: []byte("not json"), Algorithm: "sha256", Digest: make([]byte, 32), ExtraTrustedRoot: extra})
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("%s extra root: err = %v, want ErrInvalid", name, err)
		}
	}
	// An unusable first root is still not a verdict, whatever the extra one is.
	_, err := Verify(Input{Bundle: []byte("{}"), Algorithm: "sha256", Digest: make([]byte, 32), TrustedRoot: []byte("nope"), ExtraTrustedRoot: publicGoodTrustedRoot})
	if err == nil || errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want a non-ErrInvalid error", err)
	}
}

func TestExtraTrustedRootTravelsInTheContext(t *testing.T) {
	if got := ExtraTrustedRootFrom(context.Background()); got != nil {
		t.Fatalf("empty context: %q", got)
	}
	ctx := WithExtraTrustedRoot(context.Background(), []byte("root"))
	if got := string(ExtraTrustedRootFrom(ctx)); got != "root" {
		t.Fatalf("context: %q", got)
	}
}

func TestDigestFromHex(t *testing.T) {
	if b, err := DigestFromHex("00ff"); err != nil || len(b) != 2 || b[1] != 0xff {
		t.Fatalf("got %v, %v", b, err)
	}
	if _, err := DigestFromHex("zz"); err == nil {
		t.Fatal("want an error for non-hex")
	}
}

func TestIdentityLabel(t *testing.T) {
	if got := (Identity{Workflow: "w", Repository: "r", Subject: "s"}).Label(); got != "w" {
		t.Fatal(got)
	}
	if got := (Identity{Repository: "r", Subject: "s"}).Label(); got != "r" {
		t.Fatal(got)
	}
	if got := (Identity{Subject: "s"}).Label(); got != "s" {
		t.Fatal(got)
	}
}

func TestIdentityProvenance_GitHubBuild(t *testing.T) {
	signed := time.Date(2026, 7, 22, 4, 5, 6, 0, time.UTC)
	p := Identity{
		Issuer:        "https://token.actions.githubusercontent.com",
		Repository:    "https://github.com/certifi/python-certifi",
		Ref:           "refs/tags/2026.07.22",
		Commit:        "f4bc676bc101fe2235846e37044e8c693d6cbaf4",
		BuildConfig:   "https://github.com/certifi/python-certifi/.github/workflows/release.yml@refs/tags/2026.07.22",
		Trigger:       "push",
		Runner:        "github-hosted",
		RunURI:        "https://github.com/certifi/python-certifi/actions/runs/29888764268/attempts/1",
		PredicateType: "https://docs.pypi.org/attestations/publish/v1",
		HasLog:        true,
		LogIndex:      1234,
		LogV1:         true,
		SignedAt:      signed,
	}.Provenance()
	if p == nil {
		t.Fatal("no provenance")
	}
	want := map[string][2]string{
		"workflow":     {p.Workflow, ".github/workflows/release.yml"},
		"workflow url": {p.WorkflowURL, "https://github.com/certifi/python-certifi/blob/f4bc676bc101fe2235846e37044e8c693d6cbaf4/.github/workflows/release.yml"},
		"commit url":   {p.CommitURL, "https://github.com/certifi/python-certifi/commit/f4bc676bc101fe2235846e37044e8c693d6cbaf4"},
		"log url":      {p.LogURL, "https://search.sigstore.dev/?logIndex=1234"},
		"run url":      {p.RunURL, "https://github.com/certifi/python-certifi/actions/runs/29888764268/attempts/1"},
		"trigger":      {p.Trigger, "push"},
		"runner":       {p.Runner, "github-hosted"},
	}
	for name, v := range want {
		if v[0] != v[1] {
			t.Errorf("%s = %q, want %q", name, v[0], v[1])
		}
	}
	if p.LogIndex == nil || *p.LogIndex != 1234 || p.SignedAt == nil || !p.SignedAt.Equal(signed) {
		t.Errorf("log = %v, signed at = %v", p.LogIndex, p.SignedAt)
	}
}

// Only https links reach a screen, and a host whose URL layout is unknown
// gets no built links.
func TestIdentityProvenance_LinksAreSafe(t *testing.T) {
	p := Identity{
		Issuer:      "https://gitlab.com",
		Repository:  "javascript:alert(1)",
		Commit:      "f4bc676bc101fe2235846e37044e8c693d6cbaf4",
		BuildConfig: "https://gitlab.com/g/p//.gitlab-ci.yml@refs/heads/main",
		RunURI:      "http://insecure.example/run/1",
	}.Provenance()
	if p == nil {
		t.Fatal("no provenance")
	}
	if p.Repository != "" || p.RunURL != "" || p.CommitURL != "" || p.WorkflowURL != "" || p.LogURL != "" {
		t.Errorf("unsafe or unknown link kept: %+v", p)
	}
	if p.Workflow == "" || p.Commit == "" {
		t.Errorf("text fields lost: %+v", p)
	}
	if got := (Identity{Issuer: "https://token.actions.githubusercontent.com", Repository: "https://github.com/o/r", Commit: "not a sha"}).Provenance(); got == nil || got.Commit != "" || got.CommitURL != "" {
		t.Errorf("a commit that is not a hash was kept: %+v", got)
	}
}

func TestIdentityProvenance_NothingNamedIsNil(t *testing.T) {
	if got := (Identity{Subject: "someone@example.com"}).Provenance(); got != nil {
		t.Fatalf("got %+v, want nil", got)
	}
}
