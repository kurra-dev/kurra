import { createFileRoute, Outlet } from "@tanstack/react-router";

// Layout route for /organization/tenants and its child $tenantId — same
// shape as _authenticated.access.rbac.roles.tsx. Needed so the
// $tenantId child route actually has somewhere to render: without this
// Outlet, this path segment's own component (formerly the Tenants list
// itself) was what rendered for every URL under it, so navigating to
// /organization/tenants/$tenantId left the list on screen instead of
// swapping to TenantSettings — see screens/tenants.tsx (moved to
// tenants.index.tsx) for the list.
export const Route = createFileRoute("/_authenticated/organization/tenants")({
  component: Outlet,
});
