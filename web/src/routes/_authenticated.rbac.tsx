import { createFileRoute, Outlet } from "@tanstack/react-router";

// Layout route for /rbac and its children (/rbac/roles and beyond) —
// mirrors _authenticated.upstreams.tsx's own layout-route-with-Outlet
// shape. The tenant-role-assignment view lives in
// _authenticated.rbac.index.tsx: without that split, this route's
// component *is* /rbac, and /rbac/roles has nowhere to render.
export const Route = createFileRoute("/_authenticated/rbac")({
  component: Outlet,
});
