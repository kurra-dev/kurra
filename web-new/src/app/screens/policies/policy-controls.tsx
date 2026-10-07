// The controls the rows hand to settings-inheritance: a switch, and a severity picker.
import { Icon } from "@/components/icon";
import { IconButton } from "@/components/icon-button";
import { NumberInput } from "@/components/number-input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/select";
import { SegmentedControl } from "@/components/segmented-control";
import type { SettingControlContext } from "@/components/settings-inheritance";
import { Switch } from "@/components/switch";

import {
  MIN_AGE_ECOSYSTEMS,
  NO_FLOOR,
  SEVERITIES,
  decodeOverrides,
  encodeOverrides,
  severityRank,
} from "./policy-model";

type SeverityLabels = {
  /** The visible name of a severity level, or of the no-minimum option. */
  severityLabel: (value: string) => string;
  /** Why an option below the organization's minimum can't be chosen. */
  belowMinimum: string;
};

export const switchControl = (reason: string) =>
  function SwitchControl(ctx: SettingControlContext) {
    return (
      <Switch
        id={ctx.id}
        name={ctx.name}
        variant="inline"
        stateText
        aria-labelledby={ctx["aria-labelledby"]}
        aria-describedby={ctx["aria-describedby"]}
        checked={ctx.value === true}
        unavailable={ctx.readOnly ? { reason } : undefined}
        onCheckedChange={(on) => ctx.onValueChange(on)}
      />
    );
  };

/**
 * A tenant's severity: four options, so a segmented control (SEL-01 sends fewer than five to one). `min` disables every
 * option below the organization's minimum.
 */
export const severityControl = (
  opts: { min?: string; reason: string } & SeverityLabels,
) =>
  function SeverityControl(ctx: SettingControlContext) {
    const { severityLabel } = opts;
    const min = opts.min ? severityRank(opts.min) : -1;
    const below = (v: string) =>
      severityRank(v) < min
        ? { unavailable: { reason: opts.belowMinimum } }
        : {};
    return (
      <SegmentedControl
        id={ctx.id}
        aria-labelledby={ctx["aria-labelledby"]}
        aria-describedby={ctx["aria-describedby"]}
        value={String(ctx.value)}
        unavailable={ctx.readOnly ? { reason: opts.reason } : undefined}
        onValueChange={(v) => ctx.onValueChange(v)}
        options={[
          {
            value: SEVERITIES[0],
            label: severityLabel(SEVERITIES[0]),
            ...below(SEVERITIES[0]),
          },
          {
            value: SEVERITIES[1],
            label: severityLabel(SEVERITIES[1]),
            ...below(SEVERITIES[1]),
          },
          {
            value: SEVERITIES[2],
            label: severityLabel(SEVERITIES[2]),
            ...below(SEVERITIES[2]),
          },
          {
            value: SEVERITIES[3],
            label: severityLabel(SEVERITIES[3]),
            ...below(SEVERITIES[3]),
          },
        ]}
      />
    );
  };

/** The organization's minimum: the four severities plus "No minimum", five options. */
export const floorControl = (
  reason: string,
  severityLabel: SeverityLabels["severityLabel"],
) =>
  function FloorControl(ctx: SettingControlContext) {
    return (
      <Select
        value={String(ctx.value)}
        onValueChange={(v) => {
          if (v !== null) ctx.onValueChange(v);
        }}
      >
        <SelectTrigger
          id={ctx.id}
          aria-labelledby={ctx["aria-labelledby"]}
          aria-describedby={ctx["aria-describedby"]}
          unavailable={ctx.readOnly ? { reason } : undefined}
        />
        <SelectContent>
          <SelectItem value={NO_FLOOR}>{severityLabel(NO_FLOOR)}</SelectItem>
          {SEVERITIES.map((s) => (
            <SelectItem key={s} value={s}>
              {severityLabel(s)}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    );
  };

/** A number of days. At tenant level `min` is the organization's floor; empty means none (0). */
export const daysControl = (opts: {
  min: number;
  reason: string;
  unit: string;
}) =>
  function DaysControl(ctx: SettingControlContext) {
    const n = typeof ctx.value === "number" && ctx.value > 0 ? ctx.value : null;
    return (
      <NumberInput
        id={ctx.id}
        aria-labelledby={ctx["aria-labelledby"]}
        aria-describedby={ctx["aria-describedby"]}
        value={n}
        min={opts.min}
        unit={opts.unit}
        unavailable={ctx.readOnly ? { reason: opts.reason } : undefined}
        onValueChange={(v) => ctx.onValueChange(v ?? 0)}
      />
    );
  };

/** A tenant's pick of two values (block or allow, off or auto). */
export const choiceControl = (
  values: readonly [string, string],
  label: (value: string) => string,
  reason: string,
) =>
  function ChoiceControl(ctx: SettingControlContext) {
    return (
      <SegmentedControl
        id={ctx.id}
        aria-labelledby={ctx["aria-labelledby"]}
        aria-describedby={ctx["aria-describedby"]}
        value={String(ctx.value)}
        unavailable={ctx.readOnly ? { reason } : undefined}
        onValueChange={(v) => ctx.onValueChange(v)}
        options={[
          { value: values[0], label: label(values[0]) },
          { value: values[1], label: label(values[1]) },
        ]}
      />
    );
  };

/** The organization's pick: the two values plus "Not set", which removes the key. */
export const optionalChoiceControl = (
  notSet: string,
  values: readonly [string, string],
  label: (value: string) => string,
  reason: string,
) =>
  function OptionalChoiceControl(ctx: SettingControlContext) {
    return (
      <Select
        value={String(ctx.value)}
        onValueChange={(v) => {
          if (v !== null) ctx.onValueChange(v);
        }}
      >
        <SelectTrigger
          id={ctx.id}
          aria-labelledby={ctx["aria-labelledby"]}
          aria-describedby={ctx["aria-describedby"]}
          unavailable={ctx.readOnly ? { reason } : undefined}
        />
        <SelectContent>
          {[notSet, ...values].map((v) => (
            <SelectItem key={v} value={v}>
              {label(v)}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    );
  };

type OverridesLabels = {
  ecosystemName: (eco: string) => string;
  daysLabel: (eco: string) => string;
  removeLabel: (eco: string) => string;
  removeBlocked: string;
  addLabel: string;
  none: string;
  unit: string;
  reason: string;
};

/**
 * The per-ecosystem days: one row per ecosystem that has a value, plus a menu to add another. `floors` is the least a
 * row may hold; `fixed` rows (the organization sets them) can't be removed. The value is the encoded map.
 */
export const overridesControl = (
  opts: {
    floors: Readonly<Record<string, number>>;
    fixed: readonly string[];
  } & OverridesLabels,
) =>
  function OverridesControl(ctx: SettingControlContext) {
    const map = decodeOverrides(ctx.value);
    const set = (next: Record<string, number>) =>
      ctx.onValueChange(encodeOverrides(next));
    const rows = MIN_AGE_ECOSYSTEMS.filter((e) => map[e] !== undefined);
    const addable = MIN_AGE_ECOSYSTEMS.filter((e) => map[e] === undefined);
    return (
      <div
        id={ctx.id}
        role="group"
        aria-labelledby={ctx["aria-labelledby"]}
        aria-describedby={ctx["aria-describedby"]}
        className="flex min-w-0 flex-col gap-2"
      >
        {rows.length === 0 && ctx.readOnly ? <span>{opts.none}</span> : null}
        {rows.map((eco) => (
          <div key={eco} className="flex items-center gap-2">
            <span className="min-w-20">{opts.ecosystemName(eco)}</span>
            <NumberInput
              aria-label={opts.daysLabel(eco)}
              value={map[eco] ? map[eco] : null}
              min={opts.floors[eco] ?? 0}
              unit={opts.unit}
              unavailable={ctx.readOnly ? { reason: opts.reason } : undefined}
              onValueChange={(v) => set({ ...map, [eco]: v ?? 0 })}
            />
            {ctx.readOnly ? null : (
              <IconButton
                aria-label={opts.removeLabel(opts.ecosystemName(eco))}
                unavailable={
                  opts.fixed.includes(eco)
                    ? { reason: opts.removeBlocked }
                    : undefined
                }
                onClick={() => {
                  const { [eco]: _removed, ...rest } = map;
                  void _removed;
                  set(rest);
                }}
              >
                <Icon name="close" size={16} />
              </IconButton>
            )}
          </div>
        ))}
        {ctx.readOnly || addable.length === 0 ? null : (
          <Select
            value={null}
            onValueChange={(v) => {
              if (v !== null)
                set({ ...map, [v]: Math.max(opts.floors[v] ?? 0, 1) });
            }}
          >
            <SelectTrigger
              aria-label={opts.addLabel}
              placeholder={opts.addLabel}
            />
            <SelectContent>
              {addable.map((e) => (
                <SelectItem key={e} value={e}>
                  {opts.ecosystemName(e)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        )}
      </div>
    );
  };
