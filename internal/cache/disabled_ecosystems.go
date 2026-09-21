package cache

// IsEcosystemDisabled reads an EffectiveSettings map for:
//
//	settings["disabled_ecosystems"] = ["npm", "pypi", ...]
//
// so an org can block adoption of an ecosystem tenant-wide (or, since
// organization settings already override a tenant's own per key —
// tenancy.EffectiveSettings — org-wide) until it's been reviewed, without
// waiting on a code change. Deliberately a denylist, not an allowlist:
// every ecosystem stays reachable by default, matching every existing
// tenant's behavior before this setting existed. Malformed/unset
// resolves to "not disabled" — the safe default for something that fails
// open into "already worked this way."
func IsEcosystemDisabled(settings map[string]any, ecosystem string) bool {
	raw, ok := settings["disabled_ecosystems"].([]any)
	if !ok {
		return false
	}
	for _, v := range raw {
		if s, ok := v.(string); ok && s == ecosystem {
			return true
		}
	}
	return false
}
