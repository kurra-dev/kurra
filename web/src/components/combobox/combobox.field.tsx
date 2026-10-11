import type { RefObject } from "react";

import { AnchoredOverlayAnchor } from "@/components/anchored-overlay";
import { Icon } from "@/components/icon";
import { Spinner } from "@/components/loading-indicator";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";
import { useMergedRef } from "@/hooks";
import { cn } from "@/lib/utils";

import { useCombobox } from "./combobox.context";
import type { ComboboxFieldProps } from "./combobox.types";
import {
  chevronClass,
  clearClass,
  endsClass,
  fieldClass,
} from "./combobox.variants";

function Ends() {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- component name for a developer error
  const ctx = useCombobox("ComboboxField");
  const showClear = ctx.value !== null && !ctx.disabled && !ctx.unavailable;
  const label = ctx.messages.clearLabel(ctx.fieldName);
  return (
    <span
      data-slot="combobox-ends"
      data-state={ctx.expanded ? "open" : "closed"}
      className={endsClass}
    >
      {ctx.variant === "remote" ? (
        <Spinner size={16} variant="inherit" active={ctx.loadingActive} />
      ) : null}
      {showClear ? (
        <Tooltip kind="name">
          <TooltipTrigger>
            <button
              type="button"
              data-slot="combobox-clear"
              aria-label={label}
              // Out of the tab order while the input is empty (contract 9.3).
              tabIndex={ctx.query === "" ? -1 : 0}
              className={clearClass}
              onClick={ctx.clear}
            >
              <Icon name="close" size={16} />
            </button>
          </TooltipTrigger>
          <TooltipContent>{label}</TooltipContent>
        </Tooltip>
      ) : null}
      <span
        data-slot="combobox-icon"
        aria-hidden="true"
        className={chevronClass}
      >
        <Icon name="chevron-down" size={16} />
      </span>
    </span>
  );
}

/** The trigger row: border, height, clear and chevron. `className` and `style` land on this box (R-09). */
export function ComboboxField({
  className,
  style,
  children,
  ref,
  ...props
}: ComboboxFieldProps) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- component name for a developer error
  const ctx = useCombobox("ComboboxField");
  const merged = useMergedRef<HTMLDivElement>(
    ref,
    ctx.fieldRef as RefObject<HTMLDivElement | null>,
  );
  const flag = (on: boolean) => (on ? "" : undefined);
  return (
    <AnchoredOverlayAnchor asChild>
      <div
        data-slot="combobox-field"
        {...props}
        ref={merged}
        style={{ ...ctx.style, ...style }}
        data-variant={ctx.variant}
        data-loading={flag(ctx.loadingShown)}
        data-disabled={flag(ctx.disabled || !!ctx.unavailable)}
        data-unavailable={flag(!!ctx.unavailable && !ctx.disabled)}
        data-invalid={flag(ctx.invalid)}
        className={cn(fieldClass, ctx.className, className)}
      >
        {children}
        <Ends />
      </div>
    </AnchoredOverlayAnchor>
  );
}
