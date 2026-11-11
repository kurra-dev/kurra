import { useCallback, useRef } from "react";

import { useToast } from "@/components/toast";

import { useApiErrorCopy } from "../lib/api-error-copy";
import { shellApi } from "../lib/queries/shell";
import { useLayoutMessages } from "./layout.messages";
import { searchHref } from "./nav";
import { landingAfterSwitch } from "./scope";

/**
 * Re-scopes the session to `tenantId`, then leaves with a full navigation (every cached query is tenant scoped): to
 * the same page when the new scope's menu has it, else the section's first sub-link. `currentId` is the page's
 * NAV_ITEMS id. A failure shows a toast; a second call while one is in flight does nothing.
 */
export function useSwitchTenant(currentId: string | null) {
  const toast = useToast();
  const m = useLayoutMessages();
  const errorCopy = useApiErrorCopy();
  const switching = useRef(false);
  return useCallback(
    async (tenantId: string) => {
      if (switching.current) return;
      switching.current = true;
      try {
        await shellApi.switchTenant(tenantId);
        const fresh = await shellApi.me();
        window.location.assign(
          landingAfterSwitch({
            permissions: fresh.permissions,
            currentId,
            currentUrl: window.location.href,
            searchUrl: searchHref,
          }),
        );
      } catch (error) {
        switching.current = false;
        toast.error(m.switchTenantFailed(errorCopy(error).reason));
      }
    },
    [currentId, toast, m, errorCopy],
  );
}
