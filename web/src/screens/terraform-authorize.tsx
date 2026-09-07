import { useState } from "react";

import { Button } from "@/components/ui/button";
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
      <div className="w-full max-w-sm rounded-[var(--radius)] border border-border bg-surface p-8 shadow-sm">
        <div className="mb-6 font-mono text-lg font-semibold tracking-tight text-text">
          Kurra
        </div>
        <h1 className="mb-3 text-lg font-semibold text-text">
          Authorize the Terraform CLI
        </h1>
        {missingField ? (
          <p className="text-sm text-danger">
            This link is missing required parameters — go back to your terminal
            and re-run <code>terraform login</code>.
          </p>
        ) : (
          <>
            <p className="mb-6 text-sm text-text-muted">
              A CLI on this machine (client &quot;{search.client_id}&quot;) is
              requesting a Kurra access token, signed in to the{" "}
              <span className="font-semibold text-text">{me.tenant.name}</span>{" "}
              tenant.
            </p>
            {error && (
              <p className="mb-4 text-sm font-semibold text-danger">{error}</p>
            )}
            <Button
              className="w-full"
              onClick={handleAuthorize}
              disabled={pending}
            >
              {pending ? "Authorizing…" : "Authorize"}
            </Button>
            <p className="mt-4 text-xs leading-relaxed text-text-muted">
              The token issued to the CLI carries the same tenant and role
              permissoins as your current session via a new, separately
              revocable credential, never your session cookie itself.
            </p>
          </>
        )}
      </div>
    </main>
  );
}
