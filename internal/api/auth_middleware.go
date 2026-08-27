package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/therealgambo/cachegate/internal/auth"
)

type principalKey struct{}

// withAuth wraps h, requiring a valid API token (bearer or HTTP Basic
// password — see the architecture doc) and attaching the resolved
// auth.Principal to the request context.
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

// principalFrom returns the auth.Principal attached by withAuth. Panics if
// called outside a withAuth-wrapped handler.
func principalFrom(r *http.Request) auth.Principal {
	return r.Context().Value(principalKey{}).(auth.Principal)
}
