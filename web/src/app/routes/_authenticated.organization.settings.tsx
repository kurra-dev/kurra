import {
  createFileRoute,
  useBlocker,
  useNavigate,
  useRouter,
} from "@tanstack/react-router";

import {
  OrgSettings,
  prefetchOrgSettings,
  validateOrgSettingsSearch,
} from "../screens/org-settings";
import type { NavigationBlockerState } from "../screens/org-settings";

// No route guard: the page shows its own no-access state without org_settings:read, which says where organization
// access comes from. Sections add, edit and remove inside the page (drawers and dialogs on this one path, with search
// params of their own, each prefixed by its section), because a pathname change closes every open overlay.
export const Route = createFileRoute("/_authenticated/organization/settings")({
  validateSearch: validateOrgSettingsSearch,
  // The search only opens the sections' overlays; nothing the page reads first depends on it.
  loaderDeps: () => ({}),
  loader: ({ context }) => prefetchOrgSettings(context.queryClient, context.me),
  component: RouteComponent,
});

// The blocker always blocks: the page lets a navigation with nothing unsaved straight through and asks inline only
// when a section has unsaved changes. Opening an overlay pushes a history entry (Back closes it); typing in a search
// box and closing an overlay replace it.
function RouteComponent() {
  const search = Route.useSearch();
  const navigate = useNavigate({ from: Route.fullPath });
  const router = useRouter();
  // An overlay that closes because the page is being left (a drawer closes on a pathname change) must not
  // navigate back here to drop its search param.
  const onThisPage = () =>
    router.latestLocation.pathname.endsWith("/organization/settings");
  const blocker = useBlocker({
    shouldBlockFn: ({ current, next }) => current.pathname !== next.pathname,
    withResolver: true,
    enableBeforeUnload: false,
  });
  const navigationBlocker: NavigationBlockerState = {
    state: blocker.status === "blocked" ? "blocked" : "unblocked",
    ...(blocker.status === "blocked"
      ? { proceed: blocker.proceed, reset: blocker.reset }
      : {}),
  };
  return (
    <OrgSettings
      navigationBlocker={navigationBlocker}
      search={search}
      onSearchChange={(patch, options) => {
        if (!onThisPage()) return;
        void navigate({
          search: (prev) => ({ ...prev, ...patch }),
          replace: options?.replace,
        });
      }}
    />
  );
}
