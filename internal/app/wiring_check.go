package app

import (
	"errors"
	"fmt"
	"strings"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/wirecheck"
)

// verifyDeps fails when a dependency the API layer needs was left unset. The
// router treats a nil field as "off", which is right for an optional feature
// and silent for a protection: without this, forgetting one assignment in Run
// would start a server whose routes quietly skip a check or answer 501.
func verifyDeps(deps api.Deps) error {
	if missing := wirecheck.Missing(deps); len(missing) > 0 {
		return fmt.Errorf("api dependencies required by this build are not wired: %s", strings.Join(missing, ", "))
	}
	return nil
}

// verifyHosted fails when a hosted ecosystem was left out of the reservation
// lookups or the shadow guardrail, or its handler was built without
// governance. The lookups treat a missing ecosystem as "nothing found" and a
// handler without governance publishes unaudited, which is right for an
// optional feature and silent for a protection.
func verifyHosted(reg *hostedRegistry, guardrail *reservations.Guardrail) error {
	var problems []string
	hosted := ecosystem.HostedCapable()
	if err := reg.verify(hosted); err != nil {
		problems = append(problems, err.Error())
	}
	if missing := guardrail.MissingProbers(hosted); len(missing) > 0 {
		problems = append(problems, "the shadow guardrail has no prober for: "+strings.Join(missing, ", "))
	}
	if p := reg.governanceProblem(); p != "" {
		problems = append(problems, p)
	}
	if len(problems) == 0 {
		return nil
	}
	return errors.New("hosted ecosystem wiring is incomplete: " + strings.Join(problems, "; "))
}
