import type { ReactNode } from "react";

/** CC-40: an accessible name is required by type, as a label or a reference to one. */
export type AccessibleName =
  | { "aria-label": string; "aria-labelledby"?: never }
  | { "aria-labelledby": string; "aria-label"?: never };

/** CC-27: visible but not usable for a reason the consumer computed. Focusable, unlike `disabled`. */
export type Unavailable = { reason: ReactNode };
