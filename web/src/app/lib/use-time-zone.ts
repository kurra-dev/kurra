import { useCallback, useState } from "react";

const KEY = "kurra:time-zone";

function read(): string {
  try {
    return window.localStorage.getItem(KEY) || "local";
  } catch {
    return "local";
  }
}

/**
 * The time zone a person searches in ("local", "utc" or an IANA name), remembered in this browser. It is a
 * display and input preference, not part of any URL: the instants a search sends (`from`, `to`) are UTC and
 * mean the same thing in every zone.
 */
export function useTimeZonePreference(): [string, (zone: string) => void] {
  const [zone, setZone] = useState(read);
  const set = useCallback((next: string) => {
    setZone(next);
    try {
      window.localStorage.setItem(KEY, next);
    } catch {
      // A preference is a convenience; without storage it lasts for the page.
    }
  }, []);
  return [zone, set];
}
