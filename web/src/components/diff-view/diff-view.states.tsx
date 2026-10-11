import { defineStates } from "@/gallery/types";

import { DiffView } from "./index";
import {
  changes,
  hunkLines,
  identicalLines,
  longLine,
  longRunLines,
  packageLines,
  packageLinesUnified,
  settingsLines,
  statLines,
} from "./diff-view.fixtures";

// The specimen has no `.state` cells (bare stage sections), so every state is `visual: false`.
// The pixel comparison against the specimen stage is in e2e/components/diff-view.spec.ts.
// The specimen's fold label says 24 while the contract labels min(20, hidden) (open question 4): pin the copy.
const specimenCopy = { showUnchanged: () => "Show 24 unchanged lines" };
const name = "Diff of lodash-es 4.17.21 and 4.17.22, package.json";

// Scaffold: the specimen's panel around the structured rows (header and stat belong to the consumer).
const panel =
  "rounded-panel border border-solid border-border-default bg-bg-surface min-w-0";
const panelHead =
  "flex items-center justify-between gap-2 rounded-t-panel [border-bottom:1px_solid_var(--border-default)] bg-bg-subtle px-4 py-2 text-body-strong";

export const states = defineStates([
  {
    id: "split",
    label: "split",
    visual: false,
    render: () => (
      <DiffView
        aria-label={name}
        lines={packageLines}
        context={0}
        messages={specimenCopy}
        selected={["d4"]}
      />
    ),
  },
  {
    id: "unified",
    label: "unified",
    visual: false,
    render: () => (
      <DiffView
        aria-label={name}
        lines={packageLinesUnified}
        context={0}
        messages={specimenCopy}
        defaultValue="unified"
      />
    ),
  },
  {
    id: "toolbar",
    label: "toolbar and diffstat",
    visual: false,
    render: () => (
      <DiffView
        aria-label={name}
        density="comfortable"
        lines={packageLines}
        context={0}
        messages={specimenCopy}
        stat="always"
      />
    ),
  },
  {
    id: "structured",
    label: "structured",
    visual: false,
    render: () => (
      <div className={`${panel} w-full`}>
        <div className={panelHead}>
          <span>Changed in 4.17.22</span>
          <span className="text-mono-small text-fg-muted">+2 -1</span>
        </div>
        <DiffView
          variant="structured"
          aria-label="Dependency changes for lodash-es"
          changes={changes}
        />
      </div>
    ),
  },
  {
    id: "versions",
    label: "versions and labels",
    visual: false,
    render: () => (
      <DiffView
        aria-label="Diff of v7 and v8"
        lines={packageLines}
        oldLabel="4.17.21"
        newLabel="4.17.22"
      />
    ),
  },
  {
    id: "inherited",
    label: "inherited comparison",
    visual: false,
    render: () => (
      <DiffView
        aria-label="Effective settings for platform-team"
        comparison="inherited"
        lines={settingsLines}
      />
    ),
  },
  {
    id: "comfortable",
    label: "comfortable density",
    visual: false,
    render: () => (
      <DiffView aria-label={name} density="comfortable" lines={packageLines} />
    ),
  },
  {
    id: "collapsed",
    label: "long unchanged run",
    visual: false,
    render: () => <DiffView aria-label="Long diff" lines={longRunLines} />,
  },
  {
    id: "hunks",
    label: "three hunks",
    visual: false,
    render: () => (
      <DiffView aria-label="Three hunks" lines={hunkLines} context={1} />
    ),
  },
  {
    id: "long-lines",
    label: "long lines",
    visual: false,
    render: () => <DiffView aria-label="Long lines" lines={longLine} />,
  },
  {
    id: "selected",
    label: "selected line",
    visual: false,
    render: () => (
      <DiffView aria-label={name} lines={packageLines} selected={["d4"]} />
    ),
  },
  {
    id: "stat-21",
    label: "21 lines",
    visual: false,
    render: () => <DiffView aria-label="21 lines" lines={statLines(21)} />,
  },
  {
    id: "loading",
    label: "loading",
    visual: false,
    render: () => (
      <DiffView aria-label="Loading diff" status="loading" lines={[]} />
    ),
  },
  {
    id: "no-changes",
    label: "no changes",
    visual: false,
    render: () => (
      <DiffView
        aria-label="No changes"
        lines={identicalLines}
        oldLabel="4.17.21"
        newLabel="4.17.22"
      />
    ),
  },
  {
    id: "error",
    label: "error",
    visual: false,
    render: () => (
      <DiffView
        aria-label="Diff failed"
        status="error"
        lines={[]}
        error={{ message: "Could not load the diff.", onRetry: () => {} }}
      />
    ),
  },
]);
