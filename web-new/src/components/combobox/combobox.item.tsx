import { Command, useCommandState } from "cmdk";
import { useContext, type ReactNode } from "react";

import { Icon } from "@/components/icon";
import { UnavailableTooltip } from "@/components/tooltip";
import { cn } from "@/lib/utils";

import { RecentContext, useCombobox } from "./combobox.context";
import { tag } from "./combobox.kind";
import { highlight } from "./combobox.highlight";
import type { ComboboxGroupProps, ComboboxItemProps } from "./combobox.types";
import {
  groupClass,
  itemClass,
  itemTextClass,
  monoClass,
  secondaryClass,
} from "./combobox.variants";

type BodyProps = {
  label: string;
  query: string;
  mono?: boolean;
  secondary?: ReactNode;
  leading?: ReactNode;
  selected?: boolean;
};

/** The row content, shared by the live item and the static specimen panels. */
export function ItemBody({
  label,
  query,
  mono,
  secondary,
  leading,
  selected,
}: BodyProps) {
  return (
    <>
      {leading}
      <span
        data-slot="combobox-item-text"
        className={cn(itemTextClass, mono && monoClass)}
      >
        {highlight(label, query)}
      </span>
      {secondary ? (
        <span data-slot="combobox-item-secondary" className={secondaryClass}>
          {secondary}
        </span>
      ) : null}
      {selected ? (
        <span className="inline-grid shrink-0 text-brand">
          <Icon name="check" size={16} />
        </span>
      ) : null}
    </>
  );
}

export function ComboboxItem({
  value,
  label,
  mono = false,
  secondary,
  leading,
  keywords,
  disabled = false,
  unavailable,
  className,
  ref,
  ...rest
}: ComboboxItemProps) {
  void keywords;
  const ctx = useCombobox("ComboboxItem");
  const recent = useContext(RecentContext);
  const cmdkValue = recent ? `recent:${value}` : value;
  const highlighted = useCommandState((s) => s.value === cmdkValue);
  const selected = ctx.value === value;
  const blocked = !!unavailable;
  const row = (
    <Command.Item
      asChild
      value={cmdkValue}
      disabled={disabled}
      onSelect={() => {
        if (!blocked) ctx.select(value);
      }}
    >
      <div
        data-slot="combobox-item"
        {...rest}
        ref={ref}
        data-highlighted={highlighted ? "" : undefined}
        data-selected={selected ? "" : undefined}
        data-disabled={disabled || blocked ? "" : undefined}
        data-unavailable={blocked ? "" : undefined}
        aria-disabled={disabled || blocked ? true : undefined}
        className={cn(itemClass, className)}
      >
        <ItemBody
          label={label}
          query={ctx.filterQuery}
          mono={mono}
          secondary={secondary}
          leading={leading}
          selected={selected}
        />
      </div>
    </Command.Item>
  );
  if (blocked && typeof unavailable.reason === "string") {
    return (
      <UnavailableTooltip reason={unavailable.reason}>{row}</UnavailableTooltip>
    );
  }
  return row;
}
tag(ComboboxItem, "item");

export function ComboboxGroup({
  label,
  className,
  children,
  ref,
  ...rest
}: ComboboxGroupProps) {
  return (
    <Command.Group
      data-slot="combobox-group"
      {...rest}
      ref={ref}
      heading={label}
      className={cn(groupClass, className)}
    >
      {children}
    </Command.Group>
  );
}
tag(ComboboxGroup, "group");
