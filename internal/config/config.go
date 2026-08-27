// Package config loads cachegate's runtime configuration from environment
// variables. Kept dependency-free (stdlib only) so the server can build and
// boot without any package manager access.
package config

import "os"

// Config holds all runtime configuration for a cachegate instance.
type Config struct {
	// Addr is the host:port the HTTP API listens on.
	Addr string

	// StorageRoot is the filesystem path used by the local blob store
	// (internal/storage/localfs) to cache proxied artifacts. In production
	// this is expected to be replaced by an object-storage-backed
	// implementation of storage.Store.
	StorageRoot string

	// Environment is a free-form deployment label (e.g. "dev", "staging",
	// "prod") surfaced in logs and health checks.
	Environment string

	// DatabaseURL is a standard PostgreSQL connection string. The default
	// matches deploy/docker-compose.dev.yml for local development.
	DatabaseURL string
}

// Load reads configuration from environment variables, applying defaults
// suitable for local development.
func Load() Config {
	return Config{
		Addr:        getEnv("CACHEGATE_ADDR", ":8080"),
		StorageRoot: getEnv("CACHEGATE_STORAGE_ROOT", "./data"),
		Environment: getEnv("CACHEGATE_ENV", "dev"),
		DatabaseURL: getEnv("CACHEGATE_DATABASE_URL", "postgres://cachegate:cachegate@localhost:5432/cachegate?sslmode=disable"),
	}
}

func getEnv(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return fallback
}
