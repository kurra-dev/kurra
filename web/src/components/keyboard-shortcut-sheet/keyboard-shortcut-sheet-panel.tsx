import { useEffect, useId, useMemo, useState, type ReactNode } from "react";

import { DialogBody, DialogHeader, DialogTitle } from "@/components/dialog";
import { Icon } from "@/components/icon";
import {
  Kbd,
  KbdProvider,
  type KbdBinding,
  type KbdMessages,
} from "@/components/kbd";
import { warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";

import type { KeyboardShortcutSheetMessages } from "./keyboard-shortcut-sheet.messages";
import type {
  ShortcutRow,
  ShortcutSheetGroup,
} from "./keyboard-shortcut-sheet.types";
import {
  makeSource,
  useRegistryValue,
  useSnapshotWith,
} from "./shortcut-registry.context";
import { toKbdBinding } from "./shortcuts";

const headingClass =
  "m-0 mb-1 text-overline uppercase text-fg-subtle [letter-spacing:0.06em]";
const rowClass =
  "flex min-h-control items-center justify-between gap-4 data-[unavailable]:[&_kbd]:text-fg-disabled";

function Row({
  row,
  kbdMessages,
}: {
  row: ShortcutRow;
  kbdMessages: Partial<KbdMessages>;
}) {
  return (
    <div
      data-slot="keyboard-shortcut-sheet-row"
      data-unavailable={row.unavailable ? "" : undefined}
      className={rowClass}
    >
      <dt className="m-0 min-w-0 text-body break-words text-fg-default">
        {row.description}
        {row.unavailable ? (
          <span className="block text-small text-fg-muted">
            {row.unavailable.reason}
          </span>
        ) : null}
      </dt>
      <dd className="m-0 inline-flex flex-none shrink-0 items-center gap-1 text-small text-fg-muted">
        <Kbd
          shortcut={row.id}
          usage="reference"
          messages={kbdMessages}
          className="gap-1"
        />
      </dd>
    </div>
  );
}

function Group({
  label,
  rows,
  kbdMessages,
}: {
  label: string;
  rows: readonly ShortcutRow[];
  kbdMessages: Partial<KbdMessages>;
}) {
  const id = useId();
  return (
    <section
      aria-labelledby={id}
      data-slot="keyboard-shortcut-sheet-group"
      className="grid min-w-0 content-start gap-1"
    >
      <h3 id={id} className={headingClass}>
        {label}
      </h3>
      <dl className="m-0 grid">
        {rows.map((row) => (
          <Row key={row.id} row={row} kbdMessages={kbdMessages} />
        ))}
      </dl>
    </section>
  );
}

const columns =
  "grid grid-cols-1 items-start gap-6 compact:gap-4 pointer-coarse:gap-4 @cq-sm/vp:grid-cols-2";

function OpenGroups({
  groups,
  kbdMessages,
}: {
  groups: readonly ShortcutSheetGroup[];
  kbdMessages: Partial<KbdMessages>;
}) {
  const [first, ...rest] = groups;
  if (!first) return null;
  return (
    <div className={columns}>
      <Group label={first.label} rows={first.rows} kbdMessages={kbdMessages} />
      {rest.length > 0 ? (
        <div className="grid min-w-0 content-start gap-5 compact:gap-4 pointer-coarse:gap-4">
          {rest.map((g) => (
            <Group
              key={g.group}
              label={g.label}
              rows={g.rows}
              kbdMessages={kbdMessages}
            />
          ))}
        </div>
      ) : null}
    </div>
  );
}

function Disclosure({
  label,
  pages,
  kbdMessages,
}: {
  label: string;
  pages: {
    page: string;
    label: string;
    groups: readonly ShortcutSheetGroup[];
  }[];
  kbdMessages: Partial<KbdMessages>;
}) {
  const [expanded, setExpanded] = useState(false);
  const panelId = useId();
  return (
    <div
      data-slot="keyboard-shortcut-sheet-more"
      className="border-t border-border-default pt-3"
    >
      <button
        type="button"
        aria-expanded={expanded}
        aria-controls={panelId}
        data-state={expanded ? "expanded" : "collapsed"}
        data-slot="keyboard-shortcut-sheet-disclosure"
        onClick={() => setExpanded((v) => !v)}
        className="focus-ring inline-flex min-h-control cursor-pointer items-center gap-2 rounded-control border-0 bg-transparent p-0 text-body-medium text-fg-default"
      >
        <Icon name={expanded ? "chevron-down" : "chevron-right"} size={16} />
        {label}
      </button>
      <div id={panelId} hidden={!expanded} className="pt-3">
        <div className={columns}>
          {pages.map((p) => (
            <Group
              key={p.page}
              label={p.label}
              rows={p.groups.flatMap((g) => g.rows)}
              kbdMessages={kbdMessages}
            />
          ))}
        </div>
      </div>
    </div>
  );
}

/** Header and body of the sheet: drawn live inside `DialogContent` and static inside `DialogSurface` (states). */
export function KeyboardShortcutSheetPanel({
  messages: m,
  children,
}: {
  messages: KeyboardShortcutSheetMessages;
  children?: ReactNode;
}) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing part name in an error
  const reg = useRegistryValue("KeyboardShortcutSheet");
  const snapshot = useSnapshotWith(m);
  const { defs, access, platform } = reg;

  const kbdMessages = useMemo<Partial<KbdMessages>>(
    () => ({
      modCmd: m.modifierApple,
      modCtrl: m.modifierOther,
      keyEnter: m.enterKey,
      keyEsc: m.escapeKey,
      chordSeparator: m.combinationJoiner,
      sequenceSeparator: m.sequenceJoiner,
    }),
    [m],
  );
  // Rows also name other pages' keys, so keys resolve against the whole catalog, not the active page.
  const source = useMemo(() => {
    const map = new Map<string, KbdBinding>();
    for (const d of defs) {
      if (d.requires && access(d.requires) === "never") continue;
      map.set(d.id, toKbdBinding(d));
    }
    return makeSource(map);
  }, [defs, access]);

  useEffect(() => {
    for (const g of snapshot.open) {
      for (const row of g.rows) {
        const def = defs.find((d) => d.id === row.id);
        if (def && !def.external && !reg.hasHandler(row.id)) {
          warnOnce(
            `ksh:unbound:${row.id}`,
            `Shortcut "${row.id}" is listed but no handler is bound (KSH-02).`,
          );
        }
      }
    }
  }, [snapshot, defs, reg]);

  return (
    <div data-slot="keyboard-shortcut-sheet" className="contents">
      <DialogHeader className="items-center border-b border-border-default @max-cq-sm/vp:py-3">
        <DialogTitle className="text-section">{m.title}</DialogTitle>
      </DialogHeader>
      <DialogBody
        className={cn("gap-6 pt-4 compact:gap-4 pointer-coarse:gap-4")}
      >
        <KbdProvider registry={source} platform={platform}>
          <OpenGroups groups={snapshot.open} kbdMessages={kbdMessages} />
          {reg.platformKnown ? null : (
            <p className="m-0 text-small text-fg-muted">{m.platformNote}</p>
          )}
          {snapshot.otherPages.length > 0 ? (
            <Disclosure
              label={m.otherPages}
              pages={[...snapshot.otherPages]}
              kbdMessages={kbdMessages}
            />
          ) : null}
        </KbdProvider>
        {children}
      </DialogBody>
    </div>
  );
}
