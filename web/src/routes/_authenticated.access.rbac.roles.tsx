import { createFileRoute, Outlet } from "@tanstack/react-router";

// Layout route for /access/rbac/roles and its children (new, $roleId) —
// same shape as _authenticated.registry.upstreams.tsx.
export const Route = createFileRoute("/_authenticated/access/rbac/roles")({
  component: Outlet,
});
