import { createFileRoute, useBlocker } from "@tanstack/react-router";

import { OrgSettings } from "../screens/org-settings";
import type { NavigationBlockerState } from "../screens/org-settings";

// No route guard: the page shows its own no-access state without org_settings:read, which says where organization
// access comes from. Sections add, edit and remove inside the page (drawers and dialogs on this one path, with search
// params of their own), because a pathname change closes every open overlay.
export const Route = createFileRoute("/_authenticated/organization/settings")({
  component: RouteComponent,
});

// The blocker always blocks: the page lets a navigation with nothing unsaved straight through and asks inline only
// when a section has unsaved changes.
function RouteComponent() {
  const blocker = useBlocker({
    shouldBlockFn: () => true,
    withResolver: true,
    enableBeforeUnload: false,
  });
  const navigationBlocker: NavigationBlockerState = {
    state: blocker.status === "blocked" ? "blocked" : "unblocked",
    ...(blocker.status === "blocked"
      ? { proceed: blocker.proceed, reset: blocker.reset }
      : {}),
  };
  return <OrgSettings navigationBlocker={navigationBlocker} />;
}
