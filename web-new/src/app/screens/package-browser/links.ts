// Where the cold start sends people until the new app has those pages. These are the existing app's routes
// (same origin, shared session), so they are full navigations. Swap for router links as pages land.
export const OLD_APP_BASE = "/dashboard";

export const coldStartLinks = {
  upstreams: `${OLD_APP_BASE}/registry/upstreams`,
  tokens: `${OLD_APP_BASE}/access/tokens`,
  tenant: (tenantID: string) =>
    `${OLD_APP_BASE}/organization/tenants/${tenantID}`,
} as const;
