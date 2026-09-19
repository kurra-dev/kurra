import { useEffect, useState, type FormEvent } from "react";

import { Avatar, AvatarImage, AvatarFallback } from "@/components/ui/avatar";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { api, APIError } from "@/lib/api";

type OnboardingInfo = {
  login: string;
  name: string;
  avatar_url: string;
  has_existing_membership: boolean;
};

// Onboarding is where internal/githubauth.CallbackHandler redirects a
// signed-out browser instead of auto-creating an organization with a
// profile-derived name — see ErrOnboardingRequired's doc. Also reached
// from the select-organization screen's "+ Create a new organization"
// action (has_existing_membership true in that case), reusing this same
// form: the backend branches on whether the token carries an existing
// user id, this screen only changes its copy.
export function Onboarding({ token }: { token: string }) {
  const [info, setInfo] = useState<OnboardingInfo | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [orgName, setOrgName] = useState("");
  const [tenantName, setTenantName] = useState("Production");
  const [submitError, setSubmitError] = useState<string | null>(null);
  const [pending, setPending] = useState(false);

  useEffect(() => {
    let cancelled = false;
    api.githubOnboarding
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

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    setPending(true);
    setSubmitError(null);
    try {
      await api.githubOnboarding.complete({
        token,
        org_name: orgName,
        tenant_name: tenantName,
      });
      window.location.href = "/dashboard/packages";
    } catch (err) {
      setPending(false);
      setSubmitError(
        err instanceof APIError ? err.message : "Something went wrong — try again.",
      );
    }
  }

  return (
    <main className="flex min-h-screen items-center justify-center bg-bg px-4">
      <div className="w-full max-w-[440px] rounded-[10px] border border-border bg-surface p-9 pb-[30px] shadow-lg">
        {loadError ? (
          <p className="text-sm text-danger">{loadError}</p>
        ) : !info ? (
          <p className="text-sm text-text-muted">Loading…</p>
        ) : (
          <>
            <div className="mb-[22px] flex items-center gap-2.5 border-b border-border pb-[18px]">
              <Avatar className="h-8 w-8">
                {info.avatar_url && <AvatarImage src={info.avatar_url} alt="" />}
                <AvatarFallback>
                  {(info.name || info.login).slice(0, 2).toUpperCase()}
                </AvatarFallback>
              </Avatar>
              <div>
                <div className="text-[13px] font-semibold text-text">
                  Signed in as {info.login}
                </div>
                <div className="text-[11.5px] text-text-muted">
                  {info.has_existing_membership
                    ? "via GitHub"
                    : "via GitHub — not yet a member of any organization"}
                </div>
              </div>
            </div>

            <h1 className="mb-1.5 text-[17px] font-bold tracking-tight text-text">
              {info.has_existing_membership
                ? "Create a new organization"
                : "Create your organization"}
            </h1>
            <p className="mb-[22px] text-[12.5px] leading-[1.55] text-text-muted">
              {info.has_existing_membership
                ? "This creates a brand-new organization with you as its first Owner, alongside the ones you already belong to."
                : "This GitHub identity isn't a member of any kurra organization yet. Creating one makes you its first Owner, with one tenant to get started."}
            </p>

            <form onSubmit={handleSubmit}>
              <div className="mb-4">
                <Label htmlFor="org-name" className="mb-1.5 block text-[11.5px] font-semibold text-text-muted">
                  Organization name
                </Label>
                <Input
                  id="org-name"
                  placeholder="e.g. Acme Corp"
                  value={orgName}
                  onChange={(e) => setOrgName(e.target.value)}
                  required
                />
              </div>
              <div className="mb-4">
                <Label htmlFor="tenant-name" className="mb-1.5 block text-[11.5px] font-semibold text-text-muted">
                  First tenant name
                </Label>
                <Input
                  id="tenant-name"
                  value={tenantName}
                  onChange={(e) => setTenantName(e.target.value)}
                  required
                />
                <p className="mt-1.5 text-[11px] text-text-muted">
                  You can rename this or add more tenants later — see
                  Organization → Tenants.
                </p>
              </div>
              {submitError && (
                <p className="mb-3 text-sm font-semibold text-danger">
                  {submitError}
                </p>
              )}
              <Button type="submit" className="w-full" disabled={pending}>
                {pending ? "Creating…" : "Create organization"}
              </Button>
            </form>

            {!info.has_existing_membership && (
              <>
                <div className="my-5 flex items-center gap-2.5">
                  <div className="h-px flex-1 bg-border" />
                  <span className="text-[10.5px] uppercase tracking-wide text-text-muted">
                    or
                  </span>
                  <div className="h-px flex-1 bg-border" />
                </div>
                <p className="rounded-[var(--radius)] border border-border bg-surface-alt px-3.5 py-3 text-[11.5px] leading-[1.55] text-text-muted">
                  Joining an existing org instead? Ask an admin there to
                  invite your GitHub account under Access → Users. Next
                  time you sign in, you&apos;ll land straight in their
                  console — this screen only appears for an identity with
                  no membership at all.
                </p>
              </>
            )}
          </>
        )}
      </div>
    </main>
  );
}
