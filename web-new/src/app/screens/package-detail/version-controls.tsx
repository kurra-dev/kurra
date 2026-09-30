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
import { MIN_SEARCH, SELECT_MAX, visibleItems, type PickerItem } from "./picker-items";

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
