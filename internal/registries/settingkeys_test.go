package registries_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// shape is one ecosystem and kind of registry.
type shape struct {
	ecosystem ecosystem.Ecosystem
	kind      registries.Kind
}

func (s shape) String() string { return string(s.ecosystem) + "/" + string(s.kind) }

func allShapes() []shape {
	var out []shape
	for _, eco := range registries.Ecosystems {
		for _, kind := range []registries.Kind{registries.KindMirror, registries.KindHosted} {
			out = append(out, shape{ecosystem.Ecosystem(eco), kind})
		}
	}
	return out
}

// acceptedKeys are the settings, besides delivery_mode, each shape of registry
// accepts. For the ecosystems that already checked their keys this is what the
// validators accepted before the key table existed; the rest are the shapes
// that used to accept anything and now accept nothing.
var acceptedKeys = map[shape][]string{
	{registries.NPM, registries.KindMirror}:       nil,
	{registries.NPM, registries.KindHosted}:       {"attestation_publishers", "attestations"},
	{registries.PyPI, registries.KindMirror}:      nil,
	{registries.PyPI, registries.KindHosted}:      {"attestation_publishers", "attestations"},
	{registries.Maven, registries.KindMirror}:     nil,
	{registries.Maven, registries.KindHosted}:     {"attestation_publishers", "attestations", "signature_policy", "version_policy"},
	{registries.NuGet, registries.KindMirror}:     nil,
	{registries.NuGet, registries.KindHosted}:     nil,
	{registries.Go, registries.KindMirror}:        nil,
	{registries.Go, registries.KindHosted}:        nil,
	{registries.Cargo, registries.KindMirror}:     nil,
	{registries.Cargo, registries.KindHosted}:     nil,
	{registries.RubyGems, registries.KindMirror}:  nil,
	{registries.RubyGems, registries.KindHosted}:  nil,
	{registries.Composer, registries.KindMirror}:  nil,
	{registries.Composer, registries.KindHosted}:  nil,
	{registries.Terraform, registries.KindMirror}: {"module_passthrough"},
	{registries.Terraform, registries.KindHosted}: nil,
	{registries.Apt, registries.KindMirror}:       {"osv_release"},
	{registries.Apt, registries.KindHosted}:       {"architectures", "label", "origin", "signing", "valid_until_days"},
	{registries.RPM, registries.KindMirror}:       {"osv_release"},
	{registries.RPM, registries.KindHosted}:       {"signing"},
	{registries.Apk, registries.KindMirror}:       {"architectures", "branches", "repositories"},
	{registries.Apk, registries.KindHosted}:       {"architectures", "repositories", "signing"},
	{registries.Docker, registries.KindMirror}:    {"blob_fetch_mode"},
	{registries.Docker, registries.KindHosted}:    {"gc_grace_hours", "untagged_retention_days"},
	{registries.Helm, registries.KindMirror}:      {"chart_hosts", "merge_pruned_versions", "oci"},
	{registries.Helm, registries.KindHosted}:      {"gc_grace_hours", "oci", "signature_policy", "untagged_retention_days"},
}

// validValue is a value the setting accepts on the shape that has it.
func validValue(s shape, key string) any {
	switch key {
	case "delivery_mode":
		return "proxy"
	case "attestations":
		return "accept"
	case "attestation_publishers":
		return []any{"https://github.com/acme/*"}
	case "version_policy":
		return "mixed"
	case "signature_policy":
		return "verify"
	case "module_passthrough":
		return "allow"
	case "blob_fetch_mode":
		return "direct"
	case "gc_grace_hours", "untagged_retention_days", "valid_until_days":
		return float64(30)
	case "merge_pruned_versions", "oci":
		return false
	case "chart_hosts":
		return []any{"charts.example.com"}
	case "signing":
		return "none"
	case "architectures":
		if s.ecosystem == registries.Apk {
			return []any{"x86_64"}
		}
		return []any{"amd64"}
	case "branches":
		return []any{"edge"}
	case "repositories":
		return []any{"main"}
	case "origin", "label":
		return "acme"
	case "osv_release":
		if s.ecosystem == registries.RPM {
			return "Rocky Linux:9"
		}
		return "Debian:12"
	}
	return true
}

// candidateKeys is every key some shape accepts, one no shape does, and
// delivery_mode.
func candidateKeys() []string {
	seen := map[string]bool{"delivery_mode": true, "no_such_setting": true}
	for _, keys := range acceptedKeys {
		for _, k := range keys {
			seen[k] = true
		}
	}
	var out []string
	for k := range seen {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func isSettingsError(err error) (*registries.SettingsError, bool) {
	var se *registries.SettingsError
	return se, errors.As(err, &se)
}

// A registry accepts delivery_mode and the keys listed for its ecosystem and
// kind, and nothing else: not a key of another ecosystem, not one of its own
// ecosystem's other kind, not an invented one.
func TestValidateSettings_AcceptedKeysByShape(t *testing.T) {
	if len(acceptedKeys) != 2*len(registries.Ecosystems) {
		t.Fatalf("golden table has %d shapes, want %d", len(acceptedKeys), 2*len(registries.Ecosystems))
	}
	for _, s := range allShapes() {
		for _, key := range candidateKeys() {
			t.Run(s.String()+"/"+key, func(t *testing.T) {
				want := key == "delivery_mode" || slices.Contains(acceptedKeys[s], key)
				err := registries.ValidateSettings(s.ecosystem, s.kind, map[string]any{key: validValue(s, key)})
				if want && err != nil {
					t.Fatalf("refused: %v", err)
				}
				if !want {
					if _, ok := isSettingsError(err); !ok {
						t.Fatalf("err = %v (%T), want a *SettingsError", err, err)
					}
				}
			})
		}
	}
}

// SettingKeys is the same table the golden one above spells out.
func TestSettingKeys_MatchTheGoldenTable(t *testing.T) {
	for _, s := range allShapes() {
		got := registries.SettingKeys(s.ecosystem, s.kind)
		if !slices.Equal(got, acceptedKeys[s]) && (len(got) != 0 || len(acceptedKeys[s]) != 0) {
			t.Errorf("%s: SettingKeys = %v, want %v", s, got, acceptedKeys[s])
		}
	}
	if got := registries.SettingKeys("nope", registries.KindMirror); len(got) != 0 {
		t.Errorf("unknown ecosystem: SettingKeys = %v, want none", got)
	}
}

// A key in the table is not a free-form one: the ecosystem's validator checks
// its value.
func TestValidateSettings_EveryTableKeyHasAValueCheck(t *testing.T) {
	for _, s := range allShapes() {
		for _, key := range registries.SettingKeys(s.ecosystem, s.kind) {
			t.Run(s.String()+"/"+key, func(t *testing.T) {
				err := registries.ValidateSettings(s.ecosystem, s.kind, map[string]any{key: struct{}{}})
				if se, ok := isSettingsError(err); !ok || se.Key != key {
					t.Fatalf("err = %v, want a *SettingsError for %q", err, key)
				}
			})
		}
	}
}

// Every ecosystem and kind refuses a key it has no setting of, naming it, and
// delivery_mode is still checked first.
func TestValidateSettings_UnknownKeyIsRefusedEverywhere(t *testing.T) {
	for _, s := range allShapes() {
		t.Run(s.String(), func(t *testing.T) {
			se, ok := isSettingsError(registries.ValidateSettings(s.ecosystem, s.kind, map[string]any{"no_such_setting": true}))
			if !ok || se.Key != "no_such_setting" {
				t.Fatalf("err = %v, want a *SettingsError for no_such_setting", se)
			}
			se, ok = isSettingsError(registries.ValidateSettings(s.ecosystem, s.kind, map[string]any{"no_such_setting": true, "delivery_mode": "auto"}))
			if !ok || se.Key != "delivery_mode" {
				t.Fatalf("a bad delivery_mode alongside: err = %v, want a *SettingsError for delivery_mode", se)
			}
		})
	}
}

// The shapes whose own validators have nothing to say about keys get the table's
// message, which names the ecosystem and the one key they take.
func TestValidateSettings_UnknownKeyMessage(t *testing.T) {
	cases := []struct {
		shape
		want string
	}{
		{shape{registries.Cargo, registries.KindMirror}, "is not a setting of a cargo registry; the only one is delivery_mode"},
		{shape{registries.NuGet, registries.KindHosted}, "is not a setting of a nuget registry; the only one is delivery_mode"},
		{shape{registries.Go, registries.KindHosted}, "is not a setting of a go registry; the only one is delivery_mode"},
		{shape{registries.Composer, registries.KindMirror}, "is not a setting of a composer registry; the only one is delivery_mode"},
		{shape{registries.RubyGems, registries.KindHosted}, "is not a setting of a rubygems registry; the only one is delivery_mode"},
		{shape{registries.NPM, registries.KindMirror}, "is not a setting of an npm registry; the only one is delivery_mode"},
		{shape{registries.PyPI, registries.KindMirror}, "is not a setting of a pypi registry; the only one is delivery_mode"},
		{shape{registries.Maven, registries.KindMirror}, "is not a setting of a maven registry; the only one is delivery_mode"},
	}
	for _, tc := range cases {
		t.Run(tc.String(), func(t *testing.T) {
			se, ok := isSettingsError(registries.ValidateSettings(tc.ecosystem, tc.kind, map[string]any{"anything": 1}))
			if !ok || se.Message != tc.want {
				t.Fatalf("err = %v, want message %q", se, tc.want)
			}
		})
	}
}

// tableOnlyShapes are the shapes no validator of their own looks at the keys
// of: the table's answer is the only one.
var tableOnlyShapes = []shape{
	{registries.NPM, registries.KindMirror}, {registries.PyPI, registries.KindMirror}, {registries.Maven, registries.KindMirror},
	{registries.NuGet, registries.KindMirror}, {registries.NuGet, registries.KindHosted},
	{registries.Go, registries.KindMirror}, {registries.Go, registries.KindHosted},
	{registries.Cargo, registries.KindMirror}, {registries.Cargo, registries.KindHosted},
	{registries.RubyGems, registries.KindMirror}, {registries.RubyGems, registries.KindHosted},
	{registries.Composer, registries.KindMirror}, {registries.Composer, registries.KindHosted},
}

// With two bad keys the table reports the smallest, whatever the map's order.
func TestValidateSettings_UnknownKeyReportsTheSmallest(t *testing.T) {
	for _, s := range tableOnlyShapes {
		t.Run(s.String(), func(t *testing.T) {
			for range 20 {
				se, ok := isSettingsError(registries.ValidateSettings(s.ecosystem, s.kind, map[string]any{"zeta": 1, "alpha": 2, "mike": 3}))
				if !ok || se.Key != "alpha" {
					t.Fatalf("err = %v, want a *SettingsError for alpha", se)
				}
			}
		})
	}
}

// A key an ecosystem has only for the other kind of registry is refused with
// the kind it applies to.
func TestValidateSettings_KeyOfTheOtherKind(t *testing.T) {
	cases := []struct {
		shape
		key  string
		want string
	}{
		{shape{registries.NPM, registries.KindMirror}, "attestations", "applies to hosted registries only"},
		{shape{registries.Maven, registries.KindMirror}, "version_policy", "applies to hosted registries only"},
		{shape{registries.Terraform, registries.KindHosted}, "module_passthrough", "applies to mirror registries only"},
		{shape{registries.Docker, registries.KindHosted}, "blob_fetch_mode", "applies to mirror registries only"},
		{shape{registries.Apk, registries.KindHosted}, "branches", ""},
	}
	for _, tc := range cases {
		t.Run(tc.String()+"/"+tc.key, func(t *testing.T) {
			se, ok := isSettingsError(registries.ValidateSettings(tc.ecosystem, tc.kind, map[string]any{tc.key: validValue(tc.shape, tc.key)}))
			if !ok || se.Key != tc.key {
				t.Fatalf("err = %v, want a *SettingsError for %q", se, tc.key)
			}
			if tc.want != "" && se.Message != tc.want {
				t.Fatalf("message = %q, want %q", se.Message, tc.want)
			}
		})
	}
}

// An ecosystem the package does not know is not a settings error: it is a bug,
// not something a request can fix.
func TestValidateSettings_UnknownEcosystemStaysAnError(t *testing.T) {
	for _, settings := range []map[string]any{nil, {}, {"anything": 1}} {
		err := registries.ValidateSettings("nope", registries.KindMirror, settings)
		if err == nil {
			t.Fatalf("settings %v: accepted", settings)
		}
		if _, ok := isSettingsError(err); ok {
			t.Fatalf("settings %v: err = %v, want an error that is not a *SettingsError", settings, err)
		}
	}
}
