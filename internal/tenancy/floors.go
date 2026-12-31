package tenancy

import (
	"context"

	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/settings"
)

// FloorExceptionsKey is the organization setting that decides whether a
// tenant's governance exceptions may waive the organization's floors.
const FloorExceptionsKey = settings.KeyFloorExceptions

const (
	// FloorExceptionsForbid: an exception cannot waive a gate the
	// organization requires. The default.
	FloorExceptionsForbid = "forbid"
	// FloorExceptionsAllow: exceptions are honoured as they are written.
	FloorExceptionsAllow = "allow"
)

// Floors is what an organization requires of every tenant, and whether its
// tenants' governance exceptions may waive it. The zero value is not usable:
// build one with FloorsOf.
type Floors struct {
	Mode string
	org  map[string]any // the organization's own settings; read-only
}

// FloorsOf reads an organization's own settings. Anything but an explicit
// "allow" is forbid, so nil settings (nothing known) bar every gate that is
// engaged, and engage none.
func FloorsOf(orgSettings map[string]any) Floors {
	mode := FloorExceptionsForbid
	if v, _ := orgSettings[FloorExceptionsKey].(string); v == FloorExceptionsAllow {
		mode = FloorExceptionsAllow
	}
	return Floors{Mode: mode, org: orgSettings}
}

// Engaged lists the gates the organization requires for ecosystem. The
// advisory gate is engaged by a severity threshold or by enabling it, and
// brings advisory_unavailable with it: an advisory source that is down refuses
// the package, so waiving that refusal waives the check.
func (f Floors) Engaged(ecosystem string) []string {
	var gates []string
	if orgRequiresMinAgeFor(f.org, ecosystem) {
		gates = append(gates, policy.GateMinAge)
	}
	if SignaturePolicy(f.org, ecosystem) == SignatureRequire {
		gates = append(gates, policy.GateSignature)
	}
	if AttestationPolicy(f.org, ecosystem) == SignatureRequire {
		gates = append(gates, policy.GateAttestation)
	}
	enabled, _ := f.org[settings.KeyAdvisoryBlockEnabled].(bool)
	severity, _ := f.org[AdvisoryBlockSeverityKey].(string)
	if enabled || ValidSeverity(severity) {
		gates = append(gates, policy.GateAdvisory, policy.GateAdvisoryUnavailable)
	}
	return gates
}

// Barred lists the gates an exception for ecosystem may not waive.
func (f Floors) Barred(ecosystem string) []string {
	if f.Mode == FloorExceptionsAllow {
		return nil
	}
	return f.Engaged(ecosystem)
}

// FloorResolver resolves the floors that bind a tenant.
type FloorResolver interface {
	Floors(ctx context.Context, tenantID string) (Floors, error)
}
