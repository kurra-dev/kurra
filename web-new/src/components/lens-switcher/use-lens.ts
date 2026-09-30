import { useCallback, useState } from "react";

import type { LensId, UseLensOptions } from "./lens-switcher.types";

const storageKey = (viewId: string, personId?: string) =>
  `kurra:lens:${personId ?? "anonymous"}:${viewId}`;

function readStored(key: string): string | null {
  try {
    return window.localStorage.getItem(key);
  } catch {
    return null;
  }
}

function writeStored(key: string, value: LensId): void {
  try {
    window.localStorage.setItem(key, value);
  } catch {
    // Storage is unavailable: the URL still carries the lens.
  }
}

/** URL value, then the value remembered on this device, then the default (LNS-05). */
export function useLens({
  viewId,
  personId,
  urlValue,
  defaultLens,
  lenses,
  onUrlChange,
}: UseLensOptions): {
  value: LensId;
  onValueChange: (value: LensId) => void;
} {
  const key = storageKey(viewId, personId);
  const [stored, setStored] = useState<string | null>(() => readStored(key));
  const allowed = (v: string | null | undefined): v is LensId =>
    v != null && (lenses as readonly string[]).includes(v);

  const value: LensId = allowed(urlValue)
    ? urlValue
    : allowed(stored)
      ? stored
      : defaultLens;

  const onValueChange = useCallback(
    (next: LensId) => {
      setStored(next);
      writeStored(key, next);
      onUrlChange?.(next);
    },
    [key, onUrlChange],
  );

  return { value, onValueChange };
}
