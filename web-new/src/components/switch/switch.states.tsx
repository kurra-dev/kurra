import { useEffect, useState, type ReactNode } from "react";

import { Icon } from "@/components/icon";
import { tooltipVariants } from "@/components/tooltip/tooltip.variants";
import { defineStates } from "@/gallery/types";

import { Switch } from "./index";

// mask: the specimen draws check and spinner with its stand-in sprite; production uses lucide (see icon.states.tsx).
const MASK = ["svg.lucide"];

// Scaffolding: the specimen wraps every switch in a full-width block.
function Full({ children }: { children: ReactNode }) {
  return <div className="w-full">{children}</div>;
}

// Scaffolding: the open tip and the row alert belong to tooltip and settings-row.
function Tip({ children }: { children: string }) {
  return (
    <span
      role="tooltip"
      className={`inline-block ${tooltipVariants()} rounded-sm`}
    >
      {children}
    </span>
  );
}
function RowAlert() {
  return (
    <div className="flex items-center gap-pill-header text-small text-verdict-block">
      <Icon name="warning" size={16} />
      Could not save. The setting is unchanged.
    </div>
  );
}

// Scaffolding: the spinner is hidden for its first 300 ms (SWT-05), so readiness waits for it, and the
// rotation is frozen so mask boxes are measured unrotated.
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
    }, 350);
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

const NAME = "Scan new versions";
const sw = (props: Partial<Parameters<typeof Switch>[0]> = {}) => (
  <Full>
    <Switch aria-label={NAME} {...props}>
      {NAME}
    </Switch>
  </Full>
);

export const states = defineStates([
  { id: "off", label: "off", mask: MASK, render: () => sw() },
  {
    id: "on",
    label: "on",
    mask: MASK,
    render: () => sw({ defaultChecked: true }),
  },
  {
    id: "hover-off",
    label: "hover (off)",
    mask: MASK,
    interaction: "hover",
    render: () => sw({ "data-visual-target": true } as object),
  },
  {
    id: "hover-on",
    label: "hover (on)",
    mask: MASK,
    interaction: "hover",
    render: () =>
      sw({ defaultChecked: true, "data-visual-target": true } as object),
  },
  {
    id: "focus-visible",
    label: "focus-visible",
    mask: MASK,
    interaction: "focus-visible",
    render: () =>
      sw({ defaultChecked: true, "data-visual-target": true } as object),
  },
  {
    id: "pending",
    knownSpecDefect: {
      pixels: 17,
      reason:
        "The specimen pending thumb is a 14px ring with a 2px stroke; the Spinner and icon scale has only 12, 16 and 20, so the 12px ring leaves its outermost pixel row outside the glyph mask.",
    },
    label: "pending",
    mask: MASK,
    render: () => <Settled>{sw({ loading: true })}</Settled>,
  },
  {
    id: "disabled",
    label: "disabled",
    mask: MASK,
    render: () => sw({ disabled: true }),
  },
  {
    id: "permission-denied",
    label: "permission denied",
    mask: MASK,
    // The specimen draws the open tip in flow; a live tip portals out of the cell (see tooltip the handoff notes).
    render: () => (
      <>
        {sw({ unavailable: { reason: "Requires settings:write" } })}
        <Tip>Requires settings:write</Tip>
      </>
    ),
  },
  {
    id: "error-after-toggle",
    label: "error after toggle",
    mask: MASK,
    render: () => (
      <>
        {sw()}
        <RowAlert />
      </>
    ),
  },
  // Live states (no specimen cell) feed the browser cases: G-83, SWT-07, spec 11, G-27, G-32.
  {
    id: "live-async",
    label: "live: async toggle that fails",
    visual: false,
    render: () => <LiveAsync />,
  },
  {
    id: "live-described",
    label: "live: row with description",
    visual: false,
    render: () => (
      <div data-probe="described" className="w-full">
        <Switch
          defaultChecked
          description="New versions are scanned before they are Allowed, which can delay the first pull of a package while the vulnerability scan runs on the Registry."
        >
          Scan new versions
        </Switch>
      </div>
    ),
  },
  {
    id: "live-inline",
    label: "live: inline variant",
    visual: false,
    render: () => (
      <Switch variant="inline" defaultChecked>
        Notify on Quarantined
      </Switch>
    ),
  },
  {
    id: "live-matrix",
    label: "live: all states in one panel",
    visual: false,
    render: () => (
      <Settled>
        <div className="w-full" data-probe="matrix">
          <Switch>Off</Switch>
          <Switch defaultChecked>On</Switch>
          <Switch loading>Pending</Switch>
          <Switch disabled>Disabled</Switch>
          <Switch unavailable={{ reason: "Requires settings:write" }}>
            Unavailable
          </Switch>
        </div>
      </Settled>
    ),
  },
]);

// A row that rejects after a moment and shows the failure inline, as settings-row does.
function LiveAsync() {
  const [failed, setFailed] = useState(false);
  return (
    <div className="w-full">
      <Switch
        onCheckedChange={() =>
          new Promise<void>((_, reject) =>
            setTimeout(reject, 50, new Error("x")),
          )
        }
        onError={() => setFailed(true)}
      >
        Scan new versions
      </Switch>
      {failed ? <RowAlert /> : null}
    </div>
  );
}
