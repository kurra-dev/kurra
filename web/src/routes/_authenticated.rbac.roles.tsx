import { createFileRoute, Outlet } from "@tanstack/react-router";

// Layout route for /rbac/roles and its children (new, $roleId) — same
// shape as _authenticated.upstreams.tsx.
export const Route = createFileRoute("/_authenticated/rbac/roles")({
  component: Outlet,
});
