package authtest_test

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/auth/authtest"
)

func TestTokenStore_VerifyToken(t *testing.T) {
	admin := auth.Principal{TenantID: "t1", UserID: "u-admin"}
	tests := []struct {
		name  string
		store *authtest.TokenStore
		token string
		want  auth.Principal
		err   error
	}{
		{"registered", authtest.NewTokenStore(map[string]auth.Principal{"tok": admin}), "tok", admin, nil},
		{"unknown", authtest.NewTokenStore(map[string]auth.Principal{"tok": admin}), "other", auth.Principal{}, auth.ErrInvalidToken},
		{"empty token", authtest.NewTokenStore(map[string]auth.Principal{"tok": admin}), "", auth.Principal{}, auth.ErrInvalidToken},
		{"nil map", authtest.NewTokenStore(nil), "tok", auth.Principal{}, auth.ErrInvalidToken},
		{"zero value", &authtest.TokenStore{}, "tok", auth.Principal{}, auth.ErrInvalidToken},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.store.VerifyToken(context.Background(), tc.token)
			if !errors.Is(err, tc.err) || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("VerifyToken(%q) = %+v, %v; want %+v, %v", tc.token, got, err, tc.want, tc.err)
			}
		})
	}
}

func TestNewTokenStore_CopiesItsInput(t *testing.T) {
	in := map[string]auth.Principal{"tok": {TenantID: "t1"}}
	s := authtest.NewTokenStore(in)
	in["tok"] = auth.Principal{TenantID: "changed"}
	in["late"] = auth.Principal{}
	if p, err := s.VerifyToken(context.Background(), "tok"); err != nil || p.TenantID != "t1" {
		t.Fatalf("VerifyToken(tok) = %+v, %v; want the principal as registered", p, err)
	}
	if _, err := s.VerifyToken(context.Background(), "late"); !errors.Is(err, auth.ErrInvalidToken) {
		t.Fatalf("VerifyToken(late) err = %v, want ErrInvalidToken", err)
	}
}

func TestTokenStore_SetAndPrincipals(t *testing.T) {
	s := &authtest.TokenStore{}
	s.Set("a", auth.Principal{TenantID: "t1"})
	s.Set("b", auth.Principal{TenantID: "t1"})
	snap := s.Principals()
	delete(snap, "a")
	for token, p := range s.Principals() {
		p.TenantID = "t2"
		s.Set(token, p)
	}
	for _, token := range []string{"a", "b"} {
		if p, err := s.VerifyToken(context.Background(), token); err != nil || p.TenantID != "t2" {
			t.Fatalf("VerifyToken(%s) = %+v, %v; want tenant t2", token, p, err)
		}
	}
}

func TestTokenStore_OtherMethodsAreInert(t *testing.T) {
	s := authtest.NewTokenStore(nil)
	ctx := context.Background()
	if tok, err := s.CreateToken(ctx, "t", "n", "admin", "u"); err != nil || !reflect.DeepEqual(tok, auth.Token{}) {
		t.Fatalf("CreateToken = %+v, %v", tok, err)
	}
	if err := s.RevokeToken(ctx, "t", "id"); err != nil {
		t.Fatalf("RevokeToken = %v", err)
	}
	if page, err := s.ListTokens(ctx, "t", auth.TokenListFilter{}); err != nil || len(page.Records) != 0 {
		t.Fatalf("ListTokens = %+v, %v", page, err)
	}
	if m, err := s.LastUsedForUsers(ctx, "t", []string{"u"}); err != nil || len(m) != 0 {
		t.Fatalf("LastUsedForUsers = %v, %v", m, err)
	}
}

func TestTokenStore_ConcurrentUse(t *testing.T) {
	s := authtest.NewTokenStore(map[string]auth.Principal{"tok": {}})
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(2)
		go func() { defer wg.Done(); _, _ = s.VerifyToken(context.Background(), "tok") }()
		go func() { defer wg.Done(); s.Set("tok", auth.Principal{TenantID: "t"}) }()
	}
	wg.Wait()
}
