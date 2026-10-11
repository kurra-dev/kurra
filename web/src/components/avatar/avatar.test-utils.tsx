import { Slot } from "@radix-ui/react-slot";
import type { ReactNode } from "react";

// Stands in for a menu trigger with asChild: passes props and a marker to its child.
export function DropdownMenuTriggerStandIn({
  children,
  onClick,
}: {
  children: ReactNode;
  onClick: () => void;
}) {
  return (
    <Slot data-from-trigger="1" onClick={onClick}>
      {children}
    </Slot>
  );
}
