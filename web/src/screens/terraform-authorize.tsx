import { useState } from "react";
import { Terminal } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Avatar, AvatarFallback } from "@/components/ui/avatar";
import { api, APIError } from "@/lib/api";
import type { Me } from "@/lib/types";

// The five login.v1 fields internal/api/terraform_oauth.go's
// terraformAuthzHandler already validated before redirecting the
// browser to this screen — re-validated again server-side by
// terraformAuthorizeHandler when "Authorize" posts them back, so a
// missing/tampered value here only ever degrades to the friendly error
// below, never a security boundary of its own.
export interface TerraformAuthorizeSearch {
  redirect_uri: string;
  state: string;
  client_id: string;
  code_challenge: string;
  code_challenge_method: string;
}

// TerraformAuthorize is `terraform login`/`tofu login`'s browser step —
// what internal/api/terraform_oauth.go's GET /oauth/terraform/authz
// redirects a signed-in visitor to (routes/terraform-authorize.tsx wires
// this up; see its doc for why this isn't nested under
// /_authenticated's AppShell). One click posts search back to POST
// /oauth/terraform/authorize (api.terraform.authorize), which mints a
// signed authorization code and returns the CLI's loopback redirect_uri
// — navigated to directly, since it's the CLI's own listener, not a
// route this SPA's router knows about.
export function TerraformAuthorize({
  me,
  search,
}: {
  me: Me;
  search: TerraformAuthorizeSearch;
}) {
  const [error, setError] = useState<string | null>(null);
  const [pending, setPending] = useState(false);

  const identityLabel = me.name || me.login || me.user_id;
  const initials = identityLabel.slice(0, 2).toUpperCase();

  const missingField =
    !search.redirect_uri ||
    !search.state ||
    !search.client_id ||
    !search.code_challenge ||
    !search.code_challenge_method;

  async function handleAuthorize() {
    setPending(true);
    setError(null);
    try {
      const { redirect_uri } = await api.terraform.authorize(search);
      window.location.href = redirect_uri;
    } catch (err) {
      setPending(false);
      setError(
        err instanceof APIError
          ? err.message
          : "Something went wrong — try again.",
      );
    }
  }

  return (
    <main className="flex min-h-screen items-center justify-center bg-bg px-4">
      <div className="w-full max-w-[420px] rounded-[10px] border border-border bg-surface p-8 shadow-lg">
        <div className="mb-5 flex items-center gap-2.5 border-b border-border pb-4">
          <span className="flex h-[34px] w-[34px] shrink-0 items-center justify-center rounded-[var(--radius)] bg-surface-alt text-text-muted">
            <Terminal className="h-[18px] w-[18px]" aria-hidden="true" />
          </span>
          <div>
            <div className="text-sm font-bold text-text">Terraform CLI</div>
            <div className="mt-0.5 font-mono text-[11px] text-text-muted">
              terraform login {window.location.host}
            </div>
          </div>
        </div>

        <h1 className="mb-1.5 text-[17px] font-bold tracking-tight text-text">
          Authorize Terraform CLI
        </h1>
        {missingField ? (
          <p className="text-sm text-danger">
            This link is missing required parameters — go back to your terminal
            and re-run <code>terraform login</code>.
          </p>
        ) : (
          <>
            <p className="mb-5 text-[12.5px] leading-[1.55] text-text-muted">
              Your terminal is waiting for this — running{" "}
              <code>terraform login</code> opened this tab to generate an API
              token (client &quot;{search.client_id}&quot;) and hand it back
              to the CLI.
            </p>

            <div className="mb-[18px] flex items-center gap-2.5 rounded-[var(--radius)] border border-border bg-surface-alt px-3 py-2.5">
              <Avatar className="h-[26px] w-[26px] text-[10px]">
                <AvatarFallback>{initials}</AvatarFallback>
              </Avatar>
              <div>
                <div className="text-[12.5px] font-semibold text-text">
                  {identityLabel}
                </div>
                <div className="text-[11px] text-text-muted">
                  {me.organization.name} / {me.tenant.name}
                </div>
              </div>
            </div>

            <p className="mb-[22px] rounded-[var(--radius)] border border-border bg-surface-alt px-3.5 py-2.5 text-[11.5px] leading-[1.6] text-text-muted">
              This creates a personal API token — the same kind you&apos;d
              create yourself under Account → Your tokens — scoped to your
              existing permissions. It grants nothing beyond what you can
              already do signed in.
            </p>

            {error && (
              <p className="mb-4 text-sm font-semibold text-danger">{error}</p>
            )}
            <div className="flex gap-2.5">
              <Button
                variant="outline"
                className="flex-1"
                onClick={() => {
                  window.location.href = "/dashboard/packages";
                }}
                disabled={pending}
              >
                Cancel
              </Button>
              <Button
                className="flex-1"
                onClick={handleAuthorize}
                disabled={pending}
              >
                {pending ? "Authorizing…" : "Authorize"}
              </Button>
            </div>
          </>
        )}
      </div>
    </main>
  );
}
