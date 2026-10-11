import {
  Children,
  Fragment,
  cloneElement,
  isValidElement,
  useEffect,
  type ComponentProps,
  type ReactElement,
  type ReactNode,
} from "react";

import { EMPTY_VALUE, useDelayedFlag, warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";

import { Icon } from "@/components/icon";
import { Skeleton } from "@/components/skeleton";

import {
  useChipMessages,
  type ChipMessages,
} from "./chip-scoped-label.messages";
import { ChipOverflowPopover } from "./chip-scoped-label.overflow";
import {
  HIDE_BY_INDEX,
  HIDE_FROM_4,
  TRIGGER_BY_LIMIT,
  chipVariants,
  overflowTrigger,
  scopedKey,
  scopedValue,
  type ChipVariants,
} from "./chip-scoped-label.variants";

export type ChipVariant = NonNullable<ChipVariants["variant"]>;

type ChipBase = Omit<
  ComponentProps<"span">,
  "role" | "tabIndex" | "onClick" | "onKeyDown" | "children"
> & {
  /** One 12 px `Icon` or a small ecosystem tile prefix. */
  leading?: ReactNode;
  /** Skeleton 64 by 20 after the shared delay (CC-42). */
  loading?: boolean;
  messages?: Partial<ChipMessages>;
};

export type ChipProps = ChipBase &
  (
    | { variant?: "chip"; mono?: boolean; label?: never; children?: ReactNode }
    | { variant: "scoped"; label: string; mono?: boolean; children: ReactNode }
    | { variant: "inherited"; label?: never; mono?: never; children?: never }
  );

const MAX_SCOPED_VALUE = 32;

export function Chip(props: ChipProps) {
  const {
    variant = "chip",
    leading,
    loading = false,
    messages,
    label,
    mono,
    children,
    className,
    ref,
    ...rest
  } = props as ChipBase & {
    variant?: ChipVariant;
    label?: string;
    mono?: boolean;
    children?: ReactNode;
    ref?: ComponentProps<"span">["ref"];
  };
  const m = { ...useChipMessages(), ...messages };
  const shown = useDelayedFlag(loading);

  const value = typeof children === "string" ? children : null;
  useEffect(() => {
    if (
      variant === "scoped" &&
      value !== null &&
      (value.length > MAX_SCOPED_VALUE || /\s/.test(value))
    ) {
      warnOnce(
        "chip-scoped-value",
        "A scoped value is 32 characters or fewer with no spaces; longer values are plain text in a description list (CHP-08).",
      );
    }
  }, [variant, value]);

  const isMono = mono ?? variant === "scoped";

  if (loading) {
    return (
      <span
        data-slot="chip"
        data-variant={variant}
        data-loading=""
        aria-busy="true"
        {...rest}
        ref={ref}
        className={cn("inline-flex h-5 w-16 shrink-0", className)}
      >
        {shown ? <Skeleton className="h-5 w-16" /> : null}
        <span className="sr-only">{m.loadingLabel}</span>
      </span>
    );
  }

  const empty =
    variant !== "inherited" &&
    (children === undefined ||
      children === null ||
      children === false ||
      children === "");
  if (empty) {
    return (
      <span
        data-slot="chip"
        data-variant={variant}
        data-empty=""
        {...rest}
        ref={ref}
        className={cn("text-small text-fg-muted", className)}
      >
        {EMPTY_VALUE}
      </span>
    );
  }

  const classes = cn(chipVariants({ variant, mono: isMono }), className);

  if (variant === "scoped") {
    return (
      <span
        data-slot="chip"
        data-variant="scoped"
        {...rest}
        ref={ref}
        className={classes}
      >
        <span data-slot="chip-key" className={scopedKey}>
          {label}
          <span className="sr-only">{m.scopedSeparator}</span>
        </span>
        <span data-slot="chip-value" className={scopedValue}>
          {children}
        </span>
      </span>
    );
  }

  return (
    <span
      data-slot="chip"
      data-variant={variant}
      {...rest}
      ref={ref}
      className={classes}
    >
      {variant === "inherited" ? (
        <>
          <Icon name="section-organization" size={12} />
          {m.inheritedLabel}
        </>
      ) : (
        <>
          {leading}
          {children}
        </>
      )}
    </span>
  );
}

/**
 * Replaces the default overflow (the real `popover`). Receives the "+N" trigger and the full chip list and
 * returns the trigger wired to whatever lists them, with a `display: contents` wrapper so hidden tiers add no gap.
 */
export type ChipOverflowSlot = (args: {
  trigger: ReactElement<ComponentProps<"button">>;
  content: ReactNode;
  count: number;
}) => ReactNode;

export type ChipGroupProps = Omit<ComponentProps<"div">, "children"> & {
  children: ReactElement<ChipProps> | readonly ReactElement<ChipProps>[];
  overflowLabel?: (count: number) => string;
  messages?: Partial<ChipMessages>;
  renderOverflow?: ChipOverflowSlot;
};

const LIMITS = [4, 3, 2, 1] as const;

export function ChipGroup({
  children,
  overflowLabel,
  messages,
  renderOverflow,
  className,
  ref,
  ...rest
}: ChipGroupProps) {
  const m = { ...useChipMessages(), ...messages };
  const label = overflowLabel ?? m.overflowLabel;
  const chips = Children.toArray(children).filter(
    (c): c is ReactElement<ChipProps> => isValidElement(c),
  );
  const total = chips.length;

  return (
    <div
      data-slot="chip-group"
      role={rest["aria-label"] || rest["aria-labelledby"] ? "group" : undefined}
      {...rest}
      ref={ref}
      className={cn("flex flex-wrap items-center gap-2", className)}
    >
      {chips.map((chip, i) => {
        const hide = i >= 4 ? HIDE_FROM_4 : (HIDE_BY_INDEX[i] ?? "");
        return hide
          ? cloneElement(chip, {
              className: cn(chip.props.className, hide),
            })
          : chip;
      })}
      {LIMITS.filter((limit) => total > limit).map((limit) => {
        const count = total - limit;
        const trigger = (
          <button
            type="button"
            data-slot="chip-overflow"
            data-limit={limit}
            aria-label={label(count)}
            className={cn(overflowTrigger, TRIGGER_BY_LIMIT[limit])}
          >
            +{count}
          </button>
        );
        return (
          <Fragment key={limit}>
            {renderOverflow ? (
              renderOverflow({ trigger, content: chips, count })
            ) : (
              <ChipOverflowPopover
                trigger={trigger}
                content={chips}
                label={m.overflowPopoverLabel}
              />
            )}
          </Fragment>
        );
      })}
    </div>
  );
}
