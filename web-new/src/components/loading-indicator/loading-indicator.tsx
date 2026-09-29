import * as Progress from "@radix-ui/react-progress";
import {
  useContext,
  useEffect,
  useId,
  useRef,
  useState,
  type ComponentProps,
  type CSSProperties,
  type ReactNode,
} from "react";

import { Icon } from "@/components/icon";
import {
  AnnounceContext,
  useDelayedFlag,
  useMergedRef,
  warnOnce,
} from "@/hooks";
import { cn } from "@/lib/utils";

import "./loading-indicator.css";
import {
  loadingIndicatorMessages,
  type LoadingIndicatorMessages,
} from "./loading-indicator.messages";
import {
  fillVariants,
  progressVariants,
  refreshVariants,
  spinnerVariants,
  trackVariants,
} from "./loading-indicator.variants";

export { useBusyState } from "./use-busy-state";
export type { BusyState } from "./use-busy-state";

/** LDG-07: at most one progress announcement per this many ms. */
export const LOADING_ANNOUNCE_INTERVAL_MS = 10000;

export type SpinnerSize = 12 | 16 | 20;
export type SpinnerProps = Omit<ComponentProps<"span">, "children"> & {
  size?: SpinnerSize;
  variant?: "brand" | "inherit";
  active?: boolean;
  label?: string;
};

export function Spinner({
  size = 16,
  variant = "brand",
  active = true,
  label,
  className,
  ref,
  ...rest
}: SpinnerProps) {
  const own = useRef<HTMLSpanElement>(null);
  const merged = useMergedRef(own, ref);
  const shown = useDelayedFlag(active);

  useEffect(() => {
    if (size !== 20) return;
    const parent = own.current?.parentElement;
    if (parent?.matches('main, [data-slot="page"]')) {
      warnOnce(
        "spinner-page-level",
        "A 20px Spinner directly in a page root stands in for a region; use a Skeleton (LDG-03).",
      );
    }
  }, [size]);

  return (
    <span
      {...rest}
      ref={merged}
      data-slot="spinner"
      data-size={size}
      {...(label ? {} : { "aria-hidden": true })}
      className={cn(
        spinnerVariants({ size, variant }),
        !shown && "invisible",
        className,
      )}
    >
      <Icon name="spinner" size={size} />
      {label && shown ? <span className="sr-only">{label}</span> : null}
    </span>
  );
}

/** Announcements need the live region; a missing provider throws in development only when one is used. */
function useAnnouncer(needed: boolean) {
  const announce = useContext(AnnounceContext);
  if (needed && !announce && import.meta.env.DEV) {
    throw new Error(
      "LoadingProgress announcements need LiveRegionProvider (mount a LiveRegion at the app root, CC-63).",
    );
  }
  return announce;
}

type LoadingProgressBase = Omit<ComponentProps<"div">, "children"> & {
  label: ReactNode;
  status?: "running" | "complete";
  active?: boolean;
  completeLabel?: string;
  announceCompletion?: boolean;
  announceProgress?: boolean;
  messages?: Partial<LoadingIndicatorMessages>;
};
export type LoadingProgressProps = LoadingProgressBase &
  (
    | {
        variant?: "determinate";
        value: number;
        max: number;
        valueText: string;
        resultHint?: ReactNode;
      }
    | {
        variant: "indeterminate";
        resultHint: ReactNode;
        value?: never;
        max?: never;
        valueText?: never;
      }
  );

/** Fill animates only for changes after mount (G-33). */
function useAnimateAfterMount(): boolean {
  const [on, setOn] = useState(false);
  useEffect(() => setOn(true), []);
  return on;
}

export function LoadingProgress(props: LoadingProgressProps) {
  const {
    variant = "determinate",
    value,
    max,
    valueText,
    resultHint,
    label,
    status = "running",
    active = true,
    completeLabel,
    announceCompletion = true,
    announceProgress = false,
    messages: messageOverrides,
    className,
    ref,
    ...rest
  } = props as LoadingProgressBase & {
    variant?: "determinate" | "indeterminate";
    value?: number;
    max?: number;
    valueText?: string;
    resultHint?: ReactNode;
  };
  const m = { ...loadingIndicatorMessages, ...messageOverrides };
  const id = useId();
  const labelId = `${id}-label`;
  const complete = status === "complete";
  const indeterminate = variant === "indeterminate";
  const shown = useDelayedFlag(active);
  const animated = useAnimateAfterMount();
  const announce = useAnnouncer(
    (announceCompletion && complete) || announceProgress,
  );
  const doneText = completeLabel ?? m.doneLabel;

  const announced = useRef(false);
  useEffect(() => {
    if (!complete) {
      announced.current = false;
      return;
    }
    if (announced.current || !announceCompletion) return;
    announced.current = true;
    announce?.(doneText, {
      politeness: "polite",
      key: "loading-progress:done",
    });
  }, [complete, announceCompletion, announce, doneText]);

  const lastProgress = useRef<number | null>(null);
  useEffect(() => {
    if (!announceProgress || complete || indeterminate || !valueText) return;
    const now = Date.now();
    if (
      lastProgress.current !== null &&
      now - lastProgress.current < LOADING_ANNOUNCE_INTERVAL_MS
    )
      return;
    lastProgress.current = now;
    announce?.(valueText, {
      politeness: "polite",
      key: "loading-progress:progress",
    });
  }, [announceProgress, complete, indeterminate, valueText, announce]);

  const safeMax = max !== undefined && max > 0 ? max : 1;
  const current = complete
    ? safeMax
    : indeterminate || value === undefined
      ? null
      : Math.min(Math.max(value, 0), safeMax);
  const visible = shown || complete;
  const state = complete
    ? "complete"
    : indeterminate
      ? "indeterminate"
      : "loading";

  return (
    <div
      {...rest}
      ref={ref}
      data-slot="loading-progress"
      data-state={state}
      data-variant={variant}
      className={cn(progressVariants(), !visible && "invisible", className)}
    >
      {complete ? (
        <span
          data-slot="loading-progress-complete"
          className="flex items-center gap-2 text-fg-default"
        >
          <Icon name="check" size={16} />
          <b className="font-medium">{doneText}</b>
          {resultHint ? (
            <span data-slot="loading-progress-hint">{resultHint}</span>
          ) : null}
        </span>
      ) : null}
      <span
        id={labelId}
        data-slot="loading-progress-label"
        className={cn("font-medium text-fg-default", complete && "sr-only")}
      >
        {label}
      </span>
      <Progress.Root
        data-slot="loading-progress-bar"
        value={current}
        max={safeMax}
        aria-labelledby={labelId}
        {...(valueText ? { "aria-valuetext": valueText } : {})}
        getValueLabel={() => valueText ?? ""}
        className={trackVariants()}
      >
        <Progress.Indicator
          className={fillVariants({
            mode: indeterminate && !complete ? "indeterminate" : "determinate",
            animated: animated && !indeterminate,
          })}
          style={
            indeterminate && !complete
              ? undefined
              : ({
                  "--x-p": current === null ? 0 : current / safeMax,
                } as CSSProperties)
          }
        />
      </Progress.Root>
      {!complete && valueText ? (
        <span data-slot="loading-progress-value">{valueText}</span>
      ) : null}
      {!complete && resultHint ? (
        <p data-slot="loading-progress-hint" className="m-0">
          {resultHint}
        </p>
      ) : null}
    </div>
  );
}

export type RefreshIndicatorProps = Omit<
  ComponentProps<"span">,
  "children"
> & {
  refreshing: boolean;
  updatedAt: string;
  now?: number;
  messages?: Partial<LoadingIndicatorMessages>;
};

const UNITS: readonly [Intl.RelativeTimeFormatUnit, number][] = [
  ["day", 86_400],
  ["hour", 3_600],
  ["minute", 60],
  ["second", 1],
];

function relativeTime(then: number, now: number): string {
  const formatter = new Intl.RelativeTimeFormat("en", {
    style: "narrow",
    numeric: "auto",
  });
  const seconds = Math.round((then - now) / 1000);
  const abs = Math.abs(seconds);
  const [unit, size] = UNITS.find(([, s]) => abs >= s) ?? UNITS[3]!;
  return formatter.format(Math.trunc(seconds / size), unit);
}

export function RefreshIndicator({
  refreshing,
  updatedAt,
  now,
  messages: messageOverrides,
  className,
  ref,
  ...rest
}: RefreshIndicatorProps) {
  const m = { ...loadingIndicatorMessages, ...messageOverrides };
  const [mountedAt] = useState(() => Date.now());
  const relative = relativeTime(Date.parse(updatedAt), now ?? mountedAt);
  return (
    <span
      {...rest}
      ref={ref}
      data-slot="refresh-indicator"
      {...(refreshing ? { "data-loading": "", "aria-busy": true } : {})}
      className={cn(refreshVariants(), className)}
    >
      <Spinner variant="inherit" size={16} active={refreshing} />
      <time dateTime={updatedAt} title={updatedAt}>
        {m.updatedLabel(relative)}
      </time>
    </span>
  );
}
