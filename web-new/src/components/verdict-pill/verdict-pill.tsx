import { useEffect, useRef, type ComponentProps, type ReactNode } from "react";

import { VerdictIcon } from "@/components/icon";
import { Skeleton } from "@/components/skeleton";
import { useDelayedFlag, useMergedRef, warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";

import "./verdict-pill.css";
import {
  defaultVerdictMessages,
  type Verdict,
  type VerdictPillMessages,
} from "./verdict-pill.messages";
import { verdictPillVariants } from "./verdict-pill.variants";

type PillBase = Omit<
  ComponentProps<"span">,
  | "role"
  | "tabIndex"
  | "onClick"
  | "onKeyDown"
  | "onPointerDown"
  | "children"
  | "color"
> & {
  verdict: Verdict;
  loading?: boolean;
  /** Renders the en dash for an unknown verdict (G-44). */
  empty?: boolean;
  messages?: Partial<Omit<VerdictPillMessages, "labels">> & {
    labels?: Partial<VerdictPillMessages["labels"]>;
  };
};

type ReasonRequired =
  | { verdict: "quarantined" | "blocked"; reason: ReactNode }
  | { verdict: "allowed" | "scanning"; reason?: ReactNode };

export type VerdictPillProps = PillBase &
  (
    | ({ variant?: "standard" | "header" } & ReasonRequired & {
          label?: never;
          glyph?: never;
        })
    | { variant: "glyph"; reason?: never; label?: never; glyph?: never }
    | {
        variant: "attention";
        label: string;
        glyph: ReactNode;
        reason?: ReactNode;
      }
  );

export type VerdictReasonProps = ComponentProps<"span">;

const EN_DASH = "–";
const GLYPH_SELECTOR =
  "svg.lucide-circle-check, svg.lucide-square-pause, svg.lucide-circle-slash, svg.lucide-circle-dashed";
const ROW_SELECTOR = '[role="row"], li, article';

const isPresent = (node: ReactNode) =>
  node !== undefined && node !== null && node !== false && node !== "";

/** The reason text beside a pill (or on the second line of a two-line row). */
export function VerdictReason({
  className,
  ref,
  ...props
}: VerdictReasonProps) {
  return (
    <span
      data-slot="verdict-reason"
      {...props}
      ref={ref}
      className={cn(
        "min-w-0 text-small text-fg-muted [&_code]:text-mono-small [&_code]:text-fg-default",
        className,
      )}
    />
  );
}

/** The loaded-state box: 84 by 20, also used by the states file. */
export function VerdictPillSkeleton() {
  return <Skeleton variant="pill" className="w-[84px]" />;
}

export function VerdictPill(props: VerdictPillProps) {
  const {
    variant = "standard",
    verdict,
    loading = false,
    empty = false,
    reason,
    label,
    glyph,
    messages,
    className,
    ref,
    ...rest
  } = props as PillBase & {
    variant?: "standard" | "header" | "glyph" | "attention";
    reason?: ReactNode;
    label?: string;
    glyph?: ReactNode;
  };
  const own = useRef<HTMLSpanElement>(null);
  const merged = useMergedRef(own, ref);
  const shown = useDelayedFlag(loading);
  const busy = loading || shown;

  const m = {
    ...defaultVerdictMessages,
    ...messages,
    labels: { ...defaultVerdictMessages.labels, ...messages?.labels },
  };
  const text = m.labels[verdict];
  const hasReason = isPresent(reason);
  const needsReason =
    (variant === "standard" || variant === "header") &&
    (verdict === "quarantined" || verdict === "blocked");

  useEffect(() => {
    // TRE-08: a tree keeps the reason in its details area, so a pill in a treeitem carries none.
    if (own.current?.closest('[role="treeitem"]')) return;
    if (needsReason && !hasReason && !busy && !empty) {
      warnOnce(
        `verdict-pill-reason-${verdict}`,
        `A ${text} verdict pill needs a reason beside it (VDP-04).`,
      );
    }
  }, [needsReason, hasReason, busy, empty, verdict, text]);

  useEffect(() => {
    const el = own.current;
    if (!el || busy || empty || variant === "attention") return;
    // An expanded tree parent's `li` holds its children's pills; the tree draws one pill per row.
    if (el.closest('[role="treeitem"]')) return;
    const row = el.closest(ROW_SELECTOR);
    if (!row) return;
    const pills = row.querySelectorAll(
      '[data-slot="verdict-pill"]:not([data-variant="attention"]):not([data-loading]):not([data-empty])',
    );
    if (pills.length > 1) {
      warnOnce(
        "verdict-pill-one-per-row",
        "More than one verdict pill in a row; one per row or header (VDP-03).",
      );
    }
  });

  useEffect(() => {
    if (variant === "attention" && own.current?.querySelector(GLYPH_SELECTOR)) {
      warnOnce(
        "verdict-pill-attention-glyph",
        "An attention pill must not use a verdict glyph; those are reserved (VDP-02).",
      );
    }
  }, [variant, glyph]);

  const common = {
    "data-slot": "verdict-pill",
    "data-verdict": verdict,
    "data-variant": variant,
  } as const;

  if (busy) {
    return (
      <span
        {...common}
        {...rest}
        ref={merged}
        data-loading=""
        aria-busy="true"
        className={cn("inline-flex h-5 w-[84px] shrink-0", className)}
      >
        {shown ? <VerdictPillSkeleton /> : null}
        <span className="sr-only">{m.loadingLabel}</span>
      </span>
    );
  }

  if (empty) {
    return (
      <span
        {...common}
        {...rest}
        ref={merged}
        data-empty=""
        className={cn("text-body text-fg-subtle", className)}
      >
        {EN_DASH}
        <span className="sr-only">{m.emptyLabel}</span>
      </span>
    );
  }

  if (variant === "glyph") {
    return (
      <span
        {...common}
        {...rest}
        ref={merged}
        role="img"
        aria-label={text}
        className={cn(verdictPillVariants({ variant, verdict }), className)}
      >
        <VerdictIcon
          verdict={verdict}
          size={16}
          className={
            verdict === "scanning"
              ? "animate-[vdp-rotate_2.4s_linear_infinite] motion-reduce:animate-none"
              : undefined
          }
        />
      </span>
    );
  }

  const size = variant === "header" ? 16 : 12;
  const pill = (
    <span
      {...common}
      {...rest}
      ref={merged}
      className={cn(verdictPillVariants({ variant, verdict }), className)}
    >
      {variant === "attention" ? (
        glyph
      ) : (
        <VerdictIcon
          verdict={verdict}
          size={size}
          className={
            verdict === "scanning"
              ? "animate-[vdp-rotate_2.4s_linear_infinite] motion-reduce:animate-none"
              : undefined
          }
        />
      )}
      <span data-slot="verdict-pill-label">
        {variant === "attention" ? label : text}
      </span>
    </span>
  );
  if (!hasReason) return pill;

  return (
    <span
      data-slot="verdict-pill-group"
      className={cn(
        "flex flex-wrap items-center gap-2",
        variant === "header" && "@max-cq-sm/vp:grid",
      )}
    >
      {pill}
      <span className="sr-only">{m.reasonSeparator}</span>
      <VerdictReason>{reason}</VerdictReason>
    </span>
  );
}
