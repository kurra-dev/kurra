import {
  useEffect,
  useRef,
  useState,
  type CSSProperties,
  type ReactNode,
} from "react";

import { defineStates } from "@/gallery/types";

import { Button } from "../button";
import { IconButton } from "../icon-button";
import { Icon } from "../icon";
import { ToastName, ToastRegionView } from "./toast";
import { Live } from "./toast.demo";
import { createToastStore, type ToastStore } from "./toast.store";

// The frame, the page bars, the scrim, the dialog and the safe-area band are owned by other components or by
// the specimen page and are re-drawn here with utilities as scaffolding. The toast items and the region are real.
// mask: the specimen draws glyphs with its stand-in sprite; production uses lucide.
const MASK = [":not(.invisible) > svg.lucide"];
const WIDTHS = [360, 840, 1280];

const approved = (
  <>
    Approved <ToastName>lodash-es 4.17.22</ToastName>
  </>
);
const blocked = (
  <>
    Blocked <ToastName>event-stream 3.3.6</ToastName>
  </>
);
const copied = (
  <>
    Copied token prefix <ToastName>kt_3f9a</ToastName>
  </>
);
const undo = { label: "Undo", onSelect: () => undefined };

// Timers are held by the pointer reason so a capture never sees a toast leave.
function frozen(fill: (store: ToastStore) => void): ToastStore {
  const store = createToastStore();
  store.pause("pointer");
  fill(store);
  return store;
}

const plain = () =>
  frozen((s) => {
    s.add({ message: approved });
    s.add({ message: blocked, action: undo });
    s.add({ message: copied, tone: "info" });
  });

const failure = () =>
  frozen((s) => {
    s.add({ message: blocked, action: undo });
    s.add({
      tone: "error",
      message:
        "Could not refresh the Activity feed. Showing the last loaded data.",
    });
  });

/** Stack in normal flow, centered in the cell (the specimen's `.x-feedback-stack`). */
function Stack({ store, mark }: { store: ToastStore; mark?: boolean }) {
  const host = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!mark || !host.current) return;
    const el = host.current;
    const find = () => {
      for (const b of el.querySelectorAll<HTMLElement>(
        '[data-slot="toast-item"] button',
      )) {
        if (b.textContent === "Undo") b.setAttribute("data-visual-target", "");
      }
    };
    find();
    const observer = new MutationObserver(find);
    observer.observe(el, { childList: true, subtree: true });
    return () => observer.disconnect();
  }, [mark]);
  return (
    <div ref={host} className="w-full">
      <ToastRegionView
        store={store}
        container={null}
        className="static! grid w-full max-w-none justify-items-center gap-3"
      />
    </div>
  );
}

const bar = "h-3 w-full rounded-sm bg-bg-subtle";
function PageBars() {
  return (
    <div
      aria-hidden="true"
      className="absolute inset-0 grid content-start gap-2 p-4"
    >
      <div className="h-5 w-[40%] rounded-sm bg-bg-inset" />
      {[0, 1, 2, 3, 4, 5].map((n) => (
        <div
          key={n}
          className="flex h-9 items-center gap-3 border-b border-border-default px-2"
        >
          <div className="h-3 w-6 flex-none rounded-sm bg-bg-subtle" />
          <div className={`${bar} flex-1`} />
          <div className={`${bar} max-w-[60px] flex-1`} />
        </div>
      ))}
    </div>
  );
}

function Frame({
  store,
  width,
  height,
  safe,
  children,
}: {
  store: ToastStore;
  width?: number;
  height: number;
  safe?: number;
  children?: ReactNode;
}) {
  const [el, setEl] = useState<HTMLDivElement | null>(null);
  const style = {
    width: width ?? "100%",
    height,
    ...(safe ? { "--safe-b": `${safe}px` } : {}),
  } as CSSProperties;
  return (
    <div
      ref={setEl}
      style={style}
      className="relative max-w-full min-w-0 overflow-hidden rounded-panel border border-border-default bg-bg-canvas @container/vp"
    >
      <PageBars />
      {children}
      {el ? <ToastRegionView store={store} container={el} /> : null}
      {safe ? (
        <div
          style={{ height: safe }}
          className="absolute inset-x-0 bottom-0 z-tooltip box-border grid place-items-center border-0 border-t border-dashed border-border-strong bg-bg-subtle font-mono text-[10px]/[1] font-medium text-fg-subtle"
        >
          safe area
        </div>
      ) : null}
    </div>
  );
}

// The specimen page's own `select.k-input` chevron (a composite rule that leaks onto every specimen).
const chevron: CSSProperties = {
  appearance: "none",
  paddingRight: "var(--space-8)",
  backgroundImage:
    "linear-gradient(45deg,transparent 50%,var(--fg-muted) 50%),linear-gradient(135deg,var(--fg-muted) 50%,transparent 50%)",
  backgroundPosition: "calc(100% - 18px) 50%,calc(100% - 13px) 50%",
  backgroundSize: "5px 5px,5px 5px",
  backgroundRepeat: "no-repeat",
};

const field = "grid gap-1 text-body-strong text-fg-default";
const input =
  "box-border min-h-control w-full rounded-control border border-border-strong bg-bg-surface px-pad text-input text-fg-default";

function DialogScaffold() {
  return (
    <>
      <div className="absolute inset-0 bg-scrim" />
      <div
        role="dialog"
        aria-modal="true"
        aria-label="Add upstream"
        style={{ top: "42%" }}
        className="absolute left-1/2 flex max-h-[calc(100%-2*var(--space-8))] w-[min(var(--dialog-md),calc(100%-2*var(--space-4)))] -translate-x-1/2 -translate-y-1/2 flex-col rounded-dialog border border-border-default bg-bg-raised text-fg-default shadow-dialog"
      >
        <div className="flex min-h-14 items-start gap-3 px-6 py-4">
          <div className="min-w-0 flex-1">
            <p className="m-0 text-sub text-fg-default">Add upstream</p>
            <p className="m-0 mt-1 flex flex-wrap items-center gap-2 text-small text-fg-muted">
              <span className="inline-flex h-5 items-center gap-1 rounded-control border border-border-default bg-bg-surface px-[6px] text-small whitespace-nowrap text-fg-muted">
                Tenant platform-team
              </span>
            </p>
          </div>
          <IconButton aria-label="Close">
            <Icon name="close" size={16} />
          </IconButton>
        </div>
        <div className="grid min-h-0 flex-1 content-start gap-4 overflow-auto px-6 pb-6 text-body">
          <div className="grid grid-cols-2 gap-3 @max-cq-sm/vp:grid-cols-1">
            <label className={field}>
              Name
              <input className={input} defaultValue="npmjs" readOnly />
            </label>
            <label className={field}>
              Ecosystem
              <select style={chevron} className={input} defaultValue="npm">
                <option>npm</option>
                <option>PyPI</option>
                <option>Maven</option>
              </select>
            </label>
          </div>
          <label className={field}>
            URL
            <input
              className={input}
              defaultValue="https://registry.npmjs.org"
              readOnly
            />
          </label>
          <label className={field}>
            Credential
            <select
              style={chevron}
              className={input}
              defaultValue="npmjs-readonly"
            >
              <option>npmjs-readonly</option>
            </select>
          </label>
        </div>
        <div className="flex min-h-16 items-center justify-end gap-2 border-t border-border-default px-6 py-4">
          <Button>Cancel</Button>
          <Button variant="primary">Add upstream</Button>
        </div>
      </div>
    </>
  );
}

function Stacked() {
  const [store] = useState(() =>
    frozen((s) => {
      s.add({ message: approved });
      s.add({ message: blocked, action: undo });
      s.add({ message: copied, tone: "info" });
      s.add({ message: "Restored event-stream 3.3.6" });
    }),
  );
  return <Frame store={store} height={300} />;
}

function Phone() {
  const [store] = useState(() =>
    frozen((s) => {
      s.add({ message: blocked, action: undo });
      s.add({ message: copied, tone: "info" });
    }),
  );
  return <Frame store={store} width={360} height={420} safe={24} />;
}

function AboveDialog() {
  const [store] = useState(() =>
    frozen((s) =>
      s.add({
        message: (
          <>
            Added upstream <ToastName>npmjs</ToastName>
          </>
        ),
      }),
    ),
  );
  return (
    <Frame store={store} width={640} height={420}>
      <DialogScaffold />
    </Frame>
  );
}

function Plain() {
  const [store] = useState(plain);
  return <Stack store={store} />;
}

function Failure() {
  const [store] = useState(failure);
  return <Stack store={store} mark />;
}

export const states = defineStates([
  {
    id: "live",
    label: "live host for browser cases",
    render: () => <Live />,
    visual: false,
  },
  {
    id: "plain-success-info",
    label: "success (5 s), success with Undo (10 s), info (5 s)",
    render: () => <Plain />,
    widths: WIDTHS,
    mask: MASK,
  },
  {
    id: "undo-focused-error",
    label: "Undo focused (timer paused), error (no timer, Dismiss)",
    render: () => <Failure />,
    interaction: "focus-visible",
    widths: WIDTHS,
    mask: MASK,
  },
  {
    id: "stack-of-3",
    label: "stack of 3, bottom-left, 4th queued (auto: full width under 480)",
    render: () => <Stacked />,
    widths: WIDTHS,
    mask: MASK,
  },
  {
    id: "phone",
    label: "phone 360 x 420: above the safe area",
    render: () => <Phone />,
    widths: WIDTHS,
    mask: MASK,
  },
  {
    id: "above-dialog",
    label: "above a dialog: toast layer above scrim",
    render: () => <AboveDialog />,
    widths: WIDTHS,
    mask: MASK,
  },
]);
