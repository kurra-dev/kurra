package postgres_test

import (
	"context"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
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

	parent := "sha256:" + strings.Repeat("a1", 32)
	c1, c2 := "sha256:"+strings.Repeat("c1", 32), "sha256:"+strings.Repeat("c2", 32)
	if _, _, ok, err := lin.SignedParent(ctx, a.ID, "library/app", kind, c1); err != nil || ok {
		t.Fatalf("before: ok=%v err=%v", ok, err)
	}
	if err := lin.NoteChildren(ctx, a.ID, "library/app", kind, parent, "signer@example.test", []string{c1, c2}); err != nil {
		t.Fatal(err)
	}
	got, signer, ok, err := lin.SignedParent(ctx, a.ID, "library/app", kind, c2)
	if err != nil || !ok || got != parent || signer != "signer@example.test" {
		t.Fatalf("got %q %q %v %v", got, signer, ok, err)
	}

	// Another registry, another repository: not shared.
	if _, _, ok, _ := lin.SignedParent(ctx, b.ID, "library/app", kind, c1); ok {
		t.Fatal("a sibling registry inherited the record")
	}
	if _, _, ok, _ := lin.SignedParent(ctx, a.ID, "library/other", kind, c1); ok {
		t.Fatal("another repository inherited the record")
	}

	// A newer signed index listing the same manifest replaces the record, and an
	// empty list or an unknown registry writes nothing.
	newer := "sha256:" + strings.Repeat("b2", 32)
	if err := lin.NoteChildren(ctx, a.ID, "library/app", kind, newer, "other@example.test", []string{c1}); err != nil {
		t.Fatal(err)
	}
	if p, s, _, _ := lin.SignedParent(ctx, a.ID, "library/app", kind, c1); p != newer || s != "other@example.test" {
		t.Fatalf("replaced = %q %q", p, s)
	}
	if err := lin.NoteChildren(ctx, a.ID, "library/app", kind, parent, "x", nil); err != nil {
		t.Fatal(err)
	}
	if err := lin.NoteChildren(ctx, "00000000-0000-0000-0000-000000000000", "library/app", kind, parent, "x", []string{c1}); err != nil {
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
	keyless, keyed := "sha256:"+strings.Repeat("a1", 32), "sha256:"+strings.Repeat("a2", 32)

	if err := lin.NoteChildren(ctx, reg.ID, "app", oci.LineageAttestation, keyless, "https://github.com/o/r/.github/workflows/w.yml@refs/heads/main", []string{child}); err != nil {
		t.Fatal(err)
	}
	if _, _, ok, _ := lin.SignedParent(ctx, reg.ID, "app", oci.LineageSignature, child); ok {
		t.Fatal("a keyless signature was read as a registry signature")
	}
	if err := lin.NoteChildren(ctx, reg.ID, "app", oci.LineageSignature, keyed, "ABCD", []string{child}); err != nil {
		t.Fatal(err)
	}
	if p, s, ok, _ := lin.SignedParent(ctx, reg.ID, "app", oci.LineageSignature, child); !ok || p != keyed || s != "ABCD" {
		t.Fatalf("signature kind = %q %q %v", p, s, ok)
	}
	if p, _, ok, _ := lin.SignedParent(ctx, reg.ID, "app", oci.LineageAttestation, child); !ok || p != keyless {
		t.Fatalf("attestation kind was overwritten: %q %v", p, ok)
	}
}
