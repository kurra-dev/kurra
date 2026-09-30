import { useEffect, useState } from "react";
import * as Dialog from "@radix-ui/react-dialog";

import { useAnnounce } from "@/hooks";
import { defineStates } from "@/gallery/types";

import type { Announce } from "./live-region.store";

// The specimen has no `.state` cells (one interactive demo), so there is no reference to
// diff: these states are the gallery demo and the browser cases of e2e/components. See the handoff notes.

const btn =
  "inline-flex min-h-control items-center justify-start gap-2 rounded-control border border-border-strong bg-bg-surface px-pad text-left [font:500_14px/20px_var(--font-sans)] text-fg-default";
const panel =
  "grid content-start gap-2 rounded-panel border border-border-default bg-bg-surface p-3";
const mir =
  "grid gap-1 rounded-control border border-border-default bg-bg-inset px-3 py-2 min-w-0";

function Mirror({ region, label }: { region: string; label: string }) {
  const [text, setText] = useState("");
  useEffect(() => {
    const el = document.querySelector(`[data-slot="live-region-${region}"]`);
    if (!el) return;
    const read = () => setText(el.textContent ?? "");
    const mo = new MutationObserver(read);
    mo.observe(el, { childList: true, characterData: true, subtree: true });
    return () => mo.disconnect();
  }, [region]);
  return (
    <div className={mir}>
      <b className="text-kbd text-fg-muted">{label}</b>
      <span
        className="min-h-4 text-mono-small text-fg-default"
        data-mirror={region}
      >
        {text || "(empty)"}
      </span>
    </div>
  );
}

function Buttons() {
  const announce = useAnnounce() as Announce;
  return (
    <div className="grid gap-2">
      <button
        type="button"
        className={btn}
        onClick={() => announce("Digest copied")}
      >
        Copy digest (polite)
      </button>
      <button
        type="button"
        className={btn}
        onClick={() =>
          announce("Approved lodash-es 4.17.22. 11 remaining", {
            key: "decision",
          })
        }
      >
        Approve lodash-es 4.17.22 (polite)
      </button>
      <button
        type="button"
        className={btn}
        onClick={() =>
          announce("Token creation failed. Check the name and try again.", {
            politeness: "assertive",
          })
        }
      >
        Fail token creation (assertive)
      </button>
      <button
        type="button"
        className={btn}
        onClick={() => {
          for (let i = 1; i <= 8; i++) announce(`Scanning upstream ${i} of 8`);
        }}
      >
        Send 8 different messages (queue)
      </button>
    </div>
  );
}

function Demo() {
  return (
    <div className="grid w-full gap-4 @cq-md/vp:grid-cols-2">
      <div className={panel}>
        <h4 className="m-0 text-overline text-fg-subtle uppercase">
          Announce from a component
        </h4>
        <Buttons />
      </div>
      <div className={panel}>
        <h4 className="m-0 text-overline text-fg-subtle uppercase">
          What a screen reader would hear
        </h4>
        <Mirror region="polite" label="polite region text" />
        <Mirror region="assertive" label="assertive region text" />
      </div>
    </div>
  );
}

function InDialog() {
  const announce = useAnnounce() as Announce;
  return (
    <Dialog.Root defaultOpen>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 bg-bg-canvas" />
        <Dialog.Content className="fixed top-10 left-10 grid gap-2 rounded-panel border border-border-default bg-bg-surface p-4">
          <Dialog.Title className="text-body-strong">
            Copy a digest
          </Dialog.Title>
          <Dialog.Description className="text-small text-fg-muted">
            The announcer keeps working while this dialog is open.
          </Dialog.Description>
          <button
            type="button"
            className={btn}
            onClick={() => announce("Digest copied")}
          >
            Copy digest
          </button>
          <Dialog.Close className={btn}>Close</Dialog.Close>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

export const states = defineStates([
  {
    id: "demo",
    visual: false,
    label: "Announce from a component",
    render: () => <Demo />,
    themes: ["light", "dark"],
  },
  {
    id: "in-dialog",
    visual: false,
    label: "Announce while a modal dialog is open",
    render: () => (
      <div data-app-content="">
        <p className="text-body">App content behind the dialog</p>
        <InDialog />
      </div>
    ),
  },
]);
