// Shapes the Policies page reads (SettingsMap, Tenant.settings).
import type { Schema } from "./api-types";

/** The free-form settings bag tenants and organizations both carry (tenancy.EffectiveSettings). */
export type SettingsMap = Record<string, unknown>;

/**
 * GET /api/v1/tenants/{t}/settings?include=own, normalized: `effective` is the organization-merged view; `own` is the
 * tenant's unmerged map (what PUT replaces), undefined when the server predates `include=own` (it answers with the
 * flat merged map and ignores the parameter).
 */
export interface TenantSettingsView {
  effective: SettingsMap;
  own: SettingsMap | undefined;
}

/** GET /api/v1/organizations/{org}/tenants: each row carries the tenant's own, unmerged settings. Only what the page reads. */
export type TenantWithSettings = Pick<
  Schema<"OrgTenant">,
  "id" | "organization_id" | "name" | "slug" | "settings"
>;
