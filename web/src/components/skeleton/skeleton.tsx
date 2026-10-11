import {
  useContext,
  useEffect,
  useRef,
  type ComponentProps,
  type CSSProperties,
  type ReactNode,
} from "react";

import { AnnounceContext, useMergedRef, warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";

import {
  useSkeletonMessages,
  type SkeletonMessages,
} from "./skeleton.messages";
import {
  TEXT_LINE_WIDTHS,
  skeletonVariants,
  type SkeletonVariants,
} from "./skeleton.variants";
import { useSkeleton } from "./use-skeleton";

export type SkeletonVariant = NonNullable<SkeletonVariants["variant"]>;

/** Blocks are decorative: no children, no role, always aria-hidden (SKL-05, SKL-11). */
type BlockProps = Omit<
  ComponentProps<"div">,
  "children" | "role" | "aria-hidden" | "tabIndex"
>;

export type SkeletonProps = BlockProps & {
  variant?: SkeletonVariant;
  emphasized?: boolean;
  /** Line box around a bar: 16px (sm) or 20px (md). Unset is the bare 12px bar. */
  size?: "sm" | "md";
};

const FORBIDDEN_HOSTS =
  'button, [data-slot="dialog-footer"], [data-slot="top-bar"], [data-slot="toast"]';

export function Skeleton({
  variant,
  emphasized,
  size,
  className,
  ref,
  ...props
}: SkeletonProps) {
  const own = useRef<HTMLDivElement>(null);
  const merged = useMergedRef(own, ref);
  useEffect(() => {
    if (own.current?.closest(FORBIDDEN_HOSTS)) {
      warnOnce(
        "skeleton-forbidden-host",
        "Skeleton blocks do not belong inside a button, dialog footer, top bar or toast; use a spinner (SKL-12).",
      );
    }
  }, []);
  return (
    <div
      data-slot="skeleton"
      {...props}
      ref={merged}
      aria-hidden="true"
      className={cn(
        skeletonVariants({ variant, emphasized: emphasized ?? false, size }),
        className,
      )}
    />
  );
}

const wrap = "w-full min-w-0";

function Shape({ className, ...props }: ComponentProps<"div">) {
  return <div aria-hidden="true" {...props} className={cn(wrap, className)} />;
}

const clamp = (n: number, max: number) =>
  Math.min(Math.max(Math.floor(n), 1), max);
const MAX_ROWS = 10;

export type SkeletonTextProps = BlockProps & {
  /** Default 3; widths 90%, 70%, 40% in turn. */
  lines?: number;
  size?: "sm" | "md";
};

export function SkeletonText({
  lines = 3,
  size = "md",
  className,
  ...props
}: SkeletonTextProps) {
  return (
    <Shape
      data-slot="skeleton-text"
      {...props}
      className={cn("grid gap-2", className)}
    >
      {Array.from({ length: Math.max(lines, 1) }, (_, i) => (
        <Skeleton
          key={i}
          size={size}
          style={{ width: `${TEXT_LINE_WIDTHS[i % TEXT_LINE_WIDTHS.length]}%` }}
        />
      ))}
    </Shape>
  );
}

/** A field or code block; height through `--x-skeleton-h`, default the control height. */
export function SkeletonBlock({ className, ...props }: BlockProps) {
  return (
    <Skeleton
      variant="block"
      data-slot="skeleton-block"
      {...props}
      className={className}
    />
  );
}

export type SkeletonTableRowsProps = BlockProps & {
  rows?: number;
  columns: readonly {
    priority: 1 | 2 | 3;
    width: 30 | 40 | 60 | 90;
  }[];
  leading?: "tile" | "avatar" | "none";
  trailing?: "pill" | "none";
};

export function SkeletonTableRows({
  rows = 5,
  columns,
  leading = "none",
  trailing = "none",
  className,
  ...props
}: SkeletonTableRowsProps) {
  const first = columns.find((c) => c.priority === 2);
  return (
    <Shape data-slot="skeleton-table-rows" {...props} className={className}>
      {Array.from({ length: clamp(rows, MAX_ROWS) }, (_, r) => (
        <div
          key={r}
          data-slot="skeleton-row"
          className="flex min-h-row items-center gap-3 px-3 @max-cq-md/vp:min-h-row2 [[data-density=compact]_&]:gap-2"
        >
          {leading !== "none" && (
            <Skeleton variant={leading === "tile" ? "tile" : "avatar"} />
          )}
          {columns.map((c, i) => {
            const bar = <Skeleton style={{ width: `${c.width}%` }} />;
            if (c.priority === 1) {
              return (
                <div key={i} className="grid min-w-0 flex-1 gap-2">
                  {bar}
                  {first && (
                    <Skeleton
                      className="hidden @max-cq-md/vp:block"
                      style={{ width: `${first.width}%` }}
                    />
                  )}
                </div>
              );
            }
            return (
              <div
                key={i}
                data-priority={c.priority}
                className={cn(
                  "min-w-0 flex-1 @max-cq-md/vp:hidden",
                  c.priority === 3 && "@max-cq-lg/vp:hidden",
                )}
              >
                {bar}
              </div>
            );
          })}
          {trailing === "pill" && <Skeleton variant="pill" />}
        </div>
      ))}
    </Shape>
  );
}

export type SkeletonListRowsProps = BlockProps & {
  rows?: number;
  lines?: 1 | 2;
  leading?: "avatar" | "none";
};

export function SkeletonListRows({
  rows = 5,
  lines = 2,
  leading = "avatar",
  className,
  ...props
}: SkeletonListRowsProps) {
  return (
    <Shape data-slot="skeleton-list-rows" {...props} className={className}>
      {Array.from({ length: clamp(rows, MAX_ROWS) }, (_, r) => (
        <div
          key={r}
          data-slot="skeleton-row"
          className={cn(
            "flex items-center gap-3 px-3",
            lines === 2 ? "min-h-row2" : "min-h-row",
          )}
        >
          {leading === "avatar" && <Skeleton variant="avatar" />}
          <div className="grid min-w-0 flex-1 gap-2">
            <Skeleton style={{ width: "70%" }} />
            {lines === 2 && <Skeleton style={{ width: "40%" }} />}
          </div>
        </div>
      ))}
    </Shape>
  );
}

export type SkeletonPanelProps = BlockProps & {
  /** Text lines under the heading bar. Default 3. */
  lines?: number;
  pill?: boolean;
};

export function SkeletonPanel({
  lines = 3,
  pill = true,
  className,
  ...props
}: SkeletonPanelProps) {
  return (
    <Shape
      data-slot="skeleton-panel"
      {...props}
      className={cn("grid gap-3", className)}
    >
      <Skeleton emphasized className="h-4" style={{ width: "50%" }} />
      {Array.from({ length: Math.max(lines, 0) }, (_, i) => (
        <Skeleton
          key={i}
          style={{ width: `${TEXT_LINE_WIDTHS[i % TEXT_LINE_WIDTHS.length]}%` }}
        />
      ))}
      {pill && <Skeleton variant="pill" />}
    </Shape>
  );
}

export function SkeletonChart({ className, ...props }: BlockProps) {
  return (
    <Shape
      data-slot="skeleton-chart"
      {...props}
      className={cn("grid gap-2", className)}
    >
      <Skeleton emphasized className="h-4" style={{ width: "40%" }} />
      <Skeleton className="h-24 rounded-panel" />
      <div className="flex gap-4">
        <Skeleton className="w-14" />
        <Skeleton className="w-14" />
      </div>
    </Shape>
  );
}

export type SkeletonEcosystemTileProps = BlockProps & { size?: 24 | 32 };

/** An empty square, never a glyph or letters (SKL-11). */
export function SkeletonEcosystemTile({
  size = 24,
  className,
  ...props
}: SkeletonEcosystemTileProps) {
  return (
    <Skeleton
      variant="tile"
      data-slot="skeleton-ecosystem-tile"
      {...props}
      className={cn(size === 32 && "size-8", className)}
    />
  );
}

export function SkeletonAvatar(props: BlockProps) {
  return <Skeleton variant="avatar" data-slot="skeleton-avatar" {...props} />;
}

type RegionCommon = Omit<ComponentProps<"div">, "children" | "style"> & {
  style?: CSSProperties & { "--x-skeleton-region-h"?: string };
  shape: ReactNode;
  children: ReactNode;
  timeout?: number;
  onTimeout?: () => void;
  userInitiated?: boolean;
  label?: string;
  rowCount?: number;
  messages?: Partial<SkeletonMessages>;
};

export type SkeletonRegionProps = RegionCommon &
  (
    | { status?: "ready" | "loading"; errorContent?: ReactNode }
    | { status: "error"; errorContent: ReactNode }
  );

export function SkeletonRegion({
  status = "ready",
  shape,
  children,
  errorContent,
  timeout,
  onTimeout,
  userInitiated = false,
  label,
  rowCount,
  messages,
  className,
  style,
  ref,
  ...props
}: SkeletonRegionProps) {
  const loading = status === "loading";
  const { busy, showSkeleton, timedOut } = useSkeleton({ loading, timeout });
  const announce = useContext(AnnounceContext);
  const defaults = useSkeletonMessages();
  const own = useRef<HTMLDivElement>(null);
  const merged = useMergedRef(own, ref);

  const onTimeoutRef = useRef(onTimeout);
  onTimeoutRef.current = onTimeout;
  useEffect(() => {
    if (timedOut) onTimeoutRef.current?.();
  }, [timedOut]);

  useEffect(() => {
    if (own.current?.parentElement?.closest('[data-slot="skeleton-region"]')) {
      warnOnce(
        "skeleton-nested-region",
        "SkeletonRegion is nested in another region; use one region per component (SKL-07).",
      );
    }
  }, []);

  const prev = useRef(status);
  useEffect(() => {
    const was = prev.current;
    prev.current = status;
    if (was !== "loading" || status !== "ready" || userInitiated || !label) {
      return;
    }
    if (!announce) {
      warnOnce(
        "skeleton-no-live-region",
        "No live region provider: the skeleton completion announcement is skipped (SKL-06).",
      );
      return;
    }
    const m = { ...defaults, ...messages };
    announce(m.loadedAnnouncement(label, rowCount), { politeness: "polite" });
  }, [status, userInitiated, label, rowCount, messages, announce, defaults]);

  const failed = status === "error" || timedOut;
  const content = failed ? errorContent : showSkeleton ? shape : children;
  const isBusy = !failed && busy;

  return (
    <div
      data-slot="skeleton-region"
      {...props}
      ref={merged}
      aria-busy={isBusy ? true : undefined}
      data-loading={isBusy ? "" : undefined}
      className={cn(
        "min-w-0",
        isBusy && "min-h-[var(--x-skeleton-region-h,0px)]",
        className,
      )}
      style={style}
    >
      {content}
    </div>
  );
}
