import { useId, useMemo, useState } from "react";

import { Button } from "@/components/button";
import {
  Combobox,
  ComboboxContent,
  ComboboxField,
  ComboboxInput,
  ComboboxItem,
} from "@/components/combobox";

import { packageDetailMessages as t } from "./package-detail.messages";
import { MIN_SEARCH, visibleItems, type PickerItem } from "./picker-items";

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

/**
 * One picker over `items`. A single item is plain text; otherwise a filterable Combobox (remote variant, since the
 * list can hold thousands of versions and Select is for 5 to 12 options).
 */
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
  if (items.length === 1 && items[0]) {
    return (
      <span data-slot="picker-single" className="text-mono text-fg-default">
        {items[0].label}
      </span>
    );
  }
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
  headerVersion,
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
  /** The version the pane header already shows: a lone item that is just that version is not repeated here. */
  headerVersion?: string;
  /** Extra controls after the picker (the Platform select). */
  children?: React.ReactNode;
}) {
  const id = useId();
  const repeats =
    items.length === 1 &&
    !!headerVersion &&
    !!items[0]?.label.startsWith(headerVersion);
  if (repeats && !hasMore && !children) return null;
  return (
    <div
      data-slot="version-controls"
      role="group"
      aria-labelledby={repeats ? undefined : id}
      aria-label={repeats ? label : undefined}
      className="flex flex-wrap items-center gap-3"
    >
      {repeats ? null : (
        <>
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
        </>
      )}
      {hasMore ? (
        <Button loading={loadingMore} onClick={onLoadMore}>
          {loadingMore ? t.loadingMoreVersions : t.loadMoreVersions}
        </Button>
      ) : null}
      {children}
    </div>
  );
}
