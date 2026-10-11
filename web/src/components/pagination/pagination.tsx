import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ComponentProps,
  type MouseEvent,
  type ReactNode,
  type RefObject,
} from "react";

import { Button } from "@/components/button";
import { Icon } from "@/components/icon";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/select";
import { useAnnounce, useMergedRef, warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";

import {
  usePaginationMessages,
  type PageSize,
  type PaginationMessages,
} from "./pagination.messages";
import { PAGE_SIZES } from "./pagination.model";
import {
  paginationButtonsClass,
  paginationNavClass,
  paginationRangeClass,
  paginationRootClass,
  paginationSelectClass,
  paginationSizeClass,
  paginationSizerClass,
  paginationStickyClass,
} from "./pagination.variants";

export type PaginationStatus = "ready" | "loading" | "error";

export type PaginationProps = Omit<
  ComponentProps<"div">,
  "children" | "defaultValue"
> & {
  cursor: string | null;
  onCursorChange: (cursor: string | null) => void | Promise<void>;
  previous: { cursor: string | null } | null;
  next: { cursor: string } | null;
  pageSize: PageSize;
  onPageSizeChange?: (size: PageSize) => void;
  range?: { from: number; to: number };
  total?: number;
  status?: PaginationStatus;
  empty?: boolean;
  error?: ReactNode;
  selectionCount?: number;
  resultsTarget: RefObject<HTMLElement | null> | string;
  sticky?: boolean;
  messages?: Partial<PaginationMessages>;
};

type Direction = "previous" | "next";
type Move = { direction: Direction; cleared: boolean; sawLoading: boolean };

function resolveTarget(
  target: PaginationProps["resultsTarget"],
): HTMLElement | null {
  return typeof target === "string"
    ? document.getElementById(target)
    : target.current;
}

export function Pagination({
  cursor: _cursor,
  onCursorChange,
  previous,
  next,
  pageSize,
  onPageSizeChange,
  range,
  total,
  status = "ready",
  empty = false,
  error,
  selectionCount = 0,
  resultsTarget,
  sticky = false,
  messages: messagesProp,
  className,
  ref,
  "aria-label": ariaLabel,
  ...rest
}: PaginationProps) {
  void _cursor; // server owned: the consumer changes it, focus follows the pending move only
  const m = { ...usePaginationMessages(), ...messagesProp };
  const announce = useAnnounce();
  const own = useRef<HTMLDivElement>(null);
  const merged = useMergedRef<HTMLDivElement>(own, ref);
  const move = useRef<Move | null>(null);
  const [moving, setMoving] = useState<Direction | null>(null);
  const [arrivals, setArrivals] = useState(0);
  const sizer = useRef<HTMLSpanElement>(null);
  const [sizerWidth, setSizerWidth] = useState(0);
  const previousStatus = useRef<PaginationStatus>(status);
  const latest = useRef({ range, resultsTarget, m, announce });
  useLayoutEffect(() => {
    latest.current = { range, resultsTarget, m, announce };
  });

  useEffect(() => {
    if (!empty && previous === null && next === null) {
      warnOnce(
        "pagination-single",
        "Pagination with no previous and no next page: a set under 25 shows all rows, hide the footer.",
      );
    }
  }, [previous, next, empty]);

  // A native select rounds its width up to whole pixels; match it so the range label never shifts.
  useLayoutEffect(() => {
    const el = sizer.current;
    if (!el) return;
    const read = () =>
      setSizerWidth(Math.ceil(el.getBoundingClientRect().width));
    read();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(read);
    observer.observe(el);
    return () => observer.disconnect();
  }, [empty]);

  const arrive = useCallback(() => {
    const current = move.current;
    if (!current) return;
    move.current = null;
    setMoving(null);
    const {
      range: r,
      resultsTarget: target,
      m: msg,
      announce: say,
    } = latest.current;
    resolveTarget(target)?.focus();
    const parts: string[] = [];
    if (r) parts.push(msg.rangeWithoutTotal(r.from, r.to));
    if (current.cleared) parts.push(msg.selectionCleared);
    if (parts.length > 0) say(parts.join(". "), { key: "pagination:page" });
  }, []);

  useEffect(() => {
    const was = previousStatus.current;
    previousStatus.current = status;
    const current = move.current;
    if (!current) return;
    if (status === "loading") current.sawLoading = true;
    else if (status === "error") {
      move.current = null;
      setMoving(null);
    } else if (was === "loading" && status === "ready") arrive();
  }, [status, arrive]);

  useEffect(() => {
    if (arrivals > 0) arrive();
  }, [arrivals, arrive]);

  if (empty) return null;

  const loading = status === "loading";
  const go = (direction: Direction) => (event: MouseEvent<HTMLElement>) => {
    const target = direction === "previous" ? previous : next;
    if (!target || loading) {
      event.preventDefault();
      return;
    }
    const mine: Move = {
      direction,
      cleared: selectionCount > 0,
      sawLoading: false,
    };
    move.current = mine;
    setMoving(direction);
    const result = onCursorChange(target.cursor);
    if (result && typeof result.then === "function") {
      return result.then(() => {
        if (move.current === mine && !mine.sawLoading)
          setArrivals((n) => n + 1);
      });
    }
    return undefined;
  };

  const rangeText =
    range && total !== undefined
      ? m.rangeWithTotal(range.from, range.to, total)
      : next === null
        ? m.endOfResults
        : range
          ? m.rangeWithoutTotal(range.from, range.to)
          : "";

  const widest = PAGE_SIZES.map((s) => m.pageSizeOption(s)).reduce((a, b) =>
    b.length > a.length ? b : a,
  );
  const size = (
    <span
      className="inline-grid"
      style={sizerWidth ? { minWidth: sizerWidth } : undefined}
    >
      <span ref={sizer} aria-hidden="true" className={paginationSizerClass}>
        {widest}
      </span>
      <Select
        value={String(pageSize)}
        onValueChange={(value) => {
          const chosen = PAGE_SIZES.find((s) => String(s) === value);
          if (chosen && chosen !== pageSize) onPageSizeChange?.(chosen);
        }}
      >
        <SelectTrigger
          data-slot="pagination-size"
          aria-label={m.pageSizeLabel}
          className={paginationSelectClass}
        />
        <SelectContent>
          {PAGE_SIZES.map((s) => (
            <SelectItem key={s} value={String(s)}>
              {m.pageSizeOption(s)}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </span>
  );

  return (
    <div
      {...rest}
      ref={merged}
      data-slot="pagination"
      data-loading={loading ? "" : undefined}
      className={cn(
        paginationRootClass,
        sticky && paginationStickyClass,
        className,
      )}
    >
      {status === "error" ? error : null}
      <nav
        data-slot="pagination-nav"
        aria-label={ariaLabel ?? m.navLabel}
        aria-busy={loading ? true : undefined}
        className={paginationNavClass}
      >
        <span className={paginationSizeClass}>
          <span aria-hidden="true">{m.pageSizeCaption}</span>
          {size}
        </span>
        <span
          data-slot="pagination-range"
          className={cn(paginationRangeClass, loading && "text-fg-subtle")}
        >
          {rangeText}
        </span>
        <span className={paginationButtonsClass}>
          <span data-slot="pagination-previous" className="contents">
            <Button
              aria-label={m.previousName}
              aria-disabled={!previous || loading ? true : undefined}
              data-disabled={!previous || loading ? "" : undefined}
              leading={<Icon name="chevron-left" size={16} />}
              loading={loading && moving === "previous"}
              onClick={go("previous")}
            >
              {m.previousLabel}
            </Button>
          </span>
          <span data-slot="pagination-next" className="contents">
            <Button
              aria-label={m.nextName}
              aria-disabled={!next || loading ? true : undefined}
              data-disabled={!next || loading ? "" : undefined}
              leading={<Icon name="chevron-right" size={16} />}
              loading={loading && moving === "next"}
              className="flex-row-reverse"
              onClick={go("next")}
            >
              {m.nextLabel}
            </Button>
          </span>
        </span>
      </nav>
    </div>
  );
}
