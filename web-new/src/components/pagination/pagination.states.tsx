import { useEffect, useRef, useState, type ReactNode } from "react";

import { Button } from "@/components/button";
import { Icon } from "@/components/icon";
import { VerdictPill } from "@/components/verdict-pill";
import { defineStates } from "@/gallery/types";

import { Pagination, type PaginationProps } from "./index";

// mask: the specimen draws chevron and verdict glyphs with its stand-in sprite; production uses lucide.
const MASK = ["svg.lucide"];
const WIDTHS = [840, 1280];

// Scaffolding owned by table and inline-alert: the panel, three rows and the error alert.
function Row({ name, children }: { name: string; children: ReactNode }) {
  return (
    <div className="flex h-9 min-w-0 items-center gap-3 border-b border-border-default text-body">
      <span className="min-w-0 flex-1 truncate font-mono">{name}</span>
      {children}
    </div>
  );
}

function Panel({ children }: { children: ReactNode }) {
  return (
    <div className="w-full min-w-0 rounded-panel border border-border-default bg-bg-surface">
      <div className="px-3">
        <Row name="lodash-es 4.17.22">
          <VerdictPill verdict="allowed" />
        </Row>
        <Row name="requests 2.32.9">
          <VerdictPill verdict="quarantined" reason={null} />
        </Row>
        <Row name="left-pad 1.3.0">
          <VerdictPill verdict="blocked" reason={null} />
        </Row>
      </div>
      {children}
    </div>
  );
}

function Alert() {
  return (
    <div
      role="alert"
      className="flex items-center gap-2 border-t border-border-default bg-verdict-block-bg px-3 py-2 text-small text-verdict-block"
    >
      <Icon name="error" size={16} />
      Couldn&apos;t load the next page. Try again.
      <Button className="ml-auto min-w-0">Try again</Button>
    </div>
  );
}

const base = {
  cursor: "c50",
  previous: { cursor: null },
  next: { cursor: "c100" },
  pageSize: 50 as const,
  range: { from: 51, to: 100 },
  total: 1204,
  resultsTarget: "results",
  onCursorChange: () => {},
  onPageSizeChange: () => {},
} satisfies PaginationProps;

// Marks the button the harness drives (hover, focus-visible); the specimen forces these with classes.
function Target({
  which,
  children,
}: {
  which: "previous" | "next";
  children: ReactNode;
}) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    ref.current
      ?.querySelector(`[data-slot="pagination-${which}"] button`)
      ?.setAttribute("data-visual-target", "");
  }, [which]);
  return (
    <div ref={ref} className="w-full">
      {children}
    </div>
  );
}

// The 300 ms spinner delay hides the spinner right after mount: hold the ready flag until it shows.
function Settled({ children }: { children: ReactNode }) {
  useEffect(() => {
    const w = window as { __KURRA_READY__?: boolean };
    const original = Object.getOwnPropertyDescriptor(w, "__KURRA_READY__");
    let wanted = w.__KURRA_READY__ === true;
    let elapsed = false;
    Object.defineProperty(w, "__KURRA_READY__", {
      configurable: true,
      get: () => (wanted && elapsed ? true : undefined),
      set: (v: boolean) => {
        wanted = v;
      },
    });
    const timer = setTimeout(() => {
      elapsed = true;
    }, 400);
    return () => {
      clearTimeout(timer);
      delete (w as Record<string, unknown>)["__KURRA_READY__"];
      if (original) Object.defineProperty(w, "__KURRA_READY__", original);
    };
  }, []);
  return (
    <>
      <style>{`[data-slot="spinner"] > svg { animation: none !important; }`}</style>
      {children}
    </>
  );
}

// Clicks Next once so the spinner sits in the clicked button, as in the specimen.
function LoadingDemo() {
  const [status, setStatus] = useState<"ready" | "loading">("ready");
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    ref.current
      ?.querySelector<HTMLElement>('[data-slot="pagination-next"] button')
      ?.click();
  }, []);
  return (
    <Settled>
      <div ref={ref} className="w-full">
        <Panel>
          <Pagination
            {...base}
            status={status}
            onCursorChange={() => setStatus("loading")}
          />
        </Panel>
      </div>
    </Settled>
  );
}

// Behavior demos with no specimen cell: a consumer that owns the status, and a drawer-style scroller.
function Live() {
  const [status, setStatus] = useState<"ready" | "loading" | "error">("ready");
  return (
    <div className="grid w-full gap-2">
      <h2 id="results" tabIndex={-1} className="text-body-strong">
        Results
      </h2>
      <Panel>
        <Pagination
          {...base}
          status={status}
          error={status === "error" ? <Alert /> : undefined}
          onCursorChange={() => setStatus("loading")}
        />
      </Panel>
      <div className="flex gap-2">
        <Button data-probe="settle" onClick={() => setStatus("ready")}>
          Settle
        </Button>
        <Button data-probe="fail" onClick={() => setStatus("error")}>
          Fail
        </Button>
      </div>
    </div>
  );
}

function StickyDemo() {
  return (
    <div
      data-probe="scroller"
      className="h-[240px] w-full overflow-auto rounded-panel border border-border-default bg-bg-surface"
    >
      <div className="h-[600px] px-3 text-body">Rows</div>
      <Pagination {...base} sticky />
    </div>
  );
}

const cell = (props: Partial<PaginationProps>, error?: ReactNode) => (
  <Panel>
    {error}
    <Pagination {...base} {...props} />
  </Panel>
);

const STATE = { mask: MASK, widths: WIDTHS };

export const states = defineStates([
  {
    id: "reflow",
    label: "reflow: one row at 480 container width and up, two rows below",
    visual: false,
    render: () => cell({}),
  },
  {
    id: "first-page",
    label: "first page (Previous aria-disabled)",
    ...STATE,
    render: () =>
      cell({
        previous: null,
        range: { from: 1, to: 50 },
      }),
  },
  {
    id: "middle-page",
    label: "middle page",
    ...STATE,
    render: () => cell({}),
  },
  {
    id: "hover-next",
    label: "hover on Next",
    ...STATE,
    interaction: "hover",
    render: () => <Target which="next">{cell({})}</Target>,
  },
  {
    id: "focus-visible-previous",
    label: "focus-visible on Previous",
    ...STATE,
    interaction: "focus-visible",
    render: () => <Target which="previous">{cell({})}</Target>,
  },
  {
    id: "last-page",
    label: "last page (Next aria-disabled)",
    ...STATE,
    render: () => cell({ next: null, range: { from: 1201, to: 1204 } }),
  },
  {
    id: "loading",
    label: "loading (rows kept, buttons aria-disabled)",
    ...STATE,
    render: () => <LoadingDemo />,
  },
  {
    id: "without-total",
    label: "without exact total",
    ...STATE,
    render: () => cell({ total: undefined }),
  },
  {
    id: "error",
    label: "error",
    ...STATE,
    render: () => (
      <Panel>
        <Pagination {...base} status="error" error={<Alert />} />
      </Panel>
    ),
  },
  {
    id: "live",
    label: "live",
    visual: false,
    render: () => <Live />,
  },
  {
    id: "sticky",
    label: "sticky",
    visual: false,
    render: () => <StickyDemo />,
  },
]);
