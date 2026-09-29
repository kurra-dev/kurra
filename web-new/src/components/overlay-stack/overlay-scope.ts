import { useEffect, useState } from "react";

import type { ScopeAttributes } from "./overlay-stack.types";

const ATTRS = ["data-theme", "data-density", "data-contrast"] as const;
const VALID = {
  "data-theme": ["light", "dark"],
  "data-density": ["comfortable", "compact"],
  "data-contrast": ["more"],
} as const;

/** Nearest ancestor carrying each attribute, independently (G-89, ANO-07). */
export function resolveScopeAttributes(
  source: Element | null,
): ScopeAttributes {
  const out: Record<string, string> = {};
  if (!source) return out;
  for (const name of ATTRS) {
    let el: Element | null = source;
    while (el) {
      const v = el.getAttribute(name);
      if (v !== null) {
        if ((VALID[name] as readonly string[]).includes(v)) out[name] = v;
        break;
      }
      el = el.parentElement;
    }
  }
  return out as ScopeAttributes;
}

const same = (a: ScopeAttributes, b: ScopeAttributes) =>
  ATTRS.every((k) => a[k] === b[k]);

/** Live scope of `source`; follows attribute changes on it and its ancestors. */
export function useScopeAttributes(source: Element | null): ScopeAttributes {
  const [attrs, setAttrs] = useState<ScopeAttributes>(() =>
    resolveScopeAttributes(source),
  );
  useEffect(() => {
    const read = () => {
      const next = resolveScopeAttributes(source);
      setAttrs((prev) => (same(prev, next) ? prev : next));
    };
    read();
    if (!source || typeof MutationObserver === "undefined") return;
    const observer = new MutationObserver(read);
    for (let el: Element | null = source; el; el = el.parentElement) {
      observer.observe(el, { attributes: true, attributeFilter: [...ATTRS] });
    }
    return () => observer.disconnect();
  }, [source]);
  return attrs;
}
