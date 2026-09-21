import { createFileRoute } from "@tanstack/react-router";

import { TenantSettings } from "@/screens/tenant-settings";

export const Route = createFileRoute("/_authenticated/organization/tenants/$tenantId")({
  component: RouteComponent,
});

function RouteComponent() {
  const { tenantId } = Route.useParams();
  return <TenantSettings tenantID={tenantId} />;
}
