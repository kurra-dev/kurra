package registries_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// Every ecosystem a registry can have is known to the settings validation: an
// empty object is accepted for any kind, so a new ecosystem cannot slip in
// without a decision about its settings.
func TestValidateSettings_EveryEcosystemHasRules(t *testing.T) {
	for _, eco := range registries.Ecosystems {
		for _, kind := range []registries.Kind{registries.KindMirror, registries.KindHosted} {
			for _, settings := range []map[string]any{nil, {}} {
				if err := registries.ValidateSettings(ecosystem.Ecosystem(eco), kind, settings); err != nil {
					t.Errorf("%s %s with %v: %v", eco, kind, settings, err)
				}
			}
		}
	}
}

// An ecosystem the package does not know is a programming error, not a
// setting the caller got wrong, so it is not a *SettingsError.
func TestValidateSettings_UnknownEcosystemIsNotASettingsError(t *testing.T) {
	for _, settings := range []map[string]any{
		nil,
		{"anything": 1},
		{registries.SettingDeliveryMode: registries.DeliveryProxy},
	} {
		err := registries.ValidateSettings("nope", registries.KindMirror, settings)
		if err == nil {
			t.Fatalf("settings %v: no error for an unknown ecosystem", settings)
		}
		var bad *registries.SettingsError
		if errors.As(err, &bad) {
			t.Errorf("settings %v: err = %v, want an error that is not a *SettingsError", settings, err)
		}
		if !strings.Contains(err.Error(), `"nope"`) {
			t.Errorf("settings %v: err = %q, want it to name the ecosystem", settings, err)
		}
	}
}
