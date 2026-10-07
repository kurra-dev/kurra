// The page's URL params: each section that opens overlays through them contributes its own validator (its keys carry
// the section's prefix), and the route keeps what they accept.
import type { OrgSettingsSearch } from "./section-access";
import { validateWorkloadIdentitySearch } from "./workload-identity/workload-identity-model";

/**
 * The SSO section's overlay keys (`sso`, `ssoNew`, `ssoEdit`, ...): every key with that prefix is kept as a string (the
 * router would parse `1` as a number); anything else under it that is not a non-empty string or a number is dropped.
 */
function validateSsoSearch(search: Record<string, unknown>): OrgSettingsSearch {
  const out: Record<string, string | undefined> = {};
  for (const [key, value] of Object.entries(search)) {
    if (!key.startsWith("sso")) continue;
    if (typeof value === "string" && value !== "") out[key] = value;
    else if (typeof value === "number") out[key] = String(value);
  }
  return out;
}

const SECTION_VALIDATORS: readonly ((
  search: Record<string, unknown>,
) => OrgSettingsSearch)[] = [validateSsoSearch, validateWorkloadIdentitySearch];

/** Route `validateSearch`: a stale or malformed value is dropped, never thrown on. */
export function validateOrgSettingsSearch(
  search: Record<string, unknown>,
): OrgSettingsSearch {
  return Object.assign({}, ...SECTION_VALIDATORS.map((v) => v(search)));
}
