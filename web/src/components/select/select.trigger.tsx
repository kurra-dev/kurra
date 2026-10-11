import * as RadixSelect from "@radix-ui/react-select";
import {
  useEffect,
  useId,
  useLayoutEffect,
  useState,
  type ComponentProps,
  type KeyboardEvent,
  type ReactNode,
} from "react";

import { useFieldContext } from "@/components/field";
import { Icon } from "@/components/icon";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";
import { useMergedRef, warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";

import { flatItems } from "./select.collect";
import { useSelect, type SelectContextValue } from "./select.context";
import {
  selectIconClass,
  selectPrefixVariants,
  selectVariants,
} from "./select.variants";
import type { SelectTriggerProps, SelectUnavailable } from "./select.types";

type TriggerBase = {
  variant?: "form" | "toolbar";
  label?: string;
  placeholder?: string;
  invalid?: boolean;
  unavailable?: SelectUnavailable;
  inputClassName?: string;
} & Omit<ComponentProps<"button">, "type" | "value" | "children">;

const ARROWS = ["ArrowUp", "ArrowDown"];

function selectedText(ctx: SelectContextValue): string | undefined {
  if (ctx.value === null) return undefined;
  return flatItems(ctx.groups).find((i) => i.value === ctx.value)?.text;
}

/** Closed-trigger arrows step the value without opening (wrapper obligation 1). */
function stepValue(ctx: SelectContextValue, direction: 1 | -1) {
  const items = flatItems(ctx.groups).filter((i) => !i.disabled);
  if (items.length === 0) return;
  const at = items.findIndex((i) => i.value === ctx.value);
  const next =
    at < 0
      ? direction === 1
        ? items[0]
        : items[items.length - 1]
      : items[Math.min(Math.max(at + direction, 0), items.length - 1)];
  if (next && next.value !== ctx.value) ctx.setValue(next.value);
}

function useAccessibleNameWarning(
  el: HTMLElement | null,
  props: TriggerBase,
): void {
  const { placeholder, label } = props;
  const named = props["aria-label"] ?? props["aria-labelledby"];
  useEffect(() => {
    if (!el || named || label) return;
    const labels = (el as HTMLButtonElement).labels;
    if (labels && labels.length > 0) return;
    warnOnce(
      "select-name",
      placeholder
        ? "SelectTrigger has only a placeholder for a name; give it a Field label, label or aria-label (SEL-04)."
        : "SelectTrigger has no accessible name; give it a Field label, label or aria-label (SEL-04).",
    );
  }, [el, named, label, placeholder]);
}

function Prefix({
  id,
  label,
  dimmed,
}: {
  id: string;
  label: string;
  dimmed: boolean;
}) {
  return (
    <span
      id={id}
      data-slot="select-prefix"
      className={selectPrefixVariants({ unavailable: dimmed })}
    >
      {label}
    </span>
  );
}

function FineTrigger(props: TriggerBase) {
  const ctx = useSelect("SelectTrigger");
  const {
    variant = "form",
    label,
    placeholder,
    invalid,
    unavailable,
    inputClassName,
    className,
    ref,
    onKeyDown,
    ...rest
  } = props;
  const merged = useMergedRef<HTMLButtonElement>(
    ref,
    ctx.triggerRef as React.RefObject<HTMLButtonElement | null>,
    ctx.setTriggerEl,
  );
  useAccessibleNameWarning(ctx.triggerEl, props);
  const prefixId = useId();
  const valueId = useId();
  const text = selectedText(ctx);
  const shown = text ?? placeholder;
  const truncatable = !!shown && !unavailable;
  const labelledBy =
    rest["aria-labelledby"] ??
    (label && !rest["aria-label"] ? `${prefixId} ${valueId}` : undefined);

  const handleKeyDown = (event: KeyboardEvent<HTMLButtonElement>) => {
    onKeyDown?.(event);
    if (event.defaultPrevented) return;
    if (unavailable) {
      if (
        event.key === "Enter" ||
        event.key === " " ||
        ARROWS.includes(event.key)
      )
        event.preventDefault();
      return;
    }
    if (
      !ctx.open &&
      ARROWS.includes(event.key) &&
      !event.altKey &&
      !event.ctrlKey &&
      !event.metaKey
    ) {
      event.preventDefault();
      stepValue(ctx, event.key === "ArrowDown" ? 1 : -1);
    }
  };

  const value: ReactNode = (
    <span
      id={valueId}
      data-slot="select-value"
      className={cn("min-w-0 flex-1 truncate", inputClassName)}
      {...(truncatable ? { tabIndex: -1 } : {})}
      onMouseDown={truncatable ? (event) => event.preventDefault() : undefined}
    >
      {shown}
    </span>
  );

  const trigger = (
    <RadixSelect.Trigger
      data-slot="select-trigger"
      aria-haspopup="listbox"
      {...rest}
      ref={merged}
      data-state={ctx.open ? "open" : "closed"}
      data-variant={variant}
      data-placeholder={ctx.value === null ? "" : undefined}
      data-invalid={invalid ? "" : undefined}
      data-unavailable={unavailable ? "" : undefined}
      aria-invalid={invalid ? true : undefined}
      aria-disabled={unavailable ? true : rest["aria-disabled"]}
      aria-labelledby={labelledBy}
      onKeyDown={handleKeyDown}
      className={cn(selectVariants({ variant }), className)}
    >
      {label ? (
        <Prefix
          id={prefixId}
          label={label}
          dimmed={!!unavailable || ctx.disabled}
        />
      ) : null}
      {truncatable ? (
        <Tooltip kind="truncated" route="detail">
          <TooltipTrigger>{value}</TooltipTrigger>
          <TooltipContent>{shown}</TooltipContent>
        </Tooltip>
      ) : (
        value
      )}
      <span aria-hidden data-slot="select-icon" className={selectIconClass}>
        <Icon name={ctx.open ? "chevron-up" : "chevron-down"} size={16} />
      </span>
    </RadixSelect.Trigger>
  );

  if (!unavailable) return trigger;
  const reason = unavailable.reason;
  if (typeof reason !== "string") {
    warnOnce(
      "select-reason",
      "SelectTrigger unavailable.reason must be a string.",
    );
    return trigger;
  }
  return (
    <Tooltip kind="explanation" describedBy="always">
      <TooltipTrigger>{trigger}</TooltipTrigger>
      <TooltipContent>{reason}</TooltipContent>
    </Tooltip>
  );
}

function NativeTrigger(props: TriggerBase) {
  const ctx = useSelect("SelectTrigger");
  const {
    variant = "form",
    label,
    placeholder,
    invalid,
    unavailable,
    inputClassName: _inputClassName,
    className,
    style,
    ref,
    onKeyDown: _onKeyDown,
    ...rest
  } = props;
  void _inputClassName;
  void _onKeyDown;
  const merged = useMergedRef<HTMLSelectElement>(
    ref as ComponentProps<"select">["ref"],
    ctx.triggerRef as React.RefObject<HTMLSelectElement | null>,
    ctx.setTriggerEl,
  );
  useAccessibleNameWarning(ctx.triggerEl, props);
  const prefixId = useId();
  const [prefixEl, setPrefixEl] = useState<HTMLElement | null>(null);
  const [prefixW, setPrefixW] = useState(0);
  useLayoutEffect(() => {
    if (prefixEl) setPrefixW(prefixEl.offsetWidth);
  }, [prefixEl, label]);
  const labelledBy =
    rest["aria-labelledby"] ??
    (label && !rest["aria-label"] ? prefixId : undefined);
  const dimmed = !!unavailable || ctx.disabled;
  const selectProps = rest as unknown as Omit<
    ComponentProps<"select">,
    "ref" | "style"
  >;

  return (
    <span
      data-slot="select-native-wrap"
      className="relative inline-flex w-full min-w-44 max-w-form"
    >
      <select
        data-slot="select-native"
        {...selectProps}
        ref={merged}
        name={ctx.name}
        form={ctx.form}
        required={ctx.required}
        disabled={ctx.disabled}
        value={ctx.value ?? ""}
        data-variant={variant}
        data-placeholder={ctx.value === null ? "" : undefined}
        data-invalid={invalid ? "" : undefined}
        data-unavailable={unavailable ? "" : undefined}
        aria-invalid={invalid ? true : undefined}
        aria-disabled={unavailable ? true : rest["aria-disabled"]}
        aria-labelledby={labelledBy}
        onMouseDown={(event) => {
          selectProps.onMouseDown?.(event);
          if (unavailable) event.preventDefault();
        }}
        onChange={(event) => {
          selectProps.onChange?.(event);
          if (event.defaultPrevented || unavailable) return;
          ctx.setValue(event.target.value === "" ? null : event.target.value);
        }}
        style={{
          ...(label && prefixW
            ? {
                paddingInlineStart: `calc(var(--pad-x) + ${prefixW}px + var(--space-2))`,
              }
            : {}),
          ...style,
        }}
        className={cn(selectVariants({ variant }), className)}
      >
        <option value="" disabled hidden>
          {placeholder}
        </option>
        {ctx.groups.map((group) => {
          const options = group.items.map((item) => (
            <option
              key={item.value}
              value={item.value}
              disabled={item.disabled}
            >
              {item.text}
            </option>
          ));
          return group.label === null ? (
            options
          ) : (
            <optgroup key={group.label} label={group.label}>
              {options}
            </optgroup>
          );
        })}
      </select>
      {label ? (
        <span
          ref={setPrefixEl}
          className="pointer-events-none absolute inset-y-0 start-[calc(var(--pad-x)+1px)] flex items-center"
        >
          <Prefix id={prefixId} label={label} dimmed={dimmed} />
        </span>
      ) : null}
      <span aria-hidden data-slot="select-icon" className={selectIconClass}>
        <Icon name="chevron-down" size={16} />
      </span>
    </span>
  );
}

export function SelectTrigger(props: SelectTriggerProps) {
  const ctx = useSelect("SelectTrigger");
  const field = useFieldContext();
  // CC-26 and R-11: the Field's id, description or message, then the consumer's own; explicit props win.
  const describedBy =
    [field?.describedBy, props["aria-describedby"]].filter(Boolean).join(" ") ||
    undefined;
  const base = {
    ...props,
    id: props.id ?? field?.controlId,
    "aria-describedby": describedBy,
    invalid: props.invalid ?? (field?.invalid ? true : undefined),
    ...(field?.busy && !ctx.disabled ? { "aria-disabled": true } : {}),
  } as TriggerBase;
  return ctx.coarse ? <NativeTrigger {...base} /> : <FineTrigger {...base} />;
}
