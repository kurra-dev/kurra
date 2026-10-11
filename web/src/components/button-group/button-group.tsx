import { useRef, type ComponentProps, type ReactNode } from "react";

import { useMergedRef } from "@/hooks";
import type { AccessibleName } from "@/lib/types";
import { cn } from "@/lib/utils";

import { useButtonGroupChecks } from "./button-group.checks";
import {
  attachedWithCollapse,
  buttonGroupVariants,
  collapseClass,
  type ButtonGroupVariants,
} from "./button-group.variants";

export type ButtonGroupProps = Omit<
  ComponentProps<"div">,
  "role" | "aria-label" | "aria-labelledby"
> &
  ButtonGroupVariants &
  AccessibleName &
  (
    | { variant?: "spaced"; collapse?: never }
    | { variant: "attached"; collapse?: ReactNode }
  );

export function ButtonGroup({
  variant = "spaced",
  collapse,
  className,
  ref,
  children,
  ...rest
}: ButtonGroupProps) {
  const own = useRef<HTMLDivElement>(null);
  const merged = useMergedRef<HTMLDivElement>(own, ref);
  useButtonGroupChecks(own, variant);
  const collapsible =
    variant === "attached" && collapse !== undefined && collapse !== null;

  const group = (
    <div
      {...rest}
      ref={merged}
      role="group"
      data-slot="button-group"
      data-variant={variant}
      data-orientation="horizontal"
      className={cn(
        buttonGroupVariants({ variant }),
        collapsible && attachedWithCollapse,
        className,
      )}
    >
      {children}
    </div>
  );
  if (!collapsible) return group;
  return (
    <>
      {group}
      <div data-slot="button-group-collapse" className={collapseClass}>
        {collapse}
      </div>
    </>
  );
}
