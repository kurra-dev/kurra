import {
  createContext,
  useContext,
  useMemo,
  useSyncExternalStore,
} from "react";

import { ariaShortcutsFor } from "./kbd-registry";
import type { KbdBinding, KbdPlatform, KbdRegistrySource } from "./kbd-types";

export type KbdContextValue = {
  registry: KbdRegistrySource;
  platform: KbdPlatform;
  /** Counts visible `hint` chips; warns once above 3 (KBD-12). Returns the unregister function. */
  registerHint: () => () => void;
};

export const MAX_VISIBLE_HINTS = 3;

export const KbdContext = createContext<KbdContextValue | null>(null);

/** Internal: null outside a provider (Kbd then renders nothing and warns once). */
export function useKbdContext(): KbdContextValue | null {
  return useContext(KbdContext);
}

export function useKbdPlatform(): KbdPlatform {
  return useContext(KbdContext)?.platform ?? "other";
}

/** Resolve a registry id to its active binding, re-rendering when the registry changes. */
export function useKbdBinding(shortcut: string): KbdBinding | null {
  const registry = useContext(KbdContext)?.registry;
  const subscribe = useMemo(
    () => (listener: () => void) => registry?.subscribe(listener) ?? (() => {}),
    [registry],
  );
  return useSyncExternalStore(
    subscribe,
    () => registry?.resolve(shortcut) ?? null,
    () => null,
  );
}

/**
 * `aria-keyshortcuts` for the HOST of a hint (KBD-07, R-35): `Control+K` (other), `Meta+K` (apple),
 * `/`, `A`; with `bothPlatforms` a `mod` chord returns `Control+K Meta+K` (the palette trigger).
 * `undefined` when there is no active binding or it is a sequence.
 */
export function useAriaKeyShortcuts(
  shortcut: string,
  options?: { bothPlatforms?: boolean },
): string | undefined {
  const binding = useKbdBinding(shortcut);
  return ariaShortcutsFor(binding, useKbdPlatform(), options?.bothPlatforms);
}
