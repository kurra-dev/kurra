package app

import (
	"fmt"
	"slices"
	"strings"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/reservations"
)

// hostedHandler is what a hosted ecosystem's handler offers the reservation
// rules: whether every version of a name is purged, and whether a name exists
// in one of its hosted registries, and whether it was built with governance.
type hostedHandler interface {
	reservations.PurgeChecker
	reservations.HostedNameFinder
	hosted.Governed
}

// hostedRegistry collects the hosted ecosystems at boot and routes the two
// reservation lookups to each one's handler. Adding an ecosystem registers
// both lookups in one call, so one cannot be forgotten.
type hostedRegistry struct {
	purge reservations.PurgeCheckers
	names reservations.HostedNameFinders
	// ungoverned are the ecosystems whose handler was built without governance.
	ungoverned []string
}

func newHostedRegistry() *hostedRegistry {
	return &hostedRegistry{
		purge: reservations.PurgeCheckers{},
		names: reservations.HostedNameFinders{},
	}
}

// add registers h for eco. A nil handler or a second add for the same
// ecosystem is a wiring mistake, so it panics at boot.
func (r *hostedRegistry) add(eco ecosystem.Ecosystem, h hostedHandler) {
	if h == nil {
		panic(fmt.Sprintf("app: nil hosted handler for ecosystem %q", eco))
	}
	if _, dup := r.purge[string(eco)]; dup {
		panic(fmt.Sprintf("app: hosted ecosystem %q added twice", eco))
	}
	r.purge[string(eco)] = h
	r.names[string(eco)] = h
	if !h.Governed() {
		r.ungoverned = append(r.ungoverned, string(eco))
	}
}

// governanceProblem names, sorted, the ecosystems whose handler was built
// without governance, or is empty.
func (r *hostedRegistry) governanceProblem() string {
	if len(r.ungoverned) == 0 {
		return ""
	}
	names := slices.Clone(r.ungoverned)
	slices.Sort(names)
	return "hosted handlers built without governance: " + strings.Join(names, ", ")
}

// verify returns an error naming, sorted, every ecosystem in want that was
// not added. An ecosystem without a handler would otherwise read as "nothing
// purged" and "no such name".
func (r *hostedRegistry) verify(want []string) error {
	var missing []string
	for _, eco := range want {
		_, purge := r.purge[eco]
		_, names := r.names[eco]
		if !purge || !names {
			missing = append(missing, eco)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	slices.Sort(missing)
	return fmt.Errorf("hosted ecosystems not registered: %s", strings.Join(missing, ", "))
}
