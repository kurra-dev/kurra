import { Command, useCommandState } from "cmdk";
import { useContext, useEffect, useRef, useState, type ReactNode } from "react";

import { Icon } from "@/components/icon";
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  UnavailableTooltip,
} from "@/components/tooltip";
import { useMergedRef } from "@/hooks";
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
  /** Live rows only: the full label as a truncated-kind tooltip while the row is highlighted (G-41). */
  tooltipOpen?: boolean;
  onTooltipDismiss?: () => void;
};

/** The row content, shared by the live item and the static specimen panels. */
export function ItemBody({
  label,
  query,
  mono,
  secondary,
  leading,
  selected,
  tooltipOpen,
  onTooltipDismiss,
}: BodyProps) {
  const text = (
    <span
      data-slot="combobox-item-text"
      // Never a tab stop: the row is reached by aria-activedescendant.
      tabIndex={onTooltipDismiss ? -1 : undefined}
      className={cn(itemTextClass, mono && monoClass)}
    >
      {highlight(label, query)}
    </span>
  );
  return (
    <>
      {leading}
      {onTooltipDismiss ? (
        <Tooltip
          kind="truncated"
          route="detail"
          open={tooltipOpen}
          onOpenChange={(next) => {
            if (!next) onTooltipDismiss();
          }}
        >
          <TooltipTrigger>{text}</TooltipTrigger>
          <TooltipContent side="bottom">{label}</TooltipContent>
        </Tooltip>
      ) : (
        text
      )}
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
  // eslint-disable-next-line lingui/no-unlocalized-strings -- component name for a developer error
  const ctx = useCombobox("ComboboxItem");
  const recent = useContext(RecentContext);
  const cmdkValue = recent ? `recent:${value}` : value;
  const highlighted = useCommandState((s) => s.value === cmdkValue);
  const selected = ctx.value === value;
  const blocked = !!unavailable;
  const own = useRef<HTMLDivElement>(null);
  const merged = useMergedRef<HTMLDivElement>(ref, own);
  // Tooltip while highlighted and cut (G-41); Escape dismisses it until the highlight moves.
  const [cut, setCut] = useState(false);
  const [dismissed, setDismissed] = useState(false);
  useEffect(() => {
    if (!highlighted) {
      setDismissed(false);
      return;
    }
    const text = own.current?.querySelector<HTMLElement>(
      '[data-slot="combobox-item-text"]',
    );
    setCut(!!text && text.scrollWidth > text.clientWidth);
  }, [highlighted]);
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
        ref={merged}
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
          tooltipOpen={highlighted && cut && !dismissed}
          onTooltipDismiss={() => setDismissed(true)}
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
