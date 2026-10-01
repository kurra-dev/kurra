import { SegmentedControl } from "@/components/segmented-control";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/select";

import { advisoriesMessages as t } from "./advisories.messages";

export interface FilterOption {
  value: string;
  label: string;
}

const ALL = "__all__";

/** A single-value server filter: a label, then the shared select; the "all" choice clears it. */
export function FilterSelect({
  label,
  allLabel,
  options,
  value,
  onValueChange,
}: {
  label: string;
  allLabel: string;
  options: readonly FilterOption[];
  value: string | undefined;
  onValueChange: (value: string | undefined) => void;
}) {
  return (
    <div
      data-slot="advisories-filter"
      className="flex min-w-0 items-center gap-2"
    >
      <span className="text-small text-fg-muted" aria-hidden="true">
        {label}
      </span>
      <Select
        value={value ?? ALL}
        onValueChange={(v) =>
          onValueChange(v === null || v === ALL ? undefined : v)
        }
      >
        <SelectTrigger aria-label={label} placeholder={t.anySeverity} />
        <SelectContent>
          <SelectItem value={ALL}>{allLabel}</SelectItem>
          {options.map((o) => (
            <SelectItem key={o.value} value={o.value}>
              {o.label}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </div>
  );
}

/**
 * The ecosystem filter: a segmented control (All, then each ecosystem), because only a few have advisory data
 * (SEG-01 holds 2 to 7; SEL-01 keeps a select for 5 or more choices).
 */
export function FilterSegments({
  label,
  allLabel,
  options,
  value,
  onValueChange,
}: {
  label: string;
  allLabel: string;
  options: readonly FilterOption[];
  value: string | undefined;
  onValueChange: (value: string | undefined) => void;
}) {
  const all = [{ value: ALL, label: allLabel }, ...options].slice(0, 7);
  return (
    <SegmentedControl
      aria-label={label}
      value={value ?? ALL}
      onValueChange={(v) => onValueChange(v === ALL ? undefined : v)}
      options={all as unknown as [(typeof all)[0], (typeof all)[0]]}
    />
  );
}
