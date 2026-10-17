package fixture

import (
	"net"
	"net/http"
	"net/url"
	"strings"
)

// DepsDevHost is the hostname kurra reads package licenses from for PyPI,
// Cargo, Maven, NuGet, Go and RubyGems.
const DepsDevHost = "api.deps.dev"

// withDepsDev answers requests for DepsDevHost from the configured licenses
// and passes everything else to next.
func withDepsDev(next http.Handler) http.Handler {
	return &depsDevRouter{next: next}
}

type depsDevRouter struct {
	next     http.Handler
	licenses func() map[string]string
}

func (h *depsDevRouter) bindConfig(get func() Config) {
	h.licenses = func() map[string]string { return get().Licenses }
	if b, ok := h.next.(configBinder); ok {
		b.bindConfig(get)
	}
}

func (h *depsDevRouter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host := r.Host
	if hostOnly, _, err := net.SplitHostPort(host); err == nil {
		host = hostOnly
	}
	if host != DepsDevHost {
		h.next.ServeHTTP(w, r)
		return
	}
	// /v3/systems/{system}/packages/{name}/versions/{version}
	parts := strings.Split(strings.TrimPrefix(r.URL.EscapedPath(), "/"), "/")
	if len(parts) != 7 || parts[0] != "v3" || parts[1] != "systems" || parts[3] != "packages" || parts[5] != "versions" {
		http.NotFound(w, r)
		return
	}
	name, err := url.PathUnescape(parts[4])
	if err != nil {
		http.NotFound(w, r)
		return
	}
	var licenses map[string]string
	if h.licenses != nil {
		licenses = h.licenses()
	}
	license, ok := licenses[name]
	if !ok {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, map[string]any{"licenses": []string{license}})
}
