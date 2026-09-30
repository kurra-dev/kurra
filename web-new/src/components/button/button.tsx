import { Slot } from "@radix-ui/react-slot";
import {
  useRef,
  useState,
  type ComponentProps,
  type Ref,
  type MouseEvent,
  type ReactNode,
} from "react";
import { useFormStatus } from "react-dom";

import { Icon } from "@/components/icon";
import { Spinner } from "@/components/loading-indicator";
import { UnavailableTooltip } from "@/components/tooltip";
import { useDelayedFlag, useMergedRef, useUnavailable } from "@/hooks";
import type { Unavailable } from "@/lib/types";
import { cn } from "@/lib/utils";

import {
  buttonVariants,
  type ButtonVariant,
  type ButtonVariants,
} from "./button.variants";
import { useButtonChecks } from "./button.checks";

export type { Unavailable };

type ButtonCommonProps = Omit<
  ComponentProps<"button">,
  "type" | "onClick" | "disabled" | "children" | "color"
> & { variant?: ButtonVariant } & {
  /** Native, not focusable (CC-27). */
  disabled?: boolean;
  /** Permission or precondition; focusable, blocked, tooltip (CC-27, BTN-05). */
  unavailable?: Unavailable;
  onClick?: (event: MouseEvent<HTMLElement>) => void | Promise<void>;
  onError?: (error: unknown) => void;
  children: ReactNode;
};

export type ButtonProps = ButtonCommonProps &
  (
    | {
        asChild?: false;
        type?: "button" | "submit" | "reset";
        loading?: boolean;
        leading?: ReactNode;
        trailing?: "chevron";
      }
    | {
        asChild: true;
        type?: never;
        loading?: never;
        leading?: never;
        trailing?: never;
      }
  );

/** Unstyled behavior layer composed by IconButton, SplitButton and ToggleButton. */
export type ButtonBaseProps = ButtonProps & { "data-slot"?: string };

const isPromise = (value: unknown): value is Promise<unknown> =>
  typeof (value as { then?: unknown } | null)?.then === "function";

export function ButtonBase({
  variant: _variant,
  loading,
  disabled = false,
  unavailable,
  type,
  onClick,
  onError,
  leading,
  trailing,
  asChild = false,
  className,
  children,
  ref,
  ...rest
}: ButtonBaseProps) {
  void _variant; // the behavior layer has no visual variant
  const off = disabled ? undefined : unavailable;
  const { blocked, attrs, block } = useUnavailable(off, disabled);
  const { pending: formPending } = useFormStatus();
  const [pending, setPending] = useState(false);
  const [, rethrow] = useState();

  const busy = (loading ?? (type === "submit" && formPending)) || pending;
  const shown = useDelayedFlag(busy);
  const busyNow = busy || shown;

  const handleClick = (event: MouseEvent<HTMLElement>) => {
    if (disabled || block(event)) {
      event.preventDefault();
      return;
    }
    if (busyNow) {
      event.preventDefault();
      return;
    }
    const result = onClick?.(event);
    if (isPromise(result)) {
      setPending(true);
      result.then(
        () => setPending(false),
        (error: unknown) => {
          setPending(false);
          if (onError) onError(error);
          else
            rethrow(() => {
              throw error;
            });
        },
      );
    }
  };

  const props = {
    ...rest,
    ref,
    className,
    ...attrs,
    ...(busyNow ? { "aria-busy": true, "data-loading": "" } : {}),
    ...(asChild
      ? disabled
        ? { "aria-disabled": true, tabIndex: -1 }
        : {}
      : { type: type ?? "button", disabled }),
    onClick: handleClick,
  };

  if (asChild) {
    return <Slot {...props}>{children}</Slot>;
  }

  const hasLeading = leading !== undefined && leading !== null;
  const spinner = <Spinner variant="inherit" size={16} active={busy} />;
  const button = (
    <button {...props}>
      {hasLeading ? (
        <span
          data-slot="button-leading"
          aria-hidden="true"
          className="inline-grid shrink-0 place-items-center"
        >
          <span
            className={cn(
              "col-start-1 row-start-1 inline-flex",
              shown && "invisible",
            )}
          >
            {leading}
          </span>
          <span
            data-slot="button-spinner"
            className="col-start-1 row-start-1 inline-flex"
          >
            {spinner}
          </span>
        </span>
      ) : null}
      <span
        data-slot="button-label"
        className={cn(!hasLeading && shown && "opacity-0")}
      >
        {children}
      </span>
      {trailing === "chevron" ? (
        <span
          data-slot="button-trailing"
          aria-hidden="true"
          className="inline-flex shrink-0"
        >
          <Icon name="chevron-down" size={16} />
        </span>
      ) : null}
      {hasLeading ? null : (
        <span
          data-slot="button-spinner"
          className="pointer-events-none absolute inset-0 inline-grid place-items-center"
        >
          {spinner}
        </span>
      )}
    </button>
  );

  if (blocked && unavailable) {
    return (
      <UnavailableTooltip reason={unavailable.reason as string}>
        {button}
      </UnavailableTooltip>
    );
  }
  return button;
}

export function Button({
  variant = "secondary",
  className,
  ref,
  ...props
}: ButtonProps) {
  const own = useRef<HTMLElement>(null);
  const merged = useMergedRef<HTMLElement>(own, ref);
  useButtonChecks(
    own,
    variant,
    props.children,
    props.trailing,
    props["aria-haspopup"],
  );
  return (
    <ButtonBase
      {...props}
      ref={merged as Ref<HTMLButtonElement>}
      data-slot="button"
      data-variant={variant}
      className={cn(buttonVariants({ variant }), className)}
    />
  );
}

export type { ButtonVariant, ButtonVariants };
