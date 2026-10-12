import { APP_BASE } from "../../lib/paths";

// Where the cold start sends people (full navigations).
export const coldStartLinks = {
  upstreams: `${APP_BASE}/registry/mirrors`,
  servicePrincipals: `${APP_BASE}/access/service-principals`,
  // The tenant's object storage.
  storage: `${APP_BASE}/registry/storage`,
} as const;
