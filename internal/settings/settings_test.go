package settings

import (
	"slices"
	"strings"
	"testing"
)

func problemKeys(ps []Problem) []string {
	var keys []string
	for _, p := range ps {
		keys = append(keys, p.Key)
	}
	slices.Sort(keys)
	return keys
}

func TestCheck_ValidSettingsPass(t *testing.T) {
	problems, unknown := Check(map[string]any{
		KeyAdvisoryBlockEnabled:       true,
		KeyAdvisoryBlockSeverity:      "high",
		KeyDisabledEcosystems:         []any{"npm", "pypi"},
		KeyFetchMode:                  "direct",
		KeyFetchModeOverrides:         map[string]any{"npm": "direct"},
		KeyRateLimitRPS:               100.0,
		KeyMinAgeDays:                 float64(7),
		KeyMinAgeUnknownAction:        "allow",
		KeySignaturePolicy:            "require",
		KeyGovernanceFailClosed:       true,
		KeyDeliveryMode:               "redirect",
		KeyAttestationPublishers:      []string{"github.com/acme/*"},
		KeyWorkloadIdentityTTLSeconds: 900,
	})
	if len(problems) != 0 || len(unknown) != 0 {
		t.Fatalf("problems = %v, unknown = %v", problems, unknown)
	}
}

// A null value removes a key, so it is never a type error.
func TestCheck_NullIsAlwaysAllowed(t *testing.T) {
	if problems, _ := Check(map[string]any{KeyAdvisoryBlockEnabled: nil, KeyFetchMode: nil}); len(problems) != 0 {
		t.Fatalf("problems = %v", problems)
	}
}

// A value of the wrong type is silently ignored by every reader, which is the
// failure this check exists to surface.
func TestCheck_WrongTypesAreProblems(t *testing.T) {
	problems, _ := Check(map[string]any{
		KeyAdvisoryBlockEnabled: "true",
		KeyRateLimitRPS:         "fast",
		KeyDisabledEcosystems:   "npm",
		KeyFetchModeOverrides:   []any{"npm"},
		KeyFetchMode:            7.0,
	})
	want := []string{KeyAdvisoryBlockEnabled, KeyDisabledEcosystems, KeyFetchMode, KeyFetchModeOverrides, KeyRateLimitRPS}
	if got := problemKeys(problems); !slices.Equal(got, want) {
		t.Fatalf("problem keys = %v, want %v", got, want)
	}
	for _, p := range problems {
		if p.Message == "" {
			t.Errorf("%s: empty message", p.Key)
		}
	}
}

func TestCheck_ListsMustHoldStrings(t *testing.T) {
	problems, _ := Check(map[string]any{KeyDisabledEcosystems: []any{"npm", 3.0}})
	if len(problems) != 1 || problems[0].Key != KeyDisabledEcosystems {
		t.Fatalf("problems = %v", problems)
	}
}

func TestCheck_EnumValuesAreChecked(t *testing.T) {
	problems, _ := Check(map[string]any{KeyFetchMode: "sideways", KeySignaturePolicy: "strict", KeyDeliveryMode: "proxy"})
	if got := problemKeys(problems); !slices.Equal(got, []string{KeyFetchMode, KeySignaturePolicy}) {
		t.Fatalf("problem keys = %v", got)
	}
	for _, p := range problems {
		if p.Key == KeyFetchMode && !strings.Contains(p.Message, "cache_first") {
			t.Errorf("the message should list the allowed values: %q", p.Message)
		}
	}
}

func TestCheck_AdvisoryImageSettings(t *testing.T) {
	for _, mode := range []string{"off", "report", "block"} {
		if problems, _ := Check(map[string]any{KeyAdvisoryImageMode: mode, KeyAdvisoryImageBlockUnknownSeverity: true}); len(problems) != 0 {
			t.Errorf("%s: problems = %v", mode, problems)
		}
	}
	problems, _ := Check(map[string]any{KeyAdvisoryImageMode: "warn", KeyAdvisoryImageBlockUnknownSeverity: "yes"})
	if got := problemKeys(problems); !slices.Equal(got, []string{KeyAdvisoryImageBlockUnknownSeverity, KeyAdvisoryImageMode}) {
		t.Errorf("problem keys = %v", got)
	}
	if IsOrgOnly(KeyAdvisoryImageMode) || IsOrgOnly(KeyAdvisoryImageBlockUnknownSeverity) {
		t.Error("a tenant may set its own image advisory settings")
	}
}

// direct is retired: it is still accepted, for ever, but no longer offered.
func TestCheck_RetiredFetchModeIsAcceptedButNotOffered(t *testing.T) {
	if problems, _ := Check(map[string]any{KeyFetchMode: "direct", KeyFetchModeOverrides: map[string]any{"npm": "direct"}}); len(problems) != 0 {
		t.Fatalf("problems = %v, want direct accepted", problems)
	}
	problems, _ := Check(map[string]any{KeyFetchMode: "sideways"})
	if len(problems) != 1 || strings.Contains(problems[0].Message, "direct") {
		t.Fatalf("problems = %v, want one that offers cache_first only", problems)
	}
	for _, d := range Definitions() {
		if d.Key == KeyFetchMode && slices.Contains(d.Enum, "direct") {
			t.Fatalf("fetch_mode offers %v, want direct left out", d.Enum)
		}
	}
}

func TestFloorExceptions_OrgOnlyEnum(t *testing.T) {
	if !IsOrgOnly(KeyFloorExceptions) {
		t.Fatal("floor_exceptions must be settable only by an organization")
	}
	for _, v := range []string{"forbid", "allow"} {
		if problems, _ := Check(map[string]any{KeyFloorExceptions: v}); len(problems) != 0 {
			t.Errorf("%q: problems %v", v, problems)
		}
	}
	for _, v := range []any{"require_org_approval", "sometimes", true} {
		if problems, _ := Check(map[string]any{KeyFloorExceptions: v}); len(problems) != 1 {
			t.Errorf("%v: problems %v, want one", v, problems)
		}
	}
}

func TestMinAgeFirstSeen_OrgOnlyEnum(t *testing.T) {
	if !IsOrgOnly(KeyMinAgeFirstSeen) {
		t.Fatal("min_age_first_seen must be settable only by an organization")
	}
	for _, v := range []string{"enforce", "off"} {
		if problems, _ := Check(map[string]any{KeyMinAgeFirstSeen: v}); len(problems) != 0 {
			t.Errorf("%q: problems %v", v, problems)
		}
	}
	for _, v := range []any{"strict", "on", true} {
		if problems, _ := Check(map[string]any{KeyMinAgeFirstSeen: v}); len(problems) != 1 {
			t.Errorf("%v: problems %v, want one", v, problems)
		}
	}
}

// A key one or two edits from a known one is a typo: the setting would be
// stored and never read.
func TestCheck_ANearMissOfAKnownKeyIsATypo(t *testing.T) {
	problems, unknown := Check(map[string]any{
		"advisory_block_enable":  true,
		"disabled_ecosytems":     []any{"npm"},
		"governance_fail_closd":  true,
		"min_age_day":            3.0,
		"session_idle_timeout_m": 5.0, // too far from any key to call a typo
	})
	if got := problemKeys(problems); len(got) != 4 {
		t.Fatalf("typos = %v, want the four near misses", got)
	}
	for _, p := range problems {
		if !strings.Contains(p.Message, "did you mean") {
			t.Errorf("%s: %q does not suggest the key", p.Key, p.Message)
		}
	}
	if !slices.Equal(unknown, []string{"session_idle_timeout_m"}) {
		t.Fatalf("unknown = %v", unknown)
	}
}

func TestCheck_ASuggestionNamesTheRightKey(t *testing.T) {
	problems, _ := Check(map[string]any{"advisory_block_enable": true})
	if len(problems) != 1 || !strings.Contains(problems[0].Message, KeyAdvisoryBlockEnabled) {
		t.Fatalf("problems = %v", problems)
	}
}

// A key that is nowhere near a known one is accepted and reported, so a deployment
// that stores its own keys is not broken.
func TestCheck_FarUnknownKeysAreAcceptedAndReported(t *testing.T) {
	problems, unknown := Check(map[string]any{"company_wide_note": "x", "zzz": 1.0})
	if len(problems) != 0 {
		t.Fatalf("problems = %v", problems)
	}
	if !slices.Equal(unknown, []string{"company_wide_note", "zzz"}) {
		t.Fatalf("unknown = %v, want sorted", unknown)
	}
}

func TestKnownKeysAreUniqueAndDocumented(t *testing.T) {
	seen := map[string]bool{}
	for _, d := range Definitions() {
		if seen[d.Key] {
			t.Errorf("%s is defined twice", d.Key)
		}
		seen[d.Key] = true
		if d.Doc == "" {
			t.Errorf("%s has no description", d.Key)
		}
		if d.Kind == KindEnum && len(d.Enum) == 0 {
			t.Errorf("%s is an enum with no values", d.Key)
		}
	}
	if len(seen) < 20 {
		t.Fatalf("only %d keys defined", len(seen))
	}
}

func TestAccessors(t *testing.T) {
	m := map[string]any{
		"b": true, "s": "x", "n": 3.0, "i": 4, "l": []any{"a", "b"}, "sl": []string{"c"}, "bad": "no",
	}
	if !Bool(m, "b") || Bool(m, "bad") || Bool(m, "missing") {
		t.Error("Bool")
	}
	if String(m, "s") != "x" || String(m, "n") != "" {
		t.Error("String")
	}
	if n, ok := Number(m, "n"); !ok || n != 3 {
		t.Error("Number float")
	}
	if n, ok := Number(m, "i"); !ok || n != 4 {
		t.Error("Number int")
	}
	if _, ok := Number(m, "bad"); ok {
		t.Error("Number of a string")
	}
	if !slices.Equal(StringList(m, "l"), []string{"a", "b"}) || !slices.Equal(StringList(m, "sl"), []string{"c"}) {
		t.Error("StringList")
	}
	if StringList(m, "bad") != nil {
		t.Error("StringList of a string")
	}
}

// A list read from stored JSON holds plain strings. One that holds any other
// type, even a named string type, is not a string list at all: the whole list
// reads as empty, so a caller building settings by hand converts each value.
func TestStringList_AnyListNeedsPlainStrings(t *testing.T) {
	type name string
	for _, tt := range []struct {
		desc string
		v    any
		want []string
	}{
		{"plain strings", []any{"npm", "pypi"}, []string{"npm", "pypi"}},
		{"a named string type", []any{name("npm")}, nil},
		{"a named string type after a plain one", []any{"pypi", name("npm")}, nil},
		{"a string slice", []string{"npm"}, []string{"npm"}},
		{"a named string slice", []name{"npm"}, nil},
	} {
		t.Run(tt.desc, func(t *testing.T) {
			got := StringList(map[string]any{"k": tt.v}, "k")
			if !slices.Equal(got, tt.want) {
				t.Errorf("StringList = %v, want %v", got, tt.want)
			}
		})
	}
}
