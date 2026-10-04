import * as RadixSwitch from "@radix-ui/react-switch";
import {
  useContext,
  useEffect,
  useId,
  useRef,
  useState,
  type ComponentProps,
  type MouseEvent,
  type ReactNode,
} from "react";

import { useFieldContext } from "@/components/field";
import { Icon } from "@/components/icon";
import { Spinner } from "@/components/loading-indicator";
import { UnavailableTooltip } from "@/components/tooltip";
import {
  AnnounceContext,
  useControllableState,
  useDelayedFlag,
  useMergedRef,
  useUnavailable,
  warnOnce,
} from "@/hooks";
import type { AccessibleName, Unavailable } from "@/lib/types";
import { cn } from "@/lib/utils";

import { useSwitchMessages, type SwitchMessages } from "./switch.messages";
import {
  hitClasses,
  stateTextClasses,
  switchVariants,
  thumbClasses,
  trackClasses,
  type SwitchVariants,
} from "./switch.variants";

export type SwitchUnavailable = Unavailable;

type SwitchBase = Omit<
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
> &
  SwitchVariants & {
    checked?: boolean;
    defaultChecked?: boolean;
    onCheckedChange?: (checked: boolean) => void | Promise<void>;
    onError?: (error: unknown) => void;
    loading?: boolean;
    required?: boolean;
    disabled?: boolean;
    unavailable?: SwitchUnavailable;
    name?: string;
    value?: string;
    form?: string;
    description?: ReactNode;
    stateText?: boolean;
    messages?: Partial<SwitchMessages>;
  };

export type SwitchProps = SwitchBase &
  ({ children: ReactNode } | ({ children?: undefined } & AccessibleName));

const MAX_PER_PANEL = 8;
const PANEL =
  '[data-switch-panel], [data-slot="panel"], fieldset, section, form';

const isThenable = (v: unknown): v is PromiseLike<void> =>
  typeof v === "object" &&
  v !== null &&
  typeof (v as { then?: unknown }).then === "function";

export function Switch(props: SwitchProps) {
  const {
    variant = "row",
    checked,
    defaultChecked,
    onCheckedChange,
    onError,
    loading = false,
    required,
    disabled,
    unavailable,
    name,
    value = "on",
    form,
    description,
    stateText,
    messages,
    children,
    className,
    style,
    ref,
    onClick,
    ...rest
  } = props;
  // CC-26: read the Field for what is left unset; explicit props win.
  const field = useFieldContext();
  const rowId = useId();
  const labelId = `${rowId}-label`;
  const descriptionId = `${rowId}-description`;
  const rowRef = useRef<HTMLLabelElement>(null);
  const local = useRef<HTMLButtonElement | null>(null);
  const mergedRef = useMergedRef<HTMLButtonElement>(ref, local);
  const announce = useContext(AnnounceContext);
  const m = { ...useSwitchMessages(), ...messages };

  const isDisabled = (disabled ?? field?.disabled) === true;
  const isRequired = (required ?? field?.required) === true;
  const { attrs, block } = useUnavailable(unavailable, isDisabled);
  const inert = unavailable !== undefined;

  const [current, setCurrent] = useControllableState<boolean>({
    value: checked,
    defaultValue: defaultChecked,
    fallback: false,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing state name in dev warnings
    name: "Switch checked",
  });
  const [pending, setPending] = useState(false);
  const inFlight = useRef(false);
  const [, rethrow] = useState<unknown>();

  const busy = pending || loading;
  const shown = useDelayedFlag(busy);
  const showSpinner = busy || shown;

  useEffect(() => {
    if (shown) announce?.(m.pendingAnnouncement, { key: "switch:pending" });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [shown, announce]);

  const change = (next: boolean) => {
    if (inFlight.current || loading || inert || isDisabled) return;
    const prev = current;
    setCurrent(next);
    const result = onCheckedChange?.(next);
    if (!isThenable(result)) return;
    inFlight.current = true;
    setPending(true);
    result.then(
      () => {
        inFlight.current = false;
        setPending(false);
      },
      (error: unknown) => {
        inFlight.current = false;
        setPending(false);
        setCurrent(prev);
        if (onError) onError(error);
        else
          rethrow(() => {
            throw error;
          });
      },
    );
  };

  const handleClick = (event: MouseEvent<HTMLButtonElement>) => {
    onClick?.(event);
    if (block(event)) return;
    if (busy) event.preventDefault();
  };

  useEffect(() => {
    const root = rowRef.current;
    if (!root) return;
    const form = root.closest("form");
    // A form marked `data-draft-form` only edits a draft that Save applies (settings-inheritance, SIH-03): not the
    // "applies on submit" mistake this warns about.
    if (
      form &&
      !form.hasAttribute("data-draft-form") &&
      form.querySelector(
        'button[type="submit"], input[type="submit"], button:not([type])',
      )
    ) {
      warnOnce(
        "switch-in-form",
        "A Switch inside a form with a submit button applies on toggle, not on submit; use a Checkbox (SWT-01).",
      );
    }
    const panel = root.closest(PANEL) ?? root.parentElement;
    if (
      panel &&
      panel.querySelectorAll('[data-slot="switch"]').length > MAX_PER_PANEL
    ) {
      warnOnce(
        "switch-panel-count",
        `More than ${MAX_PER_PANEL} Switches in one panel; group or split the settings (SWT-07).`,
      );
    }
  }, []);

  const named =
    rest["aria-label"] !== undefined || rest["aria-labelledby"] !== undefined;
  useEffect(() => {
    if (children == null && !named) {
      warnOnce(
        "switch-unnamed",
        "A Switch needs a visible label, aria-label or aria-labelledby (SWT-03).",
      );
    }
  }, [children, named]);

  const showState = stateText ?? variant === "row";
  const dataState = current ? "checked" : "unchecked";
  const dead = inert || isDisabled;
  const describedBy =
    [
      field?.describedBy,
      description != null ? descriptionId : undefined,
      rest["aria-describedby"],
    ]
      .filter(Boolean)
      .join(" ") || undefined;

  const button = (
    <RadixSwitch.Root
      {...rest}
      id={rest.id ?? field?.controlId}
      ref={mergedRef}
      data-slot="switch"
      data-variant={variant}
      {...attrs}
      data-required={isRequired ? "" : undefined}
      data-loading={shown ? "" : undefined}
      aria-busy={shown ? true : undefined}
      aria-required={isRequired ? true : undefined}
      aria-label={rest["aria-label"]}
      aria-labelledby={
        rest["aria-labelledby"] ?? (children != null ? labelId : undefined)
      }
      aria-describedby={describedBy}
      checked={current}
      data-state={dataState}
      onCheckedChange={change}
      onClick={handleClick}
      name={name}
      value={value}
      form={form}
      required={isRequired}
      disabled={isDisabled && !inert}
      className={cn(hitClasses, className)}
      style={style}
    >
      <span
        data-slot="switch-track"
        data-state={dataState}
        data-disabled={dead ? "" : undefined}
        data-loading={shown ? "" : undefined}
        className={trackClasses}
      >
        <span
          data-slot="switch-thumb"
          data-state={dataState}
          data-disabled={dead ? "" : undefined}
          data-pending={shown ? "" : undefined}
          className={thumbClasses}
        >
          {current && !shown ? <Icon name="check" size={12} /> : null}
          {showSpinner ? (
            <Spinner size={12} variant="inherit" active={busy} />
          ) : null}
        </span>
      </span>
    </RadixSwitch.Root>
  );

  const reason = unavailable?.reason;
  const wrapped =
    typeof reason === "string" ? (
      <UnavailableTooltip reason={reason}>{button}</UnavailableTooltip>
    ) : (
      button
    );

  return (
    <label
      ref={rowRef}
      data-slot="switch-row"
      data-variant={variant}
      data-described={description != null ? "" : undefined}
      data-disabled={dead ? "" : undefined}
      className={switchVariants({ variant, disabled: dead })}
    >
      {children != null ? (
        <span className="grid min-w-0 [gap:2px]">
          <span id={labelId} data-slot="switch-label">
            {children}
          </span>
          {description != null ? (
            <span
              id={descriptionId}
              data-slot="switch-description"
              className="text-small text-fg-muted"
            >
              {description}
            </span>
          ) : null}
        </span>
      ) : null}
      <span className="inline-flex items-center gap-2">
        {showState ? (
          <span
            data-slot="switch-state"
            aria-hidden="true"
            data-disabled={dead ? "" : undefined}
            className={stateTextClasses}
          >
            <span
              className={cn("col-start-1 row-start-1", !current && "invisible")}
            >
              {m.onText}
            </span>
            <span
              className={cn("col-start-1 row-start-1", current && "invisible")}
            >
              {m.offText}
            </span>
          </span>
        ) : null}
        {wrapped}
      </span>
    </label>
  );
}
