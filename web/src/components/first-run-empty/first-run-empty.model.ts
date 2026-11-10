import type { ReactNode } from "react";

export type FirstRunStepId = "add-upstream" | "create-token" | "point-client";
export type FirstRunProgress = {
  upstreams: number;
  tokens: number;
  cachedRequests: number;
};
export type FirstRunStepStatus = "complete" | "current" | "upcoming";
export type FirstRunView = "full" | "compact" | "hidden";
export type FirstRunStepsState = readonly [
  { id: "add-upstream"; status: FirstRunStepStatus },
  { id: "create-token"; status: FirstRunStepStatus },
  { id: "point-client"; status: FirstRunStepStatus },
];

export type FirstRunClient = {
  ecosystem: string;
  label: string;
  language: string;
  command: string;
};
export type FirstRunControls = { focusStep: (id: FirstRunStepId) => void };
export type FirstRunAction = {
  onSelect: (controls: FirstRunControls) => void;
  doneHref: string;
};
export type FirstRunStatus =
  | { status?: "ready" | "loading"; error?: never }
  | { status: "error"; error: { message: ReactNode; onRetry?: () => void } };

/** Visible tabs before the rest go under More (FRE-06). */
export const FIRST_RUN_VISIBLE_CLIENTS = 6;

/** Each step is complete when its own count is above zero; the first that is not is current (FRE-03). */
export function deriveFirstRunSteps(
  progress: FirstRunProgress,
): FirstRunStepsState {
  const done = [
    progress.upstreams > 0,
    progress.tokens > 0,
    progress.cachedRequests > 0,
  ];
  const first = done.indexOf(false);
  const status = (i: number): FirstRunStepStatus =>
    done[i] ? "complete" : i === first ? "current" : "upcoming";
  return [
    { id: "add-upstream", status: status(0) },
    { id: "create-token", status: status(1) },
    { id: "point-client", status: status(2) },
  ];
}

/** Hidden when a request was already cached at mount; compact when it became cached during this mount. */
export function deriveFirstRunView(
  progress: FirstRunProgress,
  atMount: FirstRunProgress,
): FirstRunView {
  if (atMount.cachedRequests > 0) return "hidden";
  return progress.cachedRequests > 0 ? "compact" : "full";
}

/**
 * Clients with an upstream; before any exists, all. The first 6 are visible, the rest go under More, each alphabetical.
 * The first in the given order stays the one selected by default.
 */
export function selectFirstRunClients(
  clients: readonly FirstRunClient[],
  upstreamEcosystems: readonly string[],
): {
  preferred: FirstRunClient | undefined;
  visible: readonly FirstRunClient[];
  more: readonly FirstRunClient[];
} {
  const usable =
    upstreamEcosystems.length > 0
      ? clients.filter((c) => upstreamEcosystems.includes(c.ecosystem))
      : clients;
  return {
    preferred: usable[0],
    visible: byLabel(usable.slice(0, FIRST_RUN_VISIBLE_CLIENTS)),
    more: byLabel(usable.slice(FIRST_RUN_VISIBLE_CLIENTS)),
  };
}

/** Alphabetical by the name shown, ignoring case (npm sits between Go and PyPI). */
const byLabel = (clients: readonly FirstRunClient[]) =>
  [...clients].sort((a, b) =>
    a.label.localeCompare(b.label, undefined, { sensitivity: "base" }),
  );
