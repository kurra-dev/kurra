import {
  Fragment,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
} from "react";

import { Button } from "@/components/button";
import { SegmentedControl } from "@/components/segmented-control";
import { Skeleton } from "@/components/skeleton";
import { useControllableState, useMergedRef, warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";

import { buildRows, countChanges, squares, type Row } from "./diff-view.logic";
import { useDiffViewMessages } from "./diff-view.messages";
import type {
  DiffChange,
  DiffLine,
  DiffViewMessages,
  DiffViewMode,
  DiffViewProps,
} from "./diff-view.types";
import {
  addRowClass,
  cellClass,
  changeRowClass,
  changesClass,
  changeVersionClass,
  delClass,
  dividerClass,
  foldButtonClass,
  foldRowClass,
  gutterClass,
  hunkRowClass,
  insClass,
  labelsRowClass,
  messageClass,
  regionClass,
  removeRowClass,
  rootClass,
  segmentWrapClass,
  selectedGutterClass,
  signClass,
  squareVariants,
  squaresClass,
  startRowClass,
  statClass,
  statTextClass,
  stateBoxClass,
  tableClass,
  toolbarClass,
} from "./diff-view.variants";

/** Split needs room for two columns: unified below this container width (DIF-06). */
export const SPLIT_MIN_WIDTH = 720;
const STAT_AFTER = 20;

function Squares({ added, removed }: { added: number; removed: number }) {
  return (
    <span aria-hidden="true" className={squaresClass}>
      {squares(added, removed).map((fill, i) => (
        <i key={i} className={squareVariants({ fill })} />
      ))}
    </span>
  );
}

function Stat({
  added,
  removed,
  msg,
}: {
  added: number;
  removed: number;
  msg: DiffViewMessages;
}) {
  return (
    <span data-slot="diff-view-stat" className={statClass}>
      <span className={statTextClass}>{msg.diffstat(added, removed)}</span>
      <Squares added={added} removed={removed} />
    </span>
  );
}

function Content({ line }: { line: DiffLine }) {
  const words = line.kind === "context" ? undefined : line.words;
  if (!words?.length) return <>{line.text}</>;
  const Tag = line.kind === "add" ? "ins" : "del";
  const cls = line.kind === "add" ? insClass : delClass;
  const parts: ReactNode[] = [];
  let at = 0;
  [...words]
    .sort((a, b) => a.start - b.start)
    .forEach((w, i) => {
      const start = Math.max(at, w.start);
      const end = Math.min(line.text.length, w.end);
      if (end <= start) return;
      if (start > at) parts.push(line.text.slice(at, start));
      parts.push(
        <Tag key={i} className={cls}>
          {line.text.slice(start, end)}
        </Tag>,
      );
      at = end;
    });
  if (at < line.text.length) parts.push(line.text.slice(at));
  return (
    <>
      {parts.map((p, i) => (
        <Fragment key={i}>{p}</Fragment>
      ))}
    </>
  );
}

function LineRow({
  line,
  split,
  selected,
  hunkStart,
  h,
  msg,
}: {
  line: DiffLine;
  split: boolean;
  selected: boolean;
  hunkStart: boolean;
  h: string;
  msg: DiffViewMessages;
}) {
  const changed = line.kind !== "context";
  const gutter = (n: number | null, divider = false) => (
    <td
      aria-hidden="true"
      data-slot="diff-view-gutter"
      className={cn(
        cellClass(h),
        gutterClass,
        divider && dividerClass,
        selected && selectedGutterClass,
      )}
    >
      {n}
    </td>
  );
  const sign = (
    <td className={cn(cellClass(h), signClass)}>
      {changed ? (
        <>
          <span aria-hidden="true">{line.kind === "add" ? "+" : "-"}</span>
          <span className="sr-only">
            {line.kind === "add" ? msg.addedPrefix : msg.removedPrefix}
          </span>
        </>
      ) : (
        " "
      )}
    </td>
  );
  const content = (
    <td className={cellClass(h)}>
      <Content line={line} />
    </td>
  );
  const blank = (
    <>
      <td className={cn(cellClass(h), signClass)} />
      <td className={cellClass(h)} />
    </>
  );
  const rowClass = cn(
    line.kind === "add" && addRowClass,
    line.kind === "remove" && removeRowClass,
    hunkStart && startRowClass,
  );
  return (
    <tr
      data-slot="diff-view-line"
      data-kind={line.kind}
      data-selected={selected ? "" : undefined}
      data-hunk={hunkStart ? "" : undefined}
      tabIndex={hunkStart ? -1 : undefined}
      className={rowClass}
    >
      {split ? (
        <>
          {gutter(line.oldNumber)}
          {line.kind === "add" ? (
            blank
          ) : (
            <>
              {sign}
              {content}
            </>
          )}
          {gutter(line.newNumber, true)}
          {line.kind === "remove" ? (
            blank
          ) : (
            <>
              {sign}
              {content}
            </>
          )}
        </>
      ) : (
        <>
          {gutter(line.oldNumber)}
          {gutter(line.newNumber)}
          {sign}
          {content}
        </>
      )}
    </tr>
  );
}

function Loading({ label }: { label: string }) {
  return (
    <div
      data-slot="diff-view-region"
      aria-busy="true"
      aria-label={label}
      role="status"
      className={cn(stateBoxClass, "flex flex-col gap-3 p-3")}
    >
      {[0, 1, 2].map((hunk) => (
        <div key={hunk} className="flex flex-col">
          <Skeleton variant="bar" size="md" className="w-1/3" />
          {[90, 60, 75].map((w, i) => (
            <Skeleton
              key={i}
              variant="bar"
              size="md"
              style={{ width: `${w - hunk * 10}%` }}
            />
          ))}
        </div>
      ))}
    </div>
  );
}

function DiffTable({
  lines,
  context,
  split,
  selected,
  h,
  headerH,
  labels,
  msg,
  onGap,
  revealed,
}: {
  lines: readonly DiffLine[];
  context: number;
  split: boolean;
  selected: ReadonlySet<string>;
  h: string;
  headerH: string;
  labels: [ReactNode, ReactNode] | null;
  msg: DiffViewMessages;
  revealed: Readonly<Record<string, number>>;
  onGap: (gap: string, step: number) => void;
}) {
  const rows = useMemo<Row[]>(
    () => buildRows(lines, context, revealed),
    [lines, context, revealed],
  );
  const cols = split ? 6 : 4;
  return (
    <table data-slot="diff-view-table" className={tableClass}>
      {labels ? (
        <thead>
          <tr className={labelsRowClass}>
            {split ? (
              <>
                <th colSpan={3} scope="colgroup">
                  {labels[0]}
                </th>
                <th colSpan={3} scope="colgroup" className={dividerClass}>
                  {labels[1]}
                </th>
              </>
            ) : (
              <th colSpan={cols} scope="colgroup">
                <span className="inline-flex gap-4">
                  <span>{labels[0]}</span>
                  <span>{labels[1]}</span>
                </span>
              </th>
            )}
          </tr>
        </thead>
      ) : null}
      <tbody>
        {rows.map((row) => {
          if (row.type === "hunk")
            return (
              <tr
                key={row.key}
                data-slot="diff-view-hunk"
                className={hunkRowClass}
              >
                <td colSpan={cols} className={cellClass(headerH)}>
                  {row.text}
                </td>
              </tr>
            );
          if (row.type === "fold")
            return (
              <tr
                key={row.key}
                data-slot="diff-view-collapsed"
                className={foldRowClass}
              >
                <td colSpan={cols} className={cellClass(headerH)}>
                  <Button
                    variant="ghost"
                    className={foldButtonClass}
                    onClick={() => onGap(row.gap, row.step)}
                  >
                    {msg.showUnchanged(row.step)}
                  </Button>
                </td>
              </tr>
            );
          return (
            <LineRow
              key={row.key}
              line={row.line}
              split={split}
              selected={selected.has(row.line.id)}
              hunkStart={row.hunkStart}
              h={h}
              msg={msg}
            />
          );
        })}
      </tbody>
    </table>
  );
}

function changeText(c: DiffChange, msg: DiffViewMessages) {
  if (c.from === null) return msg.changeAdded(c.to ?? "");
  if (c.to === null) return msg.changeRemoved(c.from);
  return msg.changeUpdated(c.from, c.to);
}

/** Compare two versions of text or a list of dependency changes. The consumer supplies the lines. */
export function DiffView(props: DiffViewProps) {
  const {
    variant = "text",
    density = "compact",
    status = "ready",
    value,
    defaultValue,
    onValueChange,
    selected = [],
    stat = "auto",
    oldLabel,
    newLabel,
    comparison = "version",
    context = 3,
    messages,
    lines,
    changes,
    error,
    className,
    ref,
    "aria-label": ariaLabel,
    "aria-labelledby": ariaLabelledby,
    ...rest
  } = props;
  const msg = { ...useDiffViewMessages(), ...messages };
  const own = useRef<HTMLDivElement | null>(null);
  const regionRef = useRef<HTMLDivElement | null>(null);
  const merged = useMergedRef<HTMLDivElement>(ref, own);
  const [mode, setMode] = useControllableState<DiffViewMode>({
    value,
    defaultValue,
    fallback: "split",
    onChange: onValueChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- name used in a developer warning
    name: "DiffView value",
  });
  const [width, setWidth] = useState<number | null>(null);
  const [revealed, setRevealed] = useState<Record<string, number>>({});

  useLayoutEffect(() => {
    const el = own.current;
    if (!el) return;
    const measured = el.getBoundingClientRect().width;
    if (measured > 0) setWidth(measured);
    if (typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver((entries) => {
      const entry = entries[entries.length - 1];
      setWidth(
        entry?.contentBoxSize?.[0]?.inlineSize ??
          entry?.contentRect.width ??
          null,
      );
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  useEffect(() => {
    const others = document.querySelectorAll('[data-slot="diff-view"]');
    if (others.length > 1)
      warnOnce(
        "diff-view-many",
        "At most one DiffView per view (contract part 8).",
      );
  }, []);

  const narrow = width !== null && width > 0 && width < SPLIT_MIN_WIDTH;
  const layout: DiffViewMode = narrow ? "unified" : mode;
  const split = layout === "split";
  const h = density === "comfortable" ? "h-6" : "h-5";
  const headerH = density === "comfortable" ? "h-8" : "h-7";
  const selectedSet = useMemo(() => new Set(selected), [selected]);

  const onGap = useCallback((gap: string, step: number) => {
    setRevealed((r) => ({ ...r, [gap]: (r[gap] ?? 0) + step }));
  }, []);

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.key !== "n" && event.key !== "p") return;
    if (event.ctrlKey || event.metaKey || event.altKey) return;
    const region = regionRef.current;
    if (!region) return;
    const starts = [...region.querySelectorAll<HTMLElement>("[data-hunk]")];
    if (!starts.length) return;
    const active = document.activeElement;
    const at = starts.findIndex((s) => s === active || s.contains(active));
    let index: number;
    if (event.key === "n") index = Math.min(starts.length - 1, at + 1);
    else index = at < 0 ? 0 : Math.max(0, at - 1);
    event.preventDefault();
    starts[index]?.focus();
  };

  const labels: [ReactNode, ReactNode] | null =
    comparison === "inherited"
      ? [msg.inheritedLabel, msg.overrideLabel]
      : oldLabel !== undefined || newLabel !== undefined
        ? [oldLabel, newLabel]
        : null;

  const textLines = variant === "text" ? (lines ?? []) : [];
  const totals = countChanges(textLines);
  const showStat =
    stat === "always" || (stat === "auto" && textLines.length > STAT_AFTER);
  const loading = status === "loading";
  const failed = status === "error";
  const noChanges =
    variant === "text" &&
    !loading &&
    !failed &&
    !textLines.some((l) => l.kind !== "context");

  const plain = (l: ReactNode, fallback: string) =>
    typeof l === "string" || typeof l === "number" ? String(l) : fallback;

  let body: ReactNode;
  if (loading) body = <Loading label={msg.loadingLabel} />;
  else if (failed) {
    body = (
      <div
        data-slot="diff-view-region"
        className={cn(stateBoxClass, messageClass)}
      >
        <span>{error?.message}</span>
        {error?.onRetry ? (
          <Button variant="secondary" onClick={error.onRetry}>
            {msg.retryLabel}
          </Button>
        ) : null}
      </div>
    );
  } else if (variant === "structured") {
    body = (
      <div data-slot="diff-view-changes" className={changesClass}>
        {(changes ?? []).map((c) => (
          <div
            key={c.id}
            data-slot="diff-view-change"
            className={changeRowClass}
          >
            <span>{c.name}</span>
            <span className={changeVersionClass}>{changeText(c, msg)}</span>
            <Squares added={c.added} removed={c.removed} />
          </div>
        ))}
      </div>
    );
  } else if (noChanges) {
    body = (
      <div
        data-slot="diff-view-region"
        className={cn(stateBoxClass, messageClass)}
      >
        {msg.noDifferences(
          plain(oldLabel, msg.oldFallback),
          plain(newLabel, msg.newFallback),
        )}
      </div>
    );
  } else {
    body = (
      <div
        ref={regionRef}
        role="region"
        tabIndex={0}
        aria-label={ariaLabel}
        aria-labelledby={ariaLabelledby}
        data-slot="diff-view-region"
        onKeyDown={onKeyDown}
        className={regionClass}
      >
        <DiffTable
          lines={textLines}
          context={context}
          split={split}
          selected={selectedSet}
          h={h}
          headerH={headerH}
          labels={labels}
          msg={msg}
          revealed={revealed}
          onGap={onGap}
        />
      </div>
    );
  }

  const toolbar =
    variant === "text" && !loading && !failed ? (
      <div data-slot="diff-view-toolbar" className={toolbarClass}>
        <div className={segmentWrapClass}>
          <SegmentedControl
            aria-label={msg.viewLabel}
            value={layout}
            onValueChange={(v) => setMode(v as DiffViewMode)}
            options={[
              { value: "split", label: msg.splitLabel, disabled: narrow },
              { value: "unified", label: msg.unifiedLabel },
            ]}
          />
        </div>
        {showStat ? (
          <Stat added={totals.added} removed={totals.removed} msg={msg} />
        ) : null}
      </div>
    ) : null;

  return (
    <div
      {...rest}
      ref={merged}
      data-slot="diff-view"
      data-variant={variant}
      data-density={density}
      data-layout={variant === "text" ? layout : undefined}
      data-loading={loading ? "" : undefined}
      className={cn(rootClass, className)}
    >
      <div data-slot="diff-view-inner" className="min-w-0">
        {toolbar}
        {body}
      </div>
    </div>
  );
}
