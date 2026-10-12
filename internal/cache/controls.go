package cache

import "reflect"

// Control names one protection the gateway can apply. Each is switched on by
// wiring its field on Gateway; a field left unset leaves the protection off,
// which is the right default for an optional feature and the wrong one for a
// protection a deployment depends on. ActiveControls and MissingControls make
// that state visible so the process that wires the gateway can insist on the
// controls its edition requires.
type Control string

const (
	ControlReputation       Control = "reputation"
	ControlBlocklist        Control = "blocklist"
	ControlMinAge           Control = "min_age"
	ControlSignaturePolicy  Control = "signature_policy"
	ControlAttestationPol   Control = "attestation_policy"
	ControlSignatureRecords Control = "signature_records"
	ControlScan             Control = "scan"
	ControlRefusalIndex     Control = "refusal_index"
	ControlCatalog          Control = "catalog"
	ControlSettings         Control = "settings"
	ControlCredentials      Control = "upstream_credentials" //nolint:gosec // a control name, not a credential
	ControlFetchLease       Control = "fetch_lease"
	ControlUpstreamQuota    Control = "upstream_quota"
	ControlHealth           Control = "upstream_health"
	ControlSBOM             Control = "sbom"
)

// ControlStatus is one control and whether it is wired.
type ControlStatus struct {
	Name   Control
	Active bool
}

// ActiveControls reports every control, in a fixed order, and whether the
// gateway has it wired.
func (g *Gateway) ActiveControls() []ControlStatus {
	return []ControlStatus{
		{ControlReputation, wired(g.Reputation)},
		{ControlBlocklist, wired(g.Blocklist)},
		{ControlMinAge, wired(g.Age)},
		{ControlSignaturePolicy, wired(g.Signature)},
		{ControlAttestationPol, wired(g.Attestation)},
		{ControlSignatureRecords, wired(g.Signatures)},
		{ControlScan, wired(g.Scanner) && wired(g.Policy)},
		{ControlRefusalIndex, wired(g.Refusals)},
		{ControlCatalog, wired(g.Catalog)},
		{ControlSettings, wired(g.Settings)},
		{ControlCredentials, wired(g.UpstreamCredentials)},
		{ControlFetchLease, wired(g.Leaser)},
		{ControlUpstreamQuota, wired(g.Quota)},
		{ControlHealth, wired(g.Health)},
		{ControlSBOM, wired(g.Jobs)},
	}
}

// MissingControls returns those of required that are not wired, in the order given.
func (g *Gateway) MissingControls(required ...Control) []Control {
	active := make(map[Control]bool, len(required))
	for _, s := range g.ActiveControls() {
		active[s.Name] = s.Active
	}
	var missing []Control
	for _, c := range required {
		if !active[c] {
			missing = append(missing, c)
		}
	}
	return missing
}

// wired reports whether v holds an implementation. A nil pointer stored in an
// interface compares non-nil, so a constructor that returns "no checker" as a
// typed nil would otherwise pass for a wired control.
func wired(v any) bool {
	if v == nil {
		return false
	}
	switch rv := reflect.ValueOf(v); rv.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Func, reflect.Interface, reflect.Chan:
		return !rv.IsNil()
	}
	return true
}
