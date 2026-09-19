import { Children, isValidElement, type ReactNode } from "react";
import { Ban, CheckCircle2, Lock, TriangleAlert } from "lucide-react";

import { Badge, type BadgeProps } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { cn } from "@/lib/utils";
import type { GovernanceStatus } from "@/lib/types";

// The full 3-value decision an artifact can carry (GovernanceStatus's
// own inline type) — distinct from the exported GovernanceDecision,
// which only covers the two values an override action can *set*
// ("allow" isn't a settable override, it's the absence of one).
type Verdict = GovernanceStatus["decision"];

const VERDICT_LABEL: Record<Verdict, string> = {
  allow: "Allowed",
  quarantine: "Isolated",
  block: "Denylisted",
};

// Fixed (not token-driven) colors for the verdict band only — deliberate,
// matching the wireframe's own source (PackageSearch.dc.html hardcodes
// #6EE7B7/#FBBF24/#FCA5A5 here rather than using its themed tokens). The
// band is always a dark "verdict stamp" regardless of page theme — using
// bg-primary/text-* (theme-inverting) was tried first and confirmed
// broken in dark mode: --success/--warning/--danger's dark-theme values
// are tuned for a dark *page* background, but bg-primary flips the band
// itself light in dark mode, washing them out. Values below are the same
// dark-mode token values, just applied unconditionally since this
// element never actually goes light.
const VERDICT_COLOR_CLASS: Record<Verdict, string> = {
  allow: "text-[oklch(68%_0.13_155)]",
  quarantine: "text-[#fbbf24]",
  block: "text-[#e85854]",
};

const VERDICT_ICON: Record<Verdict, typeof CheckCircle2> = {
  allow: CheckCircle2,
  quarantine: TriangleAlert,
  block: Ban,
};

// TrustLedger is the consolidated Governance/Reputation/Advisory-
// quarantine module (see PackageSearch.dc.html's .trust/.trust-band) —
// one dark verdict band over a shared ledger of TrustLedgerRow children,
// replacing three separately carded panels that used to each repeat a
// border/shadow/header. verdict is a.governance.decision, the one real
// enforcement outcome: an automated advisory-quarantine decision already
// flows into that same field (see AdvisoryQuarantinePanel's own doc), so
// there's no separate "combine three verdicts" logic needed here.
export function TrustLedger({
  verdict,
  children,
}: {
  verdict: Verdict;
  children: ReactNode;
}) {
  const rowCount = Children.toArray(children).filter(isValidElement).length;
  const Icon = VERDICT_ICON[verdict];
  const colorClass = VERDICT_COLOR_CLASS[verdict];

  return (
    <div className="mt-4 overflow-hidden rounded-[var(--radius)] shadow-sm">
      {/* Fixed dark background, not bg-primary/--text: those invert in
          dark mode (ink and paper swap everywhere else in this app), but
          this band is meant to read as a fixed verdict stamp regardless
          of page theme — same reasoning as the fixed verdict colors
          above. #060a13 is light mode's own --text/--primary value. */}
      <div className="flex items-center justify-between bg-[#060a13] px-5 py-3.5">
        <div className="flex items-center gap-2.5">
          <Icon className={cn("h-5 w-5", colorClass)} aria-hidden="true" />
          <span className={cn("text-[15px] font-extrabold uppercase tracking-wide", colorClass)}>
            {VERDICT_LABEL[verdict]}
          </span>
        </div>
        <span className="text-[11px] text-white/55">
          {rowCount} {rowCount === 1 ? "signal" : "signals"} checked
        </span>
      </div>
      <div className="bg-surface">{children}</div>
    </div>
  );
}

export function TrustLedgerRow({
  id,
  icon,
  manual = false,
  name,
  kind,
  description,
  status,
  statusVariant,
  locked,
  loading,
  upsell,
  children,
}: {
  id?: string;
  icon: ReactNode;
  manual?: boolean;
  name: string;
  kind: string;
  description: ReactNode;
  status?: string;
  statusVariant?: BadgeProps["variant"];
  locked?: boolean;
  loading?: boolean;
  upsell?: string;
  children?: ReactNode;
}) {
  return (
    <div
      id={id}
      className="flex items-start gap-3 border-t border-border px-5 py-3.5 first:border-t-0"
    >
      <span
        className={cn(
          "flex h-[26px] w-[26px] shrink-0 items-center justify-center rounded-[6px]",
          manual ? "bg-accent-soft text-accent" : "bg-surface-alt text-text-muted",
        )}
        aria-hidden="true"
      >
        {icon}
      </span>
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-[12.5px] font-bold text-text">{name}</span>
          <span className="text-[9.5px] font-bold uppercase tracking-wide text-text-muted">
            {kind}
          </span>
        </div>
        {loading ? (
          <Skeleton className="mt-1.5 h-4 w-48" />
        ) : locked ? (
          <div className="mt-1.5 flex flex-wrap items-center gap-2 text-[11.5px] text-text-muted">
            <Lock className="h-3 w-3 shrink-0" aria-hidden="true" />
            <span>
              <b className="text-text">Enterprise feature.</b> {upsell}
            </span>
            <Button size="sm" variant="outline" className="h-6 px-2 text-[11px]" asChild>
              <a href="https://kurra.dev/pricing" target="_blank" rel="noreferrer">
                View plans
              </a>
            </Button>
          </div>
        ) : (
          <>
            <p className="mt-0.5 text-[11.5px] text-text-muted">{description}</p>
            {children}
          </>
        )}
      </div>
      {!loading && !locked && status && (
        <Badge variant={statusVariant} className="mt-0.5 shrink-0 capitalize">
          {status}
        </Badge>
      )}
    </div>
  );
}
