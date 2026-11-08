package registries

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/kurra-dev/kurra/internal/ecosystem"
)

// keyScope is the kinds of registry a setting applies to.
type keyScope uint8

const (
	scopeMirror keyScope = 1 << iota
	scopeHosted
	scopeBoth = scopeMirror | scopeHosted
)

func (s keyScope) covers(kind Kind) bool {
	switch kind {
	case KindMirror:
		return s&scopeMirror != 0
	case KindHosted:
		return s&scopeHosted != 0
	}
	return false
}

// kinds names the one kind a scope other than scopeBoth applies to.
func (s keyScope) kinds() string {
	if s == scopeMirror {
		return string(KindMirror)
	}
	return string(KindHosted)
}

// settingKeys is every setting, besides delivery_mode, that a registry of an
// ecosystem accepts, with the kinds of registry it applies to. An ecosystem
// with an empty entry has no settings of its own; one with no entry is unknown.
// The ecosystem's validator checks the values and may narrow a key further
// (a classic Helm mirror only takes chart_hosts and merge_pruned_versions).
var settingKeys = map[ecosystem.Ecosystem]map[string]keyScope{
	ecosystem.NPM: {
		SettingAttestations:          scopeHosted,
		SettingAttestationPublishers: scopeHosted,
	},
	ecosystem.PyPI: {
		SettingAttestations:          scopeHosted,
		SettingAttestationPublishers: scopeHosted,
	},
	ecosystem.Maven: {
		SettingVersionPolicy:         scopeHosted,
		SettingSignaturePolicy:       scopeHosted,
		SettingAttestations:          scopeHosted,
		SettingAttestationPublishers: scopeHosted,
	},
	ecosystem.NuGet:     {},
	ecosystem.Go:        {},
	ecosystem.Cargo:     {},
	ecosystem.RubyGems:  {},
	ecosystem.Composer:  {},
	ecosystem.Terraform: {SettingModulePassthrough: scopeMirror},
	ecosystem.Apt: {
		SettingOSVRelease:        scopeMirror,
		SettingSigning:           scopeHosted,
		SettingAptArchitectures:  scopeHosted,
		SettingAptOrigin:         scopeHosted,
		SettingAptLabel:          scopeHosted,
		SettingAptValidUntilDays: scopeHosted,
	},
	ecosystem.RPM: {
		SettingOSVRelease: scopeMirror,
		SettingSigning:    scopeHosted,
	},
	ecosystem.Apk: {
		SettingApkBranches:      scopeMirror,
		SettingApkRepositories:  scopeBoth,
		SettingApkArchitectures: scopeBoth,
		SettingSigning:          scopeHosted,
	},
	ecosystem.Docker: {
		SettingBlobFetchMode:         scopeMirror,
		SettingBuildInfo:             scopeMirror,
		SettingGCGraceHours:          scopeHosted,
		SettingUntaggedRetentionDays: scopeHosted,
	},
	ecosystem.Helm: {
		SettingHelmOCI:               scopeBoth,
		SettingMergePrunedVersions:   scopeMirror,
		SettingChartHosts:            scopeMirror,
		SettingGCGraceHours:          scopeHosted,
		SettingUntaggedRetentionDays: scopeHosted,
		SettingSignaturePolicy:       scopeHosted,
	},
	ecosystem.Homebrew: {},
}

// SettingKeys lists, sorted, the settings besides delivery_mode that a registry
// of the ecosystem and kind accepts. It is empty for an ecosystem with none of
// its own and for one that is unknown.
func SettingKeys(eco ecosystem.Ecosystem, kind Kind) []string {
	var keys []string
	for key, scope := range settingKeys[eco] {
		if scope.covers(kind) {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	return keys
}

// validateSettingKeys refuses a key the ecosystem has no setting of, or has
// only for the other kind of registry. It reports the smallest such key, so the
// answer does not depend on map order. It runs after the ecosystem's own
// validator, whose messages are more specific where it has them; for an
// ecosystem with no validator of its own it is the only check.
func validateSettingKeys(eco ecosystem.Ecosystem, kind Kind, settings map[string]any) error {
	own, known := settingKeys[eco]
	if !known {
		return fmt.Errorf("registries: no settings table for ecosystem %q", eco)
	}
	for _, key := range slices.Sorted(maps.Keys(settings)) {
		scope, ok := own[key]
		switch {
		case !ok:
			return &SettingsError{Key: key, Message: unknownSettingMessage(eco, kind)}
		case !scope.covers(kind):
			return &SettingsError{Key: key, Message: "applies to " + scope.kinds() + " registries only"}
		}
	}
	return nil
}

// unknownSettingMessage says what a registry of the ecosystem and kind does
// accept.
func unknownSettingMessage(eco ecosystem.Ecosystem, kind Kind) string {
	msg := "is not a setting of " + withArticle(eco) + " registry; "
	keys := SettingKeys(eco, kind)
	if len(keys) == 0 {
		return msg + "the only one is " + SettingDeliveryMode
	}
	keys = append([]string{SettingDeliveryMode}, keys...)
	last := len(keys) - 1
	return msg + "they are " + strings.Join(keys[:last], ", ") + " and " + keys[last]
}

// withArticle puts "a" or "an" before an ecosystem id as it is read aloud
// ("an npm", "an rpm", "a cargo").
func withArticle(eco ecosystem.Ecosystem) string {
	if eco == ecosystem.NPM || eco == ecosystem.RPM || (eco != "" && strings.ContainsRune("aeiou", rune(eco[0]))) {
		return "an " + string(eco)
	}
	return "a " + string(eco)
}
