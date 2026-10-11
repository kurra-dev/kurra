import { linkForId } from "../../layout/nav";
import { APP_BASE } from "../../lib/paths";

// Where the cold start sends people (full navigations). A page that is not built yet has no link: `tokens` is
// undefined until the Tokens page exists, and the cold start shows that step as unavailable.
export const coldStartLinks = {
  upstreams: `${APP_BASE}/registry/mirrors`,
  tokens: linkForId("access.tokens"),
  // The tenant's object storage.
  storage: `${APP_BASE}/registry/storage`,
} as const;
