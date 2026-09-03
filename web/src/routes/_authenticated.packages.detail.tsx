import { createFileRoute } from "@tanstack/react-router";

import { PackageDetail } from "@/screens/package-detail";
import type { ArtifactParams } from "@/lib/queries/packages";

// ecosystem/name/version/path travel as query parameters, not path
// segments — mirrors the backend's own lookupArtifactHandler route
// (internal/api/artifacts.go), for the same reason: a package name/path
// can itself contain "/" (scoped npm names, Maven groupId:artifactId,
// arbitrary upstream paths), which a URL path segment can't carry
// reliably. version is optional here — the package browser links to a
// package, not a specific version; PackageDetail defaults the selector
// to the most-recently-cached version once its versions list loads.
export const Route = createFileRoute("/_authenticated/packages/detail")({
  validateSearch: (search: Record<string, unknown>): ArtifactParams => ({
    ecosystem: String(search.ecosystem ?? ""),
    name: String(search.name ?? ""),
    version: search.version ? String(search.version) : undefined,
    path: search.path ? String(search.path) : undefined,
  }),
  component: RouteComponent,
});

// A thin wrapper handing plain props to PackageDetail — same split
// terraform-authorize.tsx uses, so the screen itself is testable without
// a router in the loop. onVersionChange updates the URL's version/path
// search params (replace, not push — switching versions isn't a distinct
// navigation a user expects Back to undo) so the selected row survives a
// refresh and stays shareable. Both, not just version: some ecosystems
// (Terraform's provider adapter is the sharpest example — see
// internal/registry/terraform/terraform.go) cache more than one row per
// version, distinguished only by path, so version alone doesn't identify
// a cached row.
function RouteComponent() {
  const params = Route.useSearch();
  const navigate = Route.useNavigate();
  return (
    <PackageDetail
      params={params}
      onVersionChange={(version, path) =>
        navigate({
          search: (prev) => ({ ...prev, version, path: path || undefined }),
          replace: true,
        })
      }
    />
  );
}
