import {
  createFileRoute,
  useBlocker,
  useNavigate,
} from "@tanstack/react-router";

import { OrgSettings } from "../screens/org-settings";
import type { NavigationBlockerState } from "../screens/org-settings";

// No route guard: the page shows its own no-access state without org_settings:read, which says where organization
// access comes from. Sections add, edit and remove inside the page (drawers and dialogs on this one path, with search
// params of their own), because a pathname change closes every open overlay.
export const Route = createFileRoute("/_authenticated/organization/settings")({
  validateSearch: validateOrgSettingsSearch,
  component: RouteComponent,
});

// The search params are the overlays' state, every key owned by one section (prefixed with its name). Any value is kept
// as a string (the router would parse `1` as a number); anything that is not a string or a number is dropped.
function validateOrgSettingsSearch(
  search: Record<string, unknown>,
): Record<string, string | undefined> {
  const out: Record<string, string | undefined> = {};
  for (const [key, value] of Object.entries(search))
    if (typeof value === "string" && value !== "") out[key] = value;
    else if (typeof value === "number") out[key] = String(value);
  return out;
}

// The blocker always blocks: the page lets a navigation with nothing unsaved straight through and asks inline only
// when a section has unsaved changes.
function RouteComponent() {
  const search = Route.useSearch();
  const navigate = useNavigate({ from: Route.fullPath });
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
  return (
    <OrgSettings
      navigationBlocker={navigationBlocker}
      search={search}
      onSearchChange={(patch, options) =>
        void navigate({
          search: (prev: Record<string, string | undefined>) => ({
            ...prev,
            ...patch,
          }),
          replace: options?.replace,
        })
      }
    />
  );
}
