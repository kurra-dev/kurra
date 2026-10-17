package scenarios

import (
	"context"
	"net/http"
	"net/url"

	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
	"github.com/kurra-dev/kurra/tests/conformance/internal/stack"
)

// deniedStatus is what a mirror answers for a name a hosted registry reserves:
// 403, or 404 where the client takes only that as "not in this source".
func deniedStatus(c *engine.Ctx) int {
	if c.Adapter.Supports(engine.CapDenialAsNotFound) {
		return http.StatusNotFound
	}
	return http.StatusForbidden
}

// hostedRegistry creates a hosted registry in the scenario's tenant, removed
// when the scenario ends. A hosted registry is what owns reserved names.
func hostedRegistry(c *engine.Ctx) string { return newHosted(c).ID }

// newHosted is hostedRegistry returning the whole registry, so a scenario
// can address it.
func newHosted(c *engine.Ctx) stack.Registry {
	c.T.Helper()
	slug := "host-" + c.Tag()
	var out stack.Registry
	c.Admin("POST", "/registries", map[string]any{
		"ecosystem": ecosystem(c), "kind": "hosted", "slug": slug, "display_name": slug,
	}, &out)
	c.Cleanup(func(ctx context.Context) error {
		_, err := c.Stack.Admin(ctx, "DELETE", "/registries/"+out.ID, nil, nil)
		return err
	})
	return out
}

// reserve reserves pattern in the hosted registry, returning the status and,
// on success, the reservation id.
func reserve(c *engine.Ctx, hostedID, pattern string, override bool) (int, string) {
	c.T.Helper()
	var out struct {
		ID string `json:"id"`
	}
	name := pattern
	if namer, ok := c.Adapter.(engine.ReservationNamer); ok {
		pattern = namer.ReservationPattern(name)
	}
	if override && !c.Adapter.Supports(engine.CapExactReservations) {
		// A reservation here covers a prefix or a vendor, so it takes no
		// override of its own; the name's acknowledgement is recorded apart.
		override = false
		c.Admin("PUT", "/shadow-overrides", map[string]any{"ecosystem": ecosystem(c), "name": name}, nil)
		c.Cleanup(func(ctx context.Context) error {
			_, err := c.Stack.Admin(ctx, "DELETE", "/shadow-overrides?"+url.Values{"ecosystem": {ecosystem(c)}, "name": {name}}.Encode(), nil, nil)
			return err
		})
	}
	status, err := c.AdminStatus("POST", "/registries/"+hostedID+"/reservations",
		map[string]any{"pattern": pattern, "shadow_public_override": override}, &out)
	if err != nil {
		c.T.Logf("reserve %q (override=%v): %v", pattern, override, err)
	}
	if err == nil && out.ID != "" {
		c.Cleanup(func(ctx context.Context) error {
			_, err := c.Stack.Admin(ctx, "DELETE", "/registries/"+hostedID+"/reservations/"+out.ID, nil, nil)
			return err
		})
	}
	return status, out.ID
}

func reservationScenarios() []*engine.Scenario {
	return []*engine.Scenario{
		{
			Name:        "reservation-not-allowed-over-served-name",
			Category:    "reservations",
			Profile:     "enterprise",
			Needs:       []engine.Capability{engine.CapExactReservations},
			Description: "Reserving a name the mirror's upstream already serves is refused, so a reservation cannot silently break installs; an explicit override is needed.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				status, _ := reserve(c, hostedRegistry(c), ref.Name, false)
				if status != http.StatusConflict {
					c.T.Errorf("reserving %s while the upstream serves it = %d, want 409", ref.Name, status)
					c.T.FailNow()
				}
				engine.RequireSuccess(c.T, c.RunRef(engine.OpInstall, ref))
			},
		},
		{
			Name:        "reservation-refused-on-mirror",
			Category:    "reservations",
			Profile:     "enterprise",
			Description: "Names can only be reserved in a hosted registry, not a mirror.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				status, _ := reserve(c, c.Registry.ID, ref.Name, true)
				if status != http.StatusUnprocessableEntity {
					c.T.Errorf("reserving in a mirror = %d, want 422", status)
					c.T.FailNow()
				}
			},
		},
		{
			Name:        "reservation-shadows-mirror",
			Category:    "reservations",
			Profile:     "enterprise",
			Description: "A name reserved by a hosted registry is no longer served by mirrors: metadata and artifacts are refused with 403, and installs fail, while other packages are unaffected.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				res := artifactResource(ref)
				if status, _ := reserve(c, hostedRegistry(c), ref.Name, true); status != http.StatusCreated && status != http.StatusOK {
					c.T.Errorf("reserve = %d", status)
					c.T.FailNow()
				}

				listing := c.HTTP(engine.HTTPRequest{Path: judged(c, res), Body: true})
				engine.RequireHTTPStatus(c.T, listing, deniedStatus(c))
				engine.RequireBodyContains(c.T, listing, "reserved")
				engine.RequireNoUpstreamRequest(c.T, listing, upstreamArtifact(res))
				engine.RequireHTTPStatus(c.T, c.HTTP(engine.HTTPRequest{Path: res.Artifact}), deniedStatus(c))

				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
				c.FreshClient()
				other := c.Run(engine.OpInstall, engine.FixtureLarge)
				engine.RequireSuccess(c.T, other)
			},
		},
		{
			Name:        "reservation-hides-cached-copy",
			Category:    "reservations",
			Profile:     "enterprise",
			Description: "A reservation also stops a mirror serving a copy it already cached.",
			Run: func(c *engine.Ctx) {
				ref := warm(c, engine.FixtureSimple)
				res := artifactResource(ref)
				if status, _ := reserve(c, hostedRegistry(c), ref.Name, true); status != http.StatusCreated && status != http.StatusOK {
					c.T.Errorf("reserve = %d", status)
					c.T.FailNow()
				}
				engine.RequireHTTPStatus(c.T, c.HTTP(engine.HTTPRequest{Path: res.Artifact}), deniedStatus(c))
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
			},
		},
		{
			Name:        "reservation-released",
			Category:    "reservations",
			Profile:     "enterprise",
			Description: "Deleting a reservation lets the mirror serve the name again at once.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureSimple)
				hosted := hostedRegistry(c)
				status, id := reserve(c, hosted, ref.Name, true)
				if id == "" {
					c.T.Errorf("reserve = %d", status)
					c.T.FailNow()
				}
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))

				c.Admin("DELETE", "/registries/"+hosted+"/reservations/"+id, nil, nil)
				c.FreshClient()
				run := c.RunRef(engine.OpInstall, ref)
				engine.RequireSuccess(c.T, run)
				engine.RequirePresence(c.T, c, ref, engine.Intact)
			},
		},
		{
			Name:        "reservation-covers-a-namespace",
			Category:    "reservations",
			Profile:     "enterprise",
			Needs:       []engine.Capability{engine.CapScoped},
			Description: "Reserving a scope covers every package under it.",
			Run: func(c *engine.Ctx) {
				ref := c.Fixture(engine.FixtureScoped)
				// A namespace takes no shadow override: only an exact name
				// can be probed against the mirrors' upstreams.
				if status, _ := reserve(c, hostedRegistry(c), "@conf", false); status != http.StatusCreated && status != http.StatusOK {
					c.T.Errorf("reserve = %d", status)
					c.T.FailNow()
				}
				engine.RequireFailure(c.T, c.RunRef(engine.OpInstall, ref))
				engine.RequireHTTPStatus(c.T, c.HTTP(engine.HTTPRequest{Path: judged(c, artifactResource(ref))}), deniedStatus(c))
			},
		},
	}
}
