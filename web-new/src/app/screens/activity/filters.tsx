import { useMemo, useRef } from "react";

import { Button } from "@/components/button";
import {
  DateTimePicker,
  timeZoneChoices,
  type DateTimePresetId,
  type DateTimeRange,
} from "@/components/datetime-picker";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSearch,
  DropdownMenuTrigger,
} from "@/components/dropdown-menu";
import type { FilterValue } from "@/components/toolbar";
import { cn } from "@/lib/utils";

import { activityMessages as t } from "./activity.messages";
import type { PeriodPreset, PeriodState } from "./activity-state";
import { chosenLabel, SEARCH_FROM, type FilterOption } from "./filter-options";

const ALL = "__all__";

/**
 * A single-choice filter as a button with a menu (the toolbar's inline control; a form-width button in the
 * Filters drawer). The first item clears it. Search appears once the list is long, as every menu does.
 */
export function FilterMenu({
  label,
  allLabel,
  searchLabel,
  options,
  value,
  onValueChange,
  block = false,
}: {
  label: string;
  allLabel: string;
  searchLabel: string;
  options: readonly FilterOption[];
  value: FilterValue;
  onValueChange: (value: FilterValue) => void;
  block?: boolean;
}) {
  const current = typeof value === "string" ? value : null;
  const shown = chosenLabel(options, current, allLabel);
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          trailing="chevron"
          className={cn(
            "min-w-0 max-w-full",
            block && "w-full justify-between",
          )}
        >
          <span className="min-w-0 truncate">{t.chip(label, shown)}</span>
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start">
        {options.length >= SEARCH_FROM ? (
          <DropdownMenuSearch aria-label={searchLabel} />
        ) : null}
        <DropdownMenuRadioGroup
          value={current ?? ALL}
          onValueChange={(next) =>
            onValueChange(next === null || next === ALL ? null : next)
          }
        >
          <DropdownMenuRadioItem value={ALL} textValue={allLabel}>
            {allLabel}
          </DropdownMenuRadioItem>
          {options.map((o) => (
            <DropdownMenuRadioItem
              key={o.value}
              value={o.value}
              textValue={o.keywords ? `${o.label} ${o.keywords}` : o.label}
            >
              {o.label}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
        {options.length === 0 ? (
          <DropdownMenuItem disabled>{t.noOptions}</DropdownMenuItem>
        ) : null}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

const toPreset = (id: string): PeriodPreset | null => {
  const m = /^last-(1h|24h|7d|30d)$/.exec(id);
  return m ? (m[1] as PeriodPreset) : null;
};

const PRESETS: readonly DateTimePresetId[] = [
  "last-1h",
  "last-24h",
  "last-7d",
  "last-30d",
  "custom",
];

/**
 * The period filter: the design system's range picker. A relative period (the default is the last 24 hours) shows
 * its own name; a custom range shows its bounds in the chosen time zone. What the picker emits is settled in one
 * place (a preset writes `period`, a custom range writes `from` and `to`), so the URL never holds a computed
 * "last 7 days" instant. The zone is a search preference (local, UTC or any IANA zone), not part of the URL.
 */
export function PeriodFilter({
  state,
  shown,
  onChange,
  zone,
  onZoneChange,
}: {
  state: PeriodState;
  /** The bounds to display (a relative period ends at its anchor). */
  shown: { from?: string; to?: string };
  onChange: (next: PeriodState) => void;
  zone: string;
  onZoneChange: (zone: string) => void;
}) {
  const presetId: DateTimePresetId =
    state.kind === "preset"
      ? (`last-${state.id}` as DateTimePresetId)
      : "custom";
  // The picker commits the range and then the preset (only when it changed): read both, decide once.
  const current = useRef(presetId);
  current.current = presetId;
  const pending = useRef<{
    range: DateTimeRange;
    preset?: DateTimePresetId | null;
  } | null>(null);
  const flush = () => {
    const p = pending.current;
    pending.current = null;
    if (!p) return;
    const id = p.preset === undefined ? current.current : p.preset;
    const preset = id ? toPreset(id) : null;
    if (preset) onChange({ kind: "preset", id: preset });
    else
      onChange({
        kind: "range",
        from: p.range.from ?? undefined,
        to: p.range.to ?? undefined,
      });
  };
  const choices = useMemo(() => timeZoneChoices(), []);
  return (
    <DateTimePicker
      variant="range"
      aria-label={t.filterPeriod}
      allow="past"
      presets={PRESETS}
      value={{ from: shown.from ?? null, to: shown.to ?? null }}
      preset={presetId}
      onValueChange={(range) => {
        pending.current = { range };
        queueMicrotask(flush);
      }}
      onPresetChange={(id) => {
        if (pending.current) pending.current.preset = id;
      }}
      timeZone={zone}
      onTimeZoneChange={onZoneChange}
      timeZones={choices}
    />
  );
}
