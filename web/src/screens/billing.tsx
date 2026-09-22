import { Check, X } from "lucide-react";
import { toast } from "sonner";

import { useAuth } from "@/lib/auth";
import {
  useBillingPlans,
  useBillingSubscription,
  useCreateCheckout,
} from "@/lib/queries/billing";
import { FEATURE_CATALOG } from "@/lib/entitlements";
import type { NotAvailable, Plan } from "@/lib/types";
import { PageHeader } from "@/components/page-header";
import { NotAvailableBanner } from "@/components/not-available-banner";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";

// Billing.dc.html's own gap-note, resolved: listPlansHandler/
// checkoutHandler already existed (enterprise/saas, a "saas"-tagged
// build only — kurra's own hosted product, never a self-hosted OSS/
// enterprise deployment), but nothing answered "what plan is this org
// on right now" — the one thing needed to gray out the org's own
// current plan instead of guessing (the wireframe's own mock hardcodes
// "Team" as current). GET .../billing/subscription closes that gap.
//
// Deliberately not the wireframe's static Free/Team/Enterprise mock:
// the real plan catalog is entirely operator-configured
// (KURRA_SAAS_PLAN_MAP_FILE), so this renders whatever's actually in
// it. Free is a synthetic card, not a catalog entry — there's no $0
// Stripe price for it, so plan_id "" (no subscription row at all) is
// what "on Free" really looks like server-side.
function featureLabel(feature: string): string {
  const known = FEATURE_CATALOG.find((f) => f.key === feature);
  return known?.label ?? feature;
}

function isNotAvailable(x: unknown): x is NotAvailable {
  return (
    !!x &&
    typeof x === "object" &&
    "status" in x &&
    x.status === "not_available"
  );
}

export function Billing() {
  const { me } = useAuth();
  const plans = useBillingPlans(me.organization.id);
  const subscription = useBillingSubscription(me.organization.id);
  const checkout = useCreateCheckout(me.organization.id);

  // A deployment not built with hosted billing reports NotAvailable from
  // both endpoints (same deployment, same answer either way) rather than
  // 404ing — see api.ts's own doc. Checking just one is enough; either
  // could in principle answer first.
  const notAvailableReason = isNotAvailable(plans.data)
    ? plans.data.reason
    : isNotAvailable(subscription.data)
      ? subscription.data.reason
      : undefined;
  const planList = plans.data && !isNotAvailable(plans.data) ? plans.data.data : undefined;
  const currentSubscription =
    subscription.data && !isNotAvailable(subscription.data) ? subscription.data : undefined;

  function handleCheckout(priceID: string) {
    checkout.mutate(priceID, {
      onSuccess: (result) => {
        window.location.href = result.checkout_url;
      },
      onError: (err) =>
        toast.error(`Couldn't start checkout: ${(err as Error).message}`),
    });
  }

  return (
    <div>
      <PageHeader
        title="Plans"
        subtitle="Reached from every &ldquo;View plans&rdquo; link across the console."
      />

      {notAvailableReason && <NotAvailableBanner reason={notAvailableReason} />}

      {!notAvailableReason && (plans.isLoading || subscription.isLoading) && (
        <div className="grid gap-4 sm:grid-cols-3">
          <Skeleton className="h-80 w-full" />
          <Skeleton className="h-80 w-full" />
          <Skeleton className="h-80 w-full" />
        </div>
      )}

      {!notAvailableReason && planList && currentSubscription && (
        <div className="grid gap-4 sm:grid-cols-3">
          <FreeCard isCurrent={currentSubscription.plan_id === ""} />
          {planList.map((plan) => (
            <PlanCard
              key={plan.price_id}
              plan={plan}
              isCurrent={plan.plan_id === currentSubscription.plan_id}
              onCheckout={() => handleCheckout(plan.price_id)}
              checkingOut={checkout.isPending}
            />
          ))}
        </div>
      )}
    </div>
  );
}

function PlanFeatureList({ features }: { features: string[] }) {
  const included = new Set(features);
  return (
    <ul className="mb-5 flex-1 space-y-1.5">
      {FEATURE_CATALOG.map((f) => {
        const has = included.has(f.key as string);
        return (
          <li
            key={f.key}
            className={`flex items-start gap-2 text-sm ${has ? "text-text-muted" : "text-text-faint"}`}
          >
            {has ? (
              <Check className="mt-0.5 h-3.5 w-3.5 shrink-0 text-success" aria-hidden="true" />
            ) : (
              <X className="mt-0.5 h-3.5 w-3.5 shrink-0 text-text-faint" aria-hidden="true" />
            )}
            {featureLabel(f.key)}
          </li>
        );
      })}
    </ul>
  );
}

function FreeCard({ isCurrent }: { isCurrent: boolean }) {
  return (
    <div
      className={`flex flex-col rounded-[var(--radius)] border bg-surface p-5 shadow-sm ${isCurrent ? "border-accent ring-1 ring-accent" : "border-border"}`}
    >
      <div className="mb-1 flex items-center justify-between">
        <span className="text-base font-bold">Free</span>
        {isCurrent && (
          <span className="rounded-full bg-accent-soft px-2.5 py-0.5 text-[10px] font-bold text-accent">
            CURRENT PLAN
          </span>
        )}
      </div>
      <div className="mb-3 text-2xl font-bold">
        $0 <span className="text-xs font-medium text-text-faint">/ month</span>
      </div>
      <PlanFeatureList features={[]} />
      {isCurrent ? (
        <Button disabled variant="outline" className="w-full">
          Current plan
        </Button>
      ) : (
        <p className="text-center text-xs text-text-muted">
          Downgrading isn&apos;t self-serve yet. Contact support.
        </p>
      )}
    </div>
  );
}

function PlanCard({
  plan,
  isCurrent,
  onCheckout,
  checkingOut,
}: {
  plan: Plan;
  isCurrent: boolean;
  onCheckout: () => void;
  checkingOut: boolean;
}) {
  return (
    <div
      className={`flex flex-col rounded-[var(--radius)] border bg-surface p-5 shadow-sm ${isCurrent ? "border-accent ring-1 ring-accent" : "border-border"}`}
    >
      <div className="mb-1 flex items-center justify-between">
        <span className="text-base font-bold capitalize">{plan.plan_id}</span>
        {isCurrent && (
          <span className="rounded-full bg-accent-soft px-2.5 py-0.5 text-[10px] font-bold text-accent">
            CURRENT PLAN
          </span>
        )}
      </div>
      {plan.display_price && (
        <div className="mb-1 text-2xl font-bold">{plan.display_price}</div>
      )}
      <div className="mb-3 text-xs text-text-muted">
        {plan.max_tenants.toLocaleString()} tenants · {plan.max_upstreams.toLocaleString()} upstreams / tenant
      </div>
      <PlanFeatureList features={plan.features} />
      {isCurrent ? (
        <Button disabled variant="outline" className="w-full">
          Current plan
        </Button>
      ) : (
        <Button onClick={onCheckout} disabled={checkingOut} className="w-full">
          {checkingOut ? "Redirecting…" : "Upgrade"}
        </Button>
      )}
    </div>
  );
}
