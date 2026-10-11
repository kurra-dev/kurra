// Shapes of Organization > Settings (internal/api/organizations.go, org.Organization), from the generated schema.
import type { Schema } from "./api-types";

/** GET /api/v1/organizations/{org}: the record. The API has no slug or creator for an organization. */
export type OrganizationRecord = Schema<"Organization">;
