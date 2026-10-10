import { useEffect, useRef, type ComponentProps, type ReactNode } from "react";

import { VerdictIcon } from "@/components/icon";
import { Skeleton } from "@/components/skeleton";
import { useDelayedFlag, useMergedRef, warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";

import {
  useVerdictMessages,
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
  /** Renders the en dash when there is no decision to show (G-44). */
  empty?: boolean;
  messages?: Partial<Omit<VerdictPillMessages, "labels">> & {
    labels?: Partial<VerdictPillMessages["labels"]>;
  };
};

/**
 * The pill is the decision and nothing else: it takes no reason. Text of arbitrary length belongs in the surface
 * that shows the pill, never in the pill's own layout.
 */
export type VerdictPillProps = PillBase &
  (
    | { variant?: "standard" | "header"; label?: never; glyph?: never }
    | { variant: "glyph"; label?: never; glyph?: never }
    | { variant: "attention"; label: string; glyph: ReactNode }
  );

const EN_DASH = "–";
const GLYPH_SELECTOR =
  "svg.lucide-circle-check, svg.lucide-square-pause, svg.lucide-circle-slash";
const ROW_SELECTOR = '[role="row"], li, article';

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
    label,
    glyph,
    messages,
    className,
    ref,
    ...rest
  } = props as PillBase & {
    variant?: "standard" | "header" | "glyph" | "attention";
    label?: string;
    glyph?: ReactNode;
  };
  const own = useRef<HTMLSpanElement>(null);
  const merged = useMergedRef(own, ref);
  const shown = useDelayedFlag(loading);
  const busy = loading || shown;

  const defaults = useVerdictMessages();
  const m = {
    ...defaults,
    ...messages,
    labels: { ...defaults.labels, ...messages?.labels },
  };
  const noDecision = empty;
  const text = m.labels[verdict];

  useEffect(() => {
    const el = own.current;
    if (!el || busy || noDecision || variant === "attention") return;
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

  if (noDecision) {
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
        <VerdictIcon verdict={verdict} size={16} />
      </span>
    );
  }

  const size = variant === "header" ? 16 : 12;
  return (
    <span
      {...common}
      {...rest}
      ref={merged}
      className={cn(verdictPillVariants({ variant, verdict }), className)}
    >
      {variant === "attention" ? (
        glyph
      ) : (
        <VerdictIcon verdict={verdict} size={size} />
      )}
      <span data-slot="verdict-pill-label">
        {variant === "attention" ? label : text}
      </span>
    </span>
  );
}
