import * as RadixSelect from "@radix-ui/react-select";
import { useLayoutEffect, useRef, type KeyboardEvent } from "react";

import { useScopeAttributes } from "@/components/overlay-stack";
import { suppressTooltipFocus } from "@/components/tooltip";
import { cn } from "@/lib/utils";

import { useSelect } from "./select.context";
import { selectContentClass } from "./select.variants";
import type { SelectContentProps } from "./select.types";

export const TYPEAHEAD_MS = 700;

/** The option to focus for `buffer`, cycling from the active one (wrapper obligation 2). */
function typeaheadTarget(
  root: HTMLElement,
  buffer: string,
): HTMLElement | undefined {
  const options = Array.from(
    root.querySelectorAll<HTMLElement>(
      '[data-slot="select-item"]:not([data-disabled])',
    ),
  );
  const same = [...buffer].every((c) => c === buffer[0]);
  const query = same ? buffer[0] : buffer;
  const from = options.indexOf(document.activeElement as HTMLElement);
  const start = from < 0 ? 0 : from + (same ? 1 : 0);
  const ordered = [...options.slice(start), ...options.slice(0, start)];
  const textOf = (o: HTMLElement) =>
    o
      .querySelector<HTMLElement>('[data-slot="select-item-text"]')
      ?.dataset.text?.toLowerCase() ?? "";
  return ordered.find((o) => textOf(o).startsWith(query ?? ""));
}

export function SelectContent({
  children,
  className,
  ref,
  onKeyDownCapture,
  onEscapeKeyDown,
  onPointerDownOutside,
  ...props
}: SelectContentProps) {
  const ctx = useSelect("SelectContent");
  const scope = useScopeAttributes(ctx.triggerEl);
  const typed = useRef({ buffer: "", at: 0 });
  const { guardRef } = ctx;
  useLayoutEffect(() => {
    guardRef.current = onEscapeKeyDown;
    return () => {
      guardRef.current = undefined;
    };
  }, [guardRef, onEscapeKeyDown]);
  if (ctx.coarse) return null;

  const handleKeyDownCapture = (event: KeyboardEvent<HTMLDivElement>) => {
    onKeyDownCapture?.(event);
    if (event.defaultPrevented) return;
    if (event.key === "Tab") {
      event.preventDefault();
      event.stopPropagation();
      ctx.setOpen(false);
      return;
    }
    const printable =
      event.key.length === 1 &&
      !event.ctrlKey &&
      !event.metaKey &&
      !event.altKey;
    if (!printable) return;
    const now = Date.now();
    const state = typed.current;
    if (now - state.at > TYPEAHEAD_MS) state.buffer = "";
    if (event.key === " " && state.buffer === "") return;
    event.preventDefault();
    event.stopPropagation();
    state.buffer += event.key.toLowerCase();
    state.at = now;
    typeaheadTarget(event.currentTarget, state.buffer)?.focus();
  };

  return (
    <RadixSelect.Portal container={ctx.overlay.container ?? undefined}>
      <RadixSelect.Content
        data-slot="select-content"
        {...props}
        {...scope}
        {...ctx.overlay.surfaceProps}
        ref={ref}
        position="popper"
        side={ctx.side}
        align="start"
        sideOffset={4}
        collisionPadding={8}
        onKeyDownCapture={handleKeyDownCapture}
        onEscapeKeyDown={(event) => event.preventDefault()}
        onPointerDownOutside={onPointerDownOutside}
        onCloseAutoFocus={(event) => {
          ctx.overlay.onCloseAutoFocus(event);
          suppressTooltipFocus();
        }}
        className={cn(
          selectContentClass,
          ctx.overlay.layerClassName,
          className,
        )}
      >
        <RadixSelect.Viewport>{children}</RadixSelect.Viewport>
      </RadixSelect.Content>
    </RadixSelect.Portal>
  );
}
