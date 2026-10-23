package api

import (
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/controlcoverage"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/signature"
)

func TestHostedSignedFile(t *testing.T) {
	cases := []struct {
		name string
		rec  catalog.Record
		want bool
	}{
		{"maven jar", catalog.Record{Ecosystem: "maven-published", Path: "org/acme/lib/1.0/lib-1.0.jar"}, true},
		{"maven signature", catalog.Record{Ecosystem: "maven-published", Path: "org/acme/lib/1.0/lib-1.0.jar.asc"}, false},
		{"maven bundle", catalog.Record{Ecosystem: "maven-published", Path: "org/acme/lib/1.0/lib-1.0.jar.sigstore.json"}, false},
		{"rpm", catalog.Record{Ecosystem: "rpm-published", Path: "rpm"}, true},
		{"apk", catalog.Record{Ecosystem: "apk-published", Path: "apk"}, true},
		{"helm chart", catalog.Record{Ecosystem: "helm-published", Path: "mychart-1.0.0.tgz"}, true},
		{"terraform archive", catalog.Record{Ecosystem: "terraform-providers-published", Path: "x.zip", Platform: "linux_amd64"}, true},
		{"terraform shasums", catalog.Record{Ecosystem: "terraform-providers-published", Path: "SHA256SUMS"}, false},
		{"terraform module", catalog.Record{Ecosystem: "terraform-modules-published", Path: "m.tgz"}, false},
		{"npm published", catalog.Record{Ecosystem: "npm-published", Path: "x.tgz"}, false},
		{"mirror", catalog.Record{Ecosystem: "maven", Path: "x.jar"}, false},
	}
	for _, c := range cases {
		if got := hostedSignedFile(c.rec); got != c.want {
			t.Errorf("%s: hostedSignedFile = %v, want %v", c.name, got, c.want)
		}
	}
}

// A hosted file the detail page reports a signature for belongs to an ecosystem
// the coverage table says checks signatures at publish.
func TestHostedSignedFileIsInTheCoverageTable(t *testing.T) {
	for label, eco := range map[ecosystem.Ecosystem]string{
		"maven-published":               string(registries.Maven),
		"rpm-published":                 string(registries.RPM),
		"apk-published":                 string(registries.Apk),
		"helm-published":                string(registries.Helm),
		"terraform-providers-published": string(registries.Terraform),
	} {
		if !hostedSignedFile(catalog.Record{Ecosystem: string(label), Path: "f", Platform: "linux_amd64"}) {
			t.Errorf("%s: no signature is reported for it", label)
		}
		if got := controlcoverage.ForHosted(eco, controlcoverage.RegistrySignature).Level; got == controlcoverage.NotCovered {
			t.Errorf("%s: the page reports a signature but the coverage table says a hosted %s registry does not check one", label, eco)
		}
	}
}

func TestRegistrySignatureForDetail_HostedFileShowsWhatPublishFound(t *testing.T) {
	env := newSignatureEnv(t)
	env.rec.Ecosystem, env.rec.Path, env.rec.RegistryID, env.rec.UpstreamID = "maven-published", "org/acme/lib/1.0/lib-1.0.jar", "", ""
	at := time.Date(2026, 10, 15, 9, 0, 0, 0, time.UTC)
	env.record(t, signature.Record{State: signature.StateVerified, Scheme: "signature", KeyID: "ABCD1234", VerifiedAt: at})

	// The tenant's policy is "require" and the caller may see it: neither
	// applies to a hosted file.
	got := env.signature(true)
	if got == nil || got.State != "verified" || got.KeyID != "ABCD1234" || got.Scheme != "signature" || got.EnforcedAt != "publish" {
		t.Fatalf("status = %+v", got)
	}
	if got.Policy != "" || got.Blocked || got.Pending || got.PolicyReason != "" {
		t.Fatalf("a hosted file reports no policy: %+v", got)
	}
}

func TestRegistrySignatureForDetail_HostedFileStates(t *testing.T) {
	for _, state := range []signature.State{signature.StateUnsigned, signature.StateInvalid, signature.StateUnverifiable} {
		env := newSignatureEnv(t)
		env.rec.Ecosystem, env.rec.Path = "rpm-published", "rpm"
		env.record(t, signature.Record{State: state, Scheme: "signature", Reason: "because", VerifiedAt: time.Now()})
		got := env.signature(false)
		if got == nil || got.State != string(state) || got.Reason != "because" || got.EnforcedAt != "publish" {
			t.Errorf("%s: status = %+v", state, got)
		}
	}
}

func TestRegistrySignatureForDetail_HostedFileNotRecorded(t *testing.T) {
	env := newSignatureEnv(t)
	env.rec.Ecosystem, env.rec.Path = "apk-published", "apk"
	got := env.signature(false)
	if got == nil || got.State != "not_recorded" || got.EnforcedAt != "publish" {
		t.Fatalf("status = %+v, want not_recorded", got)
	}
}

func TestRegistrySignatureForDetail_HostedFileNeedsNoMirror(t *testing.T) {
	env := newSignatureEnv(t)
	env.rec.Ecosystem, env.rec.Path = "terraform-providers-published", "x.zip"
	env.rec.Platform = "linux_amd64"
	env.record(t, signature.Record{State: signature.StateVerified, Scheme: "signature", KeyID: "K"})
	if got := env.signature(false); got == nil || got.State != "verified" {
		t.Fatalf("status = %+v", got)
	}
}
