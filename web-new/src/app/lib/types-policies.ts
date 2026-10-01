// Response shapes the Policies page reads (web/src/lib/types.ts: SettingsMap, Tenant.settings).

/** The free-form settings bag tenants and organizations both carry (tenancy.EffectiveSettings). */
export type SettingsMap = Record<string, unknown>;

/** GET /api/v1/organizations/{org}/tenants: each row carries the tenant's own, unmerged settings. */
export interface TenantWithSettings {
  id: string;
  organization_id: string;
  name: string;
  slug: string;
  settings?: SettingsMap;
}
