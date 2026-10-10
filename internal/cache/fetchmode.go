package cache

import (
	"context"

	"github.com/kurra-dev/kurra/internal/settings"
)

// FetchMode controls what a cache miss does — see fetchWithMode's doc
// comment and the architecture doc.
type FetchMode int

const (
	// FetchModeCacheFirst fetches fully into storage — gated by
	// Gateway.Scanner/Gateway.Policy when configured — before serving.
	// The default; matches every existing Fetch/FetchWithAdapter caller.
	FetchModeCacheFirst FetchMode = iota
	// FetchModeDirect streams the upstream response directly to the
	// caller while writing it to storage concurrently. Never gated by
	// Scanner/Policy — the caller already has the bytes by the time a
	// scan could finish — which is the actual tradeoff this mode is for.
	FetchModeDirect
)

// SettingsResolver resolves a tenant's effective settings — satisfied by
// tenancy.CachedEffectiveSettings. A narrow seam so internal/cache doesn't
// need to depend on internal/org or internal/tenancy's Store types, just
// the one method it actually calls.
type SettingsResolver interface {
	EffectiveSettings(ctx context.Context, tenantID string) (map[string]any, error)
}

// ResolveFetchMode reads FetchMode out of an EffectiveSettings map:
//
//	settings["fetch_mode"] = "cache_first" | "direct"                  // tenant/org default
//	settings["fetch_mode_overrides"] = {"npm": "direct", ...}          // per-ecosystem override
//
// An override for ecosystem wins over the default; anything unset,
// malformed, or unrecognized resolves to FetchModeCacheFirst, the safe
// default. Since organization settings already override a tenant's own
// per key (tenancy.EffectiveSettings), "global security policy" is
// setting fetch_mode at the organization level, and "per-upstream policy"
// is fetch_mode_overrides at either level.
func ResolveFetchMode(effective map[string]any, ecosystem string) FetchMode {
	if overrides, ok := effective[settings.KeyFetchModeOverrides].(map[string]any); ok {
		if v, ok := overrides[ecosystem].(string); ok {
			if mode, ok := parseFetchMode(v); ok {
				return mode
			}
		}
	}
	if mode, ok := parseFetchMode(settings.String(effective, settings.KeyFetchMode)); ok {
		return mode
	}
	return FetchModeCacheFirst
}

func parseFetchMode(s string) (FetchMode, bool) {
	switch s {
	case "cache_first":
		return FetchModeCacheFirst, true
	case "direct":
		return FetchModeDirect, true
	default:
		return FetchModeCacheFirst, false
	}
}
