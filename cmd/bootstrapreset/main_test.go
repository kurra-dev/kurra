package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
)

type listRevokeStore struct {
	auth.TokenStore
	tokens  []auth.Token
	revoked []string
}

func (s *listRevokeStore) ListTokens(context.Context, string, auth.TokenListFilter) (auth.TokenPage, error) {
	return auth.TokenPage{Records: s.tokens}, nil
}

func (s *listRevokeStore) RevokeToken(_ context.Context, _ string, id string) error {
	s.revoked = append(s.revoked, id)
	return nil
}

func TestRevokeLiveBootstrapToken(t *testing.T) {
	store := &listRevokeStore{tokens: []auth.Token{
		{ID: "user-token", Name: auth.BootstrapTokenName, CreatedBy: "u1"},
		{ID: "boot", Name: auth.BootstrapTokenName},
	}}
	got, found, err := revokeLiveBootstrapToken(context.Background(), store, "t1")
	if err != nil || !found || got.ID != "boot" {
		t.Fatalf("got %+v, %v, %v; want the bootstrap token", got, found, err)
	}
	if len(store.revoked) != 1 || store.revoked[0] != "boot" {
		t.Errorf("revoked %v, want [boot]", store.revoked)
	}

	_, found, err = revokeLiveBootstrapToken(context.Background(), &listRevokeStore{}, "t1")
	if err != nil || found {
		t.Errorf("no bootstrap token: found %v, err %v; want neither", found, err)
	}
}

func TestRevokedNotice(t *testing.T) {
	created := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	used := created.Add(time.Hour)

	for name, tc := range map[string]struct {
		token auth.Token
		want  []string
	}{
		"used":   {auth.Token{ID: "a", CreatedAt: created, LastUsedAt: &used}, []string{"id a", "created 2026-12-29T10:00:00Z", "last used 2026-12-29T11:00:00Z", "now gets 401"}},
		"unused": {auth.Token{ID: "b", CreatedAt: created}, []string{"never used", "now gets 401"}},
	} {
		got := revokedNotice(tc.token)
		for _, w := range tc.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: %q lacks %q", name, got, w)
			}
		}
	}
}
