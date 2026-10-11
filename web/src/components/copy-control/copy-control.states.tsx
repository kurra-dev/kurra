import {
  useEffect,
  useRef,
  useState,
  type ComponentProps,
  type ReactNode,
} from "react";

import { TooltipProvider, suppressTooltipFocus } from "@/components/tooltip";
import { defineStates } from "@/gallery/types";
import { EMPTY_VALUE } from "@/hooks";
import { cn } from "@/lib/utils";

import { CopyControl, SecretCopyScope } from "./index";

// mask: the specimen draws glyphs with its stand-in sprite; production uses lucide (see icon.states.tsx).
const MASK = ["svg.lucide"];
const WIDTHS = [360, 840, 1280];

const DIGEST =
  "sha256:9f2c41e8a0b7d3c55a1f6e2b9d40c7718ab3e5f2d6c09b4a17e83f0c2d95e41a";
const SHORT = "sha256:9f2c41…e41a";
const COMMAND = "npm config set registry https://kurra.example/npm/";

// Scaffolding for the specimen's host rows and cells (.x-cpy-line, .x-cpy-val, .x-cpy-tip, panels).
const line =
  "flex min-h-8 min-w-0 max-w-full items-center pointer-coarse:min-h-row";
const valClass =
  "min-w-0 overflow-hidden text-ellipsis whitespace-nowrap text-mono text-fg-default";
const tipClass =
  "ms-2 whitespace-nowrap rounded-sm bg-tooltip-bg px-2 py-[2px] text-small text-tooltip-fg";
const panel =
  "grid w-full min-w-0 gap-1 rounded-panel border border-border-default bg-bg-surface p-3";
const dt =
  "m-0 flex min-h-row min-w-0 items-center px-3 text-small text-fg-muted";
const dd = "m-0 flex min-h-row min-w-0 items-center px-3";

const Val = ({ className, ...rest }: ComponentProps<"span">) => (
  <span className={cn(valClass, className)} {...rest} />
);

// Scaffolding: the states are driven through the real click, with the clipboard stubbed, the 1.6 s and 8 s
// timers held long enough for the screenshot, and the platform pinned to a non-Apple one (the specimen says Ctrl C).
function Drive({
  mode,
  children,
}: {
  mode: "copied" | "failed";
  children: ReactNode;
}) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const realSetTimeout = window.setTimeout;
    const clipboard = Object.getOwnPropertyDescriptor(navigator, "clipboard");
    const exec = document.execCommand;
    window.setTimeout = ((fn: TimerHandler, ms?: number, ...args: unknown[]) =>
      realSetTimeout(
        fn,
        ms === 1600 || ms === 8000 ? 3_600_000 : ms,
        ...args,
      )) as typeof window.setTimeout;
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: {
        writeText: () =>
          mode === "copied"
            ? Promise.resolve()
            : Promise.reject(new Error("denied")),
      },
    });
    document.execCommand = () => false;
    ref.current?.querySelector<HTMLElement>("[data-drive]")?.click();
    return () => {
      window.setTimeout = realSetTimeout;
      if (clipboard) Object.defineProperty(navigator, "clipboard", clipboard);
      else delete (navigator as { clipboard?: unknown }).clipboard;
      document.execCommand = exec;
    };
  }, [mode]);
  return (
    <div ref={ref} className="contents">
      {children}
    </div>
  );
}

function NonApple({ children }: { children: ReactNode }) {
  Object.defineProperty(navigator, "userAgentData", {
    configurable: true,
    value: { platform: "Linux" },
  });
  Object.defineProperty(navigator, "platform", {
    configurable: true,
    value: "Linux x86_64",
  });
  return children;
}

// Scaffolding: the specimen shows no tooltip on focus.
function NoFocusTip({ children }: { children: ReactNode }) {
  useEffect(() => {
    suppressTooltipFocus(600_000);
  }, []);
  return children;
}

function DigestLine({
  extra,
  ...control
}: { extra?: ReactNode } & Partial<ComponentProps<typeof CopyControl>>) {
  return (
    <div className={line}>
      <Val>{SHORT}</Val>
      <CopyControl noun="digest" value={DIGEST} {...(control as object)} />
      {extra}
    </div>
  );
}

function FailedLine() {
  const ref = useRef<HTMLSpanElement>(null);
  const [failed, setFailed] = useState(false);
  return (
    <NonApple>
      <Drive mode="failed">
        <div className={line}>
          <Val
            ref={ref}
            className={cn(
              "selection:bg-transparent",
              failed && "bg-brand-tint outline outline-1 outline-brand",
            )}
          >
            {SHORT}
          </Val>
          <CopyControl
            noun="digest"
            value={DIGEST}
            valueRef={ref}
            data-drive=""
            onStateChange={(s) => setFailed(s === "failed")}
          />
        </div>
      </Drive>
    </NonApple>
  );
}

function LiveDemo() {
  const ref = useRef<HTMLSpanElement>(null);
  return (
    <div className="grid min-w-[560px] gap-4">
      <div className={line} data-probe="inline-row">
        <Val ref={ref} data-probe="value">
          {SHORT}
        </Val>
        <CopyControl
          noun="digest"
          value={DIGEST}
          valueRef={ref}
          data-probe="inline"
        />
      </div>
      <div className={cn(line, "gap-2")}>
        <CopyControl
          variant="labelled"
          noun="command"
          value={COMMAND}
          data-probe="labelled"
        />
        <CopyControl
          variant="standalone"
          noun="hostname"
          value="registry.npmjs.org"
          data-probe="standalone"
        />
      </div>
    </div>
  );
}

function CodeHeader() {
  return (
    <div className="w-full min-w-0 overflow-hidden rounded-panel border border-border-default bg-bg-inset">
      <div
        data-surface="subtle"
        className="flex items-center justify-between gap-2 border-b border-border-default bg-bg-subtle py-1 pe-2 ps-3 text-small text-fg-muted"
      >
        <span>Client configuration, npm</span>
        <span className="flex items-center">
          <CopyControl
            variant="labelled"
            buttonVariant="ghost"
            noun="command"
            value={COMMAND}
          />
        </span>
      </div>
      <pre
        tabIndex={0}
        className="m-0 overflow-auto p-3 text-mono text-fg-default"
      >
        {"$ " + COMMAND}
      </pre>
    </div>
  );
}

function TableRow({
  name,
  short,
  full,
  last,
}: {
  name: string;
  short: string;
  full: string;
  last?: boolean;
}) {
  return (
    <div
      className={cn(
        "grid min-h-[36px] grid-cols-[minmax(0,1fr)_minmax(0,1.2fr)_auto] items-center gap-3 border-b border-border-default px-3 text-body",
        "@max-cq-md/vp:min-h-[52px] @max-cq-md/vp:grid-cols-[minmax(0,1fr)_auto] @max-cq-md/vp:grid-rows-[auto_auto] @max-cq-md/vp:content-center @max-cq-md/vp:gap-y-0",
        last && "border-b-0",
      )}
    >
      <span className="font-mono text-[13px]">{name}</span>
      <span className="flex min-w-0 items-center @max-cq-md/vp:col-start-1 @max-cq-md/vp:row-start-2">
        <Val>{short}</Val>
      </span>
      <span className="flex w-6 justify-end @max-cq-md/vp:col-start-2 @max-cq-md/vp:row-span-2 @max-cq-md/vp:row-start-1">
        <CopyControl noun={`digest, ${name}`} value={full} />
      </span>
    </div>
  );
}

export const states = defineStates([
  {
    id: "default",
    label: "default",
    mask: MASK,
    widths: WIDTHS,
    render: () => <DigestLine />,
  },
  {
    id: "hover",
    label: "hover",
    interaction: "hover",
    mask: MASK,
    widths: WIDTHS,
    // The real tooltip is portaled and delayed: the specimen's static tip is redrawn and the real one held shut.
    render: () => (
      <TooltipProvider delayDuration={3_600_000}>
        <DigestLine
          data-visual-target=""
          extra={<span className={tipClass}>Copy digest</span>}
        />
      </TooltipProvider>
    ),
  },
  {
    id: "focus-visible",
    label: "focus-visible",
    interaction: "focus-visible",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <NoFocusTip>
        <DigestLine data-visual-target="" />
      </NoFocusTip>
    ),
  },
  {
    id: "active",
    label: "active",
    interaction: "active",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <TooltipProvider delayDuration={3_600_000}>
        <DigestLine data-visual-target="" />
      </TooltipProvider>
    ),
  },
  {
    id: "copied",
    label: "copied (1.6s)",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Drive mode="copied">
        <DigestLine
          data-drive=""
          extra={<span className={tipClass}>Copied</span>}
        />
      </Drive>
    ),
  },
  {
    id: "failed",
    label: "failed",
    mask: MASK,
    widths: WIDTHS,
    render: () => <FailedLine />,
  },
  {
    id: "labelled",
    label: "icon with label: default, copied",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <div className={cn(line, "gap-2")}>
        <CopyControl variant="labelled" noun="command" value={COMMAND} />
        <Drive mode="copied">
          <CopyControl
            variant="labelled"
            buttonVariant="ghost"
            noun="command"
            value={COMMAND}
            data-drive=""
          />
        </Drive>
      </div>
    ),
  },
  {
    id: "unavailable",
    label: "unavailable value: no control",
    widths: WIDTHS,
    render: () => (
      <div className={line}>
        <Val>{EMPTY_VALUE}</Val>
        <CopyControl noun="digest" value={EMPTY_VALUE} />
      </div>
    ),
  },
  {
    id: "live-note",
    label: "live: click a control (real clipboard, real 1.6s timer)",
    widths: WIDTHS,
    // Scaffolding: the specimen's demo switch and its own live region; the real region is visually hidden.
    render: () => (
      <div className="flex flex-wrap items-center gap-3 text-small text-fg-muted">
        <label className="inline-flex items-center gap-2">
          <input type="checkbox" /> Simulate clipboard denial
        </label>
        <span className="min-h-4 text-small text-fg-muted before:text-fg-subtle before:content-['Live_region:_']" />
      </div>
    ),
  },
  {
    id: "description-list",
    label: "description list: hostname and token prefix (inline)",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <dl className="m-0 grid w-full grid-cols-[120px_minmax(0,1fr)] rounded-panel border border-border-default bg-bg-surface @max-cq-xs/vp:grid-cols-[96px_minmax(0,1fr)]">
        <dt className={cn(dt, "border-b border-border-default")}>Hostname</dt>
        <dd className={cn(dd, "border-b border-border-default")}>
          <div className={line}>
            <Val>registry.npmjs.org</Val>
            <CopyControl noun="hostname" value="registry.npmjs.org" />
          </div>
        </dd>
        <dt className={dt}>Token prefix</dt>
        <dd className={dd}>
          <div className={line}>
            <Val>kur_live_8f3a</Val>
            <CopyControl noun="token prefix" value="kur_live_8f3a" />
          </div>
        </dd>
      </dl>
    ),
  },
  {
    id: "code-block-header",
    label:
      "code block header: labelled ghost button copies the command without its prompt",
    mask: MASK,
    widths: WIDTHS,
    render: () => <CodeHeader />,
  },
  {
    id: "table-digest-cell",
    label:
      "table digest cell: full value copied, cell shows the middle-truncated form; row 36px, control 24px",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <div className="w-full overflow-hidden rounded-panel border border-border-default bg-bg-surface">
        <TableRow name="lodash-es 4.17.22" short={SHORT} full={DIGEST} />
        <TableRow
          name="lodash-es 4.17.21"
          short="sha256:c04b7a…19d2"
          full="sha256:c04b7a5e1d8f3092b6c7e4a10d5f83b29e6a7c1d40f8b35e2a96d1c70b4e19d2"
          last
        />
      </div>
    ),
  },
  {
    id: "creation-dialog",
    label:
      "creation dialog: the only place a secret may be copied (value on screen, once)",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <div className={panel}>
        <span className="text-small text-fg-muted">
          New token ci-publish. Copy it now; you won't see it again.
        </span>
        <SecretCopyScope>
          <div className={cn(line, "gap-2")}>
            <Val>kur_live_8f3a9c…d71e</Val>
            <CopyControl
              variant="labelled"
              noun="token"
              secret
              value={() => "kur_live_8f3a9c2b47e05d1f6a83b90c4e27d71e"}
            />
          </div>
        </SecretCopyScope>
      </div>
    ),
  },
  // Browser cases only (no specimen cell): the real clipboard, the platform and the message placement.
  {
    id: "live-demo",
    label: "live demo",
    visual: false,
    render: () => <LiveDemo />,
  },
]);
