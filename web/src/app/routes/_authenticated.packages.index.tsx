import { createFileRoute } from "@tanstack/react-router";

import { PackageBrowser, prefetchPackages } from "../screens/package-browser";
import { splitCatalogEcosystem } from "../lib/ecosystem-id";
import { requireTenant } from "../lib/guards";

// ecosystem/name/version/path/q are all optional: the route renders with none of them (unselected state).
// They travel as query params, not path segments: a name or path can itself contain "/" (scoped npm names,
// Maven coordinates, arbitrary upstream paths). q is the search text; result links keep it, so Back returns
// to the same results. `hosted` picks the package published to a hosted registry over a mirror's of the same name.
export const Route = createFileRoute("/_authenticated/packages/")({
  validateSearch: (
    search: Record<string, unknown>,
  ): {
    ecosystem?: string;
    hosted?: boolean;
    name?: string;
    version?: string;
    path?: string;
    storage_key?: string;
    q?: string;
  } => {
    // A link made before the URL had `hosted` names a hosted package by its catalog id (npm-published).
    const picked = splitCatalogEcosystem(
      search.ecosystem ? String(search.ecosystem) : "",
    );
    const hosted =
      picked.hosted || search.hosted === true || search.hosted === "true";
    return {
      ecosystem: search.ecosystem ? picked.ecosystem : undefined,
      hosted: hosted ? true : undefined,
      name: search.name ? String(search.name) : undefined,
      version: search.version ? String(search.version) : undefined,
      path: search.path ? String(search.path) : undefined,
      storage_key: search.storage_key ? String(search.storage_key) : undefined,
      q: search.q ? String(search.q) : undefined,
    };
  },
  beforeLoad: ({ context }) => ({ me: requireTenant(context.me) }),
  // Switching versions changes `version` and `path` only, and must not start the list again.
  loaderDeps: ({ search: { ecosystem, hosted, name, q } }) => ({
    ecosystem,
    hosted,
    name,
    q,
  }),
  loader: ({ context, deps }) =>
    prefetchPackages(context.queryClient, context.me, deps),
  component: RouteComponent,
});

// A thin wrapper handing plain props to PackageBrowser. Picking a package and searching push history
// entries; a version change replaces (switching versions is not a step Back should undo).
function RouteComponent() {
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  return (
    <PackageBrowser
      selected={search}
      query={search.q}
      onSelect={(pkg) =>
        navigate({
          search: (prev) => ({
            ...prev,
            ecosystem: pkg.ecosystem,
            hosted: pkg.hosted ? true : undefined,
            name: pkg.name,
            version: undefined,
            path: undefined,
            storage_key: undefined,
          }),
        })
      }
      onQueryChange={(q) => navigate({ search: (prev) => ({ ...prev, q }) })}
      onClearSelection={() =>
        navigate({
          search: (prev) => ({
            ...prev,
            ecosystem: undefined,
            hosted: undefined,
            name: undefined,
            version: undefined,
            path: undefined,
            storage_key: undefined,
          }),
        })
      }
      onVersionChange={(version, path, storageKey) =>
        navigate({
          search: (prev) => ({
            ...prev,
            version,
            path: path || undefined,
            storage_key: storageKey,
          }),
          replace: true,
        })
      }
    />
  );
}
