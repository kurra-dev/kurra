package terraformhosted_test

import (
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/catalog"
	tfregistry "github.com/kurra-dev/kurra/internal/registry/terraform"
	"github.com/kurra-dev/kurra/internal/terraformhosted"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
)

var _ api.HostedFileChecker = (*terraformhosted.Handler)(nil)

// The console download presigns a hosted Terraform file only when the registry
// serves it: a provider's platform zips, SHA256SUMS and signature, and a
// module's archive, each at the key its content digest gives.
func TestHostedFileServed(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		s := newSigner(t, "release")
		e.registerKey(t, e.hosted.ID, s)
		r := newRelease(t, s, "random", "1.2.3", "linux_amd64", "darwin_arm64")
		e.mustUploadProvider(t, nsAcme, r, "")
		e.mustUploadModule(t, nsAcme, "vpc", "aws", "1.0.0", moduleArchive(t, "one"))

		ctx := t.Context()
		pv, err := e.providers.GetProviderVersion(ctx, e.tenant, e.hosted.ID, nsAcme, "random", "1.2.3")
		if err != nil {
			t.Fatalf("GetProviderVersion: %v", err)
		}
		mv, err := e.modules.GetVersion(ctx, e.tenant, e.hosted.ID, nsAcme, "vpc", "aws", "1.0.0")
		if err != nil {
			t.Fatalf("GetVersion: %v", err)
		}
		linux, ok := pv.Package("linux", "amd64")
		if !ok {
			t.Fatal("the uploaded provider has no linux_amd64 package")
		}
		darwin, _ := pv.Package("darwin", "arm64")

		provider := tfregistry.ProviderName(nsAcme, "random")
		module := tfregistry.ModuleName(nsAcme, "vpc", "aws")
		record := func(name, version, path, digest string, registryID string) catalog.Record {
			return catalog.Record{
				Ecosystem: "terraform-published", Name: name, Version: version, Path: path,
				StorageKey: terraformpackage.BlobKey(registryID, digest),
			}
		}
		zip := zipName("random", "1.2.3", "linux_amd64")
		for _, tc := range []struct {
			label string
			rec   catalog.Record
			want  bool
		}{
			{"platform zip", record(provider, "1.2.3", zip, linux.SHA256, e.hosted.ID), true},
			{"other platform zip", record(provider, "1.2.3", zipName("random", "1.2.3", "darwin_arm64"), darwin.SHA256, e.hosted.ID), true},
			{"SHA256SUMS", record(provider, "1.2.3", "SHA256SUMS", pv.ShasumsDigest, e.hosted.ID), true},
			{"SHA256SUMS.sig", record(provider, "1.2.3", "SHA256SUMS.sig", pv.SignatureDigest, e.hosted.ID), true},
			{"module archive", record(module, "1.0.0", "archive.tar.gz", mv.ContentDigest, e.hosted.ID), true},
			{"never published provider version", record(provider, "9.9.9", zip, linux.SHA256, e.hosted.ID), false},
			{"never published module version", record(module, "9.9.9", "archive.tar.gz", mv.ContentDigest, e.hosted.ID), false},
			{"unknown provider", record(tfregistry.ProviderName(nsAcme, "none"), "1.2.3", zip, linux.SHA256, e.hosted.ID), false},
			{"unknown module", record(tfregistry.ModuleName(nsAcme, "none", "aws"), "1.0.0", "archive.tar.gz", mv.ContentDigest, e.hosted.ID), false},
			{"a file the version does not have", record(provider, "1.2.3", "other.zip", linux.SHA256, e.hosted.ID), false},
			{"another file's key", record(provider, "1.2.3", zip, pv.ShasumsDigest, e.hosted.ID), false},
			{"another registry's key", record(provider, "1.2.3", zip, linux.SHA256, e.second.ID), false},
			{"a version that is not one", record(provider, "not-a-version", zip, linux.SHA256, e.hosted.ID), false},
			{"neither a provider nor a module", record("other/name", "1.2.3", zip, linux.SHA256, e.hosted.ID), false},
		} {
			got, err := e.handler.HostedFileServed(ctx, e.hosted, tc.rec)
			if err != nil || got != tc.want {
				t.Errorf("%s: HostedFileServed = %v, %v; want %v", tc.label, got, err, tc.want)
			}
		}
	})
}
