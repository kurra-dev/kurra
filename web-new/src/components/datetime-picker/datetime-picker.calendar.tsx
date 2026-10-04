import {
  createContext,
  useContext,
  useEffect,
  useRef,
  type ComponentProps,
  type KeyboardEvent,
} from "react";
import { DayPicker, UI, type DayButtonProps } from "react-day-picker";

import { Icon } from "@/components/icon";
import { IconButton } from "@/components/icon-button";
import { cn } from "@/lib/utils";

import {
  dayBlocked,
  fmtDate,
  startOfDay,
  type Limits,
} from "./datetime-picker.time";
import type { DateTimePickerMessages } from "./datetime-picker.types";

type CalendarContext = {
  messages: DateTimePickerMessages;
  step: (delta: number) => void;
  blocked: (dayMs: number) => boolean;
};
const Ctx = createContext<CalendarContext | null>(null);

const dayMs = (date: Date) =>
  Date.UTC(date.getUTCFullYear(), date.getUTCMonth(), date.getUTCDate());
const monthStartMs = (date: Date) =>
  Date.UTC(date.getUTCFullYear(), date.getUTCMonth(), 1);

function MonthCaption({
  calendarMonth,
  displayIndex: _displayIndex,
  className,
  ...rest
}: ComponentProps<"div"> & {
  calendarMonth: { date: Date };
  displayIndex: number;
}) {
  void _displayIndex;
  const ctx = useContext(Ctx)!;
  const { messages } = ctx;
  void rest;
  return (
    <div
      data-slot="datetime-picker-header"
      className={cn(
        "flex items-center justify-between text-body-strong",
        className,
      )}
    >
      <IconButton
        aria-label={messages.previousMonthLabel}
        onClick={() => ctx.step(-1)}
      >
        <Icon name="chevron-left" size={16} />
      </IconButton>
      <span role="status" aria-live="polite">
        {messages.monthHeading(
          fmtDate(monthStartMs(calendarMonth.date)).slice(0, 7),
        )}
      </span>
      <IconButton
        aria-label={messages.nextMonthLabel}
        onClick={() => ctx.step(1)}
      >
        <Icon name="chevron-right" size={16} />
      </IconButton>
    </div>
  );
}

function DayCell({
  day: _day,
  modifiers,
  ...td
}: ComponentProps<"td"> & {
  day: unknown;
  modifiers: Record<string, boolean | undefined>;
}) {
  void _day;
  return (
    <td
      {...td}
      data-blocked={modifiers.blocked ? "" : undefined}
      data-disabled={modifiers.blocked ? "" : undefined}
    />
  );
}

function DayButton({ day: _day, modifiers, ...button }: DayButtonProps) {
  void _day;
  const ref = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (modifiers.focused) ref.current?.focus();
  }, [modifiers.focused]);
  return (
    <button
      {...button}
      ref={ref}
      aria-disabled={modifiers.blocked ? true : undefined}
      aria-current={modifiers.today ? "date" : undefined}
    />
  );
}

const classNames = {
  [UI.Root]: "w-max",
  [UI.Months]: "relative flex gap-4",
  [UI.Month]: "grid content-start gap-1",
  [UI.MonthGrid]: "border-collapse",
  [UI.Weekday]: "p-0 text-center leading-6 text-small text-fg-muted",
  [UI.Day]:
    "group/day size-control p-0 text-center [&.is-mid:not(.is-out)]:bg-brand-tint",
  [UI.DayButton]:
    "focus-ring-inset relative grid size-full cursor-pointer place-items-center rounded-control border-0 bg-transparent p-0 text-mono text-fg-default hover:bg-bg-subtle " +
    "group-[.is-out]/day:not-aria-disabled:text-fg-subtle " +
    "group-[.is-sel:not(.is-mid):not(.is-out)]/day:bg-brand group-[.is-sel:not(.is-mid):not(.is-out)]/day:text-on-brand group-[.is-sel:not(.is-mid):not(.is-out)]/day:hover:bg-brand " +
    "group-[.is-mid:not(.is-out)]/day:rounded-none group-[.is-mid:not(.is-out)]/day:hover:bg-brand-tint " +
    "aria-current:inset-ring-1 aria-current:inset-ring-brand " +
    "aria-disabled:cursor-not-allowed aria-disabled:text-fg-disabled aria-disabled:line-through aria-disabled:hover:bg-transparent " +
    "forced-colors:group-[.is-sel:not(.is-mid):not(.is-out)]/day:bg-[Highlight] forced-colors:group-[.is-sel:not(.is-mid):not(.is-out)]/day:text-[HighlightText] forced-colors:group-[.is-sel:not(.is-mid):not(.is-out)]/day:border forced-colors:group-[.is-sel:not(.is-mid):not(.is-out)]/day:border-solid forced-colors:group-[.is-sel:not(.is-mid):not(.is-out)]/day:border-[Highlight]",
};

export type CalendarProps = {
  mode: "single" | "range";
  messages: DateTimePickerMessages;
  /** Selected day(s) as UTC midnights. */
  from: number | null;
  to: number | null;
  month: number;
  onMonthChange: (monthStart: number) => void;
  months: 1 | 2;
  limits: Limits;
  onPick: (dayStart: number) => void;
};

/** react-day-picker in UTC, Monday weeks, six rows, with the wrapper obligations of contract section 8. */
export function Calendar({
  mode,
  messages,
  from,
  to,
  month,
  onMonthChange,
  months,
  limits,
  onPick,
}: CalendarProps) {
  const blocked = (ms: number) => dayBlocked(ms, limits);
  const ctx: CalendarContext = {
    messages,
    blocked,
    step: (delta) => {
      const d = new Date(month);
      onMonthChange(Date.UTC(d.getUTCFullYear(), d.getUTCMonth() + delta, 1));
    },
  };
  // Shift+Arrow would jump a month or a year in the package; it is not in the key map (DTP-07).
  const guard = (event: KeyboardEvent<HTMLDivElement>) => {
    // eslint-disable-next-line lingui/no-unlocalized-strings -- keyboard key name, not copy
    if (event.shiftKey && event.key.startsWith("Arrow")) {
      event.stopPropagation();
      event.preventDefault();
    }
  };
  const common = {
    timeZone: "UTC",
    weekStartsOn: 1 as const,
    fixedWeeks: true,
    showOutsideDays: true,
    hideNavigation: true,
    numberOfMonths: months,
    month: new Date(month),
    onMonthChange: (date: Date) => onMonthChange(monthStartMs(date)),
    today: new Date(limits.nowMs),
    modifiers: { blocked: (date: Date) => blocked(dayMs(date)) },
    classNames: {
      ...classNames,
      [UI.Day]: cn(classNames[UI.Day]),
    },
    modifiersClassNames: {
      outside: "is-out",
      selected: "is-sel",
      range_middle: "is-mid",
    },
    components: {
      MonthCaption: MonthCaption as never,
      Day: DayCell as never,
      DayButton,
    },
    labels: {
      labelDayButton: (date: Date) => messages.dayLabel(fmtDate(dayMs(date))),
      labelGrid: (date: Date) =>
        messages.monthHeading(fmtDate(monthStartMs(date)).slice(0, 7)),
    },
    // Selection is the draft's, never the package's own.
    onSelect: () => {},
    onDayClick: (date: Date) => {
      const ms = startOfDay(dayMs(date));
      if (!blocked(ms)) onPick(ms);
    },
  };
  return (
    <Ctx value={ctx}>
      <div
        data-slot="datetime-picker-grid"
        onKeyDownCapture={guard}
        className="min-w-0"
      >
        {mode === "range" ? (
          <DayPicker
            {...common}
            mode="range"
            selected={
              from === null
                ? undefined
                : {
                    from: new Date(from),
                    to: to === null ? undefined : new Date(to),
                  }
            }
          />
        ) : (
          <DayPicker
            {...common}
            mode="single"
            required
            selected={from === null ? (undefined as never) : new Date(from)}
          />
        )}
      </div>
    </Ctx>
  );
}
