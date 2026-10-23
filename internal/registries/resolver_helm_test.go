package registries

import (
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
)

// A Helm registry is found by its slug whichever way it is addressed, because
// an OCI registry on its hostname also has the classic chart repository at
// /helm/<slug>/. Other ecosystems still resolve only the registries addressed
// by path.
func TestResolvePath_HelmFindsHostnameRegistries(t *testing.T) {
	st := &memStore{}
	helmOCI := hostReg("h1", "t1", "charts")
	helmOCI.Ecosystem = ecosystem.Helm
	st.set(helmOCI)
	st.set(pathReg("h2", "t1", ecosystem.Helm, "classic"))
	docker := hostReg("d1", "t1", "images")
	st.set(docker)
	r := NewResolver(st)

	for slug, want := range map[string]string{"charts": "h1", "classic": "h2"} {
		got, err := r.ResolvePath(t.Context(), "t1", ecosystem.Helm, slug)
		if err != nil || got.ID != want {
			t.Fatalf("ResolvePath(%s) = %v, %v, want %s", slug, got.ID, err, want)
		}
	}
	// The slug is the tenant's own.
	if _, err := r.ResolvePath(t.Context(), "t2", ecosystem.Helm, "charts"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another tenant's lookup: %v", err)
	}
	// A hostname Docker registry has no path address.
	if _, err := r.ResolvePath(t.Context(), "t1", ecosystem.Docker, "images"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Docker registry by path: %v", err)
	}
	// And a Helm registry by its hostname still resolves as before.
	if got, err := r.ResolveHost(t.Context(), helmOCI.Hostname); err != nil || got.ID != "h1" {
		t.Fatalf("ResolveHost = %v, %v", got.ID, err)
	}
}
