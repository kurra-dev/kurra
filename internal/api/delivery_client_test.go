package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// npmClientRig is the npm mirror of the parity table, sending userAgent.
func npmClientRig(userAgent string) func(t *testing.T) *deliveryRig {
	return func(t *testing.T) *deliveryRig {
		env := newNpmMirrorEnv(t)
		return &deliveryRig{
			deps: &env.deps,
			do: func(method, path string) *httptest.ResponseRecorder {
				req := httptest.NewRequest(method, "/npm/mirror-a"+path, nil)
				req.Header.Set("Authorization", "Bearer kurra_test")
				req.Header.Set("User-Agent", userAgent)
				rec := httptest.NewRecorder()
				NewRouter(env.deps).ServeHTTP(rec, req)
				return rec
			},
			artifact: "/lodash/-/lodash-1.0.0.tgz",
			body:     "bytes-from-a",
		}
	}
}

// A registry in redirect mode still streams to a client that would send its
// kurra token to storage (Yarn 1), metered as served bytes, and redirects
// every other npm client.
func TestDelivery_ClientExceptions(t *testing.T) {
	cases := []struct {
		userAgent string
		redirect  bool
	}{
		{"npm/10.8.2 node/v20.18.0 linux x64 workspaces/false", true},
		{"npm/11.4.2 node/v24.0.0 linux x64 workspaces/false", true},
		{"pnpm/9.15.0 npm/? node/v24.0.0 linux x64", true},
		{"yarn/4.5.3 npm/? node/v24.0.0 linux x64", true},
		{"yarn/1.22.22 npm/? node/v20.18.0 linux x64", false},
	}
	for _, tc := range cases {
		t.Run(strings.Fields(tc.userAgent)[0], func(t *testing.T) {
			f := newDeliveryFixture(t, deliveryRow{name: "npm", ecosystem: ecosystem.NPM, build: npmClientRig(tc.userAgent)})
			f.prime()
			key := f.objectKey()
			f.configure(registries.DeliveryRedirect, "", 1)
			rec := f.rig.do(http.MethodGet, f.rig.artifact)
			if tc.redirect {
				f.expectRedirect(rec, key, true)
				return
			}
			f.expectStream(rec, true)
		})
	}
}
