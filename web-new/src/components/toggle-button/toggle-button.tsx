import * as Toggle from "@radix-ui/react-toggle";
import {
  useEffect,
  useRef,
  useState,
  type ComponentProps,
  type MouseEvent,
  type ReactNode,
} from "react";

import { ButtonBase, type ButtonBaseProps } from "@/components/button";
import { Icon } from "@/components/icon";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";
import {
  useControllableState,
  useMergedRef,
  useUnavailable,
  warnOnce,
} from "@/hooks";
import type { AccessibleName, Unavailable } from "@/lib/types";
import { cn } from "@/lib/utils";

import { toggleButtonVariants } from "./toggle-button.variants";

/** At most this many toggles sit together before they move into the Filters drawer (TGB-06). */
const MAX_IN_GROUP = 4;

type ToggleButtonBaseProps = Omit<
  ComponentProps<"button">,
  | "type"
  | "disabled"
  | "children"
  | "aria-pressed"
  | "value"
  | "name"
  | "defaultValue"
  | "color"
> & {
  pressed?: boolean;
  defaultPressed?: boolean;
  onPressedChange?: (pressed: boolean) => void | Promise<void>;
  onError?: (error: unknown) => void;
  loading?: boolean;
  disabled?: boolean;
  unavailable?: Unavailable;
};

export type ToggleButtonProps = ToggleButtonBaseProps &
  (
    | ({
        iconOnly?: false;
        leading?: ReactNode;
        children: ReactNode;
      } & Partial<AccessibleName>)
    | ({
        iconOnly: true;
        leading?: never;
        children: ReactNode;
      } & AccessibleName)
  );

// A tooltip trigger above the Toggle root also writes `data-state` (closed or open) and wins the merge; this keeps the pressed state.
function PressedBase({
  state,
  ...props
}: ButtonBaseProps & { state: "on" | "off" }) {
  return <ButtonBase {...props} {...{ "data-state": state }} />;
}

const isPromise = (value: unknown): value is Promise<unknown> =>
  typeof (value as { then?: unknown } | null)?.then === "function";

/** The name text of an icon-only toggle, from `aria-label` or the element `aria-labelledby` points to. */
function useNameText(label?: string, labelledby?: string) {
  const [text, setText] = useState<string | undefined>(undefined);
  useEffect(() => {
    if (label !== undefined || !labelledby) return;
    setText(document.getElementById(labelledby)?.textContent ?? undefined);
  }, [label, labelledby]);
  return label ?? text;
}

export function ToggleButton({
  pressed: pressedProp,
  defaultPressed,
  onPressedChange,
  onError,
  loading,
  disabled = false,
  unavailable,
  iconOnly = false,
  leading,
  children,
  className,
  onClick,
  ref,
  ...restProps
}: ToggleButtonProps) {
  // aria-pressed is owned by the Toggle root (TGB-01); drop a stray one.
  const { "aria-pressed": _owned, ...rest } = restProps as typeof restProps & {
    "aria-pressed"?: unknown;
  };
  void _owned;
  const own = useRef<HTMLButtonElement>(null);
  const merged = useMergedRef<HTMLButtonElement>(own, ref);
  const [pending, setPending] = useState(false);
  const [, rethrow] = useState();
  const dropped = useRef(false);

  const off = disabled ? undefined : unavailable;
  const { blocked } = useUnavailable(off, disabled);
  const busy = Boolean(loading) || pending;
  const latest = useRef({ blocked, disabled, busy });
  latest.current = { blocked, disabled, busy };

  const [pressed, setPressed] = useControllableState<boolean>({
    value: pressedProp,
    defaultValue: defaultPressed,
    fallback: false,
    name: "ToggleButton pressed",
    onChange: (next) => {
      const result = onPressedChange?.(next);
      if (!isPromise(result)) return;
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
    },
  });

  // Radix's own click handler still runs after ours (Slot merges both), so the change is dropped here (R-38).
  const handleChange = (next: boolean) => {
    const state = latest.current;
    if (dropped.current || state.blocked || state.disabled || state.busy) {
      dropped.current = false;
      return;
    }
    setPressed(next);
  };

  const handleClick = (event: MouseEvent<HTMLElement>) => {
    dropped.current = false;
    onClick?.(event as MouseEvent<HTMLButtonElement>);
    dropped.current = event.defaultPrevented;
  };

  useEffect(() => {
    const parent = own.current?.parentElement;
    if (
      parent &&
      parent.querySelectorAll(':scope > [data-slot="toggle-button"]').length >
        MAX_IN_GROUP
    ) {
      warnOnce(
        "toggle-button:group",
        `At most ${MAX_IN_GROUP} toggle buttons in a group; move the rest into the Filters drawer (TGB-06).`,
      );
    }
  });

  const name = rest["aria-label"];
  const nameText = useNameText(name, rest["aria-labelledby"]);

  const glyph = (
    <span
      data-slot="toggle-button-glyph"
      aria-hidden="true"
      className="inline-flex size-4 shrink-0 items-center justify-center"
    >
      {pressed ? <Icon name="check" size={16} /> : leading}
    </span>
  );

  const button = (
    <Toggle.Root asChild pressed={pressed} onPressedChange={handleChange}>
      <PressedBase
        {...rest}
        state={pressed ? "on" : "off"}
        ref={merged}
        data-slot="toggle-button"
        loading={busy}
        disabled={disabled}
        unavailable={unavailable}
        onClick={handleClick}
        leading={iconOnly ? undefined : glyph}
        className={cn(toggleButtonVariants({ iconOnly }), className)}
      >
        {iconOnly ? (
          children
        ) : (
          <span data-slot="toggle-button-label">{children}</span>
        )}
      </PressedBase>
    </Toggle.Root>
  );

  if (iconOnly && !blocked && nameText) {
    return (
      <Tooltip kind="name" describedBy="never">
        <TooltipTrigger>{button}</TooltipTrigger>
        <TooltipContent>{nameText}</TooltipContent>
      </Tooltip>
    );
  }
  return button;
}
