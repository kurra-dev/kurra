import { useVirtualizer } from "@tanstack/react-virtual";
import {
  Fragment,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type MouseEvent,
  type ReactNode,
} from "react";

import { Button } from "@/components/button";
import { CopyControl } from "@/components/copy-control";
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/dropdown-menu";
import { IconButton } from "@/components/icon-button";
import { Icon } from "@/components/icon";
import { InlineAlert } from "@/components/inline-alert";
import { SearchField } from "@/components/search-field";
import { Skeleton } from "@/components/skeleton";
import { ToggleButton } from "@/components/toggle-button";
import {
  useAnnounce,
  useControllableState,
  useMergedRef,
  warnOnce,
} from "@/hooks";
import { cn } from "@/lib/utils";

import {
  buildItems,
  DEFAULT_LOG_REDACTION,
  displayOf,
  splitTime,
  type Display,
  type Item,
} from "./log-viewer.logic";
import { logViewerMessages } from "./log-viewer.messages";
import type { LogViewerProps } from "./log-viewer.types";
import {
  chipClass,
  chipWrapClass,
  countClass,
  currentClass,
  narrowHiddenClass,
  overflowClass,
  dayClass,
  emptyClass,
  frameClass,
  innerClass,
  levelVariants,
  lineCountClass,
  loadingClass,
  markClass,
  maskedClass,
  msFullClass,
  rootClass,
  rowVariants,
  searchClass,
  statusClass,
  toolbarClass,
  tsClass,
  viewportClass,
} from "./log-viewer.variants";

/** More lines than this are virtualized (LOG-05). */
export const VIRTUALIZE_ABOVE = 1000;
const OVERSCAN = 20;
const ROW_HEIGHT = 20;
const ANNOUNCE_EVERY_MS = 5000;
const NARROW_QUERY = "(max-width: 640px)";

type Marked = { start: number; end: number; kind: "masked" | "match" | "cur" };

function Message({
  display,
  current,
}: {
  display: Display;
  current: number | null;
}) {
  const marks: Marked[] = [
    ...display.masked.map((r) => ({ ...r, kind: "masked" as const })),
    ...display.matches.map((r, i) => ({
      ...r,
      kind: i === current ? ("cur" as const) : ("match" as const),
    })),
  ].sort((a, b) => a.start - b.start);
  if (marks.length === 0) return <>{display.text}</>;
  const parts: ReactNode[] = [];
  let at = 0;
  marks.forEach((m, i) => {
    if (m.start > at) parts.push(display.text.slice(at, m.start));
    const text = display.text.slice(m.start, m.end);
    parts.push(
      m.kind === "masked" ? (
        <span key={i} data-slot="log-viewer-redacted" className={maskedClass}>
          {text}
        </span>
      ) : (
        <mark
          key={i}
          data-current={m.kind === "cur" ? "" : undefined}
          className={cn(markClass, m.kind === "cur" && currentClass)}
        >
          {text}
        </mark>
      ),
    );
    at = m.end;
  });
  if (at < display.text.length) parts.push(display.text.slice(at));
  return (
    <>
      {parts.map((p, i) => (
        <Fragment key={i}>{p}</Fragment>
      ))}
    </>
  );
}

/** Scrolling, timestamped view of machine output with Follow, Wrap, Search, Copy and Download. */
export function LogViewer(props: LogViewerProps) {
  const {
    variant = "static",
    density = "compact",
    status = "ready",
    error,
    lines,
    messages,
    redact,
    onDownload,
    toolbar = true,
    query: queryProp,
    defaultQuery,
    onQueryChange,
    wrap: wrapProp,
    defaultWrap,
    onWrapChange,
    selected: selectedProp,
    defaultSelected,
    onSelectedChange,
    follow: followProp,
    defaultFollow,
    onFollowChange,
    className,
    ref,
    "aria-label": ariaLabel,
    "aria-labelledby": ariaLabelledby,
    ...rest
  } = props;
  const msg = { ...logViewerMessages, ...messages };
  const live = variant === "live";
  const announce = useAnnounce();
  const viewportRef = useRef<HTMLDivElement | null>(null);
  const searchRef = useRef<HTMLInputElement | null>(null);
  const rootRef = useMergedRef<HTMLDivElement>(ref);

  const [follow, setFollow] = useControllableState<boolean>({
    value: live ? followProp : undefined,
    defaultValue: live ? defaultFollow : undefined,
    fallback: live,
    onChange: onFollowChange,
    name: "LogViewer follow",
  });
  const following = live && follow;
  const narrow = useRef<boolean | null>(null);
  if (narrow.current === null)
    narrow.current =
      typeof window !== "undefined" &&
      typeof window.matchMedia === "function" &&
      window.matchMedia(NARROW_QUERY).matches;
  const [wrap, setWrap] = useControllableState<boolean>({
    value: wrapProp,
    defaultValue: defaultWrap,
    fallback: narrow.current,
    onChange: onWrapChange,
    name: "LogViewer wrap",
  });
  const [query, setQuery] = useControllableState<string>({
    value: queryProp,
    defaultValue: defaultQuery,
    fallback: "",
    onChange: onQueryChange,
    name: "LogViewer query",
  });
  const [selected, setSelected] = useControllableState<readonly string[]>({
    value: selectedProp,
    defaultValue: defaultSelected,
    fallback: [],
    onChange: onSelectedChange,
    name: "LogViewer selected",
  });
  const [withTimes, setWithTimes] = useState(false);
  const [currentMatch, setCurrentMatch] = useState(0);

  const items = useMemo<Item[]>(() => buildItems(lines), [lines]);
  const virtualize = lines.length > VIRTUALIZE_ABOVE;

  // Display text per line: secrets masked, then matches found in the masked text (LOG-06).
  const patterns = useMemo(
    () => [
      ...DEFAULT_LOG_REDACTION,
      ...(redact ? (Array.isArray(redact) ? redact : [redact]) : []),
    ],
    [redact],
  );
  const cacheKey = `${patterns.map(String).join("|")}\n${msg.redacted}\n${query}`;
  const cache = useRef<{ key: string; map: Map<string, Display> }>({
    key: "",
    map: new Map(),
  });
  if (cache.current.key !== cacheKey)
    cache.current = { key: cacheKey, map: new Map() };
  const displayFor = (id: string, message: string): Display => {
    const hit = cache.current.map.get(id);
    if (hit) return hit;
    const made = displayOf(message, patterns, msg.redacted, query);
    cache.current.map.set(id, made);
    return made;
  };

  // Matches in line order: [line index, match index in that line].
  const matches = useMemo(() => {
    const out: Array<[number, number]> = [];
    if (!query.trim()) return out;
    lines.forEach((line, li) => {
      const n = displayFor(line.id, line.message).matches.length;
      for (let k = 0; k < n; k++) out.push([li, k]);
    });
    return out;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [lines, cacheKey]);
  const total = matches.length;
  const current = total === 0 ? 0 : Math.min(currentMatch, total - 1);
  const currentAt = total === 0 ? null : matches[current];

  const virtualizer = useVirtualizer({
    count: virtualize ? items.length : 0,
    getScrollElement: () => viewportRef.current,
    estimateSize: () => ROW_HEIGHT,
    overscan: OVERSCAN,
    getItemKey: (i) => items[i]?.key ?? i,
    initialRect: { width: 0, height: 360 },
  });

  const rowEls = useRef(new Map<string, HTMLElement>());
  const lastTop = useRef(0);
  const anchor = useRef<{ key: string; offset: number } | null>(null);
  const [pausedAt, setPausedAt] = useState(lines.length);

  const captureAnchor = useCallback(() => {
    const vp = viewportRef.current;
    if (!vp) return;
    let found: { key: string; offset: number } | null = null;
    for (const [key, el] of rowEls.current) {
      const offset = el.offsetTop - vp.scrollTop;
      if (offset >= 0 && (found === null || offset < found.offset))
        found = { key, offset };
    }
    anchor.current = found;
  }, []);

  const scrollToEnd = () => {
    const vp = viewportRef.current;
    if (vp) vp.scrollTop = vp.scrollHeight;
  };

  const resume = () => {
    setFollow(true);
    setPausedAt(lines.length);
    scrollToEnd();
  };

  // Follow scrolls to the end; otherwise the first visible row keeps its offset (LOG-05, LOG-08).
  useLayoutEffect(() => {
    const vp = viewportRef.current;
    if (!vp) return;
    if (following) {
      scrollToEnd();
      lastTop.current = vp.scrollTop;
      return;
    }
    const a = anchor.current;
    const el = a ? rowEls.current.get(a.key) : undefined;
    if (a && el) {
      const delta = el.offsetTop - vp.scrollTop - a.offset;
      if (delta !== 0) {
        vp.scrollTop += delta;
        lastTop.current = vp.scrollTop;
      }
    }
  });

  const wasFollowing = useRef(following);
  useEffect(() => {
    if (wasFollowing.current && !following) setPausedAt(lines.length);
    wasFollowing.current = following;
  }, [following, lines.length]);

  const handleScroll = () => {
    const vp = viewportRef.current;
    if (!vp) return;
    const distance = vp.scrollHeight - vp.scrollTop - vp.clientHeight;
    const up = vp.scrollTop < lastTop.current;
    lastTop.current = vp.scrollTop;
    if (following && up && distance > ROW_HEIGHT) setFollow(false);
    captureAnchor();
  };

  // One polite summary at most every 5 seconds while live, never line text (LOG-09).
  const messagesRef = useRef(msg);
  messagesRef.current = msg;
  const seen = useRef(lines.length);
  const pending = useRef(0);
  const lastSent = useRef<number | null>(null);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const send = useCallback(() => {
    timer.current = undefined;
    const count = pending.current;
    if (count <= 0) return;
    pending.current = 0;
    lastSent.current = Date.now();
    announce(messagesRef.current.summaryAnnouncement(count), {
      politeness: "polite",
      key: "log-viewer:summary",
    });
  }, [announce]);
  useEffect(() => {
    const added = lines.length - seen.current;
    seen.current = lines.length;
    if (!live || added <= 0) return;
    pending.current += added;
    const wait =
      lastSent.current === null
        ? 0
        : lastSent.current + ANNOUNCE_EVERY_MS - Date.now();
    if (wait <= 0) send();
    else if (timer.current === undefined)
      timer.current = setTimeout(send, wait);
  }, [lines.length, live, send]);
  useEffect(() => () => clearTimeout(timer.current), []);

  // Search: jump to the current match on a query or match change.
  const jumped = useRef<string>("");
  const goToLine = (lineIndex: number) => {
    const line = lines[lineIndex];
    if (!line) return;
    if (virtualize) {
      const at = items.findIndex((it) => it.key === line.id);
      if (at >= 0) virtualizer.scrollToIndex(at, { align: "auto" });
      return;
    }
    rowEls.current.get(line.id)?.scrollIntoView?.({ block: "nearest" });
  };
  useEffect(() => {
    if (!currentAt) return;
    const id = `${query}:${current}`;
    if (jumped.current === id) return;
    jumped.current = id;
    goToLine(currentAt[0]);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [current, query, total]);

  const step = (by: 1 | -1) => {
    if (total === 0) return;
    const next = (current + by + total) % total;
    const at = matches[next];
    setCurrentMatch(next);
    jumped.current = `${query}:${next}`;
    if (at) goToLine(at[0]);
  };

  // Selection: click, Shift for a range, Ctrl or Cmd to toggle.
  const selectAnchor = useRef<number | null>(null);
  const selectedSet = useMemo(() => new Set(selected), [selected]);
  const handleRow = (event: MouseEvent<HTMLElement>, index: number) => {
    const line = lines[index];
    if (!line) return;
    if (event.shiftKey && selectAnchor.current !== null) {
      const a = Math.min(selectAnchor.current, index);
      const b = Math.max(selectAnchor.current, index);
      setSelected(lines.slice(a, b + 1).map((l) => l.id));
      return;
    }
    selectAnchor.current = index;
    if (event.ctrlKey || event.metaKey) {
      setSelected(
        selectedSet.has(line.id)
          ? selected.filter((id) => id !== line.id)
          : [...selected, line.id],
      );
      return;
    }
    setSelected([line.id]);
  };
  const copyText = () =>
    lines
      .filter((l) => selectedSet.has(l.id))
      .map((l) => {
        const text = displayFor(l.id, l.message).text;
        return withTimes ? `${l.time} ${text}` : text;
      })
      .join("\n");

  const handleViewportKey = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.target !== event.currentTarget) return;
    if (
      event.key === "/" &&
      !event.ctrlKey &&
      !event.metaKey &&
      !event.altKey
    ) {
      if (!toolbar) return;
      event.preventDefault();
      searchRef.current?.focus();
    } else if (event.key === "End" && live && !following) {
      resume();
    } else if (event.key === "F3") {
      event.preventDefault();
      step(event.shiftKey ? -1 : 1);
    }
  };
  const handleSearchKey = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.key === "Enter" || event.key === "F3") {
      event.preventDefault();
      step(event.shiftKey ? -1 : 1);
    }
  };
  // Escape leaves Search for the viewport and keeps the query. The Search field's own one-Escape
  // clear claim listens on the document, so this runs earlier, on the window (capture).
  useEffect(() => {
    const onKey = (event: globalThis.KeyboardEvent) => {
      if (event.key !== "Escape" || event.isComposing) return;
      if (!searchRef.current || event.target !== searchRef.current) return;
      event.preventDefault();
      event.stopPropagation();
      viewportRef.current?.focus();
    };
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, []);

  useEffect(() => {
    if (!import.meta.env.DEV) return;
    if (status === "error" && !error)
      warnOnce("log-viewer:error", "LogViewer status=error needs `error`.");
  }, [status, error]);

  const loading = status === "loading";
  const empty = !loading && lines.length === 0;
  const setRowEl = (key: string) => (el: HTMLElement | null) => {
    if (el) rowEls.current.set(key, el);
    else rowEls.current.delete(key);
  };

  const renderItem = (
    item: Item,
    style?: React.CSSProperties,
    index?: number,
  ) => {
    if (item.kind === "day") {
      return (
        <div
          key={item.key}
          ref={(el) => {
            setRowEl(item.key)(el);
            if (virtualize && el) virtualizer.measureElement(el);
          }}
          data-slot="log-viewer-day"
          data-index={index}
          style={style}
          className={cn(dayClass, virtualize && "absolute left-0 w-full")}
        >
          {`${item.date} UTC`}
        </div>
      );
    }
    const { line } = item;
    const time = splitTime(line.time);
    const isSel = selectedSet.has(line.id);
    const display = displayFor(line.id, line.message);
    const isCurrent =
      currentAt && currentAt[0] === item.index ? currentAt[1] : null;
    return (
      <div
        key={item.key}
        ref={(el) => {
          setRowEl(item.key)(el);
          if (virtualize && el) virtualizer.measureElement(el);
        }}
        data-slot="log-viewer-row"
        data-index={index}
        data-tone={line.tone}
        data-selected={isSel ? "" : undefined}
        style={style}
        className={cn(rowVariants({ wrap }), virtualize && "absolute left-0")}
        onClick={(event) => handleRow(event, item.index)}
      >
        <span className={tsClass}>
          {time.clock}
          <span className={msFullClass}>{time.ms}</span>
        </span>
        <span className={levelVariants({ tone: line.tone })}>
          {msg.levelLabel[line.tone]}
        </span>
        <span>
          <Message display={display} current={isCurrent} />
        </span>
      </div>
    );
  };

  const newCount = Math.max(0, lines.length - pausedAt);
  const showChip = live && !follow && newCount > 0;

  return (
    <div
      {...rest}
      ref={rootRef}
      data-slot="log-viewer"
      data-variant={variant}
      data-density={density}
      className={cn(rootClass, className)}
    >
      <div data-slot="log-viewer-inner">
        {toolbar ? (
          <div data-slot="log-viewer-toolbar" className={toolbarClass}>
            <SearchField
              ref={searchRef}
              aria-label={msg.searchLabel}
              shortcut={false}
              query={query}
              onQueryChange={(next) => {
                setQuery(next);
                setCurrentMatch(0);
              }}
              onKeyDown={handleSearchKey}
              resultCount={query.trim() ? total : null}
              className={searchClass}
            />
            {query.trim() ? (
              <span data-slot="log-viewer-count" className={countClass}>
                {msg.matchCount(total === 0 ? 0 : current + 1, total)}
              </span>
            ) : null}
            {live ? (
              <ToggleButton
                pressed={follow}
                onPressedChange={(next) => (next ? resume() : setFollow(false))}
                leading={<Icon name="chevron-down" size={16} />}
                className={narrowHiddenClass}
              >
                {msg.followLabel}
              </ToggleButton>
            ) : null}
            <ToggleButton
              pressed={wrap}
              onPressedChange={setWrap}
              className={narrowHiddenClass}
            >
              {msg.wrapLabel}
            </ToggleButton>
            {onDownload ? (
              <Button
                leading={<Icon name="upload" size={16} />}
                onClick={onDownload}
                className={narrowHiddenClass}
              >
                {msg.downloadLabel}
              </Button>
            ) : null}
            {selected.length > 0 ? (
              <>
                <ToggleButton
                  iconOnly
                  aria-label={msg.timestampsLabel}
                  pressed={withTimes}
                  onPressedChange={setWithTimes}
                >
                  <Icon name="clock" size={16} />
                </ToggleButton>
                <CopyControl
                  variant="standalone"
                  noun="selected lines"
                  value={copyText}
                  messages={{ copyLabel: () => msg.copyLabel }}
                />
              </>
            ) : null}
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <IconButton
                  aria-label={msg.moreActionsLabel}
                  className={overflowClass}
                >
                  <Icon name="more" size={16} />
                </IconButton>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end">
                {live ? (
                  <DropdownMenuCheckboxItem
                    checked={follow}
                    onCheckedChange={(next) =>
                      next ? resume() : setFollow(false)
                    }
                  >
                    {msg.followLabel}
                  </DropdownMenuCheckboxItem>
                ) : null}
                <DropdownMenuCheckboxItem
                  checked={wrap}
                  onCheckedChange={setWrap}
                >
                  {msg.wrapLabel}
                </DropdownMenuCheckboxItem>
                {onDownload ? (
                  <DropdownMenuItem
                    icon={<Icon name="upload" size={16} />}
                    onSelect={() => void onDownload()}
                  >
                    {msg.downloadLabel}
                  </DropdownMenuItem>
                ) : null}
              </DropdownMenuContent>
            </DropdownMenu>
          </div>
        ) : null}
        {status === "error" && error ? (
          <InlineAlert
            tone="error"
            action={
              error.onRetry
                ? { label: msg.retryLabel, onClick: error.onRetry }
                : undefined
            }
          >
            {error.message}
          </InlineAlert>
        ) : null}
        <div data-slot="log-viewer-frame" className={frameClass}>
          <div
            ref={viewportRef}
            role="log"
            aria-live="off"
            tabIndex={0}
            aria-label={ariaLabel}
            aria-labelledby={ariaLabelledby}
            aria-busy={loading ? true : undefined}
            data-loading={loading ? "" : undefined}
            data-slot="log-viewer-viewport"
            className={cn(viewportClass, empty && emptyClass)}
            onScroll={handleScroll}
            onKeyDown={handleViewportKey}
          >
            {loading ? (
              <div className={loadingClass}>
                {[70, 50, 62].map((w) => (
                  <Skeleton
                    key={w}
                    className="bg-log-line-sel"
                    style={{ width: `${w}%` }}
                  />
                ))}
              </div>
            ) : empty ? (
              msg.emptyLabel
            ) : virtualize ? (
              <div
                className={innerClass}
                style={{ height: virtualizer.getTotalSize() }}
              >
                {virtualizer.getVirtualItems().map((v) => {
                  const item = items[v.index];
                  return item
                    ? renderItem(item, { top: v.start }, v.index)
                    : null;
                })}
              </div>
            ) : (
              <div className={innerClass}>
                {items.map((item, i) => renderItem(item, undefined, i))}
              </div>
            )}
          </div>
          {showChip ? (
            <div data-slot="log-viewer-new-lines" className={chipWrapClass}>
              <Button className={chipClass} onClick={resume}>
                <Icon name="chevron-down" size={12} />
                {msg.newLines(newCount)}
              </Button>
            </div>
          ) : null}
        </div>
        {!loading && lines.length > 0 ? (
          <div data-slot="log-viewer-status" className={statusClass}>
            <span className={lineCountClass}>
              {msg.lineCount(lines.length)}
            </span>
            {live ? (
              <span>{follow ? msg.followingStatus : msg.pausedStatus}</span>
            ) : null}
          </div>
        ) : null}
      </div>
    </div>
  );
}
