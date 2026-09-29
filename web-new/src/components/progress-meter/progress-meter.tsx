import * as Progress from "@radix-ui/react-progress";
import {
  useEffect,
  useId,
  useRef,
  useState,
  type ComponentProps,
  type CSSProperties,
  type ReactNode,
} from "react";

import { Icon } from "@/components/icon";
import { useMergedRef, warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";

import "./progress-meter.css";
import { floorPercent, fillRatio, quotaState } from "./progress-meter.math";
import type { QuotaState } from "./progress-meter.math";
import {
  progressMessages,
  type ProgressMessages,
} from "./progress-meter.messages";
import {
  fillVariants,
  loadingBarVariants,
  loadingTextVariants,
  monoVariants,
  rootVariants,
  rowVariants,
  statusVariants,
  trackVariants,
  valueVariants,
} from "./progress-meter.variants";
import {
  useJobAnnouncements,
  useQuotaAnnouncements,
  useThresholdChange,
} from "./use-quota-signals";

export type { QuotaState } from "./progress-meter.math";

type ProgressBase = Omit<ComponentProps<"div">, "children"> & {
  label: string;
  unit?: string;
  messages?: Partial<ProgressMessages>;
};

export type QuotaMeterProps = ProgressBase & {
  used: number;
  limit: number | null;
  formatValue?: (n: number) => string;
  status?: "ready" | "loading";
  loading?: ReactNode;
  onThresholdChange?: (state: QuotaState) => void;
};

export type ProgressBarProps = ProgressBase & {
  max: number;
  formatValue?: (n: number) => string;
} & (
    | {
        state?: "running";
        value: number;
        resultHint?: ReactNode;
        doneMessage?: never;
        failure?: never;
      }
    | {
        state?: "running";
        value: null;
        resultHint: ReactNode;
        doneMessage?: never;
        failure?: never;
      }
    | {
        state: "done";
        value: number;
        doneMessage: ReactNode;
        resultHint?: never;
        failure?: never;
      }
    | {
        state: "failed";
        value: number | null;
        failure: { message: ReactNode; onRetry?: () => void };
        resultHint?: never;
        doneMessage?: never;
      }
  );

const FORBIDDEN_HOSTS =
  '[data-slot="stat-tile"], [data-slot="toast"], [data-slot="top-bar"], [data-slot="table-cell"][data-dense]';
const MAX_PER_PANEL = 6;

const defaultFormat = (n: number) => new Intl.NumberFormat("en-US").format(n);

/** Fill animates only for changes after mount, never on first render (G-33). */
function useAnimateAfterMount(): boolean {
  const [on, setOn] = useState(false);
  useEffect(() => setOn(true), []);
  return on;
}

function useMisuseWarnings(
  ref: React.RefObject<HTMLDivElement | null>,
  slot: string,
) {
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    if (el.closest(FORBIDDEN_HOSTS)) {
      warnOnce(
        "progress-forbidden-host",
        "Progress bars and quota meters do not belong in a Stat tile, a dense table cell, a toast or the top bar (PRG-10).",
      );
    }
    const panel = el.closest('[data-slot="panel"]');
    if (
      panel &&
      panel.querySelectorAll(
        '[data-slot="quota-meter"], [data-slot="progress-bar"]',
      ).length > MAX_PER_PANEL
    ) {
      warnOnce(
        "progress-too-many",
        `A panel holds at most ${MAX_PER_PANEL} meters (PRG-10).`,
      );
    }
  }, [ref, slot]);
}

function ValueRow({
  label,
  labelId,
  valueId,
  valueText,
  percent,
  children,
}: {
  label: string;
  labelId: string;
  valueId?: string;
  valueText?: string;
  percent?: string;
  children?: ReactNode;
}) {
  return (
    <div data-slot="progress-row" className={rowVariants()}>
      <span
        id={labelId}
        data-slot="progress-label"
        className="min-w-0 font-medium"
      >
        {label}
      </span>
      {children ?? (
        <span className={valueVariants()}>
          <span
            id={valueId}
            data-slot="progress-value"
            className={monoVariants()}
          >
            {valueText}
          </span>
          {percent !== undefined && (
            <span
              data-slot="progress-percent"
              aria-hidden="true"
              className={cn(monoVariants(), "text-fg-muted")}
            >
              {percent}
            </span>
          )}
        </span>
      )}
    </div>
  );
}

function Track({
  labelId,
  value,
  max,
  spoken,
  ratio,
  tone,
  indeterminate,
  animated,
}: {
  labelId: string;
  value: number | null;
  max: number;
  spoken: string;
  ratio: number;
  tone: "brand" | "progress" | "warn" | "block";
  indeterminate?: boolean;
  animated: boolean;
}) {
  return (
    <Progress.Root
      data-slot="progress-track"
      value={value}
      max={max}
      aria-labelledby={labelId}
      aria-valuetext={spoken}
      getValueLabel={() => spoken}
      className={trackVariants()}
    >
      <Progress.Indicator
        data-slot="progress-fill"
        className={fillVariants({
          tone,
          mode: indeterminate ? "indeterminate" : "determinate",
          animated: animated && !indeterminate,
        })}
        style={
          indeterminate ? undefined : ({ "--x-p": ratio } as CSSProperties)
        }
      />
    </Progress.Root>
  );
}

function Status({
  tone,
  glyph,
  children,
}: {
  tone?: "muted" | "warn" | "block" | "allow";
  glyph?: "warn" | "stop" | "check";
  children?: ReactNode;
}) {
  return (
    <div data-slot="progress-status" className={statusVariants({ tone })}>
      {glyph === "warn" && <Icon name="warning" size={12} />}
      {glyph === "check" && <Icon name="check" size={12} />}
      {glyph === "stop" && <OctagonStop />}
      {children}
    </div>
  );
}

// Warning octagon for "Limit reached" and "Failed": the contract's octagon-stop glyph, until the icon
// registry has it (HANDOFFS). Never a verdict glyph (PRG-04, G-37).
function OctagonStop() {
  return (
    <svg
      data-slot="progress-glyph"
      aria-hidden="true"
      focusable="false"
      viewBox="0 0 16 16"
      width={12}
      height={12}
      className="shrink-0"
    >
      <path
        d="M5.5 2h5L14 5.5v5L10.5 14h-5L2 10.5v-5z"
        fill="none"
        stroke="currentColor"
        strokeWidth={1.5}
        strokeLinejoin="round"
      />
      <path
        d="M8 5.5v3M8 10.5v.01"
        stroke="currentColor"
        strokeWidth={1.5}
        strokeLinecap="round"
        fill="none"
      />
    </svg>
  );
}

export function QuotaMeter({
  label,
  used,
  limit,
  unit,
  formatValue = defaultFormat,
  status = "ready",
  loading,
  onThresholdChange,
  messages: messageOverrides,
  className,
  ref,
  ...rest
}: QuotaMeterProps) {
  const own = useRef<HTMLDivElement>(null);
  const merged = useMergedRef(own, ref);
  const m = { ...progressMessages, ...messageOverrides };
  const id = useId();
  const labelId = `${id}-label`;
  const animated = useAnimateAfterMount();
  useMisuseWarnings(own, "quota-meter");

  const unlimited = limit === null;
  const percent = unlimited ? 0 : floorPercent(used, limit);
  const state = quotaState(percent);
  useQuotaAnnouncements(label, state, percent, m);
  useThresholdChange(unlimited ? "ok" : state, onThresholdChange);

  if (status === "loading") {
    return (
      <div
        {...rest}
        ref={merged}
        data-slot="quota-meter"
        data-loading=""
        aria-busy="true"
        className={cn(rootVariants(), className)}
      >
        <div
          data-slot="progress-row"
          aria-hidden="true"
          className={rowVariants()}
        >
          <span className={loadingTextVariants()} style={{ width: 96 }} />
          <span className={loadingTextVariants()} style={{ width: 120 }} />
        </div>
        {loading ?? (
          <span aria-hidden="true" className={loadingBarVariants()} />
        )}
        <div data-slot="progress-status" className={statusVariants()} />
      </div>
    );
  }

  if (unlimited) {
    return (
      <div
        {...rest}
        ref={merged}
        data-slot="quota-meter"
        className={cn(rootVariants(), className)}
      >
        <div data-slot="progress-row" className={rowVariants()}>
          <span data-slot="progress-label" className="font-medium">
            {label}
          </span>
          <span data-slot="progress-value" className="text-fg-muted">
            {m.noLimit}
          </span>
        </div>
      </div>
    );
  }

  const valueText = m.valueText(formatValue(used), formatValue(limit), unit);
  const percentText = m.percentLabel(percent);
  const tone = state === "over" ? "block" : state === "warn" ? "warn" : "brand";
  // Radix logs and turns indeterminate above max, so it gets the capped value (PRG-03).
  const max = limit > 0 ? limit : 1;
  return (
    <div
      {...rest}
      ref={merged}
      data-slot="quota-meter"
      data-state={state}
      className={cn(rootVariants(), className)}
    >
      <ValueRow
        label={label}
        labelId={labelId}
        valueId={`${id}-value`}
        valueText={valueText}
        percent={percentText}
      />
      <Track
        labelId={labelId}
        value={Math.min(Math.max(used, 0), max)}
        max={max}
        spoken={m.spokenValue(valueText, percent)}
        ratio={fillRatio(used, limit)}
        tone={tone}
        animated={animated}
      />
      <Status
        tone={state === "over" ? "block" : state === "warn" ? "warn" : "muted"}
        glyph={
          state === "over" ? "stop" : state === "warn" ? "warn" : undefined
        }
      >
        {state === "over" ? m.reached : state === "warn" ? m.approaching : null}
      </Status>
    </div>
  );
}

export function ProgressBar(props: ProgressBarProps) {
  const {
    label,
    unit,
    max,
    value,
    state = "running",
    formatValue = defaultFormat,
    resultHint,
    doneMessage,
    failure,
    messages: messageOverrides,
    className,
    ref,
    ...rest
  } = props as ProgressBarProps & {
    resultHint?: ReactNode;
    doneMessage?: ReactNode;
    failure?: { message: ReactNode; onRetry?: () => void };
  };
  const own = useRef<HTMLDivElement>(null);
  const merged = useMergedRef(own, ref);
  const m = { ...progressMessages, ...messageOverrides };
  const id = useId();
  const labelId = `${id}-label`;
  const animated = useAnimateAfterMount();
  useMisuseWarnings(own, "progress-bar");
  useJobAnnouncements(label, state, m);

  const indeterminate = value === null;
  const safeMax = max > 0 ? max : 1;
  const capped = indeterminate ? null : Math.min(Math.max(value, 0), safeMax);
  const percent = capped === null ? null : floorPercent(capped, safeMax);
  const valueText = indeterminate
    ? m.inProgress
    : m.jobValueText(formatValue(capped ?? 0), formatValue(safeMax), unit);
  const spoken =
    state === "failed"
      ? m.spokenFailed(indeterminate ? undefined : valueText)
      : indeterminate
        ? valueText
        : m.spokenValue(valueText, percent ?? 0);

  return (
    <div
      {...rest}
      ref={merged}
      data-slot="progress-bar"
      data-state={state}
      className={cn(rootVariants(), className)}
    >
      <ValueRow
        label={label}
        labelId={labelId}
        valueId={`${id}-value`}
        valueText={valueText}
        {...(percent !== null ? { percent: m.percentLabel(percent) } : {})}
      />
      <Track
        labelId={labelId}
        value={capped}
        max={safeMax}
        spoken={spoken}
        ratio={capped === null ? 0 : capped / safeMax}
        tone={state === "failed" ? "block" : "progress"}
        indeterminate={indeterminate && state !== "failed"}
        animated={animated}
      />
      {state === "failed" && failure ? (
        <Status tone="block" glyph="stop">
          <span>{failure.message}</span>
          {failure.onRetry && (
            <button
              type="button"
              onClick={failure.onRetry}
              className="border-0 bg-transparent p-0 text-brand underline underline-offset-2 [font:inherit] hover:text-brand-hover"
            >
              {m.retryLabel}
            </button>
          )}
        </Status>
      ) : state === "done" ? (
        <Status tone="allow" glyph="check">
          {doneMessage}
        </Status>
      ) : (
        <Status>{resultHint}</Status>
      )}
    </div>
  );
}
