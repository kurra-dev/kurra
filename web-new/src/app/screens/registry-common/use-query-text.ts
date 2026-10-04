import { useEffect, useRef, useState } from "react";

/** The search box commits to the URL after a pause (replacing the entry), so typing is not a step Back undoes. */
export function useQueryText(
  value: string | undefined,
  commit: (q: string | undefined) => void,
) {
  const [text, setText] = useState(value ?? "");
  const last = useRef(value);
  if (last.current !== value) {
    // The URL changed from outside (Clear all, Back): follow it.
    last.current = value;
    if ((value ?? "") !== text.trim()) setText(value ?? "");
  }
  useEffect(() => {
    const next = text.trim() || undefined;
    if (next === last.current) return;
    const timer = setTimeout(() => {
      last.current = next;
      commit(next);
    }, 250);
    return () => clearTimeout(timer);
    // `commit` is a fresh closure each render; the text is the trigger.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [text]);
  return [text, setText] as const;
}

export const asList = (v: unknown): string[] =>
  Array.isArray(v) ? [...v] : typeof v === "string" && v ? [v] : [];
