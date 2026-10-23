package app

import (
	"fmt"
	"slices"
	"strings"

	"github.com/kurra-dev/kurra/internal/reservations"
)

// hostedHandler is what a hosted ecosystem's handler offers the reservation
// rules: whether every version of a name is purged, and whether a name exists
// in one of its hosted registries.
type hostedHandler interface {
	reservations.PurgeChecker
	reservations.HostedNameFinder
}

// hostedRegistry collects the hosted ecosystems at boot and routes the two
// reservation lookups to each one's handler. Adding an ecosystem registers
// both lookups in one call, so one cannot be forgotten.
type hostedRegistry struct {
	purge reservations.PurgeCheckers
	names reservations.HostedNameFinders
}

func newHostedRegistry() *hostedRegistry {
	return &hostedRegistry{
		purge: reservations.PurgeCheckers{},
		names: reservations.HostedNameFinders{},
	}
}

// add registers h for eco. A nil handler or a second add for the same
// ecosystem is a wiring mistake, so it panics at boot.
func (r *hostedRegistry) add(eco string, h hostedHandler) {
	if h == nil {
		panic(fmt.Sprintf("app: nil hosted handler for ecosystem %q", eco))
	}
	if _, dup := r.purge[eco]; dup {
		panic(fmt.Sprintf("app: hosted ecosystem %q added twice", eco))
	}
	r.purge[eco] = h
	r.names[eco] = h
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
