import {
  useLayoutEffect,
  useState,
  type ComponentProps,
  type CSSProperties,
  type ReactNode,
} from "react";

import { Icon } from "@/components/icon";
import { VerdictPill } from "@/components/verdict-pill";
import { defineStates } from "@/gallery/types";

import { List, ListGroup, ListItem } from "./index";

// mask: the specimen draws verdict and empty-state glyphs with its stand-in sprite; production uses lucide.
// See icon.states.tsx. Only glyph interiors are blanked; boxes, spacing and colors are compared.
const MASK = ["svg.lucide"];
const WIDTHS = [360, 840, 1280];

// Hosts owned by other components, re-drawn with utilities as scaffolding only.
// button (ghost), verdict-pill (glyph variant), empty-state, inline-alert.
const btnBase =
  "inline-flex items-center justify-center gap-2 min-h-control px-pad rounded-control border whitespace-nowrap text-body-medium";
const ghostBtn = `${btnBase} border-transparent bg-transparent text-fg-muted hover:bg-bg-subtle hover:text-fg-default`;
const unavailableBtn = `${btnBase} border-dashed border-border-disabled bg-bg-disabled text-fg-disabled`;
type Verdict = "allowed" | "quarantined" | "blocked";

function Review({ disabled }: { disabled?: boolean }) {
  return (
    <button
      type="button"
      className={disabled ? unavailableBtn : ghostBtn}
      {...(disabled ? { "aria-disabled": true } : {})}
    >
      Allow
    </button>
  );
}

function Glyph({ verdict }: { verdict: Verdict }) {
  return <VerdictPill variant="glyph" verdict={verdict} />;
}

const strong = "font-semibold text-fg-default";

type RowProps = {
  id: string;
  name: string;
  version: string;
  verdict: Verdict;
  word: string;
  reason: string;
  meta: string;
  disabled?: boolean;
  unavailable?: { reason: ReactNode };
} & Omit<ComponentProps<typeof ListItem>, "id" | "meta" | "children">;

function Row({
  name,
  version,
  verdict,
  word,
  reason,
  meta,
  disabled,
  ...rest
}: RowProps) {
  return (
    <ListItem
      leading={<Glyph verdict={verdict} />}
      glyphLabel={word}
      secondary={
        <>
          <b className={strong}>{word}</b> {reason}
        </>
      }
      meta={meta}
      action={<Review disabled={disabled} />}
      {...rest}
    >
      {/* one text node, as in the specimen: two nodes round to 1/64 px separately and shift later glyphs */}
      {`${name} `}
      <span className="text-fg-muted">{version}</span>
    </ListItem>
  );
}

// The specimen forces one row into focus with a class; here row 4 takes real focus on mount.
function FocusOnMount({ id, children }: { id: string; children: ReactNode }) {
  useLayoutEffect(() => {
    document
      .querySelector<HTMLElement>(`[data-slot="list-item"][data-id="${id}"]`)
      ?.focus();
  }, [id]);
  return <>{children}</>;
}

// Skeleton rows appear after 300 ms (G-62); the harness screenshots at ready, so hold ready until they show.
function HoldReady({ ms, children }: { ms: number; children: ReactNode }) {
  useLayoutEffect(() => {
    const w = window as unknown as { __KURRA_READY__?: boolean };
    let stored = w.__KURRA_READY__;
    let released = false;
    Object.defineProperty(w, "__KURRA_READY__", {
      configurable: true,
      get: () => (released ? stored : false),
      set: (v: boolean) => {
        stored = v;
      },
    });
    const t = setTimeout(() => {
      released = true;
    }, ms);
    return () => {
      clearTimeout(t);
      Object.defineProperty(w, "__KURRA_READY__", {
        configurable: true,
        writable: true,
        value: stored,
      });
    };
  }, [ms]);
  return <>{children}</>;
}

function EmptyStand() {
  return (
    <div className="grid justify-items-center gap-2 px-4 py-8 text-center text-body text-fg-muted">
      <span className="text-fg-subtle">
        <Icon name="check" size={48} />
      </span>
      <b className="text-body-strong text-fg-default">
        No quarantined versions
      </b>
      <span>Quarantined versions appear here.</span>
    </div>
  );
}

function Lifecycle() {
  const [status, setStatus] = useState<"ready" | "loading">("ready");
  const [added, setAdded] = useState(0);
  return (
    <div className="grid gap-3">
      <div className="flex gap-2">
        <button
          type="button"
          className={ghostBtn}
          onClick={() => setStatus("loading")}
        >
          Start loading
        </button>
        <button
          type="button"
          className={ghostBtn}
          onClick={() => setStatus("ready")}
        >
          Finish loading
        </button>
        <button
          type="button"
          className={ghostBtn}
          onClick={() => setAdded((n) => n + 1)}
        >
          Add row
        </button>
      </div>
      <List
        aria-label="Quarantined packages"
        {...({ status } as { status: "loading" })}
        skeletonRows={3 + added}
      >
        {queue.slice(0, 3).map((r) => (
          <Row key={r.id} {...r} />
        ))}
        {Array.from({ length: added }, (_, i) => (
          <Row key={`added-${i + 1}`} {...queue[0]} id={`added-${i + 1}`} />
        ))}
      </List>
    </div>
  );
}

const queue = [
  {
    id: "lodash-es",
    name: "lodash-es",
    version: "4.17.22",
    verdict: "quarantined",
    word: "Quarantined",
    reason: "flagged by typosquat heuristic · npmjs",
    meta: "2h ago",
  },
  {
    id: "event-stream",
    name: "event-stream",
    version: "3.3.6",
    verdict: "quarantined",
    word: "Quarantined",
    reason: "new maintainer, install script added · npmjs",
    meta: "5h ago",
  },
  {
    id: "log4j-core",
    name: "log4j-core",
    version: "2.14.1",
    verdict: "blocked",
    word: "Blocked",
    reason: "GHSA-jfh8-c2jp-5v3q critical, fixed in 2.17.1 · maven-central",
    meta: "1d ago",
  },
  {
    id: "library/postgres",
    name: "library/postgres",
    version: "16.4",
    verdict: "allowed",
    word: "Allowed",
    reason: "no advisories found · dockerhub",
    meta: "just now",
  },
] as const satisfies readonly Omit<RowProps, "disabled">[];

export const states = defineStates([
  {
    id: "needs-review",
    label: "Needs review (oldest first): hover, selected, focus rows",
    interaction: "hover",
    widths: WIDTHS,
    mask: MASK,
    // The specimen puts an Allow button inside each selectable row (contract section 8, one trailing
    // action). A button inside role=option is what nested-interactive flags; see the handoff notes.
    axeDisable: ["nested-interactive"],
    render: () => (
      <FocusOnMount id="library/postgres">
        <List
          aria-label="Quarantined packages, 4 items"
          selectionMode="single"
          selected={["event-stream"]}
        >
          {queue.map((r) => (
            <Row
              key={r.id}
              {...r}
              {...(r.id === "log4j-core" ? { "data-visual-target": "" } : {})}
            />
          ))}
        </List>
      </FocusOnMount>
    ),
  },
  {
    id: "narrow",
    label: "narrow: meta joins line 2, action stays",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <List aria-label="Quarantined packages, 2 items">
        <Row
          id="lodash-es"
          name="lodash-es"
          version="4.17.22"
          verdict="quarantined"
          word="Quarantined"
          reason="flagged by typosquat heuristic"
          meta="2h ago"
        />
        <Row
          id="log4j-core"
          name="log4j-core"
          version="2.14.1"
          verdict="blocked"
          word="Blocked"
          reason="GHSA-jfh8-c2jp-5v3q critical"
          meta="1d ago"
        />
      </List>
    ),
  },
  {
    id: "pressed-disabled",
    label: "pressed and disabled",
    interaction: "active",
    // The disabled row is drawn as plain elements; disabled text is exempt from contrast (G-17).
    axeDisable: ["color-contrast"],
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <List aria-label="Recent decisions">
        <Row
          id="requests"
          name="requests"
          version="2.32.3"
          verdict="allowed"
          word="Allowed"
          reason="allowed by Ada Okafor"
          meta="5m ago"
          data-visual-target=""
        />
        <Row
          id="tokio"
          name="tokio"
          version="1.40.0"
          verdict="allowed"
          word="Allowed"
          reason="policy: default"
          meta="1h ago"
          disabled
          unavailable={{ reason: "Requires policies:write" }}
        />
      </List>
    ),
  },
  {
    id: "loading",
    knownSpecDefect: {
      pixels: 6251,
      pixelsByTheme: { light: 5308, dark: 6251 },
      reason:
        "The specimen paints a shimmer gradient over every skeleton bar (.x-data1-sk::after, linear-gradient with --skeleton-shine at opacity .6), against SKL-04 (static fill, no shimmer, G-33) and the skeleton specimen. The real static Skeleton is rendered. The specimen bars are also 10px tall against the 12px Skeleton bar.",
      specSelector: ".x-data1-sk::after",
    },
    label: "loading",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <HoldReady ms={450}>
        <List
          aria-label="Quarantined packages"
          status="loading"
          skeletonRows={3}
          items={[]}
          renderItem={() => null}
        />
      </HoldReady>
    ),
  },
  {
    id: "empty",
    label: "empty",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <List aria-label="Quarantined packages, 0 items" empty={<EmptyStand />}>
        {null}
      </List>
    ),
  },
  // States below have no specimen cell: gallery and browser cases only.
  {
    id: "wide-plain",
    label: "plain list, wide container",
    visual: false,
    render: () => (
      <List aria-label="Quarantined packages, 3 items">
        {queue.slice(0, 3).map((r) => (
          <Row key={r.id} {...r} />
        ))}
      </List>
    ),
  },
  {
    id: "truncation",
    label: "truncation",
    visual: false,
    render: () => (
      <List aria-label="Recent decisions">
        <ListItem
          id="long"
          secondary="a second line that is far too long to fit on one line at this width, so it ends with an ellipsis"
        >
          a-very-long-package-name-that-cannot-fit-on-one-line{" "}
          <span className="text-fg-muted">1.2.3-beta.4</span>
        </ListItem>
      </List>
    ),
  },
  {
    id: "single-line-action",
    label: "single-line with action",
    visual: false,
    render: () => (
      <List aria-label="Recent decisions" variant="single-line">
        <ListItem id="a" meta="2h ago" action={<Review />}>
          lodash-es 4.17.22
        </ListItem>
      </List>
    ),
  },
  {
    id: "densities",
    label: "single-line then two-line rows",
    visual: false,
    render: () => (
      <>
        <List aria-label="Single-line rows" variant="single-line">
          <ListItem id="a">lodash-es 4.17.22</ListItem>
        </List>
        <List aria-label="Two-line rows">
          <ListItem id="b" secondary="second line">
            event-stream 3.3.6
          </ListItem>
        </List>
      </>
    ),
  },
  {
    id: "virtualized",
    label: "virtualized, 1000 items",
    visual: false,
    render: () => (
      <List
        aria-label="Versions, 1000 items"
        selectionMode="single"
        variant="single-line"
        virtualize={{ overscan: 4 }}
        style={{ "--x-list-max-h": "288px" } as CSSProperties}
        items={Array.from({ length: 1000 }, (_, i) => ({ id: `v${i}` }))}
        renderItem={(item) => <ListItem id={item.id}>{item.id}</ListItem>}
      />
    ),
  },
  {
    id: "lifecycle",
    label: "loading, ready and live insert",
    visual: false,
    render: () => <Lifecycle />,
  },
  {
    id: "facts",
    label: "second line with facts",
    visual: false,
    render: () => (
      <List aria-label="Quarantined packages, 1 item">
        <ListItem
          id="f"
          secondary={[
            <b key="w" className={strong}>
              Quarantined
            </b>,
            "flagged by typosquat heuristic",
            "npmjs",
          ]}
        >
          lodash-es 4.17.22
        </ListItem>
      </List>
    ),
  },
  {
    id: "single-line",
    label: "single-line variant",
    visual: false,
    render: () => (
      <List aria-label="Recent decisions" variant="single-line">
        <ListItem id="a" meta="2h ago">
          lodash-es 4.17.22
        </ListItem>
        <ListItem id="b" meta="5h ago">
          event-stream 3.3.6
        </ListItem>
      </List>
    ),
  },
  {
    id: "grouped",
    label: "grouped",
    visual: false,
    render: () => (
      <List aria-label="Versions by ecosystem">
        <ListGroup label="npm">
          <ListItem id="g1">lodash-es 4.17.22</ListItem>
          <ListItem id="g2">event-stream 3.3.6</ListItem>
        </ListGroup>
        <ListGroup label="Maven">
          <ListItem id="g3">log4j-core 2.14.1</ListItem>
        </ListGroup>
      </List>
    ),
  },
  {
    id: "error",
    label: "error",
    visual: false,
    render: () => (
      <List
        aria-label="Quarantined packages"
        status="error"
        error={{
          message: "Could not load quarantined versions.",
          onRetry: () => {},
        }}
        items={[]}
        renderItem={() => null}
      />
    ),
  },
]);
