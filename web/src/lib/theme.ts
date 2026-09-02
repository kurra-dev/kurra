import { useCallback, useEffect, useState } from "react";

const STORAGE_KEY = "kurra-theme";

type Theme = "light" | "dark";

function systemTheme(): Theme {
  return window.matchMedia("(prefers-color-scheme: dark)").matches
    ? "dark"
    : "light";
}

function storedTheme(): Theme | null {
  try {
    const v = localStorage.getItem(STORAGE_KEY);
    return v === "light" || v === "dark" ? v : null;
  } catch {
    return null;
  }
}

// Tracks the resolved light/dark theme and lets the user override the
// system preference; see styles.css's [data-theme] rules. Persisted in
// localStorage so the choice survives reloads — index.html's inline
// script applies that same stored value before first paint to avoid a
// flash. Until the user picks explicitly, this tracks prefers-color-
// scheme instead of writing anything.
export function useTheme() {
  const [theme, setTheme] = useState<Theme>(
    () => storedTheme() ?? systemTheme(),
  );

  useEffect(() => {
    if (storedTheme()) return; // explicit choice already applied by index.html
    const mql = window.matchMedia("(prefers-color-scheme: dark)");
    const onChange = () => setTheme(mql.matches ? "dark" : "light");
    mql.addEventListener("change", onChange);
    return () => mql.removeEventListener("change", onChange);
  }, []);

  const toggleTheme = useCallback(() => {
    setTheme((prev) => {
      const next: Theme = prev === "dark" ? "light" : "dark";
      try {
        localStorage.setItem(STORAGE_KEY, next);
      } catch {
        // ignore — theme still applies for this session, just won't persist
      }
      document.documentElement.setAttribute("data-theme", next);
      return next;
    });
  }, []);

  return { theme, toggleTheme };
}
