import { createFileRoute } from "@tanstack/react-router";

import { PackageDetail } from "@/screens/package-detail";
import type { ArtifactParams } from "@/lib/queries/packages";

// ecosystem/name/version/path travel as query parameters, not path
// segments — mirrors the backend's own lookupArtifactHandler route
// (internal/api/artifacts.go), for the same reason: a package name/path
// can itself contain "/" (scoped npm names, Maven groupId:artifactId,
// arbitrary upstream paths), which a URL path segment can't carry
// reliably.
export const Route = createFileRoute("/_authenticated/packages/detail")({
  validateSearch: (search: Record<string, unknown>): ArtifactParams => ({
    ecosystem: String(search.ecosystem ?? ""),
    name: String(search.name ?? ""),
    version: String(search.version ?? ""),
    path: search.path ? String(search.path) : undefined,
  }),
  component: RouteComponent,
});

// A thin wrapper handing plain props to PackageDetail — same split
// terraform-authorize.tsx uses, so the screen itself is testable without
// a router in the loop.
function RouteComponent() {
  const params = Route.useSearch();
  return <PackageDetail params={params} />;
}
