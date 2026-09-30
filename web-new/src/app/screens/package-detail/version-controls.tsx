import { useId, useMemo, useState } from "react";

import { Button } from "@/components/button";
import {
  Combobox,
  ComboboxContent,
  ComboboxField,
  ComboboxInput,
  ComboboxItem,
} from "@/components/combobox";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/select";

import { packageDetailMessages as t } from "./package-detail.messages";

export type PickerItem = { key: string; label: string };

// Select holds 12 or fewer options; a long version list needs a filter, which is the Combobox.
export const SELECT_MAX = 12;
const COMBOBOX_SHOWN = 50;
const MIN_SEARCH = 2;

/** The items to render for a filter text: matches first 50, and the selected item always present. */
export function visibleItems(
  items: readonly PickerItem[],
  search: string,
  value: string,
): { shown: PickerItem[]; total: number } {
  const needle = search.trim().toLowerCase();
  const matched = needle
    ? items.filter((i) => i.label.toLowerCase().includes(needle))
    : items;
  const shown = matched.slice(0, COMBOBOX_SHOWN);
  if (!needle && value && !shown.some((i) => i.key === value)) {
    const current = items.find((i) => i.key === value);
    if (current) shown.unshift(current);
  }
  return { shown, total: matched.length };
}

function LongPicker({
  label,
  items,
  value,
  placeholder,
  onSelect,
  disabled,
}: {
  label: string;
  items: readonly PickerItem[];
  value: string;
  placeholder: string;
  onSelect: (key: string) => void;
  disabled: boolean;
}) {
  const [search, setSearch] = useState("");
  const { shown, total } = useMemo(
    () => visibleItems(items, search, value),
    [items, search, value],
  );
  return (
    <Combobox
      variant="remote"
      fieldName={label}
      value={value || null}
      onValueChange={(next) => {
        if (next) onSelect(next);
      }}
      onSearch={setSearch}
      resultsFor={search}
      onQueryChange={(q) => {
        if (q.trim().length < MIN_SEARCH) setSearch("");
      }}
      total={total}
      disabled={disabled}
      className="w-[240px] max-w-full"
    >
      <ComboboxField>
        <ComboboxInput aria-label={label} placeholder={placeholder} />
      </ComboboxField>
      <ComboboxContent>
        {shown.map((item) => (
          <ComboboxItem
            key={item.key}
            value={item.key}
            label={item.label}
            mono
          />
        ))}
      </ComboboxContent>
    </Combobox>
  );
}

/** One picker over `items`: a Select up to 12 items, a filterable Combobox beyond. */
export function Picker({
  label,
  items,
  value,
  placeholder,
  onSelect,
  disabled = false,
}: {
  label: string;
  items: readonly PickerItem[];
  value: string;
  placeholder: string;
  onSelect: (key: string) => void;
  disabled?: boolean;
}) {
  if (items.length > SELECT_MAX) {
    return (
      <LongPicker
        label={label}
        items={items}
        value={value}
        placeholder={placeholder}
        onSelect={onSelect}
        disabled={disabled}
      />
    );
  }
  return (
    <Select
      value={value || null}
      onValueChange={(next) => {
        if (next) onSelect(next);
      }}
      disabled={disabled}
    >
      <SelectTrigger
        aria-label={label}
        placeholder={placeholder}
        className="w-[240px] max-w-full"
      />
      <SelectContent>
        {items.map((item) => (
          <SelectItem key={item.key} value={item.key}>
            {item.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

/** A labelled picker with the "Load more versions" step of the cursor-paginated list. */
export function VersionRow({
  label,
  items,
  value,
  placeholder,
  onSelect,
  disabled,
  hasMore,
  loadingMore,
  onLoadMore,
  children,
}: {
  label: string;
  items: readonly PickerItem[];
  value: string;
  placeholder: string;
  onSelect: (key: string) => void;
  disabled?: boolean;
  hasMore?: boolean;
  loadingMore?: boolean;
  onLoadMore?: () => void;
  /** Extra controls after the picker (the Platform select). */
  children?: React.ReactNode;
}) {
  const id = useId();
  return (
    <div
      data-slot="version-controls"
      role="group"
      aria-labelledby={id}
      className="flex flex-wrap items-center gap-3"
    >
      <span id={id} className="text-small text-fg-muted">
        {label}
      </span>
      <Picker
        label={label}
        items={items}
        value={value}
        placeholder={placeholder}
        onSelect={onSelect}
        disabled={disabled}
      />
      {hasMore ? (
        <Button loading={loadingMore} onClick={onLoadMore}>
          {loadingMore ? t.loadingMoreVersions : t.loadMoreVersions}
        </Button>
      ) : null}
      {children}
    </div>
  );
}
