import { useInfiniteQuery } from "@tanstack/react-query";

import { api } from "../api";

// The org-wide Activity feed's own query key — distinct from
// org-tenants.ts (org-scoped tenant/member management) and
// queries/account.ts's myActivityKey (the personal, self-scoped feed
// this screen mirrors the shape of, but with every identity/tenant of
// the organization instead of just the caller's own).
export const orgActivityKey = (orgID: string) => ["org-activity", orgID] as const;

// useInfiniteOrgActivity backs the Organization settings screen's
// Activity tab — same cursor "Load more" pattern as
// useInfiniteMyActivity (queries/account.ts). filters is part of the
// query key: changing any filter (tenant/user/action/date) starts a
// fresh paginated query rather than reusing one scoped to the old
// filters.
export function useInfiniteOrgActivity(
  orgID: string,
  filters: {
    tenant_id?: string;
    actor?: string;
    action?: string;
    from?: string;
    to?: string;
  },
) {
  return useInfiniteQuery({
    queryKey: [...orgActivityKey(orgID), filters] as const,
    queryFn: ({ pageParam }) =>
      api.organizations.activity(orgID, { ...filters, cursor: pageParam }),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (lastPage) =>
      lastPage.meta.has_more ? lastPage.meta.next_cursor : undefined,
  });
}
