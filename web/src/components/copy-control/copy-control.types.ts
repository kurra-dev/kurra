import type { ComponentProps, ReactNode, RefObject } from "react";

export type CopyControlVariant = "inline" | "labelled" | "standalone";
export type CopyControlState = "idle" | "copied" | "failed";

export type CopyControlMessages = {
  copyLabel: (noun: string) => string;
  copyShort: string;
  copiedLabel: string;
  copiedAnnouncement: (noun: string) => string;
  failedAnnouncement: (noun: string) => string;
  failedText: (shortcut: string) => string;
  shortcutApple: string;
  shortcutOther: string;
};

type CopyControlBase = Omit<
  ComponentProps<"button">,
  | "type"
  | "children"
  | "disabled"
  | "aria-label"
  | "aria-labelledby"
  | "aria-disabled"
  | "color"
  | "value"
> & {
  /** The full raw string, never the rendered text. A function runs at click time. */
  value: string | (() => string) | null | undefined;
  /** Distinct per control on the page: names it "Copy <noun>". */
  noun: string;
  /** The visible sibling value: selected when the copy fails. */
  valueRef?: RefObject<HTMLElement | null>;
  /** Only valid inside SecretCopyScope (the creation dialog). */
  secret?: boolean;
  /** Never receives the value. */
  onStateChange?: (state: CopyControlState) => void;
  messages?: Partial<CopyControlMessages>;
};

export type CopyControlProps = CopyControlBase &
  (
    | {
        variant?: "inline" | "standalone";
        buttonVariant?: never;
        showNoun?: never;
      }
    | {
        variant: "labelled";
        buttonVariant?: "ghost" | "secondary";
        showNoun?: boolean;
      }
  );

export type SecretCopyScopeProps = { children: ReactNode };
