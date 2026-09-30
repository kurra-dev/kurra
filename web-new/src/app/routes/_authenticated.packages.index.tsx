import { createFileRoute } from "@tanstack/react-router";

import { PackagesPlaceholder } from "../screens/packages-placeholder";

// Same search params as /dashboard/packages. They travel as query params, not path segments: a name or
// path can itself contain "/" (scoped npm names, Maven coordinates, arbitrary upstream paths).
export const Route = createFileRoute("/_authenticated/packages/")({
  validateSearch: (
    search: Record<string, unknown>,
  ): {
    ecosystem?: string;
    name?: string;
    version?: string;
    path?: string;
    q?: string;
  } => ({
    ecosystem: search.ecosystem ? String(search.ecosystem) : undefined,
    name: search.name ? String(search.name) : undefined,
    version: search.version ? String(search.version) : undefined,
    path: search.path ? String(search.path) : undefined,
    q: search.q ? String(search.q) : undefined,
  }),
  component: RouteComponent,
});

function RouteComponent() {
  const search = Route.useSearch();
  return <PackagesPlaceholder search={search} />;
}
