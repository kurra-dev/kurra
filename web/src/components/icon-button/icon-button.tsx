import {
  useEffect,
  useRef,
  type ComponentProps,
  type MouseEvent,
  type ReactNode,
  type Ref,
} from "react";

import { ButtonBase } from "@/components/button";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";
import { useMergedRef, useUnavailable, warnOnce } from "@/hooks";
import type { Unavailable } from "@/lib/types";
import { cn } from "@/lib/utils";

import {
  iconButtonVariants,
  type IconButtonVariant,
  type IconButtonVariants,
} from "./icon-button.variants";

const MAX_SIBLINGS = 4;

type IconButtonBaseProps = Omit<
  ComponentProps<"button">,
  | "type"
  | "onClick"
  | "disabled"
  | "children"
  | "aria-label"
  | "aria-labelledby"
  | "color"
> &
  IconButtonVariants & {
    disabled?: boolean;
    unavailable?: Unavailable;
    onClick?: (event: MouseEvent<HTMLElement>) => void | Promise<void>;
    onError?: (error: unknown) => void;
    /** One Icon child (12, 16, 18 or 20px). */
    children: ReactNode;
  };

type IconButtonNameProps =
  | { "aria-label": string; "aria-labelledby"?: never; tooltip?: never }
  | { "aria-labelledby": string; "aria-label"?: never; tooltip: string };

export type IconButtonProps = IconButtonBaseProps &
  IconButtonNameProps &
  (
    | {
        asChild?: false;
        loading?: boolean;
        type?: "button" | "submit" | "reset";
      }
    | { asChild: true; loading?: never; type?: never }
  );

/** A square, glyph-only button. The name is always `aria-label` text; the tooltip repeats it. */
export function IconButton({
  variant = "ghost",
  tooltip,
  unavailable,
  disabled = false,
  onClick,
  className,
  ref,
  ...rest
}: IconButtonProps) {
  const own = useRef<HTMLElement>(null);
  const merged = useMergedRef<HTMLElement>(own, ref);
  const off = disabled ? undefined : unavailable;
  const { attrs, block, reason } = useUnavailable(off, disabled);

  const name = rest["aria-label"] ?? tooltip;
  const haspopup = rest["aria-haspopup"];
  const children = rest.children;

  useEffect(() => {
    const el = own.current;
    if (!el || !import.meta.env.DEV) return;
    if (typeof children === "string" || typeof children === "number") {
      warnOnce(
        "icon-button-text",
        "An IconButton holds one Icon, not text; use Button for a labelled action (ICB-06).",
      );
    }
    if (variant === "danger" && haspopup !== "dialog") {
      warnOnce(
        "icon-button-danger",
        'A danger icon button opens a confirmation: set aria-haspopup="dialog" (ICB-07, G-61).',
      );
    }
    const parent = el.parentElement;
    if (
      parent &&
      parent.querySelectorAll(':scope > [data-slot="icon-button"]').length >
        MAX_SIBLINGS
    ) {
      warnOnce(
        "icon-button-siblings",
        "At most 4 icon buttons per row; move the rest into a More actions menu (ICB-05).",
      );
    }
  });

  const handleClick = (event: MouseEvent<HTMLElement>) => {
    if (block(event)) return;
    return onClick?.(event);
  };

  const button = (
    <ButtonBase
      {...(rest as ComponentProps<typeof ButtonBase>)}
      {...attrs}
      ref={merged as Ref<HTMLButtonElement>}
      disabled={disabled}
      onClick={handleClick}
      data-slot="icon-button"
      data-variant={variant}
      className={cn(iconButtonVariants({ variant }), className)}
    />
  );

  // A natively disabled control never opens a tooltip (TIP-07).
  if (disabled || name === undefined) return button;
  const text = unavailable && reason ? `${name}. ${reason}` : name;
  return (
    <Tooltip
      kind={unavailable && reason ? "explanation" : "name"}
      describedBy={unavailable && reason ? "always" : undefined}
    >
      <TooltipTrigger>{button}</TooltipTrigger>
      <TooltipContent>{text}</TooltipContent>
    </Tooltip>
  );
}

export type { IconButtonVariant, IconButtonVariants };
