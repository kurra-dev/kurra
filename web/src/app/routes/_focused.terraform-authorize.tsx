import { createFileRoute } from "@tanstack/react-router";

import { requireTenant } from "../lib/guards";
import { TerraformAuthorize } from "../screens/terraform-authorize";

// /dashboard/terraform-authorize?redirect_uri=...&state=...&client_id=...&code_challenge=...&code_challenge_method=...
// Where `terraform login` and `tofu login` send the browser (GET /oauth/terraform/authz redirects here when
// KURRA_TERRAFORM_LOGIN_NEW_CONSOLE is on). Under `_focused`: signed in, but no app frame. The page checks the
// parameters itself; the route passes them through as plain strings and decides nothing.
const read = (search: Record<string, unknown>, key: string): string =>
  typeof search[key] === "string" ? search[key] : "";

export const Route = createFileRoute("/_focused/terraform-authorize")({
  validateSearch: (search: Record<string, unknown>) => ({
    redirect_uri: read(search, "redirect_uri"),
    state: read(search, "state"),
    client_id: read(search, "client_id"),
    code_challenge: read(search, "code_challenge"),
    code_challenge_method: read(search, "code_challenge_method"),
  }),
  beforeLoad: ({ context }) => ({ me: requireTenant(context.me) }),
  component: RouteComponent,
});

function RouteComponent() {
  return <TerraformAuthorize search={Route.useSearch()} />;
}
