export type KbdNamedKey =
  | "Enter"
  | "Esc"
  | "Tab"
  | "Space"
  | "ArrowUp"
  | "ArrowDown"
  | "ArrowLeft"
  | "ArrowRight";

/** A named key, or one character shown as typed (`/`, `?`, `g`). */
export type KbdKey =
  { readonly named: KbdNamedKey } | { readonly char: string };

/** `mod` is Ctrl or Cmd by platform. Alt is never bound (KSH-09). */
export type KbdModifier = "mod" | "shift";

export type KbdBinding =
  | { readonly form: "key"; readonly key: KbdKey }
  | {
      readonly form: "chord";
      readonly modifiers: readonly [KbdModifier, ...KbdModifier[]];
      readonly key: KbdKey;
    }
  | {
      readonly form: "sequence";
      readonly keys: readonly [KbdKey, KbdKey, ...KbdKey[]];
    };

export type KbdPlatform = "apple" | "other";

/**
 * Source of active bindings for the current page; implemented by the shortcut registry
 * (`keyboard-shortcut-sheet`). `resolve` MUST return a referentially stable value between changes.
 */
export type KbdRegistrySource = {
  resolve(id: string): KbdBinding | null;
  subscribe(listener: () => void): () => void;
};
