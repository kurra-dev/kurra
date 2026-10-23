package reservations

import (
	"context"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// With NoProbe the guardrail never refuses a name and never asks a mirror, but
// reserving a namespace or a glob still warns that the tenant's mirrors will
// refuse what it covers.
func TestGuardrail_NoProbeOnlyWarnsAboutNamespaces(t *testing.T) {
	ctx := context.Background()
	g := &Guardrail{
		Probers:    map[ecosystem.Ecosystem]Prober{registries.Terraform: NoProbe{}},
		Overrides:  &memOverrides{names: map[string]bool{}},
		EverHosted: &memEverHosted{},
	}

	res, err := NoProbe{}.Probe(ctx, "org", "t1", registries.Terraform, "acme/vpc/aws")
	if err != nil || res.Outcome != ProbeNotPublic || len(res.Found) != 0 || len(res.Failed) != 0 {
		t.Fatalf("Probe = %+v, %v, want not public", res, err)
	}

	verdict, err := g.CheckName(ctx, "org", "t1", registries.Terraform, "acme/vpc/aws")
	if err != nil || verdict.Refused || len(verdict.Warnings) != 0 {
		t.Fatalf("CheckName = %+v, %v, want no refusal and no warning", verdict, err)
	}

	verdict, err = g.CheckReservation(ctx, "org", "t1", registries.Terraform, "hashicorp")
	if err != nil || verdict.Refused || len(verdict.Warnings) != 1 || verdict.Warnings[0].Kind != WarnPublicPrefix || verdict.Warnings[0].Name != "hashicorp" {
		t.Fatalf("CheckReservation of a namespace = %+v, %v, want one prefix warning", verdict, err)
	}
}
