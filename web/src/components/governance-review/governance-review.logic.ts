import type { ReactNode } from "react";

import { ECOSYSTEM_NAMES } from "@/components/ecosystem-tile";
import type { Ecosystem } from "@/components/ecosystem-tile";

import {
  MIN_REASON_LENGTH,
  type GovernanceShortcut,
} from "./governance-review.types";

/** Trimmed length at least MIN_REASON_LENGTH (GVR-01). */
export function isValidReason(reason: string): boolean {
  return reason.trim().length >= MIN_REASON_LENGTH;
}

export const GOVERNANCE_SHORTCUTS: readonly GovernanceShortcut[] = [
  { id: "next", keys: ["J"] },
  { id: "previous", keys: ["K"] },
  { id: "approve", keys: ["A"] },
  { id: "block", keys: ["B"] },
  // eslint-disable-next-line lingui/no-unlocalized-strings -- key names, not copy
  { id: "submit", keys: ["Mod", "Enter"] },
  { id: "undo", keys: ["Z"] },
  { id: "help", keys: ["?"] },
];

/** Registry ids of the `keyboard-shortcut-sheet` catalog (page "governance"). */
export const REGISTRY_ID = {
  next: "governance-next-row",
  previous: "governance-previous-row",
  approve: "governance-approve",
  block: "governance-block",
  submit: "governance-submit",
  undo: "governance-undo",
  help: "toggle-shortcut-sheet",
} as const;

export function ecosystemProps(
  ecosystem: string,
): { ecosystem: Ecosystem } | { ecosystem: "unknown"; name: string } {
  return ecosystem in ECOSYSTEM_NAMES
    ? { ecosystem: ecosystem as Ecosystem }
    : { ecosystem: "unknown", name: ecosystem };
}

const AGE_UNIT_HOURS: Readonly<Record<string, number>> = {
  s: 1 / 3600,
  m: 1 / 60,
  h: 1,
  d: 24,
  w: 168,
  y: 8760,
};

/** An age such as "3d" or "1d 4h" in hours, to sort by; anything else (a node, free text) has no value. */
export function ageSortValue(age: ReactNode): number | null {
  if (typeof age !== "string") return null;
  let hours = 0;
  let found = false;
  for (const [, n, unit] of age.matchAll(/(\d+(?:\.\d+)?)\s*([smhdwy])/gi)) {
    hours += Number(n) * (AGE_UNIT_HOURS[unit!.toLowerCase()] ?? 0);
    found = true;
  }
  return found ? hours : null;
}

export function ageText(
  age: ReactNode,
  format: (age: string) => string,
): ReactNode {
  return typeof age === "string" ? format(age) : age;
}
