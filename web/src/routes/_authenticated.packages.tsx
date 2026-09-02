import { createFileRoute, Outlet } from "@tanstack/react-router";

// Pathless-in-effect layout for /packages and its children (today just
// /packages/detail) — mirrors _authenticated.upstreams.tsx's identical
// shape. The list view lives in _authenticated.packages.index.tsx: see
// that route's own note on why the split is needed for the child route
// to actually render.
export const Route = createFileRoute("/_authenticated/packages")({
  component: Outlet,
});
