import { useState } from "react";

import { DiffView } from "@/components/diff-view";
import type { DiffLine } from "@/components/diff-view";
import { Icon } from "@/components/icon";
import {
  KeyboardShortcutSheet,
  ShortcutRegistryProvider,
  defaultPageLabels,
  defaultShortcuts,
} from "@/components/keyboard-shortcut-sheet";
import { defineStates } from "@/gallery/types";

import { GovernanceReview } from "./governance-review";
import type {
  GovernanceDecision,
  GovernanceItem,
  GovernanceOutcome,
  GovernanceReviewProps,
} from "./governance-review.types";

// Scenes: the pattern composed over real components, with the specimen's data (left-pad-ng 2.3.0 first).
// The specimen `#c-governance-review` has no `.state` cell (a hand-built demo), so every state is `visual: false`.

const SEED: readonly [string, string, string, string, string][] = [
  ["left-pad-ng", "2.3.0", "npm", "npmjs", "3d"],
  ["ms-utils", "1.0.4", "npm", "npmjs", "1d"],
  ["requests-oauth", "0.9.1", "pypi", "pypi-public", "5h"],
  ["acme/ui", "8.1.0", "maven", "maven-central", "2h"],
];

export function makeItems(count = 12): GovernanceItem[] {
  return Array.from({ length: count }, (_, i) => {
    const seed = SEED[i % SEED.length]!;
    const round = Math.floor(i / SEED.length);
    return {
      id: `item-${i}`,
      name: round === 0 ? seed[0] : `${seed[0]}-${round}`,
      version: seed[1],
      ecosystem: seed[2],
      upstream: seed[3],
      tenant: "platform-team",
      age: seed[4],
      verdict: "quarantined" as const,
    };
  });
}

export function Evidence() {
  return (
    <ul className="m-0 grid list-none gap-2 p-0 text-body">
      <li className="flex items-center gap-2">
        <Icon name="warning" size={16} />
        Advisory GHSA-xxxx-xxxx-xxxx matches 2.3.0
      </li>
      <li className="flex items-center gap-2">
        <Icon name="info" size={16} />
        Scan finished 2h ago, 1 finding: new postinstall script
      </li>
      <li className="flex items-center gap-2">
        <Icon name="clock" size={16} />
        Published 3d ago, first requested by ada@acme.io
      </li>
    </ul>
  );
}

export function diffLines(count = 6): DiffLine[] {
  const base: DiffLine[] = [
    {
      id: "l1",
      kind: "context",
      oldNumber: 12,
      newNumber: 12,
      text: '  "scripts": {',
    },
    {
      id: "l2",
      kind: "remove",
      oldNumber: 13,
      newNumber: null,
      text: '    "test": "node test.js"',
    },
    {
      id: "l3",
      kind: "add",
      oldNumber: null,
      newNumber: 13,
      text: '    "test": "node test.js",',
    },
    {
      id: "l4",
      kind: "add",
      oldNumber: null,
      newNumber: 14,
      text: '    "postinstall": "node scripts/banner.js"',
    },
    { id: "l5", kind: "context", oldNumber: 14, newNumber: 15, text: "  }" },
  ];
  if (count <= 6) return base;
  const filler = Array.from({ length: count - base.length }, (_, i) => ({
    id: `f${i}`,
    kind: (i % 2 === 0 ? "add" : "remove") as "add" | "remove",
    oldNumber: i % 2 === 0 ? null : 100 + i,
    newNumber: i % 2 === 0 ? 100 + i : null,
    text: `    "line-${i}": "value ${i}"`,
  }));
  return [...base, ...filler];
}

export function Diff({ lines = diffLines() }: { lines?: DiffLine[] }) {
  return (
    <DiffView
      aria-label="Diff against 2.2.9 (approved)"
      oldLabel="2.2.9"
      newLabel="2.3.0"
      comparison="version"
      variant="text"
      lines={lines}
    />
  );
}

export type SceneMode = "ok" | "conflict" | "error" | "reject" | "slow";

export type SceneProps = Partial<
  Omit<GovernanceReviewProps, "onDecide" | "renderEvidence" | "renderDiff">
> & {
  mode?: SceneMode;
  count?: number;
  noDiff?: boolean;
  longDiff?: boolean;
  onDecide?: GovernanceReviewProps["onDecide"];
  page?: string | null;
  /** Called with (decision, reason) for each decision performed. */
  log?: (decision: GovernanceDecision, reason: string, name: string) => void;
  undoLog?: () => void;
};

export function GovernanceScene({
  mode = "ok",
  count = 12,
  noDiff = false,
  longDiff = false,
  onDecide,
  log,
  undoLog,
  items,
  ...rest
}: SceneProps) {
  const [data] = useState(() => items ?? makeItems(count));
  const decide: GovernanceReviewProps["onDecide"] =
    onDecide ??
    (async (item, decision, reason): Promise<GovernanceOutcome> => {
      log?.(decision, reason, item.name);
      if (mode === "slow") await new Promise(() => {});
      if (mode === "reject") throw new Error("network");
      if (mode === "conflict")
        return { ok: false, reason: "conflict", decidedBy: "ada@acme.io" };
      if (mode === "error")
        return {
          ok: false,
          reason: "error",
          message: "The server refused the decision",
        };
      return {
        ok: true,
        activityHref: "/organization/activity",
        undo: async () => undoLog?.(),
      };
    });
  return (
    <ShortcutRegistryProvider
      shortcuts={defaultShortcuts}
      page="governance"
      pageLabels={defaultPageLabels}
    >
      <GovernanceReview
        items={data}
        onDecide={decide}
        renderEvidence={() => <Evidence />}
        renderDiff={() =>
          noDiff ? null : (
            <Diff lines={longDiff ? diffLines(300) : diffLines()} />
          )
        }
        lastReviewed="Last review 2h ago"
        {...(rest as object)}
      />

      <KeyboardShortcutSheet />
    </ShortcutRegistryProvider>
  );
}

export const states = defineStates([
  {
    id: "split",
    label: "Layout mode: split master-detail",
    visual: false,
    widths: [1440],
    render: () => <GovernanceScene />,
  },
  {
    id: "split-1600",
    label: "Layout mode: split master-detail, 1600 and wider",
    visual: false,
    widths: [1700],
    render: () => <GovernanceScene />,
  },
  {
    id: "drawer",
    label: "Layout mode: queue table with drawer",
    visual: false,
    widths: [1000],
    render: () => <GovernanceScene />,
  },
  {
    id: "page",
    label: "Layout mode: queue table, detail as its own page",
    visual: false,
    widths: [390],
    render: () => <GovernanceScene />,
  },
  {
    id: "empty",
    label: "Queue empty",
    visual: false,
    widths: [1440],
    render: () => <GovernanceScene items={[]} />,
  },
  {
    id: "loading",
    label: "Queue loading",
    visual: false,
    widths: [1440],
    render: () => <GovernanceScene status="loading" />,
  },
  {
    id: "error",
    label: "Queue error",
    visual: false,
    widths: [1440],
    render: () => (
      <GovernanceScene
        status="error"
        error={{ message: "The queue did not load", onRetry: () => {} }}
      />
    ),
  },
  {
    id: "no-approved-version",
    label: "No previously approved version",
    visual: false,
    widths: [1440],
    render: () => <GovernanceScene noDiff />,
  },
  {
    id: "long-diff",
    label: "Diff of 300 lines",
    visual: false,
    widths: [1440],
    render: () => <GovernanceScene longDiff />,
  },
  {
    id: "pending",
    label: "Decision pending",
    visual: false,
    widths: [1440],
    render: () => <GovernanceScene mode="slow" />,
  },
  {
    id: "conflict",
    label: "Conflict",
    visual: false,
    widths: [1440],
    render: () => <GovernanceScene mode="conflict" />,
  },
  {
    id: "error-outcome",
    label: "Decision error",
    visual: false,
    widths: [1440],
    render: () => <GovernanceScene mode="error" />,
  },
  {
    id: "no-permission",
    label: "No permission",
    visual: false,
    widths: [1440],
    render: () => (
      <GovernanceScene unavailable={{ reason: "Requires governance:write" }} />
    ),
  },
]);
