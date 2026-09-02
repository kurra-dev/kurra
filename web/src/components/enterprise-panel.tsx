import type { ReactNode } from "react";
import { Lock } from "lucide-react";

import { Card, CardTitle, CardDescription } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";

// EnterprisePanel is the "locked state, never a missing nav item"
// pattern (the functional design §3.5/§4) for any enterprise-gated
// capability — driven by a real GET .../entitlements flag
// (entitlement.Static{}-backed, always false in OSS), matching
// OrgSSO.dc.html's licensed/locked toggle. Originally screens/org.tsx-
// local (Org RBAC, SSO); extracted so screens/package-detail.tsx's
// governance panel can reuse it exactly rather than duplicating it.
export function EnterprisePanel({
  title,
  description,
  unlocked,
  loading,
  upsell,
  children,
}: {
  title: string;
  description: string;
  unlocked?: boolean;
  loading: boolean;
  upsell: string;
  children: ReactNode;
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

      {!loading && unlocked && children}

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
            <a
              href="https://kurra.dev/pricing"
              target="_blank"
              rel="noreferrer"
            >
              View plans
            </a>
          </Button>
        </div>
      )}
    </Card>
  );
}
