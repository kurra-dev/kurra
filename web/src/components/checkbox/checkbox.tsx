import * as RadixCheckbox from "@radix-ui/react-checkbox";
import {
  createContext,
  use,
  useCallback,
  useEffect,
  useId,
  useMemo,
  useRef,
  type ComponentProps,
  type KeyboardEvent,
  type MouseEvent,
  type ReactNode,
} from "react";

import { useFieldContext } from "@/components/field";
import { Icon } from "@/components/icon";
import { UnavailableTooltip } from "@/components/tooltip";
import {
  useControllableState,
  useMergedRef,
  useUnavailable,
  warnOnce,
} from "@/hooks";
import type { Unavailable } from "@/lib/types";
import { cn } from "@/lib/utils";

import type { CheckedState } from "./checkbox.state";
import {
  useCheckboxMessages,
  type CheckboxMessages,
} from "./checkbox.messages";
import {
  checkboxVariants,
  hitClasses,
  markClasses,
  revealClasses,
  rowClasses,
} from "./checkbox.variants";

export type CheckboxUnavailable = Unavailable;
export type CheckboxSelectionTarget = { row: string } | "page";

type CheckboxCommonProps = Omit<
  ComponentProps<"button">,
  | "type"
  | "value"
  | "children"
  | "defaultChecked"
  | "checked"
  | "onChange"
  | "disabled"
  | "form"
  | "name"
> & {
  checked?: CheckedState;
  defaultChecked?: boolean;
  onCheckedChange?: (checked: boolean) => void;
  onRangeToggle?: (checked: boolean) => void;
  name?: string;
  value?: string;
  form?: string;
  required?: boolean;
  readOnly?: boolean;
  invalid?: boolean;
  disabled?: boolean;
  unavailable?: CheckboxUnavailable;
  messages?: Partial<CheckboxMessages>;
};

export type CheckboxProps = CheckboxCommonProps &
  (
    | {
        variant?: "form";
        children?: ReactNode;
        description?: ReactNode;
        target?: never;
        reveal?: never;
        anySelected?: never;
      }
    | {
        variant: "selection";
        target: CheckboxSelectionTarget;
        reveal?: "always" | "hover";
        anySelected?: boolean;
        children?: never;
        description?: never;
      }
  );

const toData = (state: CheckedState) =>
  state === "indeterminate" ? "indeterminate" : state ? "checked" : "unchecked";

// Radix hands the Indicator its data-state and pointer-events style; the icon follows the state.
function Mark({ className, ...props }: ComponentProps<"span">) {
  const state = (props as { "data-state"?: string })["data-state"];
  return (
    <span
      {...props}
      data-slot="checkbox-mark"
      className={cn(markClasses, className)}
    >
      <Icon name={state === "indeterminate" ? "minus" : "check"} size={12} />
    </span>
  );
}

type GroupContextValue = {
  value: readonly string[];
  toggle: (item: string, on: boolean) => void;
  name: string | undefined;
  disabled: boolean;
  required: boolean;
  invalid: boolean;
  unavailable: CheckboxUnavailable | undefined;
  register: (id: string, labelLength: number) => () => void;
};
const GroupContext = createContext<GroupContextValue | null>(null);

export function Checkbox(props: CheckboxProps) {
  const {
    variant = "form",
    checked,
    defaultChecked,
    onCheckedChange,
    onRangeToggle,
    name,
    value,
    form,
    required,
    readOnly: readOnlyProp,
    invalid,
    disabled,
    unavailable,
    messages,
    children,
    description,
    target,
    reveal = "always",
    anySelected = false,
    className,
    ref,
    onClick,
    onKeyDown,
    onKeyUp,
    ...rest
  } = props;
  const group = use(GroupContext);
  // CC-26: a form checkbox reads the Field for what it leaves unset; explicit props win.
  const fieldContext = useFieldContext();
  const field = variant === "selection" ? null : fieldContext;
  const readOnly = readOnlyProp ?? field?.readOnly ?? false;
  const rowId = useId();
  const labelId = `${rowId}-label`;
  const descriptionId = `${rowId}-description`;
  const shift = useRef(false);
  const local = useRef<HTMLButtonElement | null>(null);
  const mergedRef = useMergedRef<HTMLButtonElement>(ref, local);

  const itemValue = value ?? "on";
  const isDisabled =
    (disabled ?? field?.disabled) === true || group?.disabled === true;
  const unavailableNow = unavailable ?? group?.unavailable;
  const isInvalid =
    (invalid ?? field?.invalid) === true || group?.invalid === true;
  const isRequired =
    (required ?? field?.required) === true || group?.required === true;
  const { attrs } = useUnavailable(unavailableNow, isDisabled);
  const inert = unavailableNow !== undefined || readOnly;
  const status =
    isDisabled || unavailableNow ? "disabled" : readOnly ? "readonly" : "idle";
  const selection = variant === "selection";

  const label = children as ReactNode;
  const labelText = typeof label === "string" ? label.length : 0;
  useEffect(() => group?.register(rowId, labelText), [group, rowId, labelText]);
  useEffect(() => {
    if (
      local.current?.parentElement?.closest(
        'button, [role="button"], [role="tab"]',
      )
    ) {
      warnOnce(
        "checkbox-nested",
        "A Checkbox inside a button, tab or card (CHK spec 9).",
      );
    }
  }, []);
  const named =
    rest["aria-label"] !== undefined || rest["aria-labelledby"] !== undefined;
  useEffect(() => {
    if (!selection && label == null && !named) {
      warnOnce(
        "checkbox-unnamed",
        "A form Checkbox needs a visible label, aria-label or aria-labelledby (CHK-04).",
      );
    }
  }, [selection, label, named]);

  const m = { ...useCheckboxMessages(), ...messages };
  const selectionName =
    target === "page"
      ? m.selectAllLabel
      : target
        ? m.selectRowLabel(target.row)
        : undefined;

  const [current, setCurrent] = useControllableState<CheckedState>({
    value: group ? group.value.includes(itemValue) : checked,
    defaultValue: defaultChecked,
    fallback: false,
    onChange: (next) => {
      const on = next === true;
      group?.toggle(itemValue, on);
      onCheckedChange?.(on);
      if (shift.current) onRangeToggle?.(on);
      shift.current = false;
    },
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing state name in dev warnings
    name: "Checkbox checked",
  });
  const handleChange = (next: CheckedState) => {
    setCurrent(next === true);
    shift.current = false;
  };

  const handleClick = (event: MouseEvent<HTMLButtonElement>) => {
    onClick?.(event);
    if (inert) {
      event.preventDefault();
      return;
    }
    shift.current = shift.current || event.shiftKey;
  };
  const handleKeyDown = (event: KeyboardEvent<HTMLButtonElement>) => {
    onKeyDown?.(event);
    if (event.key === " " && event.shiftKey) shift.current = true;
  };
  const handleKeyUp = (event: KeyboardEvent<HTMLButtonElement>) => {
    onKeyUp?.(event);
    if (event.key === " ") window.setTimeout(() => (shift.current = false), 0);
  };

  const describedBy =
    [
      field?.describedBy,
      !selection && description != null ? descriptionId : undefined,
      rest["aria-describedby"],
    ]
      .filter(Boolean)
      .join(" ") || undefined;

  const button = (
    <RadixCheckbox.Root
      {...rest}
      id={rest.id ?? field?.controlId}
      ref={mergedRef}
      data-slot="checkbox"
      data-variant={variant}
      {...attrs}
      data-invalid={isInvalid ? "" : undefined}
      data-readonly={readOnly ? "" : undefined}
      data-required={isRequired ? "" : undefined}
      aria-readonly={readOnly ? true : undefined}
      aria-invalid={isInvalid ? true : undefined}
      aria-required={isRequired ? true : undefined}
      aria-label={rest["aria-label"] ?? (selection ? selectionName : undefined)}
      aria-labelledby={
        rest["aria-labelledby"] ??
        (!selection && label != null ? labelId : undefined)
      }
      aria-describedby={describedBy}
      checked={current}
      data-state={toData(current)}
      onCheckedChange={handleChange}
      onClick={handleClick}
      onKeyDown={handleKeyDown}
      onKeyUp={handleKeyUp}
      name={name ?? group?.name}
      value={itemValue}
      form={form}
      required={isRequired}
      disabled={isDisabled}
      className={cn(
        checkboxVariants({
          variant,
          status,
          invalid: isInvalid,
        }),
        selection ? hitClasses : "[margin-top:2px]",
        selection && reveal === "hover" && !anySelected && revealClasses,
        className,
      )}
    >
      <RadixCheckbox.Indicator forceMount asChild>
        <Mark />
      </RadixCheckbox.Indicator>
    </RadixCheckbox.Root>
  );

  const reason = unavailableNow?.reason;
  const wrapped =
    typeof reason === "string" ? (
      <UnavailableTooltip reason={reason}>{button}</UnavailableTooltip>
    ) : (
      button
    );

  if (selection) return wrapped;
  return (
    <label
      data-slot="checkbox-row"
      data-disabled={isDisabled || unavailableNow ? "" : undefined}
      className={rowClasses}
    >
      {wrapped}
      <span
        id={labelId}
        data-slot="checkbox-label"
        className="col-start-2 min-w-0"
      >
        {label}
      </span>
      {description != null ? (
        <span
          id={descriptionId}
          data-slot="checkbox-description"
          className={cn(
            "col-start-2 min-w-0 text-small",
            isDisabled || unavailableNow ? "text-fg-disabled" : "text-fg-muted",
          )}
        >
          {description}
        </span>
      ) : null}
    </label>
  );
}

export type CheckboxGroupProps = Omit<
  ComponentProps<"fieldset">,
  "defaultValue" | "onChange" | "name"
> & {
  value?: readonly string[];
  defaultValue?: readonly string[];
  onValueChange?: (value: readonly string[]) => void;
  orientation?: "vertical" | "horizontal";
  name?: string;
  disabled?: boolean;
  required?: boolean;
  invalid?: boolean;
  unavailable?: CheckboxUnavailable;
};

const HORIZONTAL_MAX_ITEMS = 3;
const HORIZONTAL_MAX_CHARS = 16;

export function CheckboxGroup({
  value,
  defaultValue,
  onValueChange,
  orientation = "vertical",
  name,
  disabled = false,
  required = false,
  invalid = false,
  unavailable,
  className,
  children,
  ref,
  ...props
}: CheckboxGroupProps) {
  const [current, setCurrent] = useControllableState<readonly string[]>({
    value,
    defaultValue,
    fallback: [],
    onChange: onValueChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing state name in dev warnings
    name: "CheckboxGroup value",
  });
  const items = useRef(new Map<string, number>());
  const toggle = useCallback(
    (item: string, on: boolean) =>
      setCurrent((prev) => {
        const has = prev.includes(item);
        if (on === has) return prev;
        return on ? [...prev, item] : prev.filter((v) => v !== item);
      }),
    [setCurrent],
  );
  const register = useCallback((id: string, length: number) => {
    items.current.set(id, length);
    return () => {
      items.current.delete(id);
    };
  }, []);
  useEffect(() => {
    const count = items.current.size;
    if (count < 2 || count > 6) {
      warnOnce(
        "checkbox-group-count",
        `A CheckboxGroup holds 2 to 6 options, found ${count}; use Multi-select for more (CHK-08).`,
      );
    }
    if (
      orientation === "horizontal" &&
      (count > HORIZONTAL_MAX_ITEMS ||
        [...items.current.values()].some((n) => n > HORIZONTAL_MAX_CHARS))
    ) {
      warnOnce(
        "checkbox-group-horizontal",
        "A horizontal CheckboxGroup is for 2 to 3 options of 16 characters or fewer (CHK-08).",
      );
    }
  }, [orientation]);

  const context = useMemo<GroupContextValue>(
    () => ({
      value: current,
      toggle,
      name,
      disabled,
      required,
      invalid,
      unavailable,
      register,
    }),
    [current, toggle, name, disabled, required, invalid, unavailable, register],
  );
  return (
    <GroupContext value={context}>
      <fieldset
        {...props}
        ref={ref}
        data-slot="checkbox-group"
        data-orientation={orientation}
        data-invalid={invalid ? "" : undefined}
        data-disabled={disabled ? "" : undefined}
        aria-invalid={invalid ? true : undefined}
        className={cn(
          "m-0 min-w-0 border-0 p-0",
          orientation === "horizontal"
            ? "flex flex-wrap gap-x-6 gap-y-2"
            : "grid gap-2",
          className,
        )}
      >
        {children}
      </fieldset>
    </GroupContext>
  );
}

export type CheckboxGroupLabelProps = ComponentProps<"legend">;

export function CheckboxGroupLabel({
  className,
  ref,
  ...props
}: CheckboxGroupLabelProps) {
  return (
    <legend
      {...props}
      ref={ref}
      data-slot="checkbox-group-label"
      className={cn("mb-1 p-0 text-body-strong text-fg-default", className)}
    />
  );
}

export type CheckboxBoxProps = ComponentProps<"span"> & {
  checked: CheckedState;
  invalid?: boolean;
  disabled?: boolean;
};

/** Visual box for an option or menu item that owns the role (multi-select, dropdown-menu). */
export function CheckboxBox({
  checked,
  invalid = false,
  disabled = false,
  className,
  ref,
  ...props
}: CheckboxBoxProps) {
  const state = toData(checked);
  return (
    <span
      {...props}
      ref={ref}
      aria-hidden="true"
      data-slot="checkbox-box"
      data-state={state}
      data-disabled={disabled ? "" : undefined}
      data-invalid={invalid ? "" : undefined}
      className={cn(
        checkboxVariants({
          status: disabled ? "disabled" : "static",
          invalid,
        }),
        className,
      )}
    >
      <Mark data-state={state} />
    </span>
  );
}
