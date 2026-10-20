package tenancy_test

import (
	"testing"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/settings"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// Every key a package exports for reading settings is one the schema defines, so
// a settings write that checks against the schema cannot refuse a key the code reads.
func TestSettingKeysReadByThePackagesAreDefined(t *testing.T) {
	for _, key := range []string{
		tenancy.MinAgeDaysKey, tenancy.MinAgeOverridesKey, tenancy.MinAgeUnknownActionKey, tenancy.MinAgeSecurityFixBypassKey, tenancy.MinAgeFirstSeenKey,
		tenancy.SignaturePolicyKey, tenancy.SignaturePolicyOverridesKey,
		tenancy.AttestationPolicyKey, tenancy.AttestationPolicyOverridesKey, tenancy.AttestationScopeKey, tenancy.AttestationPublishersKey,
		tenancy.AdvisoryBlockSeverityKey, tenancy.TokenMaxLifetimeDaysKey,
		session.SettingIdleTimeoutMinutesKey, session.SettingMaxLifetimeMinutesKey,
		cache.GovernanceFailClosedKey, tenancy.FloorExceptionsKey,
	} {
		if !settings.Known(key) {
			t.Errorf("%q is read by the code but is not in the settings schema", key)
		}
	}
}
