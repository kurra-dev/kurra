import { createFileRoute } from "@tanstack/react-router";

import { ComplianceLayout } from "@/screens/compliance-layout";

// Layout route for /compliance and its children (governance, security,
// policies) — see screens/compliance-layout.tsx's own doc.
export const Route = createFileRoute("/_authenticated/compliance")({
  component: ComplianceLayout,
});
