import type { ComponentProps, ReactElement, ReactNode } from "react";

import {
  Popover,
  PopoverBody,
  PopoverContent,
  PopoverTrigger,
} from "@/components/popover";

/** The "+N" trigger wired to a popover that lists every chip (CHP-02); `display: contents` so hidden tiers add no gap. */
export function ChipOverflowPopover({
  trigger,
  content,
  label,
}: {
  trigger: ReactElement<ComponentProps<"button">>;
  content: ReactNode;
  label: string;
}) {
  return (
    <span className="contents">
      <Popover>
        <PopoverTrigger asChild>{trigger}</PopoverTrigger>
        <PopoverContent aria-label={label}>
          <PopoverBody>
            <div className="flex flex-wrap gap-2">{content}</div>
          </PopoverBody>
        </PopoverContent>
      </Popover>
    </span>
  );
}
