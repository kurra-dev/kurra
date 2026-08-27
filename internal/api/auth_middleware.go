package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/therealgambo/cachegate/internal/auth"
)

type principalKey struct{}

// withAuth wraps h, requiring a valid API token and attaching the resolved
// auth.Principal to the request context. Accepts the token either as a
// bearer token ("Authorization: Bearer <token>", what CI/CD tooling and
// npm's _authToken use) or as the password in HTTP Basic auth (what pip's
// user:token@host index-url syntax sends — pip has no native bearer-token
// support). There is no session/cookie-based login in this milestone (see
// the product scope doc).
func withAuth(tokens auth.TokenStore, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := bearerOrBasicToken(r)
		if !ok || token == "" {
			http.Error(w, "missing or malformed Authorization header", http.StatusUnauthorized)
			return
		}

		principal, err := tokens.VerifyToken(r.Context(), token)
		if err != nil {
			http.Error(w, "invalid or revoked token", http.StatusUnauthorized)
			return
		}

		ctx := context.WithValue(r.Context(), principalKey{}, principal)
		h(w, r.WithContext(ctx))
	}
}

// bearerOrBasicToken extracts an API token from either auth scheme.
func bearerOrBasicToken(r *http.Request) (string, bool) {
	if token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		return token, true
	}
	if _, password, ok := r.BasicAuth(); ok {
		return password, true
	}
	return "", false
}

// principalFrom returns the auth.Principal attached by withAuth. It's only
// ever called from within a withAuth-wrapped handler, so a missing value
// here is a programmer error, not a runtime condition to handle gracefully.
func principalFrom(r *http.Request) auth.Principal {
	return r.Context().Value(principalKey{}).(auth.Principal)
}
