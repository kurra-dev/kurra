package registries

import (
	"fmt"
	"slices"
	"strings"
)

// SettingAttestations is a hosted PyPI registry's policy for the PEP 740
// attestations an upload may carry.
const SettingAttestations = "attestations"

// Attestation policies. Verification is of the bundle's signature and
// certificate chain only: kurra does not check which publisher identity
// signed, so require-valid shows that a bundle verifies, not who published.
const (
	// AttestationsIgnore drops attestations: nothing is stored or verified.
	AttestationsIgnore = "ignore"
	// AttestationsAccept stores the attestations an upload carries and
	// verifies them without blocking the upload (the default).
	AttestationsAccept = "accept"
	// AttestationsRequireValid rejects an upload whose attestations are
	// missing or fail verification.
	AttestationsRequireValid = "require-valid"
)

// AttestationPolicy is the attestation policy in settings, accept when unset.
func AttestationPolicy(settings map[string]any) string {
	if p, _ := settings[SettingAttestations].(string); p != "" {
		return p
	}
	return AttestationsAccept
}

// SettingsError is a settings object the registry's ecosystem and kind do not
// accept.
type SettingsError struct {
	Key     string
	Message string
}

func (e *SettingsError) Error() string { return fmt.Sprintf("settings.%s %s", e.Key, e.Message) }

// ValidateSettings checks the settings of a registry of the given ecosystem
// and kind. Ecosystems with no settings of their own accept any object.
func ValidateSettings(ecosystem string, kind Kind, settings map[string]any) error {
	if ecosystem != PyPI {
		return nil
	}
	if kind != KindHosted {
		if _, set := settings[SettingAttestations]; set {
			return &SettingsError{Key: SettingAttestations, Message: "applies to hosted registries only"}
		}
		return nil
	}
	policies := []string{AttestationsIgnore, AttestationsAccept, AttestationsRequireValid}
	for key, value := range settings {
		if key != SettingAttestations {
			return &SettingsError{Key: key, Message: "is not a setting of a hosted PyPI registry; the only one is " + SettingAttestations}
		}
		if p, ok := value.(string); !ok || !slices.Contains(policies, p) {
			return &SettingsError{Key: key, Message: "must be one of " + strings.Join(policies, ", ")}
		}
	}
	return nil
}
