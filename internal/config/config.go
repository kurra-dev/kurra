// Package config loads cachegate's runtime configuration from environment
// variables.
package config

import (
	"fmt"
	"os"
	"strings"
)

// Config holds all runtime configuration for a cachegate instance.
type Config struct {
	// Addr is the host:port the HTTP API listens on.
	Addr string

	// StorageRoot is the local blob store's root directory.
	StorageRoot string

	// Environment is a free-form deployment label (e.g. "dev", "staging",
	// "prod") surfaced in logs and health checks.
	Environment string

	// DatabaseURL is a standard PostgreSQL connection string.
	DatabaseURL string

	// TLSCertFile and TLSKeyFile, if both set, make the server listen with
	// TLS. Optional — most ecosystem client tooling works fine without it,
	// but Go modules is a hard requirement: the go tool refuses to send
	// any credentials (bearer, Basic, netrc) to a plain-http GOPROXY. See
	// the architecture doc.
	TLSCertFile string
	TLSKeyFile  string

	// URLSigningKey authenticates upstream URLs cachegate embeds into its
	// own rewritten routes (currently just Terraform's archive routes) as
	// its own, so a client can't substitute an arbitrary URL — see
	// internal/registry/terraform's EncodeUpstreamURL. Optional for a
	// single instance (a random key is generated if unset); a
	// highly-available deployment running more than one instance behind
	// a load balancer must set the same value on every instance, or a
	// request landing on a different instance than the one that issued
	// the URL fails signature verification.
	URLSigningKey string

	// OCIMirrors is the raw CACHEGATE_OCI_MIRRORS value — see
	// ParseOCIMirrors. Kept raw here (not parsed) so Load stays pure env
	// reading; cmd/cachegate parses and fails startup on an invalid value.
	OCIMirrors string
}

// OCIMirror is one configured OCI (Docker/Helm) upstream registry mirror.
// Unlike every other ecosystem, OCI has no single canonical upstream —
// Docker Hub, ghcr.io, a private ECR, etc. are all equally valid — so
// cachegate doesn't guess: an operator explicitly configures each mirror
// it's willing to proxy, and that configured set doubles as the allowlist
// of upstream hosts cachegate will ever fetch from (see
// the architecture doc's design decisions for the SSRF this replaces).
// Real docker/helm clients can only ever address "<host>/v2/...", with no
// path prefix, so each mirror gets its own dedicated listening port.
type OCIMirror struct {
	// Name is the ecosystem label this mirror's artifacts are cached and
	// metered under (registry.Adapter.Name(), usage.Counters.Ecosystem).
	// Operator-chosen — "docker" and "helm" are natural defaults but not
	// required; nothing stops configuring two mirrors against different
	// upstreams both meant for container images, each under its own name.
	Name string
	// Addr is the host:port cachegate listens on for this mirror alone,
	// e.g. ":5401".
	Addr string
	// Upstream is the registry host this mirror proxies to, e.g.
	// "registry-1.docker.io" (Docker Hub's actual API host — not
	// "docker.io") or "ghcr.io".
	Upstream string
}

// ParseOCIMirrors parses CACHEGATE_OCI_MIRRORS: a comma-separated list of
// "name:port:upstream-host" entries, e.g.
// "docker:5401:registry-1.docker.io,helm:5402:registry-1.docker.io". Empty
// input is valid and means no mirrors are configured (OCI support is off
// by default — an empty allowlist, not a permissive one).
func ParseOCIMirrors(s string) ([]OCIMirror, error) {
	if s == "" {
		return nil, nil
	}

	var mirrors []OCIMirror
	for _, entry := range strings.Split(s, ",") {
		parts := strings.SplitN(entry, ":", 3)
		if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
			return nil, fmt.Errorf("config: invalid CACHEGATE_OCI_MIRRORS entry %q, want name:port:upstream-host", entry)
		}
		mirrors = append(mirrors, OCIMirror{Name: parts[0], Addr: ":" + parts[1], Upstream: parts[2]})
	}
	return mirrors, nil
}

// Load reads configuration from environment variables, applying defaults
// suitable for local development.
func Load() Config {
	return Config{
		Addr:          getEnv("CACHEGATE_ADDR", ":8080"),
		StorageRoot:   getEnv("CACHEGATE_STORAGE_ROOT", "./data"),
		Environment:   getEnv("CACHEGATE_ENV", "dev"),
		DatabaseURL:   getEnv("CACHEGATE_DATABASE_URL", "postgres://cachegate:cachegate@localhost:5432/cachegate?sslmode=disable"),
		TLSCertFile:   getEnv("CACHEGATE_TLS_CERT_FILE", ""),
		TLSKeyFile:    getEnv("CACHEGATE_TLS_KEY_FILE", ""),
		URLSigningKey: getEnv("CACHEGATE_URL_SIGNING_KEY", ""),
		OCIMirrors:    getEnv("CACHEGATE_OCI_MIRRORS", ""),
	}
}

func getEnv(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return fallback
}
