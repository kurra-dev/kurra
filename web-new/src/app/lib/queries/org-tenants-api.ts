// Reading an organization's tenants (GET /organizations/{o}/tenants). Kept apart from ./org-tenants (the write calls,
// which import the shell's keys) so the shell's menu count and the Tenants screen share one reader without an import cycle.
import { request } from "../api";
import { queryString } from "../query-string";
import type { OrgTenant } from "../types-shell";

/** Server page size (the most it allows). */
const PAGE = 200;
/** A guard against a cursor that never ends: 5,000 tenants is far beyond any organization. */
const MAX_PAGES = 25;

export const orgTenantsPath = (orgId: string) =>
  `/api/v1/organizations/${orgId}/tenants`;

interface Page {
  data: OrgTenant[];
  /** `total` is the number of tenants the request lists across all pages. */
  meta: { has_more: boolean; next_cursor?: string; total: number };
}

export interface OrgTenantsResult {
  tenants: OrgTenant[];
  /** The server's count of tenants it lists (`meta.total`). */
  total: number;
}

/** Every tenant of the organization, by name (the server's order), reading each page. */
export async function listOrgTenants(
  orgId: string,
  options: { includeDeleted?: boolean } = {},
  signal?: AbortSignal,
): Promise<OrgTenantsResult> {
  const tenants: OrgTenant[] = [];
  let total = 0;
  let cursor: string | undefined;
  for (let i = 0; i < MAX_PAGES; i++) {
    const query = queryString({
      limit: PAGE,
      include_deleted: options.includeDeleted ? true : undefined,
      cursor,
    });
    const page = await request<Page>(
      "GET",
      `${orgTenantsPath(orgId)}${query}`,
      undefined,
      { signal },
    );
    tenants.push(...page.data);
    total = page.meta.total;
    cursor = page.meta.has_more ? page.meta.next_cursor : undefined;
    if (!cursor) break;
  }
  return { tenants, total };
}

/** How many tenants the organization has, for the menu: the server's `meta.total` from the first page. */
export async function countOrgTenants(
  orgId: string,
  signal?: AbortSignal,
): Promise<number> {
  const first = await request<Page>(
    "GET",
    `${orgTenantsPath(orgId)}${queryString({ limit: PAGE })}`,
    undefined,
    { signal },
  );
  return first.meta.total;
}
