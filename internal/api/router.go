// Package api wires HTTP routes to the underlying registry, policy, and
// audit layers. Ecosystem package-manager traffic (npm install, pip
// install, docker pull, ...) is expected to be routed here per-ecosystem,
// e.g. "/npm/", "/pypi/simple/", "/v2/" for OCI/Docker.
package api

import (
	"net/http"

	"github.com/therealgambo/cachegate/internal/registry"
)

// Deps holds the dependencies the API layer routes requests to.
type Deps struct {
	Registry *registry.Manager
}

// NewRouter builds the top-level HTTP handler for the cachegate API.
func NewRouter(deps Deps) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", handleHealth)

	// Ecosystem routes are added here as adapters mature, e.g.:
	//   mux.Handle("/npm/", npmHandler(deps.Registry))

	return mux
}
