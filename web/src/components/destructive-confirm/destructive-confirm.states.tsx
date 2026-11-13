import { useState, type ReactNode } from "react";

import { Chip } from "@/components/chip-scoped-label";
import { ConfirmPanel } from "@/components/confirm-dialog/confirm-dialog";
import { Icon } from "@/components/icon";
import { ToastRegionView } from "@/components/toast/toast";
import { createToastStore } from "@/components/toast";
import { defineStates } from "@/gallery/types";

import {
  DestructiveConfirm,
  DestructiveConfirmTrigger,
} from "./destructive-confirm";
import { useDestructiveDialogProps } from "./destructive-confirm.props";
import { Scene } from "./destructive-confirm.demo";
import type { DestructiveConfirmProps } from "./destructive-confirm.types";

// The specimen draws every dialog in flow, without a scrim, from its own `.x-composite-*` classes. Each state
// draws the real pattern: the trigger is the real `DestructiveConfirmTrigger`, the dialogs are the real panel
// that `DestructiveConfirm` mounts (same derived props, drawn in flow like `confirm-dialog`'s states), the toast
// is the real region view. The `.lbl` captions, the page strip and the audit list are scaffolds.
const WIDE = [840, 1280];
const noop = () => undefined;

const tenant = (
  <>
    Tenant <Chip mono>platform-team</Chip>
  </>
);

const upstream = {
  verb: "Delete",
  objectType: "upstream",
  objectName: "npmjs",
  scope: tenant,
  description: "This can't be undone.",
  effects: [
    { id: "cache", text: "Removes 4,212 cached packages (18.4 GB)" },
    {
      id: "clients",
      text: "Clients using npmjs get errors from the next request",
    },
    { id: "tokens", text: "3 tokens used this upstream in the last 24 hours" },
  ],
  impact: { tenants: 1, cachedItems: 4212, credentialUsedInLast24h: true },
  audit: {
    action: "upstream.deleted",
    tenant: "platform-team",
    counts: { cachedPackages: 4212, tokens: 3 },
  },
  doneMessage: "Deleted upstream npmjs from platform-team",
  onConfirm: () =>
    Promise.resolve({ ok: true as const, activityHref: "#activity" }),
} satisfies Omit<DestructiveConfirmProps, "children">;

// Scaffold of the specimen cell: the dialog is `width:100%; max-width` by mode, centered (`.x-composite-set .x-composite-dlg`).
const flow =
  "mx-auto w-full max-h-none overflow-visible [&_[data-slot=dialog-body]]:overflow-visible";

function focusCancel(el: HTMLButtonElement | null) {
  el?.focus();
}

function Static({
  props = upstream,
  typed,
  error,
}: {
  props?: Omit<DestructiveConfirmProps, "children">;
  typed?: string;
  error?: ReactNode;
}) {
  const { className, ...derived } = useDestructiveDialogProps(props, {
    error,
  });
  return (
    <ConfirmPanel
      {...derived}
      className={`${className} ${flow}`}
      onConfirm={noop}
      initialTyped={typed}
      cancelRef={focusCancel}
    />
  );
}

// `.lbl` of a second caption inside one cell.
function Caption({ children }: { children: string }) {
  return (
    <span className="font-mono text-[11px] leading-4 font-medium text-fg-subtle">
      {children}
    </span>
  );
}

// Scaffold of `.x-dcf-trig`.
const strip =
  "flex w-full flex-wrap items-center gap-3 rounded-panel border border-border-default bg-bg-surface px-4 py-3";

function Trigger({ unavailable }: { unavailable?: boolean }) {
  return (
    <DestructiveConfirm
      {...upstream}
      {...(unavailable
        ? { unavailable: { reason: "Requires upstreams:write" } }
        : {})}
    >
      <DestructiveConfirmTrigger leading={<Icon name="delete" size={16} />}>
        Delete upstream
      </DestructiveConfirmTrigger>
    </DestructiveConfirm>
  );
}

const auditRows = [
  ["time", "2026-09-29 14:21:07 UTC"],
  ["actor", "ada@acme.io"],
  ["action", "upstream.deleted"],
  ["object", "npmjs (npm)"],
  ["tenant", "platform-team"],
  ["detail", "4,212 cached packages, 3 tokens"],
] as const;

function ResultToast() {
  const [store] = useState(() => {
    const s = createToastStore();
    s.pause("pointer");
    s.add({
      message: upstream.doneMessage,
      action: { label: "View in Activity", onSelect: noop },
    });
    return s;
  });
  return (
    <div className="w-full">
      <ToastRegionView
        store={store}
        container={null}
        className="static! grid w-full max-w-none justify-items-center gap-3"
      />
    </div>
  );
}

export const states = defineStates([
  {
    id: "trigger",
    label: "1. trigger (danger outlined, page)",
    widths: WIDE,
    render: () => (
      <>
        <div className={strip}>
          <p className="m-0 flex-[1_1_200px] text-body text-fg-muted">
            Deleting an upstream removes its cache and stops clients that use
            it.
          </p>
          <Trigger />
        </div>
        <Caption>no permission</Caption>
        <div className={strip}>
          <Trigger unavailable />
          <span className="text-small text-fg-muted">
            Requires upstreams:write
          </span>
        </div>
      </>
    ),
  },
  {
    id: "typed-name",
    label: "2. dialog, typed name (type npmjs to try)",
    widths: WIDE,
    render: () => <Static />,
  },
  {
    id: "one-click",
    label: "2b. one-click variant (single unused credential)",
    widths: WIDE,
    render: () => (
      <Static
        props={{
          ...upstream,
          objectType: "credential",
          objectName: "old-ci",
          description: "This can't be undone.",
          effects: [
            { id: "used", text: "Not used in the last 24 hours" },
            { id: "refs", text: "No upstream references it" },
          ],
          impact: {
            tenants: 1,
            cachedItems: 0,
            credentialUsedInLast24h: false,
          },
        }}
      />
    ),
  },
  {
    id: "failed",
    label: "failed: dialog stays, input kept",
    widths: WIDE,
    render: () => (
      <Static
        typed="npmjs"
        error={
          <>
            <b>Couldn't delete npmjs.</b> 2 tokens still reference it. Remove
            them from Access, Tokens and try again.
          </>
        }
      />
    ),
  },
  {
    id: "result",
    label: "3. result toast and 4. audit entry",
    widths: WIDE,
    render: () => (
      <>
        <ResultToast />
        {/* Long values wrap: a scrolling box here would need its own tab stop. */}
        <dl className="m-0 grid w-full grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 rounded-control bg-bg-inset p-3 text-mono-small text-fg-muted">
          {auditRows.map(([term, value]) => (
            <div key={term} className="contents">
              <dt className="text-fg-subtle">{term}</dt>
              <dd className="m-0 text-fg-default [overflow-wrap:anywhere]">
                {value}
              </dd>
            </div>
          ))}
        </dl>
      </>
    ),
  },
  // Browser cases: the real pattern through the overlay stack. The specimen has no cell for them.
  {
    id: "live-typed",
    label: "live typed-name flow from the trigger (browser cases)",
    visual: false,
    render: () => <Scene />,
  },
  {
    id: "live-row",
    label:
      "live typed-name flow from a row action, trigger gone after delete (browser cases)",
    visual: false,
    render: () => <Scene where="row" />,
  },
  {
    id: "live-failure",
    label: "live failure then retry (browser cases)",
    visual: false,
    render: () => <Scene behavior="fail-once" />,
  },
  {
    id: "live-reject",
    label: "live rejection of onConfirm (browser cases)",
    visual: false,
    render: () => <Scene behavior="reject" />,
  },
  {
    id: "live-slow",
    label: "live submitting, delete never settles until told (browser cases)",
    visual: false,
    render: () => <Scene behavior="slow" />,
  },
  {
    id: "live-one-click",
    label: "live one-click flow (browser cases)",
    visual: false,
    render: () => <Scene mode="click" />,
  },
  {
    id: "live-unavailable",
    label: "live trigger without permission (browser cases)",
    visual: false,
    render: () => <Scene unavailable />,
  },
]);
