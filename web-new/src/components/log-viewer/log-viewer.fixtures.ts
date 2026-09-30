import type { LogLine } from "./log-viewer.types";

const at = (clock: string) => `2026-09-29T${clock}Z`;

/** The specimen's eight lines (lodash-es 4.17.22 scan). */
export const scanLines: LogLine[] = [
  {
    id: "l1",
    time: at("10:14:07.412"),
    tone: "info",
    message: "fetching lodash-es 4.17.22 from npmjs",
  },
  {
    id: "l2",
    time: at("10:14:07.980"),
    tone: "neutral",
    message: "cache miss, streaming 1.4 MB",
  },
  {
    id: "l3",
    time: at("10:14:08.203"),
    tone: "warning",
    message: "advisory feed is 6h old, retrying",
  },
  {
    id: "l4",
    time: at("10:14:08.611"),
    tone: "error",
    message: "scan failed: timeout after 30s",
  },
  {
    id: "l5",
    time: at("10:14:09.017"),
    tone: "info",
    message: "retry 2 of 3 (timeout 60s)",
  },
  {
    id: "l6",
    time: at("10:14:09.402"),
    tone: "info",
    message: "authorization: Bearer kur_9f2c41d0e7ab",
  },
  {
    id: "l7",
    time: at("10:14:11.288"),
    tone: "success",
    message: "scan complete: 0 advisories, 1 warning",
  },
  {
    id: "l8",
    time: at("10:14:11.301"),
    tone: "info",
    message: "verdict: Quarantined (typosquat heuristic), sha256:9f2c41…e41a",
  },
];

export const NAME = "Scan output for lodash-es 4.17.22";

/** `count` numbered lines starting at `start`, one second apart, across a UTC date change when asked. */
export function manyLines(count: number, start = 0): LogLine[] {
  return Array.from({ length: count }, (_, i) => {
    const n = start + i;
    const total = 23 * 3600 + 59 * 60 + 50 + n;
    const day = 29 + Math.floor(total / 86400);
    const s = total % 86400;
    const pad = (v: number) => String(v).padStart(2, "0");
    const time = `2026-09-${day}T${pad(Math.floor(s / 3600))}:${pad(Math.floor((s % 3600) / 60))}:${pad(s % 60)}.${String(n % 1000).padStart(3, "0")}Z`;
    const tones = ["info", "neutral", "warning", "error", "success"] as const;
    return {
      id: `n${n}`,
      time,
      tone: tones[n % tones.length] ?? "info",
      message: `line ${n} of the sync job`,
    };
  });
}
