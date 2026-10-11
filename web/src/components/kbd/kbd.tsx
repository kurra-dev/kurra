import { Fragment, useEffect, useState, type ComponentProps } from "react";

import { useMergedRef, warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";

import { Icon } from "@/components/icon";

import { useKbdMessages, type KbdMessages } from "./kbd.messages";
import {
  hintBase,
  hintHide,
  kbdVariants,
  type KbdVariants,
} from "./kbd.variants";
import { useKbdBinding, useKbdContext } from "./kbd-context";
import { orderedModifiers } from "./kbd-registry";
import type { KbdBinding, KbdKey, KbdModifier, KbdPlatform } from "./kbd-types";

/** Props the chip must never take: it is not interactive and never carries a name (KBD-03, KBD-07, KBD-09). */
export type KbdForbiddenProps =
  | "children"
  | "role"
  | "tabIndex"
  | "aria-hidden"
  | "aria-label"
  | "aria-labelledby"
  | "onClick"
  | "onDoubleClick"
  | "onPointerDown"
  | "onPointerUp"
  | "onMouseDown"
  | "onMouseUp"
  | "onMouseEnter"
  | "onMouseLeave"
  | "onFocus"
  | "onBlur"
  | "onKeyDown"
  | "onKeyUp";

type KbdBase = Omit<ComponentProps<"span">, KbdForbiddenProps> & {
  /** Registry id (KBD-03). No literal keys are accepted. Renders nothing when the id has no active binding (KBD-11). */
  shortcut: string;
  /** Skin. `on-brand` only on a `--brand` primary host (KBD-12). */
  variant?: NonNullable<KbdVariants["variant"]>;
  /** The host's own state; anything but `available` renders nothing, never a dimmed chip (KBD-11, G-49). */
  hostState?: "available" | "disabled" | "unavailable";
  messages?: Partial<KbdMessages>;
};

export type KbdProps = KbdBase &
  (
    | { usage?: "hint"; size?: "md"; hideBelow?: "host" | "page" }
    | { usage: "reference"; size?: "md" | "lg"; hideBelow?: never }
  );

const ARROWS = {
  ArrowUp: ["chevron-up", "arrowUp"],
  ArrowDown: ["chevron-down", "arrowDown"],
  ArrowLeft: ["chevron-left", "arrowLeft"],
  ArrowRight: ["chevron-right", "arrowRight"],
} as const;

const NAMED_MESSAGE = {
  Enter: "keyEnter",
  Esc: "keyEsc",
  Tab: "keyTab",
  Space: "keySpace",
} as const;

function KeyChip({
  k,
  upper,
  msg,
  className,
}: {
  k: KbdKey;
  upper: boolean;
  msg: KbdMessages;
  className: string;
}) {
  if ("named" in k && k.named in ARROWS) {
    const [icon, label] = ARROWS[k.named as keyof typeof ARROWS];
    return (
      <kbd data-slot="kbd-key" className={className}>
        <Icon name={icon} size={12} />
        <span className="sr-only">{msg[label]}</span>
      </kbd>
    );
  }
  const text =
    "named" in k
      ? msg[NAMED_MESSAGE[k.named as keyof typeof NAMED_MESSAGE]]
      : upper
        ? k.char.toUpperCase()
        : k.char;
  return (
    <kbd data-slot="kbd-key" className={className}>
      {text}
    </kbd>
  );
}

function modifierText(
  m: KbdModifier,
  platform: KbdPlatform,
  msg: KbdMessages,
): string {
  return m === "shift"
    ? msg.modShift
    : platform === "apple"
      ? msg.modCmd
      : msg.modCtrl;
}

function Chips({
  binding,
  platform,
  msg,
  chip,
}: {
  binding: KbdBinding;
  platform: KbdPlatform;
  msg: KbdMessages;
  chip: string;
}) {
  const sep = (text: string) => (
    <span data-slot="kbd-separator" className="text-small text-fg-muted">
      {text}
    </span>
  );
  if (binding.form === "key")
    return <KeyChip k={binding.key} upper={false} msg={msg} className={chip} />;
  if (binding.form === "sequence") {
    return (
      <>
        {binding.keys.map((k, i) => (
          <Fragment key={i}>
            {i > 0 && sep(msg.sequenceSeparator)}
            <KeyChip k={k} upper={false} msg={msg} className={chip} />
          </Fragment>
        ))}
      </>
    );
  }
  return (
    <>
      {orderedModifiers(binding.modifiers).map((m) => (
        <Fragment key={m}>
          <kbd data-slot="kbd-key" className={chip}>
            {modifierText(m, platform, msg)}
          </kbd>
          {sep(msg.chordSeparator)}
        </Fragment>
      ))}
      <KeyChip k={binding.key} upper msg={msg} className={chip} />
    </>
  );
}

/**
 * Shows one shortcut from the registry as key chips next to a control that already has a name.
 * Chips are `<kbd>` elements, words not glyphs, never interactive (KBD-01, KBD-04, KBD-09).
 * The host carries the accessible name and `aria-keyshortcuts` (`useAriaKeyShortcuts`, KBD-07).
 */
export function Kbd({
  shortcut,
  usage = "hint",
  variant = "default",
  size = "md",
  hideBelow = "host",
  hostState = "available",
  messages,
  className,
  style,
  ref,
  ...rest
}: KbdProps) {
  const ctx = useKbdContext();
  const defaults = useKbdMessages();
  const binding = useKbdBinding(shortcut);
  const [el, setEl] = useState<HTMLSpanElement | null>(null);
  const mergedRef = useMergedRef<HTMLSpanElement>(ref, setEl);
  const visible = !!ctx && !!binding && hostState === "available";

  useEffect(() => {
    if (!ctx)
      warnOnce(
        "kbd:no-provider",
        "Kbd must be used within KbdProvider; it rendered nothing.",
      );
  }, [ctx]);
  useEffect(() => {
    if (!visible || usage !== "hint" || !ctx) return;
    if (el?.closest('[data-slot="tooltip-content"]')) {
      warnOnce(
        "kbd:in-tooltip",
        "A Kbd hint inside a tooltip is not allowed (KBD-12).",
      );
    }
    return ctx.registerHint();
  }, [visible, usage, ctx, el]);

  if (!visible || !binding) return null;
  const msg = { ...defaults, ...messages };
  const chip = kbdVariants({ variant, size });
  return (
    <span
      {...rest}
      ref={mergedRef}
      data-slot="kbd"
      data-variant={variant}
      data-size={size}
      aria-hidden={usage === "hint" ? true : undefined}
      className={cn(
        "inline-flex items-center gap-2",
        usage === "hint" && [hintBase, hintHide[hideBelow]],
        className,
      )}
      style={style}
    >
      <Chips binding={binding} platform={ctx.platform} msg={msg} chip={chip} />
    </span>
  );
}
