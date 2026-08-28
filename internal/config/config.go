// Package config loads cachegate's runtime configuration from environment
// variables.
package config

import (
	"os"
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
}

// OCI (Docker/Helm) upstreams are no longer operator-configured here — a
// SaaS customer defines their own, per-tenant, via the admin API and
// internal/upstream's database-backed store, dispatched by hostname (see
// internal/api's NewHostRouter). What used to be CACHEGATE_OCI_MIRRORS is
// superseded by that; see the architecture doc.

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
	}
}

func getEnv(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return fallback
}
