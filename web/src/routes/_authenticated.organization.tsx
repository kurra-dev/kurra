import { createFileRoute } from "@tanstack/react-router";

import { OrganizationLayout } from "@/screens/organization-layout";

// Layout route for /organization and its children (settings, tenants,
// usage) — see screens/organization-layout.tsx's own doc.
export const Route = createFileRoute("/_authenticated/organization")({
  component: OrganizationLayout,
});
