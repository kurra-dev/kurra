package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/therealgambo/cachegate/internal/auth"
)

type principalKey struct{}

// tokenExtractor pulls a bearer token's plaintext out of a request. Each
// ecosystem file (npm.go, pypi.go, nuget.go) picks the scheme its own real
// tooling actually sends and defines its own with*Auth wrapper around
// withToken — there's no single "withAuth" every ecosystem shares, so a
// scheme change for one can't silently reach the others. See
// the architecture doc.
type tokenExtractor func(r *http.Request) (string, bool)

// withToken wraps h, requiring a token extract can find and verify, and
// attaching the resulting auth.Principal to the request context.
func withToken(tokens auth.TokenStore, extract tokenExtractor, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := extract(r)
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

// bearerToken extracts a token from "Authorization: Bearer <token>" — what
// npm's _authToken and CI/CD tooling generally send.
func bearerToken(r *http.Request) (string, bool) {
	return strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
}

// basicPasswordToken extracts a token from the password field of HTTP
// Basic auth — what pip's user:token@host index-url syntax sends; pip has
// no native bearer support.
func basicPasswordToken(r *http.Request) (string, bool) {
	_, password, ok := r.BasicAuth()
	return password, ok
}

// withAdminAuth requires a bearer token for cachegate's own admin API —
// not an ecosystem convention, so it's not any ecosystem's concern.
func withAdminAuth(tokens auth.TokenStore, h http.HandlerFunc) http.HandlerFunc {
	return withToken(tokens, bearerToken, h)
}

// principalFrom returns the auth.Principal attached by a with*Auth
// wrapper. Panics if called outside one.
func principalFrom(r *http.Request) auth.Principal {
	return r.Context().Value(principalKey{}).(auth.Principal)
}
