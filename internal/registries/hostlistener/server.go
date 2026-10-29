package hostlistener

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// readHeaderTimeout bounds how long a connection may take to send its request
// headers.
const readHeaderTimeout = 10 * time.Second

// Config configures the listener.
type Config struct {
	Addr       string
	BaseDomain registries.BaseDomain
	Resolver   *registries.Resolver
	// TLSCertFile and TLSKeyFile are both set or both empty. Without them
	// the listener is plain HTTP, for an ingress that terminates TLS.
	TLSCertFile string
	TLSKeyFile  string
	// IdleTimeout and MaxHeaderBytes are the server's fields of the same
	// name; zero leaves net/http's default.
	IdleTimeout    time.Duration
	MaxHeaderBytes int
	// Factories overrides the handlers added with RegisterHostnameHandler
	// when non-nil; for tests.
	Factories map[ecosystem.Ecosystem]HandlerFactory
}

// TLS reports whether the listener serves TLS.
func (c Config) TLS() bool { return c.TLSCertFile != "" && c.TLSKeyFile != "" }

// Validate checks the configuration.
func (c Config) Validate() error {
	if c.Addr == "" {
		return errors.New("registry listen address is empty")
	}
	if (c.TLSCertFile == "") != (c.TLSKeyFile == "") {
		return errors.New("KURRA_REGISTRY_TLS_CERT_FILE and KURRA_REGISTRY_TLS_KEY_FILE must be set together")
	}
	if !c.BaseDomain.Configured() {
		return registries.ErrBaseDomainNotConfigured
	}
	if c.Resolver == nil {
		return errors.New("registry resolver is required")
	}
	return nil
}

// New builds the HTTP server for the listener. The caller starts it (with
// ListenAndServeTLS when cfg.TLS()) and shuts it down with the main server.
func New(cfg Config) (*http.Server, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &http.Server{
		Addr:              cfg.Addr,
		Handler:           NewHandler(cfg),
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       cfg.IdleTimeout,
		MaxHeaderBytes:    cfg.MaxHeaderBytes,
	}, nil
}

// NewHandler returns the handler that resolves a request's Host to a registry
// and dispatches by the registry's ecosystem. A host that cannot be a registry
// name, an unknown registry and a removed one are all 404; an ecosystem with
// no handler registered is 501.
func NewHandler(cfg Config) http.Handler {
	factories := cfg.Factories
	if factories == nil {
		factories = registeredFactories()
	}
	built := make(map[ecosystem.Ecosystem]http.Handler, len(factories))
	for eco, f := range factories {
		built[eco] = f(Env{BaseDomain: cfg.BaseDomain})
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hostname, ok := NormalizeHost(r.Host)
		if !ok {
			writeError(w, http.StatusNotFound, "not_found", "registry not found")
			return
		}
		epoch := cfg.Resolver.Epoch()
		reg, err := cfg.Resolver.ResolveHost(r.Context(), hostname)
		switch {
		case errors.Is(err, registries.ErrNotFound), errors.Is(err, registries.ErrRemoved):
			writeError(w, http.StatusNotFound, "not_found", "registry not found")
			return
		case err != nil:
			slog.ErrorContext(r.Context(), "resolve registry host", "host", hostname, "error", err)
			writeError(w, http.StatusInternalServerError, "internal_error", "internal error")
			return
		}
		h, ok := built[reg.Ecosystem]
		if !ok {
			writeError(w, http.StatusNotImplemented, "not_implemented",
				"this server cannot serve "+string(reg.Ecosystem)+" registries on a registry hostname yet")
			return
		}
		h.ServeHTTP(w, r.WithContext(registries.NewResolvedContext(r.Context(), reg, epoch)))
	})
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "message": message}})
}
