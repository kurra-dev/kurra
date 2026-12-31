package tenancy

import "github.com/kurra-dev/kurra/internal/settings"

// ReputationActionKey says what a name the reputation check judges a likely
// typosquat gets: "warn" (default), served with a warning header, or
// "block", refused. An organization's block is a floor for its tenants.
const ReputationActionKey = settings.KeyReputationAction

const (
	ReputationActionWarn  = "warn"
	ReputationActionBlock = "block"
)

// ReputationBlocks reports whether effective settings refuse a name the
// reputation check judges a likely typosquat.
func ReputationBlocks(settings map[string]any) bool {
	return settings[ReputationActionKey] == ReputationActionBlock
}

// mergeReputationSetting folds the organization's reputation action into
// effective (which already holds the tenant's value): block wins.
func mergeReputationSetting(effective map[string]any, key string, orgVal any) bool {
	if key != ReputationActionKey {
		return false
	}
	if orgVal == ReputationActionBlock {
		effective[key] = orgVal
	}
	return true
}

// ValidateReputationFloor reports a tenant reputation action looser than the
// organization's, so the write can be refused rather than silently overridden
// on every read.
func ValidateReputationFloor(proposedTenantSettings, orgSettings map[string]any) (key, message string, ok bool) {
	if proposedTenantSettings[ReputationActionKey] == ReputationActionWarn && orgSettings[ReputationActionKey] == ReputationActionBlock {
		return ReputationActionKey, "must be block — your organization requires it", false
	}
	return "", "", true
}
