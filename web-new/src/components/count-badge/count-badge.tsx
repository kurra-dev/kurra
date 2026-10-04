import { useEffect, useRef, useState, type ComponentProps } from "react";

import {
  useDelayedFlag,
  useMergedRef,
  useReducedMotion,
  warnOnce,
} from "@/hooks";
import { cn } from "@/lib/utils";

import { Icon } from "@/components/icon";
import { Skeleton } from "@/components/skeleton";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";

import {
  useCountBadgeMessages,
  type CountBadgeMessages,
} from "./count-badge.messages";
import { countBadgeVariants, dotClasses } from "./count-badge.variants";

/** Above this the badge shows "1k+" (CNT-01). */
export const COUNT_BADGE_MAX = 999;
const OVERFLOW_TEXT = "1k+";

/** Never interactive, never a live region, never takes children (CNT-05, CNT-06). */
type CountBadgeForbidden =
  "role" | "tabIndex" | "onClick" | "onKeyDown" | "children" | "aria-live";

export type CountBadgeProps = Omit<
  ComponentProps<"span">,
  CountBadgeForbidden
> & {
  /** Non-negative integer; anything else is a dev error. */
  count: number;
  /** Omit at zero (navigation, panel titles); tabs keep "0". */
  hideZero?: boolean;
  loading?: boolean;
  messages?: Partial<CountBadgeMessages>;
} & (
    { variant?: "neutral"; dot?: never } | { variant: "attention"; dot?: true }
  );

/** The shown skeleton, 24 by 18 (also used by the states file). */
export function CountBadgeSkeleton() {
  return <Skeleton variant="pill" className="h-count w-6" />;
}

/**
 * An integer after a label. Real text in the parent's accessible name: no role, no live region.
 * Attention (items that need a person to look at them) carries the glyph, the number and "need attention".
 */
export function CountBadge({
  count,
  variant = "neutral",
  dot,
  hideZero = false,
  loading = false,
  messages,
  className,
  style,
  ref,
  ...rest
}: CountBadgeProps) {
  if (import.meta.env.DEV && (!Number.isInteger(count) || count < 0)) {
    throw new Error(
      `CountBadge count must be a non-negative integer, got ${count}.`,
    );
  }
  const msg = { ...useCountBadgeMessages(), ...messages };
  const own = useRef<HTMLSpanElement>(null);
  const mergedRef = useMergedRef(own, ref);
  const shown = useDelayedFlag(loading);
  const reduced = useReducedMotion();
  const [flash, setFlash] = useState(false);
  const prev = useRef(count);

  useEffect(() => {
    if (prev.current === count) return;
    prev.current = count;
    if (reduced) return;
    setFlash(true);
    const t = setTimeout(() => setFlash(false), 30);
    return () => clearTimeout(t);
  }, [count, reduced]);

  useEffect(() => {
    const parent = own.current?.parentElement;
    if (
      parent &&
      parent.querySelectorAll(':scope > [data-slot="count-badge"]').length > 1
    ) {
      warnOnce(
        "count-badge:two-per-parent",
        "More than one CountBadge under one parent; use at most one per tab or link (CNT-07).",
      );
    }
  });

  if (hideZero && count === 0 && !loading) return null;

  const attention = variant === "attention";
  const overflow = count > COUNT_BADGE_MAX;
  const exact = msg.exactCount(count);

  if (loading) {
    return (
      <span
        {...rest}
        ref={mergedRef}
        data-slot="count-badge"
        data-variant={variant}
        data-loading=""
        aria-busy="true"
        className={cn("inline-flex h-count min-w-6 shrink-0", className)}
        style={style}
      >
        {shown && <CountBadgeSkeleton />}
        <span className="sr-only">{msg.loadingLabel}</span>
      </span>
    );
  }

  const srText = [
    overflow || dot ? exact : null,
    attention ? msg.needsReviewLabel : null,
  ]
    .filter(Boolean)
    .join(" ");

  return (
    <span
      {...rest}
      ref={mergedRef}
      data-slot="count-badge"
      data-variant={variant}
      data-flash={flash ? "" : undefined}
      className={cn(
        dot
          ? dotClasses
          : cn(
              countBadgeVariants({ variant }),
              flash
                ? "bg-[var(--flash-bg)]"
                : "transition-colors duration-flash",
            ),
        className,
      )}
      style={style}
    >
      {!dot && attention && <Icon name="attention" size={12} />}
      {!dot &&
        (overflow ? (
          // The exact value is in the sr-only text (G-22); the tooltip is hover convenience (CNT-01).
          <Tooltip kind="explanation" describedBy="never">
            <TooltipTrigger>
              <span aria-hidden="true">{OVERFLOW_TEXT}</span>
            </TooltipTrigger>
            <TooltipContent>{exact}</TooltipContent>
          </Tooltip>
        ) : (
          <span>{exact}</span>
        ))}
      {srText && (
        <>
          {!dot && !overflow && " "}
          <span className="sr-only">{srText}</span>
        </>
      )}
    </span>
  );
}
