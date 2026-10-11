import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";

import {
  KbdProvider,
  type KbdBinding,
  type KbdPlatform,
} from "@/components/kbd";
import { useOverlayStack, useShortcutGate } from "@/components/overlay-stack";

import type {
  ShortcutAccess,
  ShortcutDefinition,
  ShortcutRegistryProviderProps,
} from "./keyboard-shortcut-sheet.types";
import {
  MODIFIER_KEYS,
  RegistryContext,
  createSheetStore,
  detectPlatform,
  makeSource,
  platformKnown,
  type Handler,
  type RegistryValue,
  type Slot,
} from "./shortcut-registry.context";
import { SEQUENCE_TIMEOUT_MS, acceptCatalog, toKbdBinding } from "./shortcuts";

const allowAll = (): ShortcutAccess => "granted";

/** Owns the catalog, the one document dispatcher and the Kbd binding source (KSH-02, KSH-03). */
export function ShortcutRegistryProvider({
  shortcuts,
  page,
  pageLabels,
  access = allowAll,
  platform,
  children,
}: ShortcutRegistryProviderProps) {
  const defs = useMemo(() => acceptCatalog(shortcuts), [shortcuts]);
  const labels = useMemo(() => pageLabels ?? {}, [pageLabels]);
  const [chosen] = useState<KbdPlatform>(() => platform ?? detectPlatform());
  const [known] = useState(() => platform !== undefined || platformKnown());
  const [sheet] = useState(createSheetStore);
  const gate = useShortcutGate();
  const { closeAll } = useOverlayStack();

  const handlers = useRef(new Map<string, Slot[]>());
  const bind = useCallback((id: string, slot: Slot) => {
    const list = handlers.current.get(id) ?? [];
    list.push(slot);
    handlers.current.set(id, list);
    return () => {
      const now = handlers.current.get(id);
      if (!now) return;
      const next = now.filter((s) => s !== slot);
      if (next.length) handlers.current.set(id, next);
      else handlers.current.delete(id);
    };
  }, []);
  const ids = useMemo(() => new Set(defs.map((d) => d.id)), [defs]);
  const hasHandler = useCallback(
    (id: string) => {
      if (handlers.current.has(id)) return true;
      const d = defs.find((x) => x.id === id);
      return !!d && d.effect === "help" && !d.external;
    },
    [defs],
  );

  const activeMap = useMemo(() => {
    const map = new Map<string, KbdBinding>();
    for (const d of defs) {
      const active =
        d.scope === "global" || (page !== null && d.scope.page === page);
      if (!active) continue;
      if (d.requires && access(d.requires) === "never") continue;
      map.set(d.id, toKbdBinding(d));
    }
    return map;
  }, [defs, page, access]);
  const source = useMemo(() => makeSource(activeMap), [activeMap]);

  const latest = useRef({ defs, page, access, gate, closeAll, sheet });
  useLayoutEffect(() => {
    latest.current = { defs, page, access, gate, closeAll, sheet };
  });

  useEffect(() => {
    let pending: { key: string; timer: ReturnType<typeof setTimeout> } | null =
      null;
    const cancel = () => {
      if (pending) clearTimeout(pending.timer);
      pending = null;
    };
    const norm = (k: string) => (k.length === 1 ? k.toLowerCase() : k);

    const onKeyDown = (event: KeyboardEvent) => {
      const { defs, page, access, gate, closeAll, sheet } = latest.current;
      if (event.repeat || event.isComposing || event.defaultPrevented) return;
      const key = event.key;
      if (MODIFIER_KEYS.has(key)) return;
      if (event.altKey) {
        cancel();
        return;
      }
      const mod = event.ctrlKey || event.metaKey;
      const matches = (b: string) =>
        b.length === 1
          ? key === b ||
            (!event.shiftKey && key.length === 1 && key.toLowerCase() === b)
          : key === b;

      const handlerOf = (d: ShortcutDefinition): Handler | null => {
        if (d.external) return null;
        const list = handlers.current.get(d.id);
        const own = list?.[list.length - 1];
        if (own) return own.current;
        if (d.effect === "help") return () => sheet.setOpen(!sheet.getOpen());
        return null;
      };
      const active = defs.filter((d) => {
        if (d.scope !== "global" && (page === null || d.scope.page !== page)) {
          return false;
        }
        if (d.requires && access(d.requires) === "never") return false;
        return handlerOf(d) !== null;
      });

      const fire = (
        d: ShortcutDefinition,
        intent: "single-key" | "sequence" | "submit-chord" | "palette-chord",
      ) => {
        const result = gate(event, intent);
        if (result === "suppress") return;
        if (d.requires && access(d.requires) === "denied") return;
        const handler = handlerOf(d);
        if (!handler) return;
        if (result === "close-overlays-then-fire") closeAll();
        event.preventDefault();
        handler(event);
      };

      if (mod) {
        cancel();
        const chord = active.find(
          (d) =>
            d.binding.shape === "chord" &&
            !event.shiftKey &&
            (d.binding.key === "Enter"
              ? key === "Enter"
              : key.toLowerCase() === d.binding.key),
        );
        if (chord && chord.binding.shape === "chord") {
          fire(
            chord,
            chord.binding.key === "Enter" ? "submit-chord" : "palette-chord",
          );
        }
        return;
      }

      if (pending) {
        const first = pending.key;
        cancel();
        const second = active.find(
          (d) =>
            d.binding.shape === "sequence" &&
            norm(d.binding.keys[0]) === first &&
            matches(d.binding.keys[1]),
        );
        if (second) {
          fire(second, "sequence");
          return;
        }
      }
      const single = active.find(
        (d) => d.binding.shape === "single" && matches(d.binding.key),
      );
      if (single) {
        fire(single, "single-key");
        return;
      }
      const starts = active.some(
        (d) => d.binding.shape === "sequence" && matches(d.binding.keys[0]),
      );
      if (starts && gate(event, "sequence") === "fire") {
        pending = {
          key: norm(key),
          timer: setTimeout(cancel, SEQUENCE_TIMEOUT_MS),
        };
      }
    };
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("keydown", onKeyDown);
      cancel();
    };
  }, []);

  const value = useMemo<RegistryValue>(
    () => ({
      defs,
      page,
      pageLabels: labels,
      access,
      platform: chosen,
      platformKnown: known,
      sheet,
      bind,
      hasHandler,
      has: (id) => ids.has(id),
    }),
    [defs, page, labels, access, chosen, known, sheet, bind, hasHandler, ids],
  );

  return (
    <RegistryContext.Provider value={value}>
      <KbdProvider registry={source} platform={chosen}>
        {children}
      </KbdProvider>
    </RegistryContext.Provider>
  );
}
