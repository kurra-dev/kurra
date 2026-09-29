import { Slot, Slottable } from "@radix-ui/react-slot";
import {
  Children,
  useEffect,
  useId,
  useRef,
  useState,
  type ComponentProps,
  type ReactNode,
} from "react";

// eslint-disable-next-line kurra/verdict-glyph-scope -- a verdict tile shows its verdict glyph (G-37); see HANDOFFS
import { Icon, VerdictIcon, type IconVerdict } from "@/components/icon";
import { Skeleton } from "@/components/skeleton";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";
import {
  EMPTY_VALUE,
  formatUtcTimestamp,
  useDelayedFlag,
  useMergedRef,
  useReducedMotion,
  warnOnce,
} from "@/hooks";
import { cn } from "@/lib/utils";

import "./stat-tile.css";
import {
  exactStat,
  formatDelta,
  formatStat,
  relativeAge,
  type StatFormat,
} from "./stat-tile.format";
import {
  statTileMessages,
  type StatDeltaUnit,
  type StatTileMessages,
} from "./stat-tile.messages";

export type { StatFormat } from "./stat-tile.format";
export type StatDelta = {
  value: number;
  unit: StatDeltaUnit;
  period: string;
};

type StatTileBase = {
  label: string;
  value: number | null;
  format?: StatFormat;
  compact?: boolean;
  unit?: string;
  variant?: "plain" | "delta" | "sparkline";
  verdict?: IconVerdict;
  delta?: StatDelta;
  sparkline?: ReactNode;
  /** A line in the delta row when no delta shows: "No requests in this period" (null) or "Awaiting review". */
  note?: string;
  updatedAt?: string;
  live?: boolean;
  messages?: Partial<StatTileMessages>;
};

export type StatTileProps = Omit<
  ComponentProps<"div">,
  "children" | "color" | "role"
> &
  StatTileBase &
  (
    | { status?: "ready" | "loading"; error?: never }
    | {
        status: "error";
        error: { message?: ReactNode; onRetry?: () => void };
      }
  ) &
  (
    | { asChild?: false; children?: never }
    | { asChild: true; children: ReactNode }
  );

const tileClass =
  "relative grid w-full min-w-40 content-start gap-1 rounded-panel border border-border-default bg-bg-surface p-4 text-fg-default no-underline compact:p-3";
const rowClass = "flex flex-wrap items-center gap-1 text-small text-fg-muted";
const verdictColor: Record<IconVerdict, string> = {
  allowed: "text-verdict-allow",
  quarantined: "text-verdict-quarantine",
  blocked: "text-verdict-block",
  scanning: "text-verdict-scan",
};

/** The tile box. Also drawn directly by the loading state, like the verdict pill skeleton. */
export function StatTileShell({
  asChild,
  className,
  ...props
}: ComponentProps<"div"> & { asChild?: boolean }) {
  const Comp = asChild ? Slot : "div";
  return (
    <Comp
      data-slot="stat-tile"
      {...props}
      className={cn(tileClass, className)}
    />
  );
}

/** Bars at the specimen's offsets; `reserve` keeps the ready height (STT-07). */
export function StatTileSkeleton({
  variant = "delta",
  reserve = false,
  bars = true,
}: {
  variant?: "plain" | "delta" | "sparkline";
  reserve?: boolean;
  bars?: boolean;
}) {
  return (
    <div
      aria-hidden="true"
      className={cn(
        "grid content-start gap-1",
        reserve && "min-h-(--x-stat-rows)",
      )}
    >
      {bars && (
        <>
          <Skeleton style={{ width: "40%" }} />
          <Skeleton className="mt-1 h-6" style={{ width: "60%" }} />
          {variant !== "plain" && <Skeleton style={{ width: "80%" }} />}
          {variant === "sparkline" && (
            <Skeleton className="mt-1 h-6 w-24 compact:hidden" />
          )}
        </>
      )}
    </div>
  );
}

function useFlash(value: number | null, live: boolean) {
  const prev = useRef(value);
  const reduced = useReducedMotion();
  const [flash, setFlash] = useState<"a" | "b" | undefined>(undefined);
  useEffect(() => {
    if (prev.current === value) return;
    prev.current = value;
    if (live && !reduced) setFlash((f) => (f === "a" ? "b" : "a"));
  }, [value, live, reduced]);
  return flash;
}

const TICK_MS = 60_000;

/** Current time, refreshed once a minute while `active` (the relative age has minute granularity). */
function useNow(active: boolean): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!active) return;
    setNow(Date.now());
    const t = setInterval(() => setNow(Date.now()), TICK_MS);
    return () => clearInterval(t);
  }, [active]);
  return now;
}

function Retry({ label, onClick }: { label: string; onClick?: () => void }) {
  return (
    <button
      type="button"
      onClick={onClick}
      className="cursor-pointer border-0 bg-transparent p-0 text-body text-brand underline underline-offset-2 hover:text-brand-hover focus-ring"
    >
      {label}
    </button>
  );
}

export function StatTile(props: StatTileProps) {
  const {
    label,
    value,
    format = "count",
    compact = false,
    unit,
    variant = "delta",
    verdict,
    delta,
    sparkline,
    note,
    updatedAt,
    live = false,
    messages,
    status = "ready",
    error,
    asChild,
    children,
    className,
    ref,
    ...rest
  } = props;
  const m = { ...statTileMessages, ...messages };
  const labelId = useId();
  const valueId = useId();
  const own = useRef<HTMLDivElement>(null);
  const merged = useMergedRef(own, ref);
  const sparkRef = useRef<HTMLSpanElement>(null);
  const shown = useDelayedFlag(status === "loading");
  const busy = status === "loading" || shown;
  const flash = useFlash(value, live);
  const now = useNow(Boolean(updatedAt));

  useEffect(() => {
    if (!sparkline || !sparkRef.current) return;
    if (!sparkRef.current.querySelector('[role="img"]')) {
      warnOnce(
        "stat-tile-sparkline-role",
        'The sparkline slot must render role="img" with a text alternative (STT-06).',
      );
    }
  });
  useEffect(() => {
    const el = own.current;
    if (!el) return;
    if (el.parentElement?.closest('[data-slot="stat-tile"], table')) {
      warnOnce(
        "stat-tile-nesting",
        "A stat tile does not go inside a table or another tile (STT-04).",
      );
    }
  }, []);

  const shared = {
    ...rest,
    ref: merged,
    "data-variant": variant,
    "data-flash": flash,
  };

  if (busy) {
    return (
      <StatTileShell
        {...shared}
        role="group"
        aria-label={label}
        aria-busy="true"
        data-loading=""
        className={className}
      >
        <StatTileSkeleton variant={variant} reserve bars={shown} />
      </StatTileShell>
    );
  }

  if (status === "error") {
    return (
      <StatTileShell
        {...shared}
        role="group"
        aria-labelledby={labelId}
        data-error=""
        className={className}
      >
        <span
          id={labelId}
          data-slot="stat-tile-label"
          className="flex items-center gap-1 text-small text-fg-muted"
        >
          {label}
        </span>
        <span
          id={valueId}
          data-slot="stat-tile-value"
          className="text-page-mono text-fg-default"
        >
          {EMPTY_VALUE}
        </span>
        <span data-slot="stat-tile-delta" className={rowClass}>
          <Icon name="warning" size={12} />
          {error?.message ?? m.errorMessage}
        </span>
        {error?.onRetry ? (
          <span>
            <Retry label={m.retryLabel} onClick={error.onRetry} />
          </span>
        ) : null}
      </StatTileShell>
    );
  }

  const empty = value === null;
  const text = empty ? EMPTY_VALUE : formatStat(value, format, compact);
  const showExact = compact && !empty && format === "count";
  const exactText = showExact ? m.exactValue(exactStat(value)) : null;
  const valueNode = (
    <span
      id={valueId}
      data-slot="stat-tile-value"
      className="text-page-mono text-fg-default"
    >
      {exactText ? (
        <>
          <span aria-hidden="true">{text}</span>
          <span className="sr-only">{exactText}</span>
        </>
      ) : (
        text
      )}
      {unit && !empty ? (
        <small className="ml-1 text-body text-fg-muted">{unit}</small>
      ) : null}
    </span>
  );

  const showDelta = !empty && value !== 0 && delta !== undefined;
  let deltaNode: ReactNode = null;
  if (showDelta) {
    const d = formatDelta(delta.value, delta.unit);
    const flat = delta.value === 0;
    const phrase = flat
      ? m.deltaFlat({ value: d.number, unit: delta.unit, period: delta.period })
      : m.deltaLabel({
          direction: delta.value > 0 ? "up" : "down",
          value: d.number,
          unit: delta.unit,
          period: delta.period,
        });
    deltaNode = (
      <>
        {!flat && (
          <Icon
            name={delta.value > 0 ? "chevron-up" : "chevron-down"}
            size={12}
          />
        )}
        <b
          aria-hidden="true"
          data-slot="stat-tile-delta-value"
          className="text-small-strong-mono text-fg-muted"
        >
          {d.text}
        </b>
        <span aria-hidden="true">{delta.period}</span>
        <span className="sr-only">{phrase}</span>
      </>
    );
  } else if (note) {
    deltaNode = (
      <span className={empty ? "text-fg-subtle" : undefined}>{note}</span>
    );
  }

  let updatedNode: ReactNode = null;
  if (updatedAt) {
    const age = relativeAge(updatedAt, now);
    if (age) {
      const rel = age === "now" ? m.justNow : m.ago(age.n, age.unit);
      updatedNode = (
        <Tooltip>
          <TooltipTrigger>
            <time
              data-slot="stat-tile-updated"
              dateTime={updatedAt}
              className="text-fg-subtle"
            >
              {m.updated(rel)}
            </time>
          </TooltipTrigger>
          <TooltipContent>{formatUtcTimestamp(updatedAt)}</TooltipContent>
        </Tooltip>
      );
    }
  }

  const content = (
    <>
      <span
        id={labelId}
        data-slot="stat-tile-label"
        className="flex items-center gap-1 text-small text-fg-muted"
      >
        {verdict ? (
          <span className={cn("inline-flex", verdictColor[verdict])}>
            <VerdictIcon verdict={verdict} size={12} />
          </span>
        ) : null}
        {label}
      </span>
      {exactText ? (
        <Tooltip>
          <TooltipTrigger>{valueNode}</TooltipTrigger>
          <TooltipContent>{exactText}</TooltipContent>
        </Tooltip>
      ) : (
        valueNode
      )}
      {variant !== "plain" && (
        <span data-slot="stat-tile-delta" className={cn(rowClass, "min-h-4")}>
          {deltaNode}
          {updatedNode}
        </span>
      )}
      {variant === "sparkline" && (
        <span
          ref={sparkRef}
          data-slot="stat-tile-sparkline"
          className="mt-1 block min-h-6 compact:hidden"
        >
          {sparkline}
        </span>
      )}
    </>
  );

  if (asChild) {
    return (
      <StatTileShell
        asChild
        {...shared}
        aria-labelledby={`${labelId} ${valueId}`}
        className={className}
      >
        <Slottable>{children}</Slottable>
        {content}
      </StatTileShell>
    );
  }
  return (
    <StatTileShell
      {...shared}
      role="group"
      aria-labelledby={labelId}
      className={className}
    >
      {content}
    </StatTileShell>
  );
}

export type StatStripProps = ComponentProps<"div">;

export function StatStrip({
  children,
  className,
  ref,
  ...props
}: StatStripProps) {
  const count = Children.toArray(children).length;
  useEffect(() => {
    if (count > 4) {
      warnOnce(
        "stat-strip-count",
        "A stat strip holds at most 4 tiles per row (STT-04).",
      );
    }
  }, [count]);
  return (
    <div
      data-slot="stat-strip"
      {...props}
      ref={ref}
      className={cn("@container/x-stat-strip w-full min-w-0", className)}
    >
      <div data-slot="stat-strip-grid">{children}</div>
    </div>
  );
}
