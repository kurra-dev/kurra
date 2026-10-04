import { Trans } from "@lingui/react/macro";
import {
  useCallback,
  useEffect,
  useId,
  useRef,
  useState,
  type ComponentProps,
  type ReactNode,
} from "react";

import { Button } from "@/components/button";
import { Icon, VerdictIcon, type IconName } from "@/components/icon";
import { Skeleton } from "@/components/skeleton";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";
import {
  VerdictPill,
  type Verdict,
  type VerdictPillProps,
} from "@/components/verdict-pill";
import {
  formatUtcTimestamp,
  useControllableState,
  useDelayedFlag,
  useMergedRef,
  useReducedMotion,
  warnOnce,
} from "@/hooks";
import type { AccessibleName } from "@/lib/types";
import { cn } from "@/lib/utils";

import "./timeline.css";
import { dayKey, dayLabel, relativeTime } from "./timeline.format";
import {
  useTimelineMessages,
  type TimelineMessages,
} from "./timeline.messages";

export type TimelineActor =
  | { kind: "person"; name: string }
  | { kind: "workload-identity"; name: string }
  | { kind: "system"; name: string };

export type TimelineEvent = {
  id: string;
  /** ISO 8601 UTC with Z. */
  time: string;
  actor: TimelineActor;
  /** Past tense: pulled, blocked, quarantined, created, revoked. */
  verb: string;
  /** Rendered in mono (G-40): a package coordinate, a tenant or a credential. */
  object: string;
  /** Present only on events that change a verdict (TML-01). */
  verdict?: Verdict;
  /** Glyph of a neutral event; ignored when `verdict` is set. */
  icon?: IconName;
  details?: ReactNode;
};

export type { TimelineMessages } from "./timeline.messages";

export type TimelineProps = Omit<ComponentProps<"div">, "children"> &
  AccessibleName & {
    events: readonly TimelineEvent[];
    empty?: ReactNode;
    live?: boolean;
    hasMore?: boolean;
    onLoadMore?: () => void | Promise<void>;
    dayHeadingLevel?: 2 | 3 | 4 | 5 | 6;
    expanded?: readonly string[];
    defaultExpanded?: readonly string[];
    onExpandedChange?: (ids: readonly string[]) => void;
    /** Epoch ms used for relative times and day names; defaults to the clock, refreshed each minute. */
    now?: number;
    messages?: Partial<TimelineMessages>;
  } & (
    | { status?: "ready" | "loading"; error?: never }
    | { status: "error"; error: { message: ReactNode; onRetry?: () => void } }
  );

const verdictColor: Record<Verdict, string> = {
  allowed: "text-verdict-allow",
  quarantined: "text-verdict-quarantine",
  blocked: "text-verdict-block",
  scanning: "text-verdict-scan",
};

const TICK_MS = 60_000;

function useNow(fixed: number | undefined): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (fixed !== undefined) return;
    const t = setInterval(() => setNow(Date.now()), TICK_MS);
    return () => clearInterval(t);
  }, [fixed]);
  return fixed ?? now;
}

/** One placeholder row: disc, two bars (the loading state draws it directly). */
export function TimelineSkeletonRow() {
  return (
    <div aria-hidden="true" className="flex gap-3">
      <Skeleton variant="tile" className="rounded-pill" />
      <div className="grid flex-1 gap-pill-header">
        <Skeleton style={{ width: "70%" }} />
        <Skeleton style={{ width: "30%" }} />
      </div>
    </div>
  );
}

type RowProps = {
  event: TimelineEvent;
  last: boolean;
  open: boolean;
  flash: boolean;
  now: number;
  m: TimelineMessages;
  onToggle: (id: string) => void;
};

function EventRow({ event, last, open, flash, now, m, onToggle }: RowProps) {
  const textId = useId();
  const panelId = useId();
  const { verdict, details } = event;
  const hasDetails = details !== undefined && details !== null;
  const { verb, object } = event;
  const actor = event.actor.name;
  const workloadLabel = m.workloadIdentityLabel;
  const actorName =
    event.actor.kind === "workload-identity"
      ? `${workloadLabel} ${actor}`
      : actor;
  return (
    <li
      data-slot="timeline-event"
      data-state={open ? "expanded" : "collapsed"}
      data-verdict={verdict}
      data-last={last ? "" : undefined}
      data-flash={flash ? "" : undefined}
      className="grid grid-cols-[var(--space-6)_1fr] gap-x-3 pb-4 last:pb-0 data-[last]:pb-0 compact:pb-3"
    >
      <span
        data-slot="timeline-glyph"
        aria-hidden="true"
        className={cn(
          "grid size-6 place-items-center rounded-pill bg-bg-subtle text-fg-muted",
          verdict && verdictColor[verdict],
        )}
      >
        {verdict ? (
          <VerdictIcon verdict={verdict} size={12} />
        ) : (
          <Icon name={event.icon ?? "info"} size={12} />
        )}
      </span>
      <div data-slot="timeline-body">
        <div data-slot="timeline-line">
          <div
            data-slot="timeline-text"
            id={textId}
            className="flex flex-wrap items-center gap-2 text-body text-fg-default"
          >
            <span>
              {event.actor.kind === "workload-identity" ? (
                <Trans
                  id="timeline.event-workload"
                  comment="One event in the activity timeline. The first word names the kind of actor, a CI job's own identity, then its name. The verb is past tense and the object is a package or credential name."
                >
                  {workloadLabel}{" "}
                  <span className="font-mono tabular-nums">{actor}</span> {verb}{" "}
                  <span
                    data-slot="timeline-object"
                    className="font-mono tabular-nums"
                  >
                    {object}
                  </span>
                </Trans>
              ) : (
                <Trans
                  id="timeline.event"
                  comment="One event in the activity timeline. The actor is a person or system, the verb is past tense, and the object is a package or credential name."
                >
                  {actor} {verb}{" "}
                  <span
                    data-slot="timeline-object"
                    className="font-mono tabular-nums"
                  >
                    {object}
                  </span>
                </Trans>
              )}
            </span>
            {verdict ? (
              <VerdictPill
                {...({ verdict, reason: null } as VerdictPillProps)}
              />
            ) : null}
          </div>
          <Tooltip>
            <TooltipTrigger>
              <time
                data-slot="timeline-time"
                dateTime={event.time}
                tabIndex={0}
                className="whitespace-nowrap text-small text-fg-muted focus-ring"
              >
                {relativeTime(event.time, now, m)}
              </time>
            </TooltipTrigger>
            <TooltipContent mono>
              {formatUtcTimestamp(event.time)}
            </TooltipContent>
          </Tooltip>
        </div>
        {hasDetails ? (
          <>
            <div className="mt-1">
              <button
                type="button"
                data-slot="timeline-disclosure"
                aria-expanded={open}
                aria-controls={panelId}
                aria-describedby={textId}
                onClick={() => onToggle(event.id)}
                className="inline-flex min-target cursor-pointer items-center gap-1 rounded-control border-0 bg-transparent p-0 text-small text-fg-muted hover:text-fg-default focus-ring"
              >
                <Icon name={open ? "chevron-up" : "chevron-down"} size={12} />
                {m.detailsLabel}
              </button>
            </div>
            <div
              id={panelId}
              data-slot="timeline-details"
              role="group"
              aria-label={m.eventLabel({
                actor: actorName,
                verb: event.verb,
                object: event.object,
                ...(verdict ? { verdict } : {}),
              })}
              hidden={!open}
              className="mt-1 rounded-control bg-bg-subtle px-3 py-2 text-small text-fg-muted"
            >
              {details}
            </div>
          </>
        ) : null}
      </div>
    </li>
  );
}

function LoadMore({
  label,
  onLoadMore,
}: {
  label: string;
  onLoadMore?: () => void | Promise<void>;
}) {
  const [pending, setPending] = useState(false);
  const alive = useRef(true);
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);
  const press = () => {
    if (pending) return;
    const result = onLoadMore?.();
    if (result && typeof (result as Promise<void>).then === "function") {
      setPending(true);
      const done = () => {
        if (alive.current) setPending(false);
      };
      (result as Promise<void>).then(done, done);
    }
  };
  return (
    <div className="mt-4" data-slot="timeline-load-more">
      <Button loading={pending} onClick={press}>
        {label}
      </Button>
    </div>
  );
}

export function Timeline(props: TimelineProps) {
  const {
    events,
    status = "ready",
    error,
    empty,
    live = false,
    hasMore = false,
    onLoadMore,
    dayHeadingLevel = 4,
    expanded,
    defaultExpanded,
    onExpandedChange,
    now: nowProp,
    messages,
    className,
    ref,
    ...rest
  } = props;
  const m = { ...useTimelineMessages(), ...messages };
  const own = useRef<HTMLDivElement>(null);
  const merged = useMergedRef(own, ref);
  const now = useNow(nowProp);
  const reduced = useReducedMotion();
  const shown = useDelayedFlag(status === "loading");
  const busy = status === "loading" || shown;

  const [open, setOpen] = useControllableState<readonly string[]>({
    value: expanded,
    defaultValue: defaultExpanded,
    fallback: [],
    onChange: onExpandedChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- name used in a developer warning
    name: "Timeline expanded",
  });
  const toggle = useCallback(
    (id: string) =>
      setOpen((prev) =>
        prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id],
      ),
    [setOpen],
  );

  const known = useRef<Set<string> | null>(null);
  const fresh = useRef<Set<string>>(new Set());
  if (known.current === null) {
    known.current = new Set(events.map((e) => e.id));
  } else {
    for (const e of events) {
      if (!known.current.has(e.id)) {
        known.current.add(e.id);
        if (live && !reduced) fresh.current.add(e.id);
      }
    }
  }

  useEffect(() => {
    const el = own.current;
    if (el?.parentElement?.closest('[data-slot="timeline"]')) {
      warnOnce(
        "timeline-nesting",
        "A timeline does not go inside another timeline (TML-05, G-74).",
      );
    }
  }, []);

  const Heading = `h${dayHeadingLevel}` as const;
  const items: ReactNode[] = [];
  if (status === "ready") {
    let prev: string | null = null;
    events.forEach((event, i) => {
      const key = dayKey(event.time);
      if (key !== prev) {
        items.push(
          <li
            key={`day-${key}-${event.id}`}
            data-slot="timeline-day"
            className="mb-2 mt-4 first:mt-0"
          >
            <Heading className="m-0 text-overline uppercase tracking-[0.06em] text-fg-subtle">
              {dayLabel(key, now, m)}
            </Heading>
          </li>,
        );
        prev = key;
      }
      const next = events[i + 1];
      items.push(
        <EventRow
          key={event.id}
          event={event}
          last={!next || dayKey(next.time) !== key}
          open={open.includes(event.id)}
          flash={fresh.current.has(event.id)}
          now={now}
          m={m}
          onToggle={toggle}
        />,
      );
    });
  }

  const nameProps = {
    "aria-label": props["aria-label"],
    "aria-labelledby": props["aria-labelledby"],
  };
  const {
    "aria-label": _l,
    "aria-labelledby": _b,
    ...divRest
  } = rest as Record<string, unknown>;
  void _l;
  void _b;

  let body: ReactNode;
  if (busy) {
    body = (
      <ol
        data-slot="timeline-list"
        {...nameProps}
        className="m-0 list-none p-0"
      >
        {shown
          ? [0, 1, 2].map((i) => (
              <li key={i} aria-hidden="true" className="mb-4 last:mb-0">
                <TimelineSkeletonRow />
              </li>
            ))
          : null}
      </ol>
    );
  } else if (status === "error") {
    body = (
      <div
        data-slot="timeline-error"
        className="flex flex-wrap items-center gap-2 text-body text-fg-default"
      >
        <Icon name="warning" size={16} />
        <span>{error?.message}</span>
        {error?.onRetry ? (
          <Button onClick={error.onRetry}>{m.retryLabel}</Button>
        ) : null}
      </div>
    );
  } else if (events.length === 0) {
    body = empty ?? (
      <p data-slot="timeline-empty" className="m-0 text-body text-fg-muted">
        {m.emptyLabel}
      </p>
    );
  } else {
    body = (
      <>
        <ol
          data-slot="timeline-list"
          {...nameProps}
          className="m-0 list-none p-0"
        >
          {items}
        </ol>
        {hasMore ? (
          <LoadMore label={m.loadMoreLabel} onLoadMore={onLoadMore} />
        ) : null}
      </>
    );
  }

  return (
    <div
      data-slot="timeline"
      {...divRest}
      ref={merged}
      data-loading={busy ? "" : undefined}
      aria-busy={busy ? true : undefined}
      className={cn("@container/x-timeline w-full min-w-0", className)}
    >
      <div data-slot="timeline-inner">{body}</div>
    </div>
  );
}
