package reservations

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/registries"
)

type fakeProber struct {
	res   ProbeResult
	err   error
	calls int
}

func (f *fakeProber) Probe(context.Context, string, string, ecosystem.Ecosystem, string) (ProbeResult, error) {
	f.calls++
	return f.res, f.err
}

type memOverrides struct {
	OverrideStore
	names map[string]bool
}

func (m *memOverrides) Get(_ context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string) (Override, bool, error) {
	return Override{}, m.names[tenantID+"|"+string(ecosystem)+"|"+name], nil
}

func newGuardrail(p Prober) (*Guardrail, *memEverHosted, *memOverrides) {
	eh, ov := &memEverHosted{}, &memOverrides{names: map[string]bool{}}
	return &Guardrail{Probers: map[ecosystem.Ecosystem]Prober{registries.NPM: p}, Overrides: ov, EverHosted: eh}, eh, ov
}

func TestGuardrail_CheckName(t *testing.T) {
	mirror := MirrorRef{ID: "m1", Slug: "npmjs"}
	ctx := context.Background()

	tests := []struct {
		name         string
		res          ProbeResult
		probeErr     error
		hosted       bool
		overridden   bool
		ecosystem    ecosystem.Ecosystem
		wantRefused  bool
		wantProbed   bool
		wantWarning  WarningKind
		wantReasonIn string
		wantErr      bool
	}{
		{name: "public refuses", res: ProbeResult{Outcome: ProbePublic, Found: []MirrorRef{mirror}}, wantRefused: true, wantProbed: true, wantReasonIn: "mirror npmjs serves it"},
		{name: "public from cache refuses", res: ProbeResult{Outcome: ProbePublic, Found: []MirrorRef{mirror}, FromCache: true}, wantRefused: true, wantProbed: true, wantReasonIn: "its cache holds a record"},
		{name: "not public proceeds", res: ProbeResult{Outcome: ProbeNotPublic}, wantProbed: true},
		{name: "unavailable fails open with a warning", res: ProbeResult{Outcome: ProbeUnavailable, Failed: []MirrorRef{mirror}}, wantProbed: true, wantWarning: WarnProbeUnavailable},
		{name: "ever hosted names are not probed", res: ProbeResult{Outcome: ProbePublic, Found: []MirrorRef{mirror}}, hosted: true},
		{name: "overridden names are not probed", res: ProbeResult{Outcome: ProbePublic, Found: []MirrorRef{mirror}}, overridden: true},
		{name: "an ecosystem without a prober is not checked", res: ProbeResult{Outcome: ProbePublic}, ecosystem: registries.PyPI},
		{name: "a probe error is an error", probeErr: errors.New("db down"), wantProbed: true, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &fakeProber{res: tt.res, err: tt.probeErr}
			g, eh, ov := newGuardrail(p)
			if tt.hosted {
				_, _, _ = eh.RecordPublish(ctx, "t1", registries.NPM, "left-pad", "r1")
			}
			if tt.overridden {
				ov.names["t1|npm|left-pad"] = true
			}
			ecosystem := tt.ecosystem
			if ecosystem == "" {
				ecosystem = registries.NPM
			}
			v, err := g.CheckName(ctx, "org", "t1", ecosystem, "Left-Pad")
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v", err)
			}
			if v.Refused != tt.wantRefused {
				t.Fatalf("Refused = %v, want %v (%+v)", v.Refused, tt.wantRefused, v)
			}
			if probed := p.calls > 0; probed != tt.wantProbed {
				t.Fatalf("probed = %v, want %v", probed, tt.wantProbed)
			}
			if tt.wantReasonIn != "" && !strings.Contains(v.Reason, tt.wantReasonIn) {
				t.Fatalf("reason = %q, want it to contain %q", v.Reason, tt.wantReasonIn)
			}
			if tt.wantRefused && (!strings.Contains(v.Reason, string(rbac.PermissionRegistriesAdmin)) || !strings.Contains(v.Reason, "shadow_public_override")) {
				t.Fatalf("a refusal must say a %s override is needed: %q", rbac.PermissionRegistriesAdmin, v.Reason)
			}
			if tt.wantWarning != "" {
				if len(v.Warnings) != 1 || v.Warnings[0].Kind != tt.wantWarning || v.Warnings[0].Name != "left-pad" || len(v.Warnings[0].MirrorRegistryIDs) != 1 {
					t.Fatalf("warnings = %+v", v.Warnings)
				}
			} else if len(v.Warnings) != 0 {
				t.Fatalf("unexpected warnings: %+v", v.Warnings)
			}
		})
	}
}

func TestGuardrail_CheckReservation(t *testing.T) {
	ctx := context.Background()
	public := ProbeResult{Outcome: ProbePublic, Found: []MirrorRef{{ID: "m1", Slug: "npmjs"}}}

	t.Run("an exact name is probed like a publish", func(t *testing.T) {
		p := &fakeProber{res: public}
		g, _, _ := newGuardrail(p)
		v, err := g.CheckReservation(ctx, "org", "t1", registries.NPM, "left-pad")
		if err != nil || !v.Refused || p.calls != 1 {
			t.Fatalf("verdict = %+v, err = %v, probes = %d", v, err, p.calls)
		}
	})
	for _, pattern := range []string{"@acme", "acme-*"} {
		t.Run(pattern+" only warns and is never probed", func(t *testing.T) {
			p := &fakeProber{res: public}
			g, _, _ := newGuardrail(p)
			v, err := g.CheckReservation(ctx, "org", "t1", registries.NPM, pattern)
			if err != nil || v.Refused || p.calls != 0 {
				t.Fatalf("verdict = %+v, err = %v, probes = %d", v, err, p.calls)
			}
			if len(v.Warnings) != 1 || v.Warnings[0].Kind != WarnPublicPrefix || v.Warnings[0].Name != pattern {
				t.Fatalf("warnings = %+v", v.Warnings)
			}
		})
	}
	t.Run("a scoped exact name is probed", func(t *testing.T) {
		p := &fakeProber{res: ProbeResult{Outcome: ProbeNotPublic}}
		g, _, _ := newGuardrail(p)
		if v, err := g.CheckReservation(ctx, "org", "t1", registries.NPM, "@acme/widget"); err != nil || v.Refused || p.calls != 1 {
			t.Fatalf("verdict = %+v, err = %v, probes = %d", v, err, p.calls)
		}
	})
}

func TestIsExactName(t *testing.T) {
	for pattern, want := range map[string]bool{
		"left-pad": true, "@acme/widget": true,
		"@acme": false, "acme-*": false, "acme-*-x": false,
	} {
		if got := IsExactName(registries.NPM, pattern); got != want {
			t.Errorf("IsExactName(npm, %q) = %v, want %v", pattern, got, want)
		}
	}
	if IsExactName(registries.NPM, "") || IsExactName("nope", "x") {
		t.Error("an invalid pattern is not an exact name")
	}
	// A vendor or a namespace has no wildcard but still names many packages.
	if IsExactName(registries.Composer, "acme") || IsExactName(registries.Terraform, "acme") {
		t.Error("a Composer vendor and a Terraform namespace are not exact names")
	}
}

// A Composer vendor reservation is never probed as if it were a package name:
// it only warns that every package of the vendor is refused by the mirrors.
func TestGuardrail_CheckReservation_ComposerVendorOnlyWarns(t *testing.T) {
	p := &fakeProber{res: ProbeResult{Outcome: ProbePublic, Found: []MirrorRef{{ID: "m1", Slug: "packagist"}}}}
	g, _, _ := newGuardrail(p)
	g.Probers[registries.Composer] = p
	v, err := g.CheckReservation(context.Background(), "org", "t1", registries.Composer, "acme")
	if err != nil || v.Refused || p.calls != 0 {
		t.Fatalf("verdict = %+v, err = %v, probes = %d", v, err, p.calls)
	}
	if len(v.Warnings) != 1 || v.Warnings[0].Kind != WarnPublicPrefix {
		t.Fatalf("warnings = %+v", v.Warnings)
	}
}

func TestNameKey_Composer(t *testing.T) {
	if key, err := NameKey(registries.Composer, " Acme/Widget "); err != nil || key != "acme/widget" {
		t.Fatalf("NameKey = %q, %v", key, err)
	}
	for _, bad := range []string{"acme", "acme/", "/widget", "acme/a/b"} {
		if _, err := NameKey(registries.Composer, bad); !errors.Is(err, ErrInvalidName) {
			t.Errorf("NameKey(%q) = %v, want ErrInvalidName", bad, err)
		}
	}
}

func TestPurgeCheckers_RouteByEcosystem(t *testing.T) {
	m := PurgeCheckers{registries.NPM: stubPurge(true)}
	if ok, err := m.AllVersionsPurged(context.Background(), "t1", registries.NPM, "x"); err != nil || !ok {
		t.Fatalf("npm = %v, %v", ok, err)
	}
	if ok, err := m.AllVersionsPurged(context.Background(), "t1", registries.PyPI, "x"); err != nil || ok {
		t.Fatalf("an ecosystem without a checker must report not purged: %v, %v", ok, err)
	}
}

type stubPurge bool

func (s stubPurge) AllVersionsPurged(context.Context, string, ecosystem.Ecosystem, string) (bool, error) {
	return bool(s), nil
}

func TestGuardrail_MissingProbers(t *testing.T) {
	tests := []struct {
		name string
		g    *Guardrail
		want []ecosystem.Ecosystem
		out  []string
	}{
		{"all present", &Guardrail{Probers: map[ecosystem.Ecosystem]Prober{registries.NPM: NoProbe{}, registries.PyPI: NoProbe{}}},
			[]ecosystem.Ecosystem{registries.NPM, registries.PyPI}, nil},
		{"one missing", &Guardrail{Probers: map[ecosystem.Ecosystem]Prober{registries.NPM: NoProbe{}}},
			[]ecosystem.Ecosystem{registries.NPM, registries.PyPI}, []string{"pypi"}},
		{"sorted whatever the order wanted", &Guardrail{Probers: map[ecosystem.Ecosystem]Prober{}},
			[]ecosystem.Ecosystem{registries.RubyGems, registries.Apk, registries.Go}, []string{"apk", "go", "rubygems"}},
		{"a nil entry is missing, as CheckName skips it", &Guardrail{Probers: map[ecosystem.Ecosystem]Prober{registries.NPM: nil}},
			[]ecosystem.Ecosystem{registries.NPM}, []string{"npm"}},
		{"a nil map is missing everything", &Guardrail{},
			[]ecosystem.Ecosystem{registries.Go}, []string{"go"}},
		{"a nil guardrail is missing everything", nil,
			[]ecosystem.Ecosystem{registries.Go}, []string{"go"}},
		{"nothing wanted", &Guardrail{}, nil, nil},
		{"an extra prober is fine", &Guardrail{Probers: map[ecosystem.Ecosystem]Prober{registries.NPM: NoProbe{}, registries.Go: NoProbe{}}},
			[]ecosystem.Ecosystem{registries.NPM}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.g.MissingProbers(tt.want); !slices.Equal(got, tt.out) {
				t.Errorf("MissingProbers(%v) = %v, want %v", tt.want, got, tt.out)
			}
		})
	}
}

// The check must agree with the guardrail: an ecosystem it reports missing is
// the one CheckName lets through unprobed.
func TestGuardrail_MissingProbersMatchesWhatCheckNameSkips(t *testing.T) {
	g := &Guardrail{Probers: map[ecosystem.Ecosystem]Prober{}}
	if got := g.MissingProbers([]ecosystem.Ecosystem{registries.NPM}); !slices.Equal(got, []string{"npm"}) {
		t.Fatalf("MissingProbers = %v, want [npm]", got)
	}
	v, err := g.CheckName(context.Background(), "o", "t", registries.NPM, "left-pad")
	if err != nil || v.Refused || len(v.Warnings) != 0 {
		t.Fatalf("CheckName with no prober = %+v, %v; want the silent skip", v, err)
	}
}
