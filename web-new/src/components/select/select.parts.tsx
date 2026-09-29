import * as RadixSelect from "@radix-ui/react-select";

import { Icon } from "@/components/icon";
import { cn } from "@/lib/utils";

import {
  selectGroupLabelClass,
  selectItemClass,
  selectItemTextClass,
} from "./select.variants";
import type { SelectGroupProps, SelectItemProps } from "./select.types";

export function SelectGroup({
  label,
  children,
  className,
  ref,
  ...props
}: SelectGroupProps) {
  return (
    <RadixSelect.Group
      data-slot="select-group"
      {...props}
      ref={ref}
      className={className}
    >
      <RadixSelect.Label
        data-slot="select-group-label"
        className={selectGroupLabelClass}
      >
        {label}
      </RadixSelect.Label>
      {children}
    </RadixSelect.Group>
  );
}

export function SelectItem({
  value,
  children,
  disabled = false,
  caution = false,
  className,
  ref,
  ...props
}: SelectItemProps) {
  return (
    <RadixSelect.Item
      data-slot="select-item"
      {...props}
      ref={ref}
      value={value}
      disabled={disabled}
      data-caution={caution ? "" : undefined}
      className={cn(selectItemClass, className)}
    >
      <RadixSelect.ItemText
        data-slot="select-item-text"
        data-text={children}
        className={selectItemTextClass}
      >
        {children}
      </RadixSelect.ItemText>
      <RadixSelect.ItemIndicator
        data-slot="select-item-indicator"
        className="inline-flex shrink-0"
      >
        <Icon name="check" size={16} />
      </RadixSelect.ItemIndicator>
    </RadixSelect.Item>
  );
}
