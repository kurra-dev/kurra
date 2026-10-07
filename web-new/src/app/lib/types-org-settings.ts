// Response shapes of Organization > Settings (internal/api/organizations.go, org.Organization).

/** GET /api/v1/organizations/{org}: the record. The API has no slug or creator for an organization. */
export interface OrganizationRecord {
  id: string;
  name: string;
  max_tenants: number;
  /** The seat limit; 0 is unlimited. Shown on Usage, not here. */
  max_members: number;
  created_at: string;
  settings?: Record<string, unknown>;
}
