package gomodhosted_test

import (
	"context"
	"net/http"
	"testing"
)

type mapSettings map[string]any

func (m mapSettings) EffectiveSettings(context.Context, string) (map[string]any, error) {
	return m, nil
}

// A module's .info, .mod, @v/list and @latest documents are governed like its
// zip: a blocked module (451) or a disabled ecosystem (403) serves none of
// them.
func TestDocuments_FollowTheZipsReadGates(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		const mod = "example.com/acme/foo"
		bl := &namesBlocklist{}
		e.gateway.Blocklist = bl
		e.gateway.Settings = mapSettings{}
		router := e.router()
		e.mustUpload(t, router, mod, "v1.0.0", buildModuleZip(t, mod, "v1.0.0"))

		paths := map[string]string{
			"info":   moduleURL(hostedSlug, mod, "v1.0.0.info"),
			"mod":    moduleURL(hostedSlug, mod, "v1.0.0.mod"),
			"list":   goPath(hostedSlug, mod+"/@v/list"),
			"latest": goPath(hostedSlug, mod+"/@latest"),
			"zip":    moduleURL(hostedSlug, mod, "v1.0.0.zip"),
		}
		for name, path := range paths {
			t.Run(name, func(t *testing.T) {
				bl.block = ""
				e.gateway.Settings = mapSettings{}
				requireStatus(t, get(router, path), http.StatusOK)

				bl.block = mod
				requireStatus(t, get(router, path), http.StatusUnavailableForLegalReasons)

				bl.block = ""
				e.gateway.Settings = mapSettings{"disabled_ecosystems": []string{"go"}}
				requireStatus(t, get(router, path), http.StatusForbidden)
			})
		}
	})
}
