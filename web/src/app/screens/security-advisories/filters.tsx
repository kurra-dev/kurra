import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/select";

export interface FilterOption {
  value: string;
  label: string;
}

const ALL = "__all__";

/**
 * A single-value filter (the severity floor), drawn like the multi-selects of the toolbar (see FilterMulti in
 * ../activity/filters.tsx): the label on one line that never shrinks, then a control of the same height and a fixed
 * width that, with the label, fits the toolbar's 200px filter slot. The trigger is `w-full min-w-44` by default, which in a content-sized slot grows over the next control, so
 * its width is set here. The "all" choice clears it.
 */
export function FilterSelect({
  label,
  visibleLabel = label,
  allLabel,
  options,
  value,
  onValueChange,
}: {
  /** The accessible name of the control. */
  label: string;
  /** What is drawn beside it, when the slot (200px at most) has no room for the full name. */
  visibleLabel?: string;
  allLabel: string;
  options: readonly FilterOption[];
  value: string | undefined;
  onValueChange: (value: string | undefined) => void;
}) {
  return (
    <div
      data-slot="advisories-filter"
      className="flex min-w-0 items-center gap-2 whitespace-nowrap"
    >
      <span
        className="shrink-0 text-small whitespace-nowrap text-fg-muted"
        aria-hidden="true"
      >
        {visibleLabel}
      </span>
      <Select
        value={value ?? ALL}
        onValueChange={(v) =>
          onValueChange(v === null || v === ALL ? undefined : v)
        }
      >
        <SelectTrigger
          aria-label={label}
          placeholder={allLabel}
          className="w-28 min-w-24 max-w-28"
        />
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
