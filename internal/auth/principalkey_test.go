package auth

import (
	"context"
	"testing"
)

func TestPrincipalKey(t *testing.T) {
	ctx := WithClientAddress(context.Background(), "203.0.113.7")
	cases := []struct {
		name string
		ctx  context.Context
		p    Principal
		want string
	}{
		{"a user", ctx, Principal{UserID: "u1", TokenID: "tok"}, "u1"},
		// Every token a workload identity mints is the one service principal.
		{"a service principal's token", ctx, Principal{ServicePrincipalID: "ci", TokenID: "job-1"}, ServicePrincipalActorPrefix + "ci"},
		{"another of its tokens", ctx, Principal{ServicePrincipalID: "ci", TokenID: "job-2"}, ServicePrincipalActorPrefix + "ci"},
		{"a token alone", ctx, Principal{TokenID: "tok"}, "token:tok"},
		{"nobody, from a client", ctx, Principal{TenantID: "t1"}, "client:203.0.113.7"},
		{"nobody, no client", context.Background(), Principal{TenantID: "t1"}, ""},
	}
	for _, tc := range cases {
		if got := PrincipalKey(tc.ctx, tc.p); got != tc.want {
			t.Errorf("%s: PrincipalKey = %q, want %q", tc.name, got, tc.want)
		}
	}
}
