import { Outlet } from "@tanstack/react-router";

import { PageHeader } from "@/components/page-header";
import { PageTabs } from "@/components/page-tabs";

// RegistryLayout is the consolidated /registry group Registry.dc.html's
// own wireframes (RegistryOCIMirrors/RegistryCredentials/RegistryBucket/
// RegistryAccess) draw as one page with a shared tabbar — previously a
// "visual reskin only" (see app-shell.tsx's git history): four separate
// sidebar links to four separate, unrelated-looking routes. Each tab
// below is its own real route (see routes/_authenticated.registry.*.tsx)
// rendering the same screen component that used to be top-level —
// screens/upstreams.tsx, credentials.tsx, bucket.tsx, registry-access.tsx
// are otherwise untouched, just reached one path segment deeper and
// rendering their own PageHeader at level="panel" instead of "page" now
// that this shell owns the page-level <h1>.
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
          { to: "/registry/bucket", label: "Bucket" },
          { to: "/registry/access", label: "Access" },
        ]}
      />
      <Outlet />
    </div>
  );
}
