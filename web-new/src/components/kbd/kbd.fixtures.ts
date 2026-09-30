import type { KbdBinding, KbdRegistrySource } from "./kbd-types";

/** A static registry for tests and states. The real one is owned by `keyboard-shortcut-sheet`. */
export function createStaticKbdRegistry(
  bindings: Record<string, KbdBinding>,
): KbdRegistrySource & {
  set(id: string, binding: KbdBinding | null): void;
} {
  const map = new Map(Object.entries(bindings));
  const listeners = new Set<() => void>();
  return {
    resolve: (id) => map.get(id) ?? null,
    subscribe: (fn) => {
      listeners.add(fn);
      return () => listeners.delete(fn);
    },
    set(id, binding) {
      if (binding) map.set(id, binding);
      else map.delete(id);
      listeners.forEach((fn) => fn());
    },
  };
}

/** The bindings the specimen shows, under the ids the contract examples use. */
export const specimenBindings: Record<string, KbdBinding> = {
  "search.focus": { form: "key", key: { char: "/" } },
  "sheet.confirm": { form: "key", key: { named: "Enter" } },
  "palette.open": { form: "chord", modifiers: ["mod"], key: { char: "k" } },
  "form.submit": { form: "chord", modifiers: ["mod"], key: { named: "Enter" } },
  "nav.go-registry": { form: "sequence", keys: [{ char: "g" }, { char: "r" }] },
  "nav.up": { form: "key", key: { named: "ArrowUp" } },
  "nav.down": { form: "key", key: { named: "ArrowDown" } },
  "governance.approve": { form: "key", key: { char: "a" } },
  "governance.block": { form: "key", key: { char: "b" } },
};
