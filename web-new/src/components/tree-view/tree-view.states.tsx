import { useEffect, useState, type ReactNode } from "react";

import { defineStates } from "@/gallery/types";

import { Tree, TreeItem, type TreeNode } from "./index";
import { TreeTimingContext } from "./tree-view.timing";

// mask: chevrons, spinner and verdict glyphs are the specimen's hand-drawn stand-ins; production uses lucide.
const MASK = ["svg.lucide"];
const WIDTHS = [360, 840, 1280];

// The panel is a host owned by another component (panel); re-drawn with utilities as scaffolding.
const panel =
  "w-full min-w-0 rounded-panel border border-border-default bg-bg-surface p-2 text-fg-default";
const Panel = ({ children }: { children: ReactNode }) => (
  <div className={panel}>{children}</div>
);

const allowed = { kind: "verdict", verdict: "allowed" } as const;
const quarantined = { kind: "verdict", verdict: "quarantined" } as const;
const blocked = { kind: "verdict", verdict: "blocked" } as const;
const tenants = (count: number) =>
  ({
    kind: "count",
    count,
    unit: { one: "tenant", other: "tenants" },
  }) as const;
const upstreams = (count: number) =>
  ({
    kind: "count",
    count,
    unit: { one: "upstream", other: "upstreams" },
  }) as const;

const leaf = (
  label: string,
  version: string,
  trailing: TreeNode["trailing"] = allowed,
): TreeNode => ({ id: `${label}@${version}`, label, version, trailing });

export const expressNodes: readonly TreeNode[] = [
  {
    id: "express",
    label: "express",
    version: "4.19.2",
    trailing: allowed,
    children: [
      {
        id: "accepts",
        label: "accepts",
        version: "1.3.8",
        trailing: allowed,
        children: [
          {
            id: "mime-types",
            label: "mime-types",
            version: "2.1.35",
            trailing: allowed,
            children: [leaf("mime-db", "1.52.0")],
          },
          leaf("negotiator", "0.6.3"),
        ],
      },
      {
        id: "body-parser",
        label: "body-parser",
        version: "1.20.2",
        trailing: allowed,
        hasChildren: true,
      },
      {
        id: "debug",
        label: "debug",
        version: "2.6.9",
        trailing: quarantined,
        children: [leaf("ms", "2.0.0")],
      },
      leaf("qs", "6.11.0", blocked),
    ],
  },
];

export const orgNodes: readonly TreeNode[] = [
  {
    id: "acme-corp",
    label: "acme-corp",
    trailing: tenants(4),
    children: [
      { id: "platform-team", label: "platform-team", trailing: upstreams(6) },
      { id: "payments", label: "payments", trailing: upstreams(3) },
      { id: "data-eng", label: "data-eng", trailing: upstreams(5) },
      {
        id: "legacy-mirror",
        label: "legacy-mirror",
        trailing: upstreams(2),
        unavailable: { reason: "Requires tenants:read" },
      },
    ],
  },
];

function chain(): readonly TreeNode[] {
  const names: [string, string][] = [
    ["webpack", "5.91.0"],
    ["terser-webpack-plugin", "5.3.10"],
    ["jest-worker", "27.5.1"],
    ["supports-color", "8.1.1"],
    ["has-flag", "4.0.0"],
    ["color-convert", "2.0.1"],
    ["color-name", "1.1.4"],
    ["simple-swizzle", "0.2.2"],
    ["is-arrayish", "0.3.2"],
  ];
  let node: TreeNode | undefined;
  for (let i = names.length - 1; i >= 0; i--) {
    const [label, version] = names[i]!;
    const trailing =
      label === "color-convert"
        ? allowed
        : label === "is-arrayish"
          ? quarantined
          : undefined;
    node = {
      id: label,
      label,
      version,
      ...(trailing ? { trailing } : {}),
      ...(node ? { children: [node] } : {}),
    };
  }
  return node ? [node] : [];
}
export const chainNodes = chain();
export const chainExpanded = chainNodes.length
  ? [
      "webpack",
      "terser-webpack-plugin",
      "jest-worker",
      "supports-color",
      "has-flag",
      "color-convert",
      "color-name",
      "simple-swizzle",
    ]
  : [];

export function manyNodes(count: number): readonly TreeNode[] {
  return [
    {
      id: "root",
      label: "monorepo",
      trailing: upstreams(count),
      children: Array.from({ length: count }, (_, i) => ({
        id: `pkg-${i}`,
        label: `package-${i}`,
        version: `1.${i}.0`,
        trailing: allowed,
      })),
    },
  ];
}

const LAZY = [
  leaf("bytes", "3.1.2"),
  leaf("content-type", "1.0.5"),
  leaf("raw-body", "2.5.2"),
];

function withChildren(
  nodes: readonly TreeNode[],
  id: string,
  patch: Partial<TreeNode>,
): TreeNode[] {
  return nodes.map((n) =>
    n.id === id
      ? ({ ...n, ...patch } as TreeNode)
      : n.children
        ? ({ ...n, children: withChildren(n.children, id, patch) } as TreeNode)
        : n,
  );
}

// The dependency tree with a details panel beside or below it (the consumer layout of part 9).
function Dependencies() {
  const [nodes, setNodes] = useState<readonly TreeNode[]>(expressNodes);
  const [selected, setSelected] = useState<readonly string[]>(["debug"]);
  const load = ({ id }: { id: string }) => {
    setNodes((n) => withChildren(n, id, { childrenStatus: "loading" }));
    setTimeout(() => {
      setNodes((n) =>
        withChildren(n, id, {
          children: LAZY,
          childCount: LAZY.length,
          childrenStatus: "ready",
        }),
      );
    }, 1200);
  };
  return (
    <div className="grid w-full gap-4 @cq-md/vp:grid-cols-[minmax(0,1fr)_320px]">
      <Panel>
        <Tree
          aria-label="Dependencies of express 4.19.2"
          nodes={nodes}
          defaultExpanded={["express", "debug"]}
          selected={selected}
          onSelectedChange={setSelected}
          onLoadChildren={load}
        />
      </Panel>
      <aside
        aria-label="Selected component details"
        className="grid min-w-0 gap-3 rounded-panel border border-border-default bg-bg-surface p-4"
      >
        <h4 className="text-mono">{selected[0] ?? "None"}</h4>
      </aside>
    </div>
  );
}

function PagedLazy() {
  const [count, setCount] = useState(0);
  const [log, setLog] = useState<string[]>([]);
  const nodes: TreeNode[] = [
    {
      id: "big",
      label: "big-monorepo",
      trailing: upstreams(250),
      hasChildren: true,
      childCount: 250,
      ...(count > 0
        ? {
            children: Array.from({ length: count }, (_, i) => ({
              id: `c${i}`,
              label: `child-${i}`,
            })),
          }
        : {}),
    },
  ];
  useEffect(() => {
    document.body.dataset.requests = log.join(",");
  }, [log]);
  return (
    <Panel>
      <Tree
        aria-label="Paged children"
        nodes={nodes}
        defaultExpanded={["big"]}
        onLoadChildren={({ offset }) => {
          setLog((l) => [...l, String(offset)]);
          setTimeout(() => setCount(Math.min(offset + 100, 250)), 50);
        }}
      />
    </Panel>
  );
}

export const states = defineStates([
  {
    id: "default",
    label: "default",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Panel>
        <Tree aria-label="Default row">
          <TreeItem
            id="negotiator"
            label="negotiator"
            version="0.6.3"
            trailing={allowed}
          />
        </Tree>
      </Panel>
    ),
  },
  {
    id: "hover",
    label: "hover",
    interaction: "hover",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Panel>
        <Tree aria-label="Hover row">
          <TreeItem
            id="negotiator"
            label="negotiator"
            version="0.6.3"
            trailing={allowed}
            data-visual-target
          />
        </Tree>
      </Panel>
    ),
  },
  {
    id: "focus-visible",
    label: "focus-visible",
    interaction: "focus-visible",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Panel>
        <Tree aria-label="Focus row">
          <TreeItem
            id="negotiator"
            label="negotiator"
            version="0.6.3"
            trailing={allowed}
            data-visual-target
          />
        </Tree>
      </Panel>
    ),
  },
  {
    id: "selected",
    label: "selected",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Panel>
        <Tree
          aria-label="Selected row"
          defaultSelected={["negotiator"]}
          nodes={[
            {
              id: "negotiator",
              label: "negotiator",
              version: "0.6.3",
              trailing: allowed,
            },
          ]}
        />
      </Panel>
    ),
  },
  {
    id: "collapsed",
    label: "collapsed",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Panel>
        <Tree
          aria-label="Collapsed parent"
          nodes={[
            {
              id: "accepts",
              label: "accepts",
              version: "1.3.8",
              trailing: allowed,
              children: [
                leaf("mime-types", "2.1.35"),
                leaf("negotiator", "0.6.3"),
              ],
            },
          ]}
        />
      </Panel>
    ),
  },
  {
    id: "expanded",
    label: "expanded",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Panel>
        <Tree
          aria-label="Expanded parent"
          defaultExpanded={["accepts"]}
          nodes={[
            {
              id: "accepts",
              label: "accepts",
              version: "1.3.8",
              trailing: allowed,
              children: [
                leaf("mime-types", "2.1.35"),
                leaf("negotiator", "0.6.3"),
              ],
            },
          ]}
        />
      </Panel>
    ),
  },
  {
    id: "disabled",
    label: "disabled",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Panel>
        <Tree
          aria-label="Disabled row"
          nodes={[
            {
              id: "legacy-mirror",
              label: "legacy-mirror",
              trailing: upstreams(2),
              unavailable: { reason: "Requires tenants:read" },
            },
          ]}
        />
      </Panel>
    ),
  },
  {
    id: "loading",
    knownSpecDefect: {
      pixels: 2756,
      pixelsByTheme: { light: 2558, dark: 2756 },
      reason:
        "The specimen skeleton bar (.x-tv-bar) animates a shimmer gradient (linear-gradient with --skeleton-shine, 1400ms), against SKL-04 (static fill, no shimmer, G-33) and contracts-k5, which says tree-view never ships its own shimmer. The real static Skeleton is rendered.",
      specSelector: ".x-tv-bar",
    },
    label: "loading (lazy branch)",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      // The 300ms delay (G-62) is proved in Vitest and a browser case; here it is 0 so the capture sees the skeleton.
      <TreeTimingContext value={{ delay: 0, min: 500 }}>
        <Panel>
          <Tree aria-label="Loading branch" defaultExpanded={["body-parser"]}>
            <TreeItem
              id="body-parser"
              label="body-parser"
              version="1.20.2"
              trailing={allowed}
              hasChildren
              childrenStatus="loading"
            />
          </Tree>
        </Panel>
      </TreeTimingContext>
    ),
  },
  {
    id: "verdicts",
    label: "verdicts, one per row",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Panel>
        <Tree
          aria-label="Decision rows"
          nodes={[
            leaf("express", "4.19.2"),
            leaf("debug", "2.6.9", quarantined),
            leaf("qs", "6.11.0", blocked),
          ]}
        />
      </Panel>
    ),
  },
  {
    id: "count-and-none",
    label: "count trailing, none trailing",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Panel>
        <Tree
          aria-label="Count and no trailing item"
          nodes={[
            { id: "acme-corp", label: "acme-corp", trailing: tenants(4) },
            { id: "platform-team", label: "platform-team" },
          ]}
        />
      </Panel>
    ),
  },
  // The states below have no specimen .state cell (visual: false); browser cases open them by id.
  {
    id: "use-case-dependencies",
    label: "use case 1, dependencies",
    visual: false,
    widths: [360, 840, 1280],
    render: () => <Dependencies />,
  },
  {
    id: "use-case-organization",
    label: "use case 2, Organization and Tenants",
    visual: false,
    widths: WIDTHS,
    render: () => (
      <div className="grid w-full gap-4 @cq-md/vp:grid-cols-2">
        <Panel>
          <Tree
            aria-label="Organization acme-corp and its Tenants"
            density="comfortable"
            defaultExpanded={["acme-corp"]}
            nodes={orgNodes}
          />
        </Panel>
        <Panel>
          <Tree
            aria-label="Organization acme-corp and its Tenants, compact"
            density="compact"
            defaultExpanded={["acme-corp"]}
            nodes={orgNodes}
          />
        </Panel>
      </div>
    ),
  },
  {
    id: "depth",
    label: "depth 6 and beyond",
    visual: false,
    widths: WIDTHS,
    render: () => (
      <Panel>
        <Tree
          aria-label="Dependency chain of webpack 5.91.0, nine levels deep"
          defaultExpanded={chainExpanded}
          nodes={chainNodes}
        />
      </Panel>
    ),
  },
  {
    id: "compact",
    label: "compact density",
    visual: false,
    density: "compact",
    render: () => (
      <Panel>
        <Tree
          aria-label="Compact"
          density="compact"
          defaultExpanded={["express"]}
          nodes={expressNodes}
        />
      </Panel>
    ),
  },
  {
    id: "long-labels",
    label: "long labels",
    visual: false,
    widths: [360, 840],
    render: () => (
      <Panel>
        <Tree
          aria-label="Long labels"
          nodes={[
            leaf(
              "a-very-long-package-name-that-keeps-going-and-going-and-going-and-going-until-it-wraps-twice-and-then-gets-cut-" +
                "and-keeps-going-and-going-and-going-and-going-and-going-and-going-and-going-and-going-and-going-and-going-and-going",
              "10.20.30-beta.1+build.5678",
            ),
            leaf("short", "1.0.0"),
          ]}
        />
      </Panel>
    ),
  },
  {
    id: "error",
    label: "error loading",
    visual: false,
    render: () => (
      <Panel>
        <Tree
          aria-label="Error"
          defaultExpanded={["body-parser"]}
          nodes={[
            {
              id: "body-parser",
              label: "body-parser",
              version: "1.20.2",
              hasChildren: true,
              childrenStatus: "error",
              childrenError: {
                message: "Could not load dependencies.",
                onRetry: () => undefined,
              },
            },
          ]}
        />
      </Panel>
    ),
  },
  {
    id: "virtualized",
    label: "virtualized, 600 rows",
    visual: false,
    render: () => (
      <Panel>
        <Tree
          aria-label="Virtualized"
          defaultExpanded={["root"]}
          nodes={manyNodes(600)}
        />
      </Panel>
    ),
  },
  {
    id: "paged",
    label: "paged lazy children",
    visual: false,
    render: () => <PagedLazy />,
  },
  {
    id: "read-only",
    label: "read only",
    visual: false,
    render: () => (
      <Panel>
        <Tree
          aria-label="Read only"
          selectionMode="none"
          defaultExpanded={["accepts"]}
          nodes={[
            {
              id: "accepts",
              label: "accepts",
              version: "1.3.8",
              trailing: allowed,
              children: [leaf("negotiator", "0.6.3")],
            },
          ]}
        />
      </Panel>
    ),
  },
  {
    id: "clip-ancestor",
    label: "focus ring in a clipping ancestor",
    visual: false,
    render: () => (
      <div className="overflow-hidden rounded-panel">
        <Tree aria-label="Clipped" nodes={[leaf("express", "4.19.2")]} />
      </div>
    ),
  },
]);
