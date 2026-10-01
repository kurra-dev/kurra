// The controls the rows hand to settings-inheritance: a switch, and a severity picker.
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/select";
import { SegmentedControl } from "@/components/segmented-control";
import type { SettingControlContext } from "@/components/settings-inheritance";
import { Switch } from "@/components/switch";

import { policiesMessages as t } from "./policies.messages";
import {
  NO_FLOOR,
  SEVERITIES,
  severityLabel,
  severityRank,
} from "./policy-model";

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
export const severityControl = (opts: { min?: string; reason: string }) =>
  function SeverityControl(ctx: SettingControlContext) {
    const min = opts.min ? severityRank(opts.min) : -1;
    const below = (v: string) =>
      severityRank(v) < min ? { unavailable: { reason: t.belowMinimum } } : {};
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
export const floorControl = (reason: string) =>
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
