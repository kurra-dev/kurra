import type { ReactNode } from "react";
import { Lock } from "lucide-react";

import { Card, CardTitle, CardDescription } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";

// EnterprisePanel is the "locked state, never a missing nav item"
// pattern (the functional design §3.5/§4) for any enterprise-gated
// capability — driven by a real GET .../entitlements flag
// (entitlement.Static{}-backed, always false in OSS), matching
// OrgSSO.dc.html's licensed/locked toggle. Originally screens/org.tsx-
// local (Org RBAC, SSO); extracted so screens/package-detail's
// governance panel can reuse it exactly rather than duplicating it.
//
// Locked state is a blurred preview + a mailto contact link, not a
// dead "View plans" button — there's no in-app purchase flow to send
// anyone to yet (see the wireframe migration tracker's
// CreateCustomRole.dc.html row). `preview` is the illustrative content
// shown blurred behind the overlay; callers that don't have one worth
// building get a generic set of placeholder bars instead.
export function EnterprisePanel({
  title,
  description,
  unlocked,
  loading,
  upsell,
  preview,
  children,
}: {
  title: string;
  description: string;
  unlocked?: boolean;
  loading: boolean;
  upsell: string;
  preview?: ReactNode;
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
          className="relative overflow-hidden rounded-[var(--radius)] border border-border"
        >
          <div
            className="pointer-events-none select-none space-y-2 p-4 opacity-50 blur-[2px]"
            aria-hidden="true"
          >
            {preview ?? (
              <>
                <Skeleton className="h-4 w-2/3" />
                <Skeleton className="h-4 w-1/2" />
                <Skeleton className="h-4 w-5/6" />
              </>
            )}
          </div>
          <div className="absolute inset-0 flex flex-col items-center justify-center gap-2 bg-surface-alt/70 px-4 py-8 text-center">
            <Lock className="h-5 w-5 text-text-muted" aria-hidden="true" />
            <p className="text-sm font-semibold text-text">
              Not included in your current plan
            </p>
            <p className="max-w-xs text-xs text-text-muted">{upsell}</p>
            <a
              href={`mailto:sales@kurra.dev?subject=${encodeURIComponent(`Upgrading to unlock ${title}`)}`}
              className="mt-1 text-sm font-medium text-accent hover:underline"
            >
              Contact sales →
            </a>
          </div>
        </div>
      )}
    </Card>
  );
}
