import { createFileRoute } from "@tanstack/react-router";

import { useNavigateToHref } from "../layout/navigate";
import { requirePermission, requireTenant } from "../lib/guards";
import {
  SecurityAdvisories,
  prefetchAdvisories,
  validateAdvisoriesSearch,
} from "../screens/security-advisories";

// ecosystem/min_severity are the list's server-side filters; `after` and `limit` are the cursor and page size under
// the names every table uses (PGN-03). All are optional: the bare route is the unfiltered first page.
export const Route = createFileRoute("/_authenticated/compliance/security")({
  beforeLoad: ({ context }) => {
    const me = requireTenant(context.me);
    requirePermission(me, "governance:read", "compliance.advisories");
    return { me };
  },
  validateSearch: validateAdvisoriesSearch,
  loaderDeps: ({ search }) => search,
  loader: ({ context, deps }) =>
    prefetchAdvisories(context.queryClient, context.me, deps),
  component: RouteComponent,
});

// A thin wrapper handing plain props to SecurityAdvisories. Every change pushes a history entry, so Back returns to
// the previous filters or page; a package link navigates in the app through the router.
function RouteComponent() {
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  const openHref = useNavigateToHref();
  return (
    <SecurityAdvisories
      search={search}
      onSearchChange={(patch) =>
        navigate({ search: (prev) => ({ ...prev, ...patch }) })
      }
      onOpenHref={openHref}
    />
  );
}
