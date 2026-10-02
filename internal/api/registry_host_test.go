package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

// A hostname-addressed registry is served only by the registry hostname
// listener. The main listener ignores such hosts and answers 404 for the
// protocol paths they would use, with or without the host router in front.
func TestMainListener_RegistryHostnamesStay404(t *testing.T) {
	store := newFakeRegistryStore()
	reg, err := store.Create(t.Context(), registries.Registry{
		TenantID: "t1", Ecosystem: registries.Docker, Kind: registries.KindMirror,
		Slug: "images", DisplayName: "images", UpstreamURL: "https://u.example.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	deps := Deps{Registry: registry.NewManager(), Registries: store}
	handlers := map[string]http.Handler{
		"router":      NewRouter(deps),
		"host router": NewHostRouter(deps, NewRouter(deps)),
	}

	for name, h := range handlers {
		for _, path := range []string{"/v2/", "/v2/library/alpine/manifests/latest"} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Host = reg.Slug + ".registry.example.com"
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound {
				t.Errorf("%s: GET %s on a registry hostname = %d, want 404", name, path, rec.Code)
			}
		}
	}
}
