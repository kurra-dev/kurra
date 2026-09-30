import { useState } from "react";

import { defineStates } from "@/gallery/types";
import { Icon } from "@/components/icon";

import { Button } from "./index";
import { Settled } from "./settled";

// mask: the specimen draws glyphs with its stand-in sprite; production uses lucide (see icon.states.tsx).
// Glyphs inside an invisible wrapper (the idle spinner slot) are not painted, so they stay unmasked.
const MASK = [":not(.invisible) > svg.lucide"];
const WIDTHS = [360, 840, 1280];

// Scaffolding for the specimen's .x-actions-panel (secondary buttons sit on a surface, BTN-04).
const panel =
  "w-full min-w-0 rounded-panel border border-border-default bg-bg-surface p-3";
// Scaffolding for the tooltip the specimen draws statically (.x-actions-tipbox, .x-actions-tip).
const tipbox = "relative inline-block pb-8";
const tip =
  "absolute left-0 top-[calc(100%-var(--space-6))] whitespace-nowrap rounded-sm bg-tooltip-bg px-2 py-1 text-small text-tooltip-fg";

const plus = <Icon name="plus" size={16} />;
const copy = <Icon name="copy" size={16} />;
const trash = <Icon name="delete" size={16} />;

function LiveLoading() {
  const [loading, setLoading] = useState(false);
  return (
    <div className="grid gap-4">
      <Button data-probe="toggle" onClick={() => setLoading((v) => !v)}>
        Toggle busy
      </Button>
      <div className="flex flex-wrap items-center gap-2">
        <Button
          variant="primary"
          data-probe="with-leading"
          leading={plus}
          loading={loading}
        >
          Add upstream
        </Button>
        <Button variant="primary" data-probe="no-leading" loading={loading}>
          Create token
        </Button>
        <Button data-probe="secondary" loading={loading}>
          Cancel
        </Button>
      </div>
    </div>
  );
}

function LiveAsync() {
  const [log, setLog] = useState("idle");
  return (
    <div className="grid gap-2">
      <Button
        variant="primary"
        data-probe="async"
        onClick={() =>
          new Promise<void>((resolve) => {
            setLog("started");
            setTimeout(() => {
              setLog("settled");
              resolve();
            }, 800);
          })
        }
      >
        Save changes
      </Button>
      <span data-probe="log">{log}</span>
    </div>
  );
}

export const states = defineStates([
  {
    id: "primary-default",
    label: "primary default",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Button variant="primary" leading={plus}>
        Add upstream
      </Button>
    ),
  },
  {
    id: "primary-hover",
    label: "primary hover",
    interaction: "hover",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Button variant="primary" data-visual-target>
        Add upstream
      </Button>
    ),
  },
  {
    id: "primary-focus-visible",
    label: "primary focus-visible",
    interaction: "focus-visible",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Button variant="primary" data-visual-target>
        Add upstream
      </Button>
    ),
  },
  {
    id: "primary-loading",
    label: "primary loading",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Settled>
        <Button variant="primary" leading={plus} loading>
          Creating token
        </Button>
      </Settled>
    ),
  },
  {
    id: "secondary-default",
    label: "secondary default",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <div className={panel}>
        <Button>Cancel</Button>
      </div>
    ),
  },
  {
    id: "secondary-hover",
    label: "secondary hover",
    interaction: "hover",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <div className={panel}>
        <Button data-visual-target>Cancel</Button>
      </div>
    ),
  },
  {
    id: "secondary-active",
    label: "secondary active",
    interaction: "active",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <div className={panel}>
        <Button data-visual-target>Cancel</Button>
      </div>
    ),
  },
  {
    id: "ghost-default",
    label: "ghost default",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Button variant="ghost" leading={copy}>
        Copy
      </Button>
    ),
  },
  {
    id: "ghost-hover",
    label: "ghost hover",
    interaction: "hover",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Button variant="ghost" leading={copy} data-visual-target>
        Copy
      </Button>
    ),
  },
  {
    id: "danger",
    label: "danger (on page)",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <div className={panel}>
        <Button variant="danger" leading={trash} aria-haspopup="dialog">
          Revoke token
        </Button>
      </div>
    ),
  },
  {
    id: "danger-hover",
    label: "danger hover",
    interaction: "hover",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <div className={panel}>
        <Button variant="danger" aria-haspopup="dialog" data-visual-target>
          Revoke token
        </Button>
      </div>
    ),
  },
  {
    id: "disabled",
    label: "disabled",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <div className={panel}>
        <Button disabled>Add upstream</Button>
      </div>
    ),
  },
  {
    id: "unavailable",
    label: "disabled for permission",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <div className={tipbox}>
        <Button unavailable={{ reason: "Requires members:write" }}>
          Invite member
        </Button>
        <span className={tip}>Requires members:write</span>
      </div>
    ),
  },
  {
    id: "danger-solid",
    label: "danger-solid, only inside the confirmation dialog",
    interaction: "focus-visible",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      // Scaffolding for the specimen's .x-actions-dlg; the dialog belongs to `dialog`.
      <div
        role="alertdialog"
        aria-labelledby="btn-dlg-title"
        className="grid w-full max-w-dialog-md gap-3 rounded-dialog border border-border-default bg-bg-raised p-4 shadow-dialog @max-cq-sm/vp:rounded-b-none"
      >
        <h5 id="btn-dlg-title" className="m-0 text-sub text-fg-default">
          Revoke token ci-token
        </h5>
        <p className="m-0 text-small text-fg-muted">
          Clients using ci-token in tenant platform-team stop working now. Last
          used 2h ago.
        </p>
        <div className="flex flex-wrap justify-end gap-2 border-t border-border-default pt-4 @max-cq-sm/vp:flex-col">
          <Button data-visual-target className="@max-cq-sm/vp:w-full">
            Cancel
          </Button>
          <Button variant="danger-solid" className="@max-cq-sm/vp:w-full">
            Revoke token
          </Button>
        </div>
      </div>
    ),
  },
  // Behavior demos with no specimen cell (browser cases).
  {
    id: "live-loading",
    label: "live loading",
    visual: false,
    render: () => <LiveLoading />,
  },
  {
    id: "live-async",
    label: "live async",
    visual: false,
    render: () => <LiveAsync />,
  },
  {
    id: "live-unavailable",
    label: "live unavailable",
    visual: false,
    render: () => (
      <Button unavailable={{ reason: "Requires members:write" }}>
        Invite member
      </Button>
    ),
  },
  {
    id: "live-menu-trigger",
    label: "live menu trigger",
    visual: false,
    render: () => (
      <Button trailing="chevron" aria-haspopup="menu">
        Export report
      </Button>
    ),
  },
  {
    id: "live-footer",
    label: "live footer",
    visual: false,
    render: () => (
      <div className="flex justify-end gap-2" data-probe="footer">
        <Button>Cancel</Button>
        <Button variant="primary" type="submit">
          Add upstream
        </Button>
      </div>
    ),
  },
  {
    id: "live-footer-stack",
    label: "live footer stacked",
    visual: false,
    render: () => (
      <div className="flex flex-col gap-2 @cq-sm/vp:flex-row @cq-sm/vp:justify-end">
        <Button className="@max-cq-sm/vp:w-full">Cancel</Button>
        <Button variant="primary" className="@max-cq-sm/vp:w-full">
          Add upstream
        </Button>
      </div>
    ),
  },
  {
    id: "live-long-label",
    label: "live long label",
    visual: false,
    render: () => (
      <Button variant="primary" leading={plus}>
        Rotate credential now
      </Button>
    ),
  },
]);
