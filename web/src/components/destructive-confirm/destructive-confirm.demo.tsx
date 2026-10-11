/* eslint-disable lingui/no-unlocalized-strings -- gallery scene with fixture text, not product copy */
import { useRef, useState } from "react";

import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import { Icon } from "@/components/icon";

import {
  DestructiveConfirm,
  DestructiveConfirmTrigger,
} from "./destructive-confirm";
import type {
  AuditEntryDraft,
  DestructiveConfirmProps,
  DestructiveContext,
  DestructiveOutcome,
} from "./destructive-confirm.types";

declare global {
  interface Window {
    /** Browser cases: settle the pending delete of the `slow` scene. */
    __dcfSettle?: (outcome: DestructiveOutcome) => void;
  }
}

export type Behavior = "ok" | "fail-once" | "reject" | "slow";

const tenant = (
  <>
    Tenant <Chip mono>platform-team</Chip>
  </>
);

const typedProps = {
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
} satisfies Partial<DestructiveConfirmProps>;

const clickProps = {
  verb: "Delete",
  objectType: "credential",
  objectName: "old-ci",
  scope: tenant,
  description: "This can't be undone.",
  effects: [
    { id: "used", text: "Not used in the last 24 hours" },
    { id: "refs", text: "No upstream references it" },
  ],
  impact: { tenants: 1, cachedItems: 0, credentialUsedInLast24h: false },
  audit: {
    action: "credential.deleted",
    tenant: "platform-team",
    counts: { credentials: 1 },
  },
  doneMessage: "Deleted credential old-ci from platform-team",
} satisfies Partial<DestructiveConfirmProps>;

/** A page with the pattern wired the way a screen would: trigger part or a row action, list heading, audit echo. */
export function Scene({
  mode = "typed",
  behavior = "ok",
  where = "trigger",
  unavailable = false,
}: {
  mode?: "typed" | "click";
  behavior?: Behavior;
  where?: "trigger" | "row";
  unavailable?: boolean;
}) {
  const props = mode === "typed" ? typedProps : clickProps;
  const [open, setOpen] = useState(false);
  const [rows, setRows] = useState([props.objectName, "pypi-mirror"]);
  const [last, setLast] = useState<AuditEntryDraft | null>(null);
  const [calls, setCalls] = useState(0);
  const attempts = useRef(0);
  const heading = useRef<HTMLHeadingElement>(null);

  const onConfirm = (ctx: DestructiveContext): Promise<DestructiveOutcome> => {
    setCalls((n) => n + 1);
    setLast(ctx.audit);
    attempts.current += 1;
    if (behavior === "slow") {
      return new Promise((resolve) => {
        window.__dcfSettle = resolve;
      });
    }
    if (behavior === "reject") return Promise.reject(new Error("network"));
    if (behavior === "fail-once" && attempts.current === 1) {
      return Promise.resolve({
        ok: false,
        error: "Couldn't delete npmjs. 2 tokens still reference it.",
      });
    }
    setRows((r) => r.filter((n) => n !== props.objectName));
    return Promise.resolve({ ok: true, activityHref: "#activity" });
  };

  const shared = {
    ...props,
    onConfirm,
    onViewActivity: () => undefined,
    returnFocus: () => heading.current,
    ...(unavailable
      ? { unavailable: { reason: "Requires upstreams:write" } }
      : {}),
  };

  return (
    <div className="grid w-[min(520px,100%)] gap-3 rounded-panel border border-border-default bg-bg-raised p-4">
      <h2
        ref={heading}
        tabIndex={-1}
        className="m-0 text-sub text-fg-default outline-none focus-visible:outline-2"
      >
        Upstreams
      </h2>
      {where === "trigger" ? (
        <DestructiveConfirm {...shared}>
          <DestructiveConfirmTrigger leading={<Icon name="delete" size={16} />}>
            {`Delete ${props.objectType}`}
          </DestructiveConfirmTrigger>
        </DestructiveConfirm>
      ) : (
        <>
          <ul className="m-0 grid list-none gap-2 p-0">
            {rows.map((name) => (
              <li
                key={name}
                className="flex items-center justify-between gap-2"
              >
                <span className="font-mono">{name}</span>
                {name === props.objectName ? (
                  <Button variant="ghost" onClick={() => setOpen(true)}>
                    {`Delete ${props.objectType}...`}
                  </Button>
                ) : null}
              </li>
            ))}
          </ul>
          <DestructiveConfirm {...shared} open={open} onOpenChange={setOpen} />
        </>
      )}
      <pre
        aria-label="Audit draft"
        className="m-0 font-mono text-mono-small break-all whitespace-pre-wrap"
      >
        {last ? JSON.stringify(last) : "none"}
      </pre>
      <p aria-label="Delete calls" className="m-0 text-small">
        {`calls: ${calls}`}
      </p>
    </div>
  );
}
