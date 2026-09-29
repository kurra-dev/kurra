import { useState } from "react";

import { defineStates } from "@/gallery/types";

import { BulkBar } from "../bulk-bar";
import { Button } from "../button";
import {
  Dialog,
  DialogBody,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
  DialogClose,
} from "../dialog";
import { Icon } from "../icon";
import { IconButton } from "../icon-button";
import { PageHeader, PageHeaderActions, PageHeaderTitle } from "../page-header";
import { StickyScope } from "../sticky-regions";
import { VerdictPill } from "../verdict-pill";

// mask: the specimen draws glyphs with its stand-in sprite; production uses lucide.
// The invisible idle spinner slot in a Button is not masked, so labels stay compared.
const MASK = [":not(.invisible) > svg.lucide"];
const WIDTHS = [360, 840, 1280];

const ROWS = [
  ["lodash-es 4.17.22", "quarantined"],
  ["left-pad 1.3.0", "quarantined"],
  ["requests 2.32.3", "quarantined"],
  ["serde 1.0.210", "allowed"],
] as const;

// Scaffold: the specimen's page frame (.x-actions-page) with its hand-placed bar; the real bulk bar
// is a table region and is exercised in the live state below.
function Allowed() {
  return (
    <div className="relative grid min-h-[220px] w-full content-start gap-3 overflow-hidden rounded-panel border border-border-default bg-bg-surface p-4">
      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
        <h4 className="m-0 text-sub">Upstreams</h4>
        <Button variant="primary" leading={<Icon name="plus" size={16} />}>
          Add upstream
        </Button>
      </div>
      <div className="grid gap-2">
        {ROWS.map(([name, verdict], i) => (
          <div
            key={name}
            className={`flex justify-between gap-3 rounded-control border border-border-default bg-bg-surface px-3 py-2 text-body ${i === ROWS.length - 1 ? "mb-12" : ""}`}
          >
            <span className="font-mono tabular-nums">{name}</span>
            {verdict === "allowed" ? (
              <VerdictPill verdict="allowed" />
            ) : (
              // The specimen shows no reason beside the pill; VDP-04 asks for one (the handoff notes).
              <VerdictPill verdict="quarantined" reason={undefined} />
            )}
          </div>
        ))}
      </div>
      <div
        role="region"
        aria-label="Bulk actions"
        className="absolute inset-x-3 bottom-3 z-sticky flex flex-wrap items-center gap-x-3 gap-y-2 rounded-panel border border-border-default bg-bg-raised px-3 py-2 shadow-menu"
      >
        <span className="m-0 text-body-strong text-fg-default">
          3 versions selected
        </span>
        <Button variant="secondary">Approve versions</Button>
        <Button variant="secondary" className="@max-cq-sm/vp:hidden">
          Quarantine versions
        </Button>
        <IconButton variant="ghost" aria-label="More bulk actions">
          <Icon name="more" size={16} />
        </IconButton>
      </div>
    </div>
  );
}

const noop = () => undefined;
const names = Array.from({ length: 40 }, (_, i) => `pkg-${i + 1} 1.0.${i}`);

/** Browser-only scene for the Playwright cases: header primary, scrolling table with the real bulk bar, dialog. */
function Live() {
  const [picked, setPicked] = useState<ReadonlySet<string>>(new Set());
  const toggle = (n: string) =>
    setPicked((prev) => {
      const next = new Set(prev);
      if (!next.delete(n)) next.add(n);
      return next;
    });
  return (
    <div data-fixture="page" className="grid gap-3">
      <PageHeader data-fixture="header" routeKey="registry/upstreams">
        <PageHeaderTitle>Upstreams</PageHeaderTitle>
        <PageHeaderActions
          primary={{ id: "add", label: "Add upstream", onSelect: noop }}
        />
      </PageHeader>
      <div className="@container/x-table w-[600px] max-w-full">
        <StickyScope
          data-fixture="scope"
          className="relative flex h-[320px] flex-col overflow-auto rounded-panel border border-border-default bg-bg-surface"
        >
          {names.map((n) => (
            <label
              key={n}
              data-fixture="row"
              className="flex min-h-row items-center gap-3 border-b border-border-default px-3 text-body"
            >
              <input
                type="checkbox"
                className="m-0 size-4 accent-brand"
                checked={picked.has(n)}
                onChange={() => toggle(n)}
                aria-label={`Select ${n}`}
              />
              <span className="text-mono">{n}</span>
            </label>
          ))}
          <BulkBar
            data-fixture="bar"
            selection={{ mode: "rows", count: picked.size }}
            loadedCount={names.length}
            onClear={() => setPicked(new Set())}
            actions={[
              {
                id: "approve",
                label: "Approve",
                kind: "reversible",
                onSelect: noop,
              },
            ]}
          />
        </StickyScope>
      </div>
      <Dialog>
        <DialogTrigger asChild>
          <Button>Open dialog</Button>
        </DialogTrigger>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Add upstream</DialogTitle>
            <DialogDescription>Create an upstream.</DialogDescription>
          </DialogHeader>
          <DialogBody>Body</DialogBody>
          <DialogFooter>
            <DialogClose asChild>
              <Button>Cancel</Button>
            </DialogClose>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}

export const states = defineStates([
  {
    id: "allowed",
    label: "allowed: primary in the header, bulk bar for selection",
    widths: WIDTHS,
    mask: MASK,
    render: () => <Allowed />,
  },
  {
    id: "live",
    label: "live: header primary, scrolling table with bulk bar, dialog",
    visual: false,
    render: () => <Live />,
  },
]);
