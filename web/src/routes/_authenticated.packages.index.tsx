import { createFileRoute } from "@tanstack/react-router";

import { PackageBrowser } from "@/screens/package-browser";

// ecosystem/name/version/path are all optional here (unlike the old,
// now-deleted /packages/detail route's ArtifactParams) — this route
// renders correctly with none of them set at all (the split view's
// unselected state), so validateSearch leaves each undefined rather
// than defaulting to "". They travel as query params, not path
// segments, for the same reason lookupArtifactHandler's own route
// does: a name/path can itself contain "/" (scoped npm names, Maven
// groupId:artifactId, arbitrary upstream paths). q is the free-text/
// qualifier query a search actually ran with — set by GlobalSearch's
// "see all results" and preserved by PackageBrowser's own result links,
// so a selection made from a search doesn't lose it, and Back returns
// to the same results list rather than an empty one.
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

// Thin wrapper handing plain props to PackageBrowser — same split
// terraform-authorize.tsx/package-detail's own route use, so the screen
// itself stays testable without a router in the loop. onVersionChange
// mirrors the old detail route's exact behavior: a replace, not push,
// navigation (switching versions isn't a distinct browser-history step
// a user expects Back to undo).
function RouteComponent() {
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  return (
    <PackageBrowser
      selected={search}
      query={search.q}
      onVersionChange={(version, path) =>
        navigate({
          search: (prev) => ({ ...prev, version, path: path || undefined }),
          replace: true,
        })
      }
    />
  );
}
