/* eslint-disable lingui/no-unlocalized-strings -- key names and developer diagnostics only; the text people read is in the messages hook and the inventory */
import { warnOnce } from "@/hooks";
import type { KbdBinding, KbdKey, KbdNamedKey } from "@/components/kbd";

import type { KeyboardShortcutSheetMessages } from "./keyboard-shortcut-sheet.messages";
import type {
  ShortcutAccess,
  ShortcutBinding,
  ShortcutDefinition,
  ShortcutGroup,
  ShortcutRegistrySnapshot,
  ShortcutRow,
  ShortcutSheetGroup,
  ShortcutViolation,
} from "./keyboard-shortcut-sheet.types";

export const MAX_ROWS_PER_GROUP = 12;
export const MAX_SHORTCUTS = 25;
export const SEQUENCE_TIMEOUT_MS = 1500;
const GROUP_ORDER: readonly ShortcutGroup[] = [
  "navigation",
  "lists-and-tables",
  "page",
  "general",
];
const RESERVED_WITH_MOD = /^(w|t|n|r|l|q|tab|[0-9])$/i;

export function defineShortcut(
  definition: ShortcutDefinition,
): ShortcutDefinition {
  return definition;
}

export class ShortcutRegistrationError extends Error {
  readonly violations: readonly ShortcutViolation[];
  constructor(violations: readonly ShortcutViolation[]) {
    super(
      `Shortcut catalog rejected: ${violations.map((v) => `${v.ruleId} ${v.reason} (${v.ids.join(", ")})`).join("; ")}`,
    );
    this.name = "ShortcutRegistrationError";
    this.violations = violations;
  }
}

const norm = (key: string) => (key.length === 1 ? key.toLowerCase() : key);

/** Identity of a binding inside one scope; the first key of a sequence is tracked separately. */
export function bindingSignature(b: ShortcutBinding): string {
  if (b.shape === "single") return `s:${norm(b.key)}`;
  if (b.shape === "sequence") return `q:${norm(b.keys[0])}>${norm(b.keys[1])}`;
  return `c:${norm(b.key)}`;
}

const scopeKey = (d: ShortcutDefinition) =>
  d.scope === "global" ? "global" : `page:${d.scope.page}`;

type Analysis = {
  violations: ShortcutViolation[];
  offenders: Set<string>;
};

function analyze(defs: readonly ShortcutDefinition[]): Analysis {
  const violations: ShortcutViolation[] = [];
  const offenders = new Set<string>();
  const flag = (
    ruleId: ShortcutViolation["ruleId"],
    ids: string[],
    reason: string,
    offending: string[],
  ) => {
    violations.push({ ruleId, ids, reason });
    offending.forEach((id) => offenders.add(id));
  };

  const seenIds = new Map<string, ShortcutDefinition>();
  const bySig = new Map<string, ShortcutDefinition>();
  const sigsByScope = new Map<string, Map<string, ShortcutDefinition>>();
  const firstKeys = new Map<string, ShortcutDefinition>();
  const globalSigs = new Map<string, ShortcutDefinition>();

  for (const d of defs) {
    if (d.scope === "global") globalSigs.set(bindingSignature(d.binding), d);
  }

  for (const d of defs) {
    if (seenIds.has(d.id)) {
      flag("KSH-09", [d.id], "duplicate id", [d.id]);
      continue;
    }
    seenIds.set(d.id, d);
    const b = d.binding as ShortcutBinding & { alt?: unknown };
    if (b.alt) {
      flag("KSH-09", [d.id], "Alt is not bindable", [d.id]);
      continue;
    }
    if (b.shape === "chord") {
      const key = String(b.key);
      if (RESERVED_WITH_MOD.test(key)) {
        flag("KSH-09", [d.id], `reserved browser or OS key ${key}`, [d.id]);
        continue;
      }
      if (key !== "k" && key !== "Enter") {
        flag("KSH-09", [d.id], "only K and Enter combine with Ctrl or Cmd", [
          d.id,
        ]);
        continue;
      }
    }
    const sig = bindingSignature(d.binding);
    const sk = scopeKey(d);
    const scoped = sigsByScope.get(sk) ?? new Map();
    sigsByScope.set(sk, scoped);
    const clash = scoped.get(sig);
    if (clash) {
      flag("KSH-09", [clash.id, d.id], `duplicate binding in ${sk}`, [d.id]);
      continue;
    }
    if (d.scope !== "global") {
      const g = globalSigs.get(sig);
      if (g && g !== d) {
        flag("KSH-09", [g.id, d.id], "page binding reuses a global key", [
          d.id,
        ]);
        continue;
      }
    }
    if (b.shape === "sequence") {
      const fk = `${sk}|${norm(b.keys[0])}`;
      const single = scoped.get(`s:${norm(b.keys[0])}`);
      if (single) {
        flag(
          "KSH-09",
          [single.id, d.id],
          "sequence starts with a key bound alone",
          [d.id],
        );
        continue;
      }
      firstKeys.set(fk, d);
    } else if (b.shape === "single") {
      const seq = firstKeys.get(`${sk}|${norm(b.key)}`);
      if (seq) {
        flag(
          "KSH-09",
          [seq.id, d.id],
          "key is the start of a sequence in the same scope",
          [d.id],
        );
        continue;
      }
    }
    scoped.set(sig, d);
    bySig.set(`${sk}|${sig}`, d);
  }

  // KSH-05: a view (global plus one page) never holds more than 12 rows in a group.
  const pages = [
    null,
    ...new Set(
      defs.flatMap((d) => (d.scope === "global" ? [] : [d.scope.page])),
    ),
  ];
  const reported = new Set<string>();
  for (const page of pages) {
    const inView = defs.filter(
      (d) =>
        !offenders.has(d.id) && (d.scope === "global" || d.scope.page === page),
    );
    for (const g of GROUP_ORDER) {
      const ids = inView.filter((d) => d.group === g).map((d) => d.id);
      const key = ids.join("|");
      if (ids.length > MAX_ROWS_PER_GROUP && !reported.has(key)) {
        reported.add(key);
        flag(
          "KSH-05",
          ids,
          `group ${g} has ${ids.length} rows, at most ${MAX_ROWS_PER_GROUP}`,
          ids.slice(MAX_ROWS_PER_GROUP),
        );
      }
    }
  }

  if (defs.length > MAX_SHORTCUTS) {
    violations.push({
      ruleId: "KSH-14",
      ids: defs.map((d) => d.id),
      reason: `${defs.length} shortcuts defined, keep it under ${MAX_SHORTCUTS}`,
    });
  }
  return { violations, offenders };
}

/** Duplicate key in one scope, page key reusing a global key, reserved key, a group over 12 rows, over 25 shortcuts. */
export function validateShortcuts(
  definitions: readonly ShortcutDefinition[],
): readonly ShortcutViolation[] {
  return analyze(definitions).violations;
}

/** Dev: KSH-09 and KSH-05 throw, KSH-14 warns. Production: offenders are dropped. */
export function acceptCatalog(
  definitions: readonly ShortcutDefinition[],
): readonly ShortcutDefinition[] {
  const { violations, offenders } = analyze(definitions);
  const hard = violations.filter((v) => v.ruleId !== "KSH-14");
  if (violations.some((v) => v.ruleId === "KSH-14")) {
    warnOnce(
      "ksh:count",
      "More than 25 shortcuts are defined; prefer palette entries (KSH-14).",
    );
  }
  if (hard.length > 0) {
    if (import.meta.env.DEV) throw new ShortcutRegistrationError(hard);
    return definitions.filter((d) => !offenders.has(d.id));
  }
  return definitions;
}

const NAMED: Readonly<Record<string, KbdNamedKey>> = {
  Enter: "Enter",
  Escape: "Esc",
  Esc: "Esc",
  Tab: "Tab",
  Space: "Space",
  " ": "Space",
  ArrowUp: "ArrowUp",
  ArrowDown: "ArrowDown",
  ArrowLeft: "ArrowLeft",
  ArrowRight: "ArrowRight",
};
const toKey = (key: string): KbdKey =>
  key in NAMED ? { named: NAMED[key]! } : { char: key };

const kbdCache = new WeakMap<ShortcutDefinition, KbdBinding>();
/** Referentially stable per definition (the kbd registry source contract). */
export function toKbdBinding(def: ShortcutDefinition): KbdBinding {
  const hit = kbdCache.get(def);
  if (hit) return hit;
  const b = def.binding;
  const out: KbdBinding =
    b.shape === "single"
      ? { form: "key", key: toKey(b.key) }
      : b.shape === "sequence"
        ? { form: "sequence", keys: [toKey(b.keys[0]), toKey(b.keys[1])] }
        : { form: "chord", modifiers: ["mod"], key: toKey(b.key) };
  kbdCache.set(def, out);
  return out;
}

export type SnapshotInput = {
  defs: readonly ShortcutDefinition[];
  page: string | null;
  pageLabels: Readonly<Record<string, string>>;
  access: (requires: string) => ShortcutAccess;
  messages: KeyboardShortcutSheetMessages;
};

function groupLabel(
  g: ShortcutGroup,
  page: string,
  labels: Readonly<Record<string, string>>,
  m: KeyboardShortcutSheetMessages,
): string {
  if (g === "navigation") return m.groupNavigation;
  if (g === "lists-and-tables") return m.groupListsAndTables;
  if (g === "general") return m.groupGeneral;
  return pageLabel(page, labels);
}

export function pageLabel(
  page: string,
  labels: Readonly<Record<string, string>>,
): string {
  const label = labels[page];
  if (label === undefined) {
    warnOnce(
      `ksh:label:${page}`,
      `No page label for "${page}"; showing the id. Pass pageLabels.`,
    );
    return page;
  }
  return label;
}

function toRow(
  def: ShortcutDefinition,
  access: (requires: string) => ShortcutAccess,
  m: KeyboardShortcutSheetMessages,
): ShortcutRow | null {
  const state = def.requires ? access(def.requires) : "granted";
  if (state === "never") return null;
  return {
    id: def.id,
    description: def.description,
    binding: def.binding,
    unavailable:
      state === "denied" && def.requires
        ? { reason: m.requires(def.requires) }
        : null,
  };
}

function groupsOf(
  defs: readonly ShortcutDefinition[],
  page: string,
  input: SnapshotInput,
  m: KeyboardShortcutSheetMessages,
): ShortcutSheetGroup[] {
  const out: ShortcutSheetGroup[] = [];
  for (const g of GROUP_ORDER) {
    const rows = defs
      .filter((d) => d.group === g)
      .map((d) => toRow(d, input.access, m))
      .filter((r): r is ShortcutRow => r !== null);
    if (rows.length === 0) continue;
    out.push({
      group: g,
      label: groupLabel(g, page, input.pageLabels, m),
      rows,
    });
  }
  return out;
}

/** Rows come only from the catalog (KSH-02): current page plus global, other pages apart. */
export function buildSnapshot(input: SnapshotInput): ShortcutRegistrySnapshot {
  const m = input.messages;
  const { defs, page } = input;
  const inView = defs.filter(
    (d) => d.scope === "global" || (page !== null && d.scope.page === page),
  );
  const pages: string[] = [];
  for (const d of defs) {
    if (d.scope !== "global" && d.scope.page !== page) {
      if (!pages.includes(d.scope.page)) pages.push(d.scope.page);
    }
  }
  return {
    open: groupsOf(inView, page ?? "", input, m),
    otherPages: pages
      .map((p) => ({
        page: p,
        label: pageLabel(p, input.pageLabels),
        groups: groupsOf(
          defs.filter((d) => d.scope !== "global" && d.scope.page === p),
          p,
          input,
          m,
        ),
      }))
      .filter((p) => p.groups.length > 0),
  };
}
