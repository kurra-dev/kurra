package hosted

import (
	"context"
	"log/slog"
	"strconv"

	"github.com/kurra-dev/kurra/internal/registries"
)

// Outcome is what a publish path does with a Governance decision.
type Outcome int

const (
	// Proceed: go ahead with the operation.
	Proceed Outcome = iota
	// Refused: a check said no. Answer as for any other refused publish
	// (403), with RefusalMessage of the returned Decision.
	Refused
	// Unavailable: no decision could be made. Answer 503 with a Retry-After
	// and do not echo the error.
	Unavailable
)

// Review asks g for a decision on req. A nil g proceeds, so a handler built
// without governance keeps working. A Decide error is logged here and
// returned only so a caller can inspect it: it is Unavailable, never a pass,
// and its text must not reach the publisher. An unallowed Decision is
// Refused and is returned for RefusalMessage. A non-empty Decision.Skipped
// logs a warning, since a check asked for but not registered did not run.
func Review(ctx context.Context, g Governance, req Request) (Outcome, Decision, error) {
	if g == nil {
		return Proceed, Decision{Allowed: true}, nil
	}
	dec, err := g.Decide(ctx, req)
	if err != nil {
		slog.ErrorContext(ctx, "hosted governance could not decide",
			"operation", string(req.Operation), "registry_id", req.Registry.ID, "name", req.Name, "version", req.Version, "err", err)
		return Unavailable, Decision{}, err
	}
	if len(dec.Skipped) > 0 {
		slog.WarnContext(ctx, "hosted checks skipped: no checker registered",
			"operation", string(req.Operation), "registry_id", req.Registry.ID, "name", req.Name, "version", req.Version, "checks", dec.Skipped)
	}
	if !dec.Allowed {
		return Refused, dec, nil
	}
	return Proceed, dec, nil
}

// Governed is implemented by a hosted handler to say whether it was built
// with a Governance, so startup can refuse to serve a registry whose
// publishes nothing audits or checks.
type Governed interface {
	Governed() bool
}

// Bounds of RefusalMessage, in bytes of escaped text.
const (
	maxRefusalCheck  = 32
	maxRefusalReason = 240
	// maxRefusalMessage is the longest RefusalMessage can be.
	maxRefusalMessage = 320
)

// RefusalMessage is the text a refused publisher is told: the check that
// refused and its reason, each quoted, so a reason a checker took from the
// content cannot forge the surrounding text. It is cut to maxRefusalMessage
// bytes.
func RefusalMessage(d Decision) string {
	if d.Check == "" {
		return "refused by a policy check"
	}
	msg := "refused by the " + quoteBounded(string(d.Check), maxRefusalCheck) + " check"
	if d.Reason != "" {
		msg += ": " + quoteBounded(d.Reason, maxRefusalReason)
	}
	return msg
}

// quoteBounded is strconv.Quote of s, cut at a character boundary so the
// escaped text is at most limit bytes, with "..." inside the quotes when cut.
func quoteBounded(s string, limit int) string {
	var b []byte
	used := 0
	cut := false
	for _, r := range s {
		q := strconv.Quote(string(r))
		q = q[1 : len(q)-1]
		if used+len(q) > limit {
			cut = true
			break
		}
		b = append(b, q...)
		used += len(q)
	}
	if cut {
		b = append(b, "..."...)
	}
	return `"` + string(b) + `"`
}

// ChecksFor returns the checks a request for op on reg opts into, in the
// order to run them: a publish asks whether the tenant has the ecosystem
// switched on. Every publish path builds its Request.Checks here, so an
// opt-in decided by the registry or its tenant lands in this one place.
func ChecksFor(reg registries.Registry, op Operation) []Check {
	if op == OpPublish {
		return []Check{CheckEcosystem}
	}
	return nil
}

// EcosystemEnabled is the Checker of CheckEcosystem: it refuses an operation
// on a registry whose ecosystem its tenant switched off. Disabled reports
// that, as cache.Gateway.EcosystemDisabled does.
type EcosystemEnabled struct {
	Disabled func(ctx context.Context, tenantID, ecosystem string) bool
}

func (e EcosystemEnabled) Check(ctx context.Context, req Request) (bool, string, error) {
	eco := string(req.Registry.Ecosystem)
	if e.Disabled(ctx, req.Registry.TenantID, eco) {
		return false, "the " + eco + " ecosystem is disabled for this tenant", nil
	}
	return true, "", nil
}
