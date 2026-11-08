package postgres_test

import (
	"context"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/oci"
	signaturepg "github.com/kurra-dev/kurra/internal/signature/postgres"
)

func TestLineage_RoundTripAndIsolation(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	mk := func(slug string) registries.Registry {
		r, err := f.registry.Create(ctx, registries.Registry{TenantID: f.tenantID, Ecosystem: ecosystem.NPM, Kind: registries.KindMirror, Slug: slug + f.tenantID[:8], DisplayName: slug, UpstreamURL: "https://registry.example.test"})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	a, b := mk("a"), mk("b")
	lin := signaturepg.NewLineage(f.db)
	kind := oci.LineageAttestation

	prov := &registry.Provenance{Repository: "https://github.com/o/r", Commit: "f4bc676", PredicateType: "https://slsa.dev/provenance/v1"}
	parent := oci.SignedIndex{Digest: "sha256:" + strings.Repeat("a1", 32), Signer: "signer@example.test", Provenance: prov}
	c1, c2 := "sha256:"+strings.Repeat("c1", 32), "sha256:"+strings.Repeat("c2", 32)
	if _, ok, err := lin.SignedParent(ctx, a.ID, "library/app", kind, c1); err != nil || ok {
		t.Fatalf("before: ok=%v err=%v", ok, err)
	}
	if err := lin.NoteChildren(ctx, a.ID, "library/app", kind, parent, []string{c1, c2}); err != nil {
		t.Fatal(err)
	}
	got, ok, err := lin.SignedParent(ctx, a.ID, "library/app", kind, c2)
	if err != nil || !ok || got.Digest != parent.Digest || got.Signer != parent.Signer {
		t.Fatalf("got %+v %v %v", got, ok, err)
	}
	if got.Provenance == nil || *got.Provenance != *prov {
		t.Fatalf("provenance = %+v, want %+v", got.Provenance, prov)
	}

	// Another registry, another repository: not shared.
	if _, ok, _ := lin.SignedParent(ctx, b.ID, "library/app", kind, c1); ok {
		t.Fatal("a sibling registry inherited the record")
	}
	if _, ok, _ := lin.SignedParent(ctx, a.ID, "library/other", kind, c1); ok {
		t.Fatal("another repository inherited the record")
	}

	// A newer signed index listing the same manifest replaces the record, its
	// provenance included, and an empty list or an unknown registry writes
	// nothing.
	newer := oci.SignedIndex{Digest: "sha256:" + strings.Repeat("b2", 32), Signer: "other@example.test"}
	if err := lin.NoteChildren(ctx, a.ID, "library/app", kind, newer, []string{c1}); err != nil {
		t.Fatal(err)
	}
	if p, _, _ := lin.SignedParent(ctx, a.ID, "library/app", kind, c1); p.Digest != newer.Digest || p.Signer != newer.Signer || p.Provenance != nil {
		t.Fatalf("replaced = %+v", p)
	}
	if err := lin.NoteChildren(ctx, a.ID, "library/app", kind, parent, nil); err != nil {
		t.Fatal(err)
	}
	if err := lin.NoteChildren(ctx, "00000000-0000-0000-0000-000000000000", "library/app", kind, parent, []string{c1}); err != nil {
		t.Fatal(err)
	}
}

// An index signed keylessly and with a registered key vouches for a manifest
// twice, and each is kept apart: one does not stand in for the other.
func TestLineage_KindsAreKeptApart(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	reg, err := f.registry.Create(ctx, registries.Registry{TenantID: f.tenantID, Ecosystem: ecosystem.NPM, Kind: registries.KindMirror, Slug: "kinds" + f.tenantID[:8], DisplayName: "kinds", UpstreamURL: "https://registry.example.test"})
	if err != nil {
		t.Fatal(err)
	}
	lin := signaturepg.NewLineage(f.db)
	child := "sha256:" + strings.Repeat("c1", 32)
	keyless := oci.SignedIndex{Digest: "sha256:" + strings.Repeat("a1", 32), Signer: "https://github.com/o/r/.github/workflows/w.yml@refs/heads/main"}
	keyed := oci.SignedIndex{Digest: "sha256:" + strings.Repeat("a2", 32), Signer: "ABCD"}

	if err := lin.NoteChildren(ctx, reg.ID, "app", oci.LineageAttestation, keyless, []string{child}); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := lin.SignedParent(ctx, reg.ID, "app", oci.LineageSignature, child); ok {
		t.Fatal("a keyless signature was read as a registry signature")
	}
	if err := lin.NoteChildren(ctx, reg.ID, "app", oci.LineageSignature, keyed, []string{child}); err != nil {
		t.Fatal(err)
	}
	if p, ok, _ := lin.SignedParent(ctx, reg.ID, "app", oci.LineageSignature, child); !ok || p.Digest != keyed.Digest || p.Signer != keyed.Signer {
		t.Fatalf("signature kind = %+v %v", p, ok)
	}
	if p, ok, _ := lin.SignedParent(ctx, reg.ID, "app", oci.LineageAttestation, child); !ok || p.Digest != keyless.Digest {
		t.Fatalf("attestation kind was overwritten: %+v %v", p, ok)
	}

	// A Notation signature is a third kind, kept apart from the cosign ones.
	notary := oci.SignedIndex{Digest: "sha256:" + strings.Repeat("a3", 32), Signer: "EF01"}
	if _, ok, _ := lin.SignedParent(ctx, reg.ID, "app", oci.LineageNotation, child); ok {
		t.Fatal("a cosign signature was read as a Notation signature")
	}
	if err := lin.NoteChildren(ctx, reg.ID, "app", oci.LineageNotation, notary, []string{child}); err != nil {
		t.Fatal(err)
	}
	if p, ok, _ := lin.SignedParent(ctx, reg.ID, "app", oci.LineageNotation, child); !ok || p.Digest != notary.Digest || p.Signer != notary.Signer {
		t.Fatalf("notation kind = %+v %v", p, ok)
	}
	if p, ok, _ := lin.SignedParent(ctx, reg.ID, "app", oci.LineageSignature, child); !ok || p.Digest != keyed.Digest {
		t.Fatalf("signature kind was overwritten: %+v %v", p, ok)
	}
}
