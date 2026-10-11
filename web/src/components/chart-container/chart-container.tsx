import {
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type PointerEvent,
} from "react";

import { EmptyState } from "@/components/empty-state";
import { InlineAlert } from "@/components/inline-alert";
import { Skeleton } from "@/components/skeleton";
import { ToggleButton } from "@/components/toggle-button";
import {
  useAnnounce,
  useContainerWidth,
  useControllableState,
  useMediaQuery,
  useMergedRef,
} from "@/hooks";
import { cn } from "@/lib/utils";

import "./chart-container.css";
import {
  defaultFormatTick,
  defaultFormatValue,
} from "./chart-container.format";
import {
  PLOT_MAX_WIDTH,
  frameFor,
  labelMargin,
  plotHeight,
  type Density,
} from "./chart-container.geometry";
import {
  useChartMessages,
  type ChartMessages,
} from "./chart-container.messages";
import { buildPlot } from "./chart-container.plot";
import { MAX_SERIES, SERIES_LOOKS } from "./chart-container.series";
import { StackKey, StackRows } from "./chart-container.stack";
import type {
  ChartContainerProps,
  ChartSeries,
  ChartVerdictSeries,
} from "./chart-container.types";

const EMPTY: readonly string[] = [];
const finite = (v: number | null | undefined): v is number =>
  typeof v === "number" && Number.isFinite(v);

function stats(s: ChartSeries, fmt: (v: number) => string) {
  const vals = s.values.filter(finite);
  const min = vals.length ? Math.min(...vals) : 0;
  const max = vals.length ? Math.max(...vals) : 0;
  const latest = vals.length ? vals[vals.length - 1]! : 0;
  return { label: s.label, min: fmt(min), max: fmt(max), latest: fmt(latest) };
}

export function ChartContainer(props: ChartContainerProps) {
  const {
    title,
    caption,
    unit,
    variant = "line",
    orientation: orientationProp,
    categories,
    series,
    formatValue = defaultFormatValue,
    formatTick = defaultFormatTick,
    yDomain,
    status = "ready",
    error,
    empty,
    level = 3,
    messages: messagesProp,
    hiddenSeries: hiddenProp,
    defaultHiddenSeries,
    onHiddenSeriesChange,
    tableOpen: tableProp,
    defaultTableOpen,
    onTableOpenChange,
    className,
    ref,
    "aria-label": ariaLabel,
    ...rest
  } = props as ChartContainerProps & { "aria-label"?: string };

  const messages: ChartMessages = { ...useChartMessages(), ...messagesProp };
  const orientation = orientationProp ?? "vertical";
  const stacked = variant === "stacked-bars";
  const isLine = variant === "line" || variant === "area";
  const ids = useId();
  const titleId = `${ids}-title`;
  const captionId = `${ids}-caption`;
  const tableId = `${ids}-table`;
  const announce = useAnnounce();

  if (import.meta.env.DEV && series.length > MAX_SERIES) {
    throw new Error(
      `ChartContainer takes at most ${MAX_SERIES} series (CHT-02); got ${series.length}.`,
    );
  }

  const own = useRef<HTMLDivElement>(null);
  const { ref: widthRef, width: measured } = useContainerWidth("x-chart");
  const merged = useMergedRef<HTMLDivElement>(own, ref, widthRef);
  const [density, setDensity] = useState<Density>("comfortable");
  useLayoutEffect(() => {
    const host = own.current?.closest<HTMLElement>("[data-density]");
    setDensity(host?.dataset.density === "compact" ? "compact" : "comfortable");
  }, []);

  const narrowScreen = useMediaQuery("(max-width: 640px)");
  const initialTable = useRef(narrowScreen);
  const [hidden, setHidden] = useControllableState<readonly string[]>({
    value: hiddenProp,
    defaultValue: defaultHiddenSeries,
    fallback: EMPTY,
    onChange: onHiddenSeriesChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- name used in a developer warning
    name: "ChartContainer hiddenSeries",
  });
  const [tableOpen, setTableOpen] = useControllableState<boolean>({
    value: tableProp,
    defaultValue: defaultTableOpen,
    fallback: initialTable.current,
    onChange: onTableOpenChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- name used in a developer warning
    name: "ChartContainer tableOpen",
  });

  const box = Math.max(1, measured ?? PLOT_MAX_WIDTH);
  const narrow = box < 480;
  const plotWidth = Math.min(box, PLOT_MAX_WIDTH);
  const height = plotHeight(density);

  const horizontal = !isLine && orientation === "horizontal";
  const cartesian = !(stacked && horizontal);
  // The verdict rows are already a visible table with the exact counts: no second table to toggle.
  const altTable = cartesian;
  const frame = frameFor(
    plotWidth,
    density,
    horizontal
      ? labelMargin(
          categories.map((c) => c.label),
          plotWidth,
        )
      : undefined,
  );

  const [cursor, setCursor] = useState<number | null>(null);
  const plotRef = useRef<HTMLDivElement>(null);
  const readoutRef = useRef<HTMLDivElement>(null);
  const model = buildPlot({
    variant,
    orientation,
    categories,
    series,
    hidden,
    frame,
    density,
    narrow,
    formatTick,
    ...(yDomain ? { yDomain } : {}),
    cursor: cursor !== null && cursor < categories.length ? cursor : null,
  });

  const isEmpty =
    categories.length === 0 || !series.some((s) => s.values.some(finite));
  const ready = status === "ready" && !isEmpty;
  const visibleSeries = series.filter((s) => !hidden.includes(s.id));
  const active = cursor !== null && cursor < categories.length ? cursor : null;

  const readoutFor = (i: number) => ({
    category: categories[i]?.detail ?? categories[i]?.label ?? "",
    values: visibleSeries.map((s) => ({
      label: s.label,
      value: finite(s.values[i]) ? formatValue(s.values[i]!) : messages.noValue,
    })),
  });

  // Position the readout beside the cursor and inside the plot.
  useLayoutEffect(() => {
    const el = readoutRef.current;
    if (!el || active === null) return;
    const w = el.offsetWidth;
    const h = el.offsetHeight;
    const a = model.anchor(active);
    let left = Math.round(a.x + 12);
    const over = left + w - box;
    if (over > 4) left = Math.max(0, Math.round(a.x - 12 - w));
    else if (over > 0) left -= over;
    el.style.left = `${left}px`;
    el.style.top = `${model.axis === "y" ? Math.max(0, Math.min(a.y - h / 2, height - h)) : 20}px`;
  });

  const move = (i: number, announceIt: boolean) => {
    setCursor(i);
    if (announceIt)
      announce(messages.pointReadout(readoutFor(i)), {
        politeness: "polite",
        key: `${ids}-cursor`,
      });
  };
  const fromPointer = (e: PointerEvent<HTMLDivElement>) => {
    const rect = plotRef.current?.getBoundingClientRect();
    if (!rect || categories.length === 0) return;
    const px =
      model.axis === "x" ? e.clientX - rect.left : e.clientY - rect.top;
    setCursor(model.indexAt(px));
  };
  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    const last = categories.length - 1;
    const at =
      active ?? (e.key === "ArrowLeft" || e.key === "End" ? last + 1 : -1);
    let next: number | null = null;
    if (e.key === "ArrowRight" || e.key === "ArrowDown")
      next = Math.min(last, at + 1);
    else if (e.key === "ArrowLeft" || e.key === "ArrowUp")
      next = Math.max(0, at - 1);
    else if (e.key === "Home") next = 0;
    else if (e.key === "End") next = last;
    else if (e.key === "Escape") {
      if (active !== null) {
        e.preventDefault();
        setCursor(null);
      }
      return;
    } else return;
    e.preventDefault();
    move(next, true);
  };

  useEffect(() => {
    if (cursor !== null && cursor >= categories.length) setCursor(null);
  }, [cursor, categories.length]);

  const summary =
    ariaLabel ??
    messages.plotSummary({
      title,
      caption,
      series: series.map((s) => stats(s, formatValue)),
    });

  const partial = categories.some((c) => c.partial);
  const toggleHidden = (id: string) =>
    setHidden(
      hidden.includes(id) ? hidden.filter((x) => x !== id) : [...hidden, id],
    );
  const Heading = `h${level}` as "h3";

  return (
    <div
      data-slot="chart-container"
      {...rest}
      ref={merged}
      role="group"
      aria-labelledby={titleId}
      aria-busy={status === "loading" || undefined}
      data-variant={variant}
      data-orientation={!isLine ? orientation : undefined}
      data-loading={status === "loading" ? "" : undefined}
      className={cn("@container/x-chart block w-full min-w-0", className)}
    >
      <div
        data-slot="chart-header"
        className="mb-2 flex flex-col items-start gap-x-4 gap-y-2 @cq-md/x-chart:flex-row @cq-md/x-chart:flex-wrap @cq-md/x-chart:items-center @cq-md/x-chart:justify-between"
      >
        <Heading id={titleId} className="m-0 text-body-strong text-fg-default">
          {title}
        </Heading>
        {!stacked && series.length > 0 && (
          <ul
            data-slot="chart-legend"
            className="m-0 flex list-none flex-wrap gap-x-4 gap-y-2 p-0 @max-cq-sm/x-chart:gap-x-3"
          >
            {series.map((s, i) => {
              const look = SERIES_LOOKS[i]!;
              const shown = !hidden.includes(s.id);
              return (
                <li key={s.id}>
                  <button
                    type="button"
                    aria-pressed={shown}
                    aria-label={messages.seriesToggleLabel(s.label)}
                    data-slot="chart-legend-item"
                    data-series={s.id}
                    onClick={() => toggleHidden(s.id)}
                    className={cn(
                      "focus-ring m-0 inline-flex min-target cursor-pointer items-center gap-2 rounded-control border-0 bg-transparent p-0 text-small pointer-coarse:min-target-touch",
                      shown ? "text-fg-default" : "text-fg-subtle line-through",
                    )}
                  >
                    <i
                      aria-hidden="true"
                      data-pattern={look.pattern}
                      className={cn(
                        "inline-block h-0 w-[14px] border-0 border-t-2",
                        look.key,
                      )}
                    />
                    <span aria-hidden="true">{s.label}</span>
                  </button>
                </li>
              );
            })}
          </ul>
        )}
      </div>

      <div
        data-slot="chart-plot-box"
        className="relative"
        style={{ minHeight: cartesian || !ready ? height : undefined }}
      >
        {status === "loading" ? (
          <Skeleton
            variant="block"
            data-slot="chart-skeleton"
            style={{ "--x-skeleton-h": `${height}px` } as React.CSSProperties}
          />
        ) : status === "error" ? (
          <InlineAlert
            tone="error"
            {...(error?.onRetry
              ? {
                  action: {
                    label: messages.retryLabel,
                    onClick: error.onRetry,
                  },
                }
              : {})}
          >
            {error?.message}
          </InlineAlert>
        ) : isEmpty ? (
          (empty ?? (
            <EmptyState
              variant="all-clear"
              size="sm"
              icon="table"
              title={messages.emptyLabel}
              description={messages.emptyDescription}
              level={4}
            />
          ))
        ) : stacked && horizontal ? (
          <StackRows
            categories={categories}
            series={series as readonly ChartVerdictSeries[]}
            formatValue={formatValue}
            messages={messages}
          />
        ) : (
          <div
            ref={plotRef}
            role="img"
            tabIndex={0}
            data-slot="chart-plot"
            aria-label={summary}
            aria-describedby={captionId}
            onPointerMove={fromPointer}
            onPointerDown={fromPointer}
            onPointerLeave={() => setCursor(null)}
            onKeyDown={onKeyDown}
            onFocus={(e) => {
              let visible = true;
              try {
                visible = e.currentTarget.matches(":focus-visible");
              } catch {
                visible = true;
              }
              if (visible && cursor === null && categories.length > 0)
                setCursor(categories.length - 1);
            }}
            onBlur={() => setCursor(null)}
            style={{ width: plotWidth, height, touchAction: "pan-y" }}
            className="focus-ring relative block max-w-full rounded-control"
          >
            <svg
              width={plotWidth}
              height={height}
              aria-hidden="true"
              focusable="false"
              className="block overflow-visible"
            >
              {model.svg}
            </svg>
            {active !== null && (
              <div
                ref={readoutRef}
                data-slot="chart-readout"
                aria-hidden="true"
                className="pointer-events-none absolute z-menu grid w-max max-w-[220px] rounded-control border border-solid border-border-default bg-bg-raised px-3 py-2 text-small text-fg-default shadow-menu"
              >
                <b className="text-body-strong">
                  {categories[active]?.detail ?? categories[active]?.label}
                </b>
                {visibleSeries.map((s) => {
                  const look =
                    SERIES_LOOKS[
                      (series as readonly ChartSeries[]).indexOf(s)
                    ]!;
                  const v = s.values[active];
                  return (
                    <span
                      key={s.id}
                      className="flex items-center gap-2 text-fg-muted"
                    >
                      <i
                        className={cn(
                          "inline-block h-0 w-[14px] border-0 border-t-2",
                          look.key,
                        )}
                      />
                      {s.label}
                      <em className="ml-auto pl-3 text-small-strong-mono not-italic text-fg-default">
                        {finite(v) ? formatValue(v) : messages.noValue}
                      </em>
                    </span>
                  );
                })}
              </div>
            )}
          </div>
        )}
      </div>

      {stacked && ready && (
        <StackKey
          series={series as readonly ChartVerdictSeries[]}
          messages={messages}
        />
      )}
      <p
        id={captionId}
        data-slot="chart-caption"
        className="m-0 mt-2 text-small text-fg-muted"
      >
        {caption}
        {partial && ready ? ` ${messages.partialNote}` : null}
      </p>

      {altTable && (
        <div className="mt-3">
          <ToggleButton
            pressed={tableOpen}
            onPressedChange={setTableOpen}
            aria-controls={tableId}
          >
            {messages.viewAsTable}
          </ToggleButton>
        </div>
      )}
      {altTable && (
        <details
          id={tableId}
          data-slot="chart-table"
          open={tableOpen}
          onToggle={(e) => setTableOpen(e.currentTarget.open)}
        >
          <summary className="sr-only" tabIndex={-1}>
            {messages.tableSummary}
          </summary>
          <table data-slot="chart-table-grid">
            <caption className="sr-only">{`${title}, ${unit}`}</caption>
            <thead>
              <tr>
                <th scope="col">{messages.categoryHeader}</th>
                {series.map((s) => (
                  <th key={s.id} scope="col">
                    {s.label}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {categories.map((c, ci) => (
                <tr key={c.id}>
                  <th scope="row">{c.detail ?? c.label}</th>
                  {series.map((s) => {
                    const v = s.values[ci];
                    return (
                      <td key={s.id}>
                        {finite(v) ? formatValue(v) : messages.noValue}
                      </td>
                    );
                  })}
                </tr>
              ))}
            </tbody>
          </table>
        </details>
      )}
    </div>
  );
}
