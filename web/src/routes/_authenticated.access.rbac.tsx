import { createFileRoute, Outlet } from "@tanstack/react-router";

// Layout route for /access/rbac and its children (.../roles and beyond)
// — mirrors _authenticated.registry.upstreams.tsx's own
// layout-route-with-Outlet shape. The tenant-role-assignment view lives
// in _authenticated.access.rbac.index.tsx: without that split, this
// route's component *is* /access/rbac, and .../roles has nowhere to
// render.
export const Route = createFileRoute("/_authenticated/access/rbac")({
  component: Outlet,
});
