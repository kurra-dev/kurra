import { useEffect, useState } from "react";
import { ChevronRight } from "lucide-react";

import { Button } from "@/components/ui/button";
import { api, APIError } from "@/lib/api";

type OrganizationChoice = {
  id: string;
  name: string;
  role: string;
  tenant_count: number;
};

type SelectOrganizationInfo = {
  login: string;
  name: string;
  avatar_url: string;
  organizations: OrganizationChoice[];
};

// SelectOrganization is where internal/githubauth.CallbackHandler
// redirects a returning identity whose user has live memberships in
// more than one organization — see ErrSelectOrganizationRequired's doc.
// Multi-tenant membership *within* one organization never reaches this
// screen; the existing org/tenant switcher already covers that.
export function SelectOrganization({ token }: { token: string }) {
  const [info, setInfo] = useState<SelectOrganizationInfo | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [pendingOrgID, setPendingOrgID] = useState<string | null>(null);
  const [creatingNewOrg, setCreatingNewOrg] = useState(false);
  const [actionError, setActionError] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    api.githubSelectOrganization
      .info(token)
      .then((data) => {
        if (!cancelled) setInfo(data);
      })
      .catch((err: unknown) => {
        if (cancelled) return;
        setLoadError(
          err instanceof APIError
            ? err.message
            : "This link is invalid or has expired — go back and sign in again.",
        );
      });
    return () => {
      cancelled = true;
    };
  }, [token]);

  async function choose(organizationID: string) {
    setPendingOrgID(organizationID);
    setActionError(null);
    try {
      await api.githubSelectOrganization.complete({
        token,
        organization_id: organizationID,
      });
      window.location.href = "/dashboard/packages";
    } catch (err) {
      setPendingOrgID(null);
      setActionError(
        err instanceof APIError ? err.message : "Something went wrong — try again.",
      );
    }
  }

  async function createNewOrganization() {
    setCreatingNewOrg(true);
    setActionError(null);
    try {
      const { onboarding_token } =
        await api.githubSelectOrganization.newOrganization(token);
      window.location.href = `/dashboard/onboarding?token=${encodeURIComponent(onboarding_token)}`;
    } catch (err) {
      setCreatingNewOrg(false);
      setActionError(
        err instanceof APIError ? err.message : "Something went wrong — try again.",
      );
    }
  }

  return (
    <main className="flex min-h-screen items-center justify-center bg-bg px-4">
      <div className="w-full max-w-[460px] rounded-[10px] border border-border bg-surface p-9 pb-[26px] shadow-lg">
        {loadError ? (
          <p className="text-sm text-danger">{loadError}</p>
        ) : !info ? (
          <p className="text-sm text-text-muted">Loading…</p>
        ) : (
          <>
            <div className="mb-[22px] border-b border-border pb-[18px]">
              <div className="text-[13px] font-semibold text-text">
                Signed in as {info.login}
              </div>
              <div className="text-[11.5px] text-text-muted">
                via GitHub — member of {info.organizations.length}{" "}
                {info.organizations.length === 1 ? "organization" : "organizations"}
              </div>
            </div>

            <h1 className="mb-1.5 text-[17px] font-bold tracking-tight text-text">
              Choose an organization
            </h1>
            <p className="mb-5 text-[12.5px] leading-[1.55] text-text-muted">
              This GitHub identity belongs to more than one kurra
              organization. Pick one to continue — you can switch anytime
              from the org switcher in the top bar.
            </p>

            <div className="mb-[18px] overflow-hidden rounded-[var(--radius)] border border-border">
              {info.organizations.map((org, i) => (
                <button
                  key={org.id}
                  type="button"
                  onClick={() => choose(org.id)}
                  disabled={pendingOrgID !== null || creatingNewOrg}
                  className={`flex w-full items-center gap-3 px-3.5 py-3 text-left hover:bg-surface-alt disabled:opacity-50 ${i > 0 ? "border-t border-border" : ""}`}
                >
                  <span className="flex h-[34px] w-[34px] shrink-0 items-center justify-center rounded-[var(--radius)] bg-accent-soft text-xs font-bold text-text">
                    {org.name.slice(0, 2).toUpperCase()}
                  </span>
                  <span className="min-w-0 flex-1">
                    <span className="block truncate text-[13px] font-semibold text-text">
                      {org.name}
                    </span>
                    <span className="block text-[11.5px] text-text-muted">
                      {org.tenant_count}{" "}
                      {org.tenant_count === 1 ? "tenant" : "tenants"}
                    </span>
                  </span>
                  {org.role && (
                    <span className="shrink-0 rounded-full border border-border-strong bg-surface-alt px-2.5 py-0.5 text-[10.5px] font-semibold text-text-muted">
                      {org.role}
                    </span>
                  )}
                  <ChevronRight className="h-3.5 w-3.5 shrink-0 text-text-muted" aria-hidden="true" />
                </button>
              ))}
            </div>

            {actionError && (
              <p className="mb-3 text-sm font-semibold text-danger">
                {actionError}
              </p>
            )}

            <div className="my-4 flex items-center gap-2.5">
              <div className="h-px flex-1 bg-border" />
              <span className="text-[10.5px] uppercase tracking-wide text-text-muted">
                or
              </span>
              <div className="h-px flex-1 bg-border" />
            </div>
            <Button
              type="button"
              variant="outline"
              className="w-full"
              onClick={createNewOrganization}
              disabled={pendingOrgID !== null || creatingNewOrg}
            >
              {creatingNewOrg ? "Creating…" : "+ Create a new organization"}
            </Button>
          </>
        )}
      </div>
    </main>
  );
}
