import {
  createContext,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useSyncExternalStore,
} from "react";

import type {
  KbdBinding,
  KbdPlatform,
  KbdRegistrySource,
} from "@/components/kbd";

import { useKeyboardShortcutSheetMessages } from "./keyboard-shortcut-sheet.messages";
import type {
  KeyboardShortcutSheetContext,
  ShortcutAccess,
  ShortcutDefinition,
  ShortcutRegistrySnapshot,
} from "./keyboard-shortcut-sheet.types";
import { buildSnapshot, type SnapshotInput } from "./shortcuts";

export type Handler = (event: KeyboardEvent) => void;
export type Slot = { current: Handler };

/** The sheet attaches itself here so `?`, the help menu and the palette all reach one open state (KSH-10). */
type SheetController = { open: boolean; set: (open: boolean) => void };
type SheetStore = {
  attach: (c: SheetController) => () => void;
  subscribe: (l: () => void) => () => void;
  getOpen: () => boolean;
  setOpen: (open: boolean) => void;
};

export function createSheetStore(): SheetStore {
  let controller: SheetController | null = null;
  const listeners = new Set<() => void>();
  const notify = () => listeners.forEach((l) => l());
  return {
    attach(c) {
      const changed = controller?.open !== c.open;
      controller = c;
      if (changed) notify();
      return () => {
        if (controller === c) {
          controller = null;
          notify();
        }
      };
    },
    subscribe(l) {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    getOpen: () => controller?.open ?? false,
    setOpen: (open) => controller?.set(open),
  };
}

export type RegistryValue = {
  readonly defs: readonly ShortcutDefinition[];
  readonly page: string | null;
  readonly pageLabels: Readonly<Record<string, string>>;
  readonly access: (requires: string) => ShortcutAccess;
  readonly platform: KbdPlatform;
  /** False only where the platform cannot be detected: the sheet then adds the platform note. */
  readonly platformKnown: boolean;
  readonly sheet: SheetStore;
  bind: (id: string, slot: Slot) => () => void;
  hasHandler: (id: string) => boolean;
  has: (id: string) => boolean;
};

export const RegistryContext = createContext<RegistryValue | null>(null);

export function useRegistryValue(part: string): RegistryValue {
  const value = useContext(RegistryContext);
  if (!value)
    throw new Error(`${part} must be used within ShortcutRegistryProvider`);
  return value;
}

export function detectPlatform(): KbdPlatform {
  const nav =
    typeof navigator === "undefined"
      ? undefined
      : (navigator as Navigator & { userAgentData?: { platform?: string } });
  const hint = nav?.userAgentData?.platform || nav?.platform || "";
  return /mac|iphone|ipad|ipod/i.test(hint) ? "apple" : "other";
}

export function platformKnown(): boolean {
  const nav =
    typeof navigator === "undefined"
      ? undefined
      : (navigator as Navigator & { userAgentData?: { platform?: string } });
  return !!(nav?.userAgentData?.platform || nav?.platform);
}

// eslint-disable-next-line lingui/no-unlocalized-strings -- KeyboardEvent.key values, not text
const MODIFIER_NAMES = ["Shift", "Control", "Alt", "Meta", "CapsLock"];
export const MODIFIER_KEYS = new Set(MODIFIER_NAMES);

export function makeSource(
  map: ReadonlyMap<string, KbdBinding>,
): KbdRegistrySource {
  return { resolve: (id) => map.get(id) ?? null, subscribe: () => () => {} };
}

/** Binds a handler to a defined shortcut while the caller is mounted. An unknown id throws (KSH-02). */
export function useShortcut(
  id: string,
  onSelect: ((event: KeyboardEvent) => void) | null,
): void {
  const reg = useRegistryValue("useShortcut");
  if (!reg.has(id)) {
    throw new Error(
      `useShortcut: "${id}" is not in the shortcut catalog (KSH-02).`,
    );
  }
  const latest = useRef(onSelect);
  useLayoutEffect(() => {
    latest.current = onSelect;
  });
  const bound = onSelect !== null;
  const { bind } = reg;
  useEffect(() => {
    if (!bound) return;
    return bind(id, { current: (e) => latest.current?.(e) });
  }, [bound, bind, id]);
}

export function useSnapshotWith(
  messages: SnapshotInput["messages"],
): ShortcutRegistrySnapshot {
  const { defs, page, pageLabels, access } = useRegistryValue(
    "useShortcutRegistry",
  );
  return useMemo(
    () => buildSnapshot({ defs, page, pageLabels, access, messages }),
    [defs, page, pageLabels, access, messages],
  );
}

/** The rows the sheet shows: current page plus global, other pages apart (KSH-02, KSH-05, KSH-06). */
export function useShortcutRegistry(): ShortcutRegistrySnapshot {
  return useSnapshotWith(useKeyboardShortcutSheetMessages());
}

export function useKeyboardShortcutSheet(): KeyboardShortcutSheetContext {
  const { sheet } = useRegistryValue("useKeyboardShortcutSheet");
  const open = useSyncExternalStore(
    sheet.subscribe,
    sheet.getOpen,
    () => false,
  );
  return useMemo(
    () => ({
      open,
      setOpen: sheet.setOpen,
      toggle: () => sheet.setOpen(!sheet.getOpen()),
    }),
    [open, sheet],
  );
}
