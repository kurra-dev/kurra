import { useEffect, useMemo, useRef, type KeyboardEvent } from "react";

import { Dialog, DialogContent } from "@/components/dialog";
import { useControllableState, useMergedRef } from "@/hooks";

import { KeyboardShortcutSheetPanel } from "./keyboard-shortcut-sheet-panel";
import { useKeyboardShortcutSheetMessages } from "./keyboard-shortcut-sheet.messages";
import type { KeyboardShortcutSheetProps } from "./keyboard-shortcut-sheet.types";
import { useRegistryValue } from "./shortcut-registry.context";

/** The `?` help dialog. Rows come from the registry, never from props (KSH-02); no footer (KSH-11). */
export function KeyboardShortcutSheet({
  open,
  defaultOpen,
  onOpenChange,
  messages,
  onKeyDown,
  ref,
  ...rest
}: KeyboardShortcutSheetProps) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing part name in an error
  const { sheet } = useRegistryValue("KeyboardShortcutSheet");
  const defaultMessages = useKeyboardShortcutSheetMessages();
  const m = useMemo(
    () => ({ ...defaultMessages, ...messages }),
    [defaultMessages, messages],
  );
  const [isOpen, setOpen] = useControllableState<boolean>({
    value: open,
    defaultValue: defaultOpen,
    fallback: false,
    onChange: onOpenChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing name in a warning
    name: "KeyboardShortcutSheet open",
  });
  useEffect(
    () => sheet.attach({ open: isOpen, set: (next) => setOpen(next) }),
    [sheet, isOpen, setOpen],
  );

  const node = useRef<HTMLDivElement | null>(null);
  const merged = useMergedRef<HTMLDivElement>(node, ref);
  // Initial focus goes to Close (KSH-11); the dialog header owns that button.
  const initialFocus = useMemo(
    () => ({
      get current() {
        return (
          node.current?.querySelector<HTMLElement>(
            '[data-dialog-part="close"]',
          ) ?? null
        );
      },
    }),
    [],
  );

  return (
    <Dialog open={isOpen} onOpenChange={setOpen}>
      <DialogContent
        {...rest}
        ref={merged}
        size="lg"
        initialFocus={initialFocus}
        messages={{ closeLabel: m.closeLabel }}
        onKeyDown={(event: KeyboardEvent<HTMLDivElement>) => {
          onKeyDown?.(event);
          if (
            !event.defaultPrevented &&
            event.key === "?" &&
            !event.ctrlKey &&
            !event.metaKey &&
            !event.altKey
          ) {
            event.preventDefault();
            setOpen(false);
          }
        }}
      >
        <KeyboardShortcutSheetPanel messages={m} />
      </DialogContent>
    </Dialog>
  );
}
