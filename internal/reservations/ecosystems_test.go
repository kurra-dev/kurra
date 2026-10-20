package reservations

import (
	"context"
	"testing"
)

// A finder handed no scope searches the narrow one.
func TestNameScope_ZeroValueIsTenantScope(t *testing.T) {
	var s NameScope
	if s != ScopeTenant || s.OrgWide() {
		t.Fatalf("zero NameScope = %d, OrgWide %v; want the tenant scope", s, s.OrgWide())
	}
	if !ScopeOrganization.OrgWide() {
		t.Fatal("ScopeOrganization must be organization-wide")
	}
}

type scopeRecordingFinder struct{ got *NameScope }

func (f scopeRecordingFinder) FindHostedName(_ context.Context, scope NameScope, _ string, _ []string, _ string) (HostedName, bool, error) {
	*f.got = scope
	return HostedName{}, false, nil
}

func TestHostedNameFinders_FindForPatternPassesTheScope(t *testing.T) {
	var got NameScope = -1
	finders := HostedNameFinders{"pypi": scopeRecordingFinder{&got}}
	for _, scope := range []NameScope{ScopeTenant, ScopeOrganization} {
		if _, _, err := finders.FindForPattern(context.Background(), scope, "t1", "pypi", "acme-*", ""); err != nil {
			t.Fatal(err)
		}
		if got != scope {
			t.Fatalf("finder saw scope %d, want %d", got, scope)
		}
	}
}
