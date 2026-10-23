package app

import (
	"context"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
)

// stubHosted satisfies hostedHandler. It is a pointer type so a test can tell
// which handler a lookup was routed to.
type stubHosted struct {
	id         string
	ungoverned bool
}

func (s *stubHosted) Governed() bool { return !s.ungoverned }

func (*stubHosted) AllVersionsPurged(context.Context, string, ecosystem.Ecosystem, string) (bool, error) {
	return true, nil
}

func (*stubHosted) FindHostedName(context.Context, reservations.NameScope, string, []string, string) (reservations.HostedName, bool, error) {
	return reservations.HostedName{}, false, nil
}

// fullHostedRegistry has a handler for every ecosystem a registry can have.
func fullHostedRegistry() *hostedRegistry {
	r := newHostedRegistry()
	for _, eco := range ecosystem.All {
		r.add(eco, &stubHosted{id: string(eco)})
	}
	return r
}

// fullGuardrail has a prober for every ecosystem a registry can have.
func fullGuardrail() *reservations.Guardrail {
	probers := map[ecosystem.Ecosystem]reservations.Prober{}
	for _, eco := range ecosystem.All {
		probers[eco] = reservations.NoProbe{}
	}
	return &reservations.Guardrail{Probers: probers}
}

func TestHostedRegistry_AddRegistersBothLookups(t *testing.T) {
	r := newHostedRegistry()
	h := &stubHosted{id: "npm"}
	r.add(registries.NPM, h)
	if got := r.purge[registries.NPM]; got != reservations.PurgeChecker(h) {
		t.Errorf("purge[npm] = %v, want the added handler", got)
	}
	if got := r.names[registries.NPM]; got != reservations.HostedNameFinder(h) {
		t.Errorf("names[npm] = %v, want the added handler", got)
	}
	if ok, err := r.purge.AllVersionsPurged(context.Background(), "t", registries.NPM, "x"); err != nil || !ok {
		t.Errorf("AllVersionsPurged through the registry = %v, %v; want true, nil", ok, err)
	}
}

func TestHostedRegistry_AddPanics(t *testing.T) {
	tests := []struct {
		name string
		run  func(r *hostedRegistry)
		want string
	}{
		{"duplicate", func(r *hostedRegistry) {
			r.add(registries.Maven, &stubHosted{})
			r.add(registries.Maven, &stubHosted{})
		}, `"maven" added twice`},
		{"nil handler", func(r *hostedRegistry) { r.add(registries.Maven, nil) }, `nil hosted handler for ecosystem "maven"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer func() {
				msg, _ := recover().(string)
				if !strings.Contains(msg, tt.want) {
					t.Errorf("panic = %q, want it to contain %q", msg, tt.want)
				}
			}()
			tt.run(newHostedRegistry())
			t.Fatal("did not panic")
		})
	}
}

func TestHostedRegistry_Verify(t *testing.T) {
	tests := []struct {
		name    string
		added   []ecosystem.Ecosystem
		want    []ecosystem.Ecosystem
		wantErr string // empty: no error
	}{
		{"complete", []ecosystem.Ecosystem{registries.NPM, registries.PyPI}, []ecosystem.Ecosystem{registries.NPM, registries.PyPI}, ""},
		{"nothing wanted", nil, nil, ""},
		{"one missing", []ecosystem.Ecosystem{registries.NPM}, []ecosystem.Ecosystem{registries.NPM, registries.PyPI}, "hosted ecosystems not registered: pypi"},
		{"every missing is named, sorted", []ecosystem.Ecosystem{registries.NPM}, []ecosystem.Ecosystem{registries.RubyGems, registries.NPM, registries.Apk, registries.Go}, "hosted ecosystems not registered: apk, go, rubygems"},
		{"an extra added ecosystem is fine", []ecosystem.Ecosystem{registries.NPM, registries.Helm}, []ecosystem.Ecosystem{registries.NPM}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newHostedRegistry()
			for _, eco := range tt.added {
				r.add(eco, &stubHosted{})
			}
			err := r.verify(tt.want)
			switch {
			case tt.wantErr == "" && err != nil:
				t.Fatalf("verify = %v, want nil", err)
			case tt.wantErr != "" && (err == nil || err.Error() != tt.wantErr):
				t.Fatalf("verify = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

// An ecosystem present in only one of the two lookups is still missing.
func TestHostedRegistry_VerifyNeedsBothLookups(t *testing.T) {
	r := &hostedRegistry{
		purge: reservations.PurgeCheckers{registries.NPM: &stubHosted{}},
		names: reservations.HostedNameFinders{},
	}
	if err := r.verify([]ecosystem.Ecosystem{registries.NPM}); err == nil || !strings.Contains(err.Error(), "npm") {
		t.Fatalf("verify = %v, want an error naming npm", err)
	}
}

func TestHostedRegistryFlagsUngoverned(t *testing.T) {
	reg := newHostedRegistry()
	reg.add(registries.Cargo, &stubHosted{ungoverned: true})
	reg.add(registries.NPM, &stubHosted{})
	reg.add(registries.Apt, &stubHosted{ungoverned: true})
	got := reg.governanceProblem()
	if got != "hosted handlers built without governance: apt, cargo" {
		t.Fatalf("problem = %q", got)
	}
	if p := fullHostedRegistry().governanceProblem(); p != "" {
		t.Fatalf("problem = %q for a fully governed registry", p)
	}
}

func TestVerifyHosted(t *testing.T) {
	t.Run("complete", func(t *testing.T) {
		if err := verifyHosted(fullHostedRegistry(), fullGuardrail()); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("a handler is missing", func(t *testing.T) {
		r := fullHostedRegistry()
		delete(r.purge, registries.Helm)
		delete(r.names, registries.Helm)
		err := verifyHosted(r, fullGuardrail())
		if err == nil || !strings.Contains(err.Error(), "hosted ecosystems not registered: helm") {
			t.Fatalf("verifyHosted = %v, want it to name helm", err)
		}
		if strings.Contains(err.Error(), "prober") {
			t.Errorf("verifyHosted = %v, mentions probers though none is missing", err)
		}
	})
	t.Run("a prober is missing", func(t *testing.T) {
		g := fullGuardrail()
		delete(g.Probers, registries.Cargo)
		err := verifyHosted(fullHostedRegistry(), g)
		if err == nil || !strings.Contains(err.Error(), "no prober for: cargo") {
			t.Fatalf("verifyHosted = %v, want it to name cargo", err)
		}
	})
	t.Run("a handler without governance is reported", func(t *testing.T) {
		r := fullHostedRegistry()
		delete(r.purge, registries.RPM)
		delete(r.names, registries.RPM)
		r.add(registries.RPM, &stubHosted{ungoverned: true})
		err := verifyHosted(r, fullGuardrail())
		if err == nil || !strings.Contains(err.Error(), "hosted handlers built without governance: rpm") {
			t.Fatalf("verifyHosted = %v, want it to name rpm", err)
		}
	})
	t.Run("both are reported together", func(t *testing.T) {
		r := fullHostedRegistry()
		delete(r.purge, registries.Apt)
		g := fullGuardrail()
		delete(g.Probers, registries.Go)
		err := verifyHosted(r, g)
		if err == nil || !strings.Contains(err.Error(), "apt") || !strings.Contains(err.Error(), "no prober for: go") {
			t.Fatalf("verifyHosted = %v, want both apt and go named", err)
		}
	})
}
