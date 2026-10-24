package rbac

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

type fakeSource struct {
	roles    map[string]map[string]struct{}
	err      error
	calls    int
	sysRoles map[string]Role
	sysErr   error
}

func (f *fakeSource) PermissionsForRole(_ context.Context, roleID string) (map[string]struct{}, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	// An unknown role has no permissions and is not an error, like the
	// Postgres store.
	return f.roles[roleID], nil
}

func (f *fakeSource) GetSystemRoleByName(_ context.Context, name string) (Role, error) {
	if f.sysErr != nil {
		return Role{}, f.sysErr
	}
	r, ok := f.sysRoles[name]
	if !ok {
		return Role{}, ErrNotFound
	}
	return r, nil
}

func set(keys ...string) map[string]struct{} {
	m := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		m[k] = struct{}{}
	}
	return m
}

func TestMissingFrom(t *testing.T) {
	src := &fakeSource{roles: map[string]map[string]struct{}{
		"r":     set("c:x", "a:x", "b:x"),
		"empty": set(),
	}}
	ctx := context.Background()

	tests := []struct {
		name  string
		held  map[string]struct{}
		admin bool
		role  string
		want  []string
	}{
		{"superset holds all", set("a:x", "b:x", "c:x", "d:x"), false, "r", nil},
		{"exact holds all", set("a:x", "b:x", "c:x"), false, "r", nil},
		{"subset reports the rest sorted", set("b:x"), false, "r", []string{"a:x", "c:x"}},
		{"nothing held reports all sorted", nil, false, "r", []string{"a:x", "b:x", "c:x"}},
		{"admin is exempt", nil, true, "r", nil},
		{"role without permissions", nil, false, "empty", nil},
		{"unknown role is not an error", set("a:x"), false, "gone", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := MissingFrom(ctx, src, tc.held, tc.admin, tc.role)
			if err != nil {
				t.Fatalf("err = %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("missing = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestMissingFrom_AdminDoesNotReadTheRole(t *testing.T) {
	src := &fakeSource{err: errors.New("boom")}
	got, err := MissingFrom(context.Background(), src, nil, true, "r")
	if err != nil || got != nil {
		t.Fatalf("got %v, %v; want nil, nil", got, err)
	}
	if src.calls != 0 {
		t.Fatalf("PermissionsForRole called %d times for an admin", src.calls)
	}
}

func TestMissingFrom_PropagatesStoreError(t *testing.T) {
	boom := errors.New("boom")
	src := &fakeSource{err: boom}
	got, err := MissingFrom(context.Background(), src, set("a:x"), false, "r")
	if !errors.Is(err, boom) || got != nil {
		t.Fatalf("got %v, %v; want nil, boom", got, err)
	}
}

func TestHoldsSystemRole(t *testing.T) {
	boom := errors.New("boom")
	src := &fakeSource{sysRoles: map[string]Role{"admin": {ID: "id-admin", Name: "admin"}}}
	ctx := context.Background()

	tests := []struct {
		name   string
		src    *fakeSource
		sys    string
		roleID string
		want   bool
		err    error
	}{
		{"the role itself", src, "admin", "id-admin", true, nil},
		{"another role", src, "admin", "id-other", false, nil},
		{"empty role id", src, "admin", "", false, nil},
		{"name is not a system role", src, "nope", "id-admin", false, nil},
		{"lookup error", &fakeSource{sysErr: boom}, "admin", "id-admin", false, boom},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := HoldsSystemRole(ctx, tc.src, tc.sys, tc.roleID)
			if !errors.Is(err, tc.err) || got != tc.want {
				t.Fatalf("got %v, %v; want %v, %v", got, err, tc.want, tc.err)
			}
		})
	}
}
