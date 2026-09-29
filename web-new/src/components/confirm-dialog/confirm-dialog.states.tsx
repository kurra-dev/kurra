import type { ReactNode } from "react";

import { Chip } from "@/components/chip-scoped-label";
import { dialogPlacement } from "@/components/dialog";
import { defineStates } from "@/gallery/types";

import {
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
    render: () => (
      <ScrimBox>
        <Panel {...upstream} initialTyped="npmjs" />
      </ScrimBox>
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
]);
