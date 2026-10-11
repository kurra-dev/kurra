// Dev-only diagnostics shared by the hooks module and by components (CC-54).
const seen = new Set<string>();

/** console.warn once per key, in development only. */
export function warnOnce(key: string, message: string): void {
  if (!import.meta.env.DEV || seen.has(key)) return;
  seen.add(key);
  console.warn(`[kurra] ${message}`);
}

/** Test helper: forget which warnings were already emitted. */
export function resetWarnOnce(): void {
  seen.clear();
}
