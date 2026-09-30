import { useCallback, useRef, useState } from "react";

import { warnOnce } from "./dev";

export type ControllableStateOptions<T> = {
  /** Controlled value. `undefined` means uncontrolled; `null` is a real value (CC-24). */
  value?: T | undefined;
  /** Initial value when uncontrolled, as given by the consumer. */
  defaultValue?: T | undefined;
  /** Initial value when the consumer gave neither: the state's empty value (`null`, `""`, `[]`, `false`). */
  fallback: T;
  onChange?: ((next: T) => void) | undefined;
  /** For the dev warning. */
  name?: string;
};

/**
 * CC-22: one hook for the controlled and uncontrolled forms of every state pair
 * (`value`/`defaultValue`, `open`/`defaultOpen`, ...). Behaves identically in both:
 * `onChange` fires once per actual change, with the new value. If both `value` and
 * `defaultValue` are given, `value` wins and dev mode warns once.
 */
export function useControllableState<T>({
  value,
  defaultValue,
  fallback,
  onChange,
  name = "state",
}: ControllableStateOptions<T>): [T, (next: T | ((prev: T) => T)) => void] {
  const controlled = value !== undefined;
  const [inner, setInner] = useState<T>(
    defaultValue !== undefined ? defaultValue : fallback,
  );
  const current = controlled ? value : inner;

  const latest = useRef({ current, controlled, onChange });
  latest.current = { current, controlled, onChange };

  if (controlled && defaultValue !== undefined) {
    warnOnce(
      `controllable:${name}`,
      `${name}: both a controlled value and a default were given; the value wins.`,
    );
  }

  const set = useCallback((next: T | ((prev: T) => T)) => {
    const {
      current: prev,
      controlled: isControlled,
      onChange: cb,
    } = latest.current;
    const resolved =
      typeof next === "function" ? (next as (p: T) => T)(prev) : next;
    if (Object.is(resolved, prev)) return;
    if (!isControlled) setInner(resolved);
    // Controlled: the parent owns the value, so a refused change must not linger as the cached value
    // (it would swallow the next identical request). The next render re-syncs the cache.
    if (!isControlled) latest.current.current = resolved;
    cb?.(resolved);
  }, []);

  return [current, set];
}
