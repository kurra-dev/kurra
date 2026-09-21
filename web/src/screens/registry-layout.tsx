import { Outlet } from "@tanstack/react-router";

import { PageHeader } from "@/components/page-header";
import { PageTabs } from "@/components/page-tabs";

// RegistryLayout is the consolidated /registry group Registry.dc.html's
// own wireframes (RegistryOCIMirrors/RegistryCredentials/RegistryAccess)
// draw as one page with a shared tabbar — previously a "visual reskin
// only" (see app-shell.tsx's git history): separate sidebar links to
// separate, unrelated-looking routes. Each tab below is its own real
// route (see routes/_authenticated.registry.*.tsx) rendering the same
// screen component that used to be top-level — screens/upstreams.tsx,
// credentials.tsx, registry-access.tsx are otherwise untouched, just
// reached one path segment deeper and rendering their own PageHeader at
// level="panel" instead of "page" now that this shell owns the
// page-level <h1>. Bucket used to be a fourth tab here
// (screens/bucket.tsx) — moved under Organization -> Tenants -> a
// tenant's own settings page instead, since only that tenant's own
// admins can ever manage it (SameAdminTenant-gated) — see
// screens/tenant-settings.tsx.
export function RegistryLayout() {
  return (
    <div>
      <PageHeader
        title="Registry"
        subtitle="Where kurra fetches from, and what it authenticates with to do it."
      />
      <PageTabs
        tabs={[
          // "Upstreams," not the wireframe's own "OCI mirrors" — matches
          // this screen's real, already-established name everywhere
          // else in the app (useUpstreams, the Upstream type, its own
          // page title just below).
          { to: "/registry/upstreams", label: "Upstreams" },
          { to: "/registry/credentials", label: "Credentials" },
          { to: "/registry/access", label: "Access" },
        ]}
      />
      <Outlet />
    </div>
  );
}
