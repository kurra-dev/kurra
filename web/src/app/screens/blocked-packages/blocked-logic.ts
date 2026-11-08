import { APP_BASE } from "../../lib/paths";
import type { BlockedEntry } from "../../lib/types-blocked";
import { exceptionSupported, recheckSupported } from "./exception-logic";

/** A reference as shown: its id always, a title, severity and link only when the server knew them. */
export interface ReferenceView {
  id: string;
  title?: string;
  severity?: string;
  href?: string;
}

/** Only web links are followed; anything else (such as a `javascript:` url) is dropped. */
const webHref = (url: string | undefined): string | undefined => {
  if (!url) return undefined;
  try {
    const u = new URL(url);
    return u.protocol === "https:" || u.protocol === "http:" ? url : undefined;
  } catch {
    return undefined;
  }
};

/** The entry's reference ids, each with its described reference when the detail has one (else just the id). */
export function referenceViews(
  e: Pick<BlockedEntry, "reference_ids" | "references">,
): ReferenceView[] {
  const byID = new Map((e.references ?? []).map((r) => [r.id, r]));
  return e.reference_ids.map((id) => {
    const r = byID.get(id);
    const href = webHref(r?.url);
    return {
      id,
      ...(r?.title ? { title: r.title } : {}),
      ...(r?.severity ? { severity: r.severity } : {}),
      ...(href ? { href } : {}),
    };
  });
}

/** The package as one identity string: `name@version`, else the file name, else the name alone. */
export function packageIdentity(
  e: Pick<BlockedEntry, "name" | "version" | "path">,
): string {
  if (e.version) return `${e.name}@${e.version}`;
  return e.path ? `${e.name} (${e.path})` : e.name;
}

/** The package browser's address for the entry's package (and version), hosted or a mirror's, in the current tenant. */
export function packageHref(
  e: Pick<BlockedEntry, "ecosystem" | "name" | "version"> & {
    hosted?: boolean;
  },
): string {
  const q = new URLSearchParams({ ecosystem: e.ecosystem });
  if (e.hosted) q.set("hosted", "true");
  q.set("name", e.name);
  if (e.version) q.set("version", e.version);
  return `${APP_BASE}/packages?${q.toString()}`;
}

export interface RowActions {
  view: boolean;
  recheck: boolean;
  addException: boolean;
  removeException: boolean;
}

/** Which row actions an entry offers: writes need governance:write, and each also depends on the entry's state. */
export function rowActions(
  e: Pick<BlockedEntry, "gate" | "status">,
  canWrite: boolean,
): RowActions {
  const active = e.status === "active";
  return {
    view: true,
    recheck:
      canWrite &&
      recheckSupported(e.gate) &&
      (active || e.status === "excepted"),
    addException: canWrite && exceptionSupported(e.gate) && active,
    removeException: canWrite && e.status === "excepted",
  };
}

export type ActorWho =
  | { kind: "person"; label: string }
  | { kind: "policy" }
  | { kind: "automatic" }
  | { kind: "unknown" };

export type ActorCause =
  | "block_removed"
  | "exception"
  | "recheck"
  | "auto_recheck_resolved"
  | "auto_recheck_excepted"
  | "release_age";

export interface ActorFact {
  who: ActorWho;
  cause?: ActorCause;
}

export type ActorFields = Pick<
  BlockedEntry,
  | "gate"
  | "status"
  | "blocked_by_id"
  | "blocked_by_name"
  | "resolved_by_id"
  | "resolved_by_name"
  | "resolution"
>;

const person = (name?: string, id?: string): ActorWho | undefined => {
  const label = name || id;
  return label ? { kind: "person", label } : undefined;
};

/** Who blocked the entry: the person behind a manual block, otherwise the policy the gate names. */
export function blockedBy(e: ActorFields): ActorFact {
  if (e.gate !== "governance") return { who: { kind: "policy" } };
  return {
    who: person(e.blocked_by_name, e.blocked_by_id) ?? { kind: "unknown" },
  };
}

/** Who ended the block or let it through, and why; undefined while it is active. Never guessed for old rows. */
export function unblockedBy(e: ActorFields): ActorFact | undefined {
  if (e.status === "active") return undefined;
  const who = person(e.resolved_by_name, e.resolved_by_id);
  if (who) return { who, ...(e.resolution ? { cause: e.resolution } : {}) };
  switch (e.resolution) {
    case "recheck":
      return {
        who: { kind: "automatic" },
        cause:
          e.status === "excepted"
            ? "auto_recheck_excepted"
            : "auto_recheck_resolved",
      };
    case "release_age":
      return { who: { kind: "automatic" }, cause: "release_age" };
    case "block_removed":
    case "exception":
      return { who: { kind: "unknown" }, cause: e.resolution };
    default:
      return { who: { kind: "unknown" } };
  }
}
