import {
  Children,
  isValidElement,
  useEffect,
  type ComponentProps,
  type ReactNode,
} from "react";

import { Skeleton, useSkeleton } from "@/components/skeleton";
import { warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";

import { useBadgeMessages, type BadgeMessages } from "./badge.messages";
import { badgeVariants, type BadgeVariants } from "./badge.variants";

export type BadgeProps = Omit<
  ComponentProps<"span">,
  | "role"
  | "tabIndex"
  | "onClick"
  | "onKeyDown"
  | "onPointerDown"
  | "children"
  | "color"
> &
  BadgeVariants & {
    children: ReactNode;
    /** One 12px neutral `Icon`; never a verdict glyph (BDG-05). */
    leading?: ReactNode;
    loading?: boolean;
    messages?: Partial<BadgeMessages>;
  };

const VERDICT_GLYPHS =
  "circle-check|square-pause|circle-slash|circle-dashed|shield";

function wordCount(node: ReactNode): number | null {
  if (typeof node === "string" || typeof node === "number")
    return String(node).trim().split(/\s+/).filter(Boolean).length;
  return null;
}

function isVerdictGlyph(node: ReactNode): boolean {
  if (
    !isValidElement<{ className?: string; verdict?: unknown; name?: unknown }>(
      node,
    )
  )
    return false;
  const { className, verdict, name } = node.props;
  if (verdict !== undefined || name === "section-compliance") return true;
  return (
    typeof className === "string" &&
    new RegExp(`lucide-(${VERDICT_GLYPHS})`).test(className)
  );
}

/** A small, static, neutral label for a non-verdict fact (BDG-01, BDG-02). */
export function Badge({
  variant,
  loading = false,
  leading,
  children,
  messages,
  className,
  ref,
  ...props
}: BadgeProps) {
  const copy = { ...useBadgeMessages(), ...messages };
  const { busy, showSkeleton } = useSkeleton({ loading });

  useEffect(() => {
    const words = wordCount(children);
    if (words !== null && words > 3)
      warnOnce(
        `badge-words:${String(children)}`,
        "Badge text is one to three words (BDG-03).",
      );
  }, [children]);

  useEffect(() => {
    if (isVerdictGlyph(leading))
      warnOnce(
        "badge-verdict-glyph",
        "Badge leading must be a neutral Icon, never a verdict glyph (BDG-05).",
      );
  }, [leading]);

  const v = variant ?? "neutral";
  return (
    <span
      data-slot="badge"
      {...props}
      ref={ref}
      data-variant={v}
      {...(busy ? { "data-loading": "", "aria-busy": true } : {})}
      className={cn(
        badgeVariants({ variant: v }),
        busy && "min-w-12",
        showSkeleton && "w-12 border-transparent bg-transparent p-0",
        className,
      )}
    >
      {showSkeleton ? (
        <>
          <Skeleton className="h-5 w-12 rounded-sm" />
          <span className="sr-only">{copy.loadingLabel}</span>
        </>
      ) : (
        <>
          {leading}
          {children}
        </>
      )}
    </span>
  );
}

export type BadgeGroupProps = ComponentProps<"div"> & {
  children: ReactNode;
  /** The consumer's "+N" count badge with its popover. */
  overflow?: ReactNode;
};

const MAX_BADGES = 2;

/** At most two badges, then `overflow` (BDG-04). */
export function BadgeGroup({
  children,
  overflow,
  className,
  ref,
  ...props
}: BadgeGroupProps) {
  const items = Children.toArray(children);
  const extra = items.length > MAX_BADGES;
  useEffect(() => {
    if (extra && overflow === undefined)
      warnOnce(
        "badge-group-overflow",
        "BadgeGroup shows two badges; pass `overflow` for the rest (BDG-04).",
      );
  }, [extra, overflow]);
  return (
    <div
      data-slot="badge-group"
      {...props}
      ref={ref}
      className={cn("flex flex-wrap items-center gap-x-2 gap-y-1", className)}
    >
      {items.slice(0, MAX_BADGES)}
      {overflow}
    </div>
  );
}
