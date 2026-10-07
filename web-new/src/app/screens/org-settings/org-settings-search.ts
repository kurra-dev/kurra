// The page's URL params: each section that opens overlays through them contributes its own validator (its keys carry
// the section's prefix), and the route keeps what they accept.
import type { OrgSettingsSearch } from "./section-access";
import { validateWorkloadIdentitySearch } from "./workload-identity/workload-identity-model";

const SECTION_VALIDATORS: readonly ((
  search: Record<string, unknown>,
) => OrgSettingsSearch)[] = [validateWorkloadIdentitySearch];

/** Route `validateSearch`: a stale or malformed value is dropped, never thrown on. */
export function validateOrgSettingsSearch(
  search: Record<string, unknown>,
): OrgSettingsSearch {
  return Object.assign({}, ...SECTION_VALIDATORS.map((v) => v(search)));
}
