import { Lock } from "lucide-react";

import { useAuth } from "@/lib/auth";
import { useEntitlements } from "@/lib/queries/org";
import { PageHeader } from "@/components/page-header";
import { Card, CardTitle, CardDescription } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";

// Org RBAC and SSO connection setup are enterprise-only — reachable from
// nav on every tier, rendering a locked/upsell state on an unlicensed
// deployment rather than a 404 or a hidden nav item. See
// the functional design §3.5 and §4, and OrgSSO.dc.html's own
// licensed/locked toggle.
//
// The locked state is real (driven by GET .../entitlements, which is
// entitlement.Static{}-backed and always false in OSS). The *unlocked*
// state below is intentionally not a full data table — this pass didn't
// verify enterprise/orgrbac's or enterprise/sso's actual route
// contracts closely enough to wire real CRUD against them (private
// submodule) — see the frontend implementation plan's scope notes.
export function Org() {
  const { me } = useAuth();
  const entitlements = useEntitlements(me.organization.id);

  return (
    <div>
      <PageHeader title="Org settings" subtitle={me.organization.name} />

      <div className="grid gap-4 sm:grid-cols-2">
        <EnterprisePanel
          title="Org-level roles"
          description="Owner / Auditor / Member — access across every tenant in the org."
          unlocked={entitlements.data?.advanced_rbac}
          loading={entitlements.isLoading}
          upsell="Upgrade to assign org-wide roles across all tenants."
        />
        <EnterprisePanel
          title="SSO connections"
          description="SAML or OIDC, one login for the whole org."
          unlocked={entitlements.data?.sso}
          loading={entitlements.isLoading}
          upsell="Upgrade to add a SAML or OIDC connection."
        />
      </div>
    </div>
  );
}

function EnterprisePanel({
  title,
  description,
  unlocked,
  loading,
  upsell,
}: {
  title: string;
  description: string;
  unlocked?: boolean;
  loading: boolean;
  upsell: string;
}) {
  return (
    <Card className="relative overflow-hidden">
      <CardTitle className="flex items-center gap-2">
        {title}
        <span className="rounded-full border border-border-strong bg-surface-alt px-2 py-0.5 text-[10px] font-semibold uppercase tracking-wide text-text-muted">
          Enterprise
        </span>
      </CardTitle>
      <CardDescription className="mb-3">{description}</CardDescription>

      {loading && <Skeleton className="h-24 w-full" />}

      {!loading && unlocked && (
        <p className="text-sm text-text-muted">
          Licensed on this organization — configured via the enterprise console.
        </p>
      )}

      {!loading && !unlocked && (
        <div
          aria-disabled="true"
          className="flex flex-col items-center gap-2 rounded-[var(--radius)] border border-dashed border-border bg-surface-alt px-4 py-8 text-center"
        >
          <Lock className="h-5 w-5 text-text-muted" aria-hidden="true" />
          <p className="text-sm text-text-muted">
            <b className="text-text">Enterprise feature.</b> {upsell}
          </p>
          <Button size="sm" variant="outline" className="mt-1" asChild>
            <a href="https://kurra.dev/pricing" target="_blank" rel="noreferrer">
              View plans
            </a>
          </Button>
        </div>
      )}
    </Card>
  );
}
