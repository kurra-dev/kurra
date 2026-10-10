package postgres_test

import (
	"context"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/registries"
	signaturepg "github.com/kurra-dev/kurra/internal/signature/postgres"
)

func TestLineage_RoundTripAndIsolation(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	mk := func(slug string) registries.Registry {
		r, err := f.registry.Create(ctx, registries.Registry{TenantID: f.tenantID, Ecosystem: registries.NPM, Kind: registries.KindMirror, Slug: slug + f.tenantID[:8], DisplayName: slug, UpstreamURL: "https://registry.example.test"})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	a, b := mk("a"), mk("b")
	lin := signaturepg.NewLineage(f.db)

	parent := "sha256:" + strings.Repeat("a1", 32)
	c1, c2 := "sha256:"+strings.Repeat("c1", 32), "sha256:"+strings.Repeat("c2", 32)
	if _, _, ok, err := lin.SignedParent(ctx, a.ID, "library/app", c1); err != nil || ok {
		t.Fatalf("before: ok=%v err=%v", ok, err)
	}
	if err := lin.NoteChildren(ctx, a.ID, "library/app", parent, "signer@example.test", []string{c1, c2}); err != nil {
		t.Fatal(err)
	}
	got, signer, ok, err := lin.SignedParent(ctx, a.ID, "library/app", c2)
	if err != nil || !ok || got != parent || signer != "signer@example.test" {
		t.Fatalf("got %q %q %v %v", got, signer, ok, err)
	}

	// Another registry, another repository: not shared.
	if _, _, ok, _ := lin.SignedParent(ctx, b.ID, "library/app", c1); ok {
		t.Fatal("a sibling registry inherited the record")
	}
	if _, _, ok, _ := lin.SignedParent(ctx, a.ID, "library/other", c1); ok {
		t.Fatal("another repository inherited the record")
	}

	// A newer signed index listing the same manifest replaces the record, and an
	// empty list or an unknown registry writes nothing.
	newer := "sha256:" + strings.Repeat("b2", 32)
	if err := lin.NoteChildren(ctx, a.ID, "library/app", newer, "other@example.test", []string{c1}); err != nil {
		t.Fatal(err)
	}
	if p, s, _, _ := lin.SignedParent(ctx, a.ID, "library/app", c1); p != newer || s != "other@example.test" {
		t.Fatalf("replaced = %q %q", p, s)
	}
	if err := lin.NoteChildren(ctx, a.ID, "library/app", parent, "x", nil); err != nil {
		t.Fatal(err)
	}
	if err := lin.NoteChildren(ctx, "00000000-0000-0000-0000-000000000000", "library/app", parent, "x", []string{c1}); err != nil {
		t.Fatal(err)
	}
}
