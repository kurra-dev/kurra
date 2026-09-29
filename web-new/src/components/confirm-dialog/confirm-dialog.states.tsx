import type { ReactNode } from "react";

import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import { dialogPlacement } from "@/components/dialog";
import { defineStates } from "@/gallery/types";

import {
  ConfirmDialog,
  ConfirmDialogTrigger,
  ConfirmName,
  ConfirmPanel,
  type ConfirmPanelProps,
} from "./confirm-dialog";

// The specimen draws each dialog in flow inside a scrim box; the real panel is drawn the same way
// (`ConfirmPanel` with `live` off). Cancel really has focus, as the specimen's `is-focus` shows.
const MASK = ["svg.lucide"];
// Static drawings are wider than 480, a 328px stage would clamp them into a sheet (see dialog).
const WIDE = [840, 1280];

const NOW = Date.parse("2026-09-30T12:00:00Z");
const now = () => NOW;
const scope = (text: string) => <Chip>{text}</Chip>;
const tenant = scope("Tenant platform-team");
const noop = () => undefined;

const focusCancel = (el: HTMLButtonElement | null) => el?.focus();

// Scaffold of `.x-feedback-static`: in flow, body not scrolling, cell width min(400px, 100%).
const flow =
  "w-[min(var(--dialog-sm),100%)] max-h-none overflow-visible [&_[data-slot=dialog-body]]:overflow-visible";

// Scaffold of `.x-feedback-scrimbox`; w-full because the specimen stretches its cells (.x-feedback-one).
function ScrimBox({ children }: { children: ReactNode }) {
  return (
    <div className="grid w-full min-w-0 justify-items-center rounded-panel bg-scrim p-4">
      {children}
    </div>
  );
}

function Panel(
  props: Partial<ConfirmPanelProps> &
    Pick<
      ConfirmPanelProps,
      "title" | "effect" | "confirmLabel" | "target" | "impact"
    >,
) {
  return (
    <ConfirmPanel
      scope={tenant}
      onConfirm={noop}
      now={now}
      cancelRef={focusCancel}
      aria-label={undefined}
      className={flow}
      {...props}
    />
  );
}

const upstreamEffect = (
  <>
    This removes <b>1,204</b> cached packages from{" "}
    <ConfirmName>npmjs</ConfirmName>.
  </>
);
const upstream = {
  title: "Delete upstream npmjs",
  effect: upstreamEffect,
  clientImpact: "Clients get 404 until a new upstream is added.",
  confirmLabel: "Delete upstream",
  target: { kind: "single", name: "npmjs" },
  impact: { tenantCount: 1, cachedItemCount: 1204, credentialLastUsedAt: null },
} as const;

// Scaffold of `.x-feedback-frame.is-fixed.is-sheet`: the frame stands in for the overlay root (it declares `vp`).
function Phone() {
  return (
    <div
      style={{ width: 360, height: 560, "--safe-b": "24px" } as object}
      className="relative min-w-0 max-w-full overflow-hidden rounded-panel border border-border-default bg-bg-canvas [container-type:inline-size] [container-name:vp_x-frame]"
    >
      <div className="absolute inset-0 bg-scrim" />
      <ConfirmPanel
        {...upstream}
        effect={
          <>
            This removes <b>1,204</b> cached packages.
          </>
        }
        clientImpact={undefined}
        scope={tenant}
        onConfirm={noop}
        now={now}
        cancelRef={focusCancel}
        initialTyped="npm"
        className={dialogPlacement}
      />
      <div className="absolute inset-x-0 bottom-0 grid h-[var(--safe-b)] place-items-center border-0 border-t border-dashed border-border-strong bg-bg-subtle font-mono text-[10px] leading-none font-medium text-fg-subtle">
        safe area
      </div>
    </div>
  );
}

// Live dialogs for the browser cases: the real ConfirmDialog through the overlay stack, opened from an
// on-page outlined danger trigger (CFM-04). The specimen has no cell for them.
function Live({ name = "npmjs", settle }: { name?: string; settle?: "never" }) {
  return (
    <div className="grid max-w-[400px] gap-2 rounded-panel border border-border-default bg-bg-raised p-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <b>{name}</b>
        <ConfirmDialog
          title={`Delete upstream ${name}`}
          scope={tenant}
          effect={
            <>
              This removes <b>1,204</b> cached packages from{" "}
              <ConfirmName>{name}</ConfirmName>.
            </>
          }
          clientImpact="Clients get 404 until a new upstream is added."
          confirmLabel="Delete upstream"
          target={{ kind: "single", name }}
          impact={upstream.impact}
          onConfirm={
            settle === "never" ? () => new Promise<void>(() => {}) : noop
          }
        >
          <ConfirmDialogTrigger asChild>
            <Button variant="danger" aria-haspopup="dialog">
              Delete npmjs
            </Button>
          </ConfirmDialogTrigger>
        </ConfirmDialog>
      </div>
      <p className="m-0 text-small text-fg-muted">
        On the page the trigger is outlined danger.
      </p>
    </div>
  );
}

export const states = defineStates([
  {
    id: "typed-unmatched",
    label:
      "typed name, unmatched: confirm is aria-disabled, Cancel focused (delete an upstream, 1,204 items)",
    widths: WIDE,
    mask: MASK,
    render: () => (
      <ScrimBox>
        <Panel {...upstream} initialTyped="npm" />
      </ScrimBox>
    ),
  },
  {
    id: "typed-matched",
    label: "typed name, matched: confirm enabled, solid danger",
    widths: WIDE,
    mask: MASK,
    knownSpecDefect: {
      pixels: 7460,
      pixelsByTheme: { light: 7275, dark: 7460 },
      reason:
        "specimen matched cell is 4px shorter than unmatched (.x-feedback-match has no margin-top, .x-feedback-help has mt-1); contradicts G-83 and confirm-dialog 5.2",
      specSelector: ".x-feedback-match",
    },
    // Scaffold: the reference cell is 379px with its label, the component keeps the unmatched height (383, G-83). The size check
    // needs equal boxes, so the cell is cropped 4px (355 of 359) at the bottom; the footer then sits 4px lower than the reference.
    render: () => (
      <div className="h-[355px] w-full overflow-hidden">
        <ScrimBox>
          <Panel {...upstream} initialTyped="npmjs" />
        </ScrimBox>
      </div>
    ),
  },
  {
    id: "one-click",
    label: "one-click: token unused for 40 days, single tenant",
    widths: WIDE,
    mask: MASK,
    render: () => (
      <ScrimBox>
        <Panel
          title="Delete token ci-old"
          effect={
            <>
              Delete token <ConfirmName>ci-old</ConfirmName>. It has not been
              used in 40 days.
            </>
          }
          confirmLabel="Delete token"
          target={{ kind: "single", name: "ci-old" }}
          impact={{
            tenantCount: 1,
            cachedItemCount: 0,
            credentialLastUsedAt: "2026-08-21T12:00:00Z",
          }}
        />
      </ScrimBox>
    ),
  },
  {
    id: "token-in-use",
    label: "revoke a token in use (used 2 hours ago): typed name",
    widths: WIDE,
    mask: MASK,
    render: () => (
      <ScrimBox>
        <Panel
          title="Revoke token ci-publish"
          effect={
            <>
              Revoke <ConfirmName>ci-publish</ConfirmName>. It was used 2 hours
              ago by 3 clients.
            </>
          }
          consequences={["They get 401 immediately."]}
          confirmLabel="Revoke token"
          target={{ kind: "single", name: "ci-publish" }}
          impact={{
            tenantCount: 1,
            cachedItemCount: 0,
            credentialLastUsedAt: "2026-09-30T10:00:00Z",
          }}
          initialTyped="ci-publi"
        />
      </ScrimBox>
    ),
  },
  {
    id: "remove-member",
    label: "remove a member across 3 tenants: typed name",
    widths: WIDE,
    mask: MASK,
    render: () => (
      <ScrimBox>
        <Panel
          title="Remove member ana"
          scope={scope("Organization acme")}
          effect={
            <>
              Remove <b>ana@example.com</b> from Organization acme.
            </>
          }
          consequences={["She loses access to 3 tenants."]}
          confirmLabel="Remove member"
          target={{ kind: "single", name: "ana@example.com" }}
          impact={{
            tenantCount: 3,
            cachedItemCount: 0,
            credentialLastUsedAt: null,
          }}
          initialTyped="ana@example.c"
        />
      </ScrimBox>
    ),
  },
  {
    id: "phone-360-x-560",
    label: "phone 360 x 560: sheet, Cancel above the confirm control",
    widths: WIDE,
    mask: MASK,
    render: () => <Phone />,
  },
  {
    id: "live",
    label: "live confirm dialog (browser cases)",
    visual: false,
    render: () => <Live />,
  },
  {
    id: "live-busy",
    label: "live confirm dialog, confirm never settles (browser cases)",
    visual: false,
    render: () => <Live settle="never" />,
  },
  {
    id: "live-long",
    label: "live confirm dialog, long unbroken name (browser cases)",
    visual: false,
    render: () => (
      <Live name="registry-mirror-eu-central-1-production-readonly-mirror-of-npmjs-org-01" />
    ),
  },
]);
