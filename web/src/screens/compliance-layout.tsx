import { Outlet } from "@tanstack/react-router";

import { PageHeader } from "@/components/page-header";
import { PageTabs } from "@/components/page-tabs";

// ComplianceLayout is the consolidated /compliance group — Governance
// and Security advisories, previously two children of app-shell.tsx's
// expandable "Compliance" nav group, plus a new Policies tab. See
// RegistryLayout's doc for the general shape. Policies has no real
// backend (see screens/policies.tsx's own doc) but gets a tab anyway,
// same as the wireframe's own CompliancePolicies.dc.html artboard —
// sketching the shape, not gating it behind anything, since there's
// nothing real to gate.
export function ComplianceLayout() {
  return (
    <div>
      <PageHeader
        title="Compliance"
        subtitle="Manual overrides, known advisories, and policy — where kurra's cache diverges from a plain pass-through."
      />
      <PageTabs
        tabs={[
          { to: "/compliance/governance", label: "Governance" },
          { to: "/compliance/security", label: "Security advisories" },
          { to: "/compliance/policies", label: "Policies" },
        ]}
      />
      <Outlet />
    </div>
  );
}
