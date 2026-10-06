import type { OrgActivityEvent } from "../../lib/types-activity";
import { formatUtcTimestamp } from "@/hooks";

import { formatAuditAction } from "./format";

/** The prefix of a service principal's actor (auth.ServicePrincipalActorPrefix). */
export const PRINCIPAL_ACTOR_PREFIX = "service_principal:";
/** The actor of a change applied from the deployment's own configuration (audit.ActorOperatorConfig). */
export const OPERATOR_ACTOR = "operator:config";

/** Who caused an event, as far as the page can tell. */
export type ActorRef =
  | { kind: "system" }
  | { kind: "operator" }
  | { kind: "principal"; id: string; name?: string; ciActor?: string }
  | { kind: "person"; id: string; name?: string };

/** A row of the table: the API gives events no id, so one is made from the event itself plus its place in the page. */
export interface ActivityRow {
  id: string;
  event: OrgActivityEvent;
  actorName: string | undefined;
  tenantName: string | undefined;
  actor: ActorRef;
}

/** The CI actor of a workload identity exchange, when the event carries one. */
export function ciActorOf(event: OrgActivityEvent): string | undefined {
  const value = event.metadata?.ci_actor;
  return typeof value === "string" && value !== "" ? value : undefined;
}

/** Reads an event's actor: a person (by email when known), a service principal (by name when known), or neither. */
export function actorOf(
  event: OrgActivityEvent,
  people: ReadonlyMap<string, string>,
  principals: ReadonlyMap<string, string>,
): ActorRef {
  const actor = event.actor;
  if (!actor) return { kind: "system" };
  if (actor === OPERATOR_ACTOR) return { kind: "operator" };
  if (actor.startsWith(PRINCIPAL_ACTOR_PREFIX)) {
    const id = actor.slice(PRINCIPAL_ACTOR_PREFIX.length);
    const name = principals.get(id);
    const ciActor = event.action.startsWith("workload_identity.exchange.")
      ? ciActorOf(event)
      : undefined;
    return {
      kind: "principal",
      id,
      ...(name ? { name } : {}),
      ...(ciActor ? { ciActor } : {}),
    };
  }
  const name = people.get(actor);
  return { kind: "person", id: actor, ...(name ? { name } : {}) };
}

/** Ids for a page: identical events (same instant, actor, action and resource) are told apart by an occurrence count. */
export function toRows(
  events: readonly OrgActivityEvent[],
  actors: ReadonlyMap<string, string>,
  tenants: ReadonlyMap<string, string>,
  principals: ReadonlyMap<string, string> = new Map(),
): ActivityRow[] {
  const seen = new Map<string, number>();
  return events.map((event) => {
    const base = [
      event.created_at,
      event.action,
      event.actor,
      event.artifact ?? "",
    ].join("|");
    const n = (seen.get(base) ?? 0) + 1;
    seen.set(base, n);
    return {
      id: `${base}|${n}`,
      event,
      actorName: actors.get(event.actor),
      tenantName: event.tenant_id ? tenants.get(event.tenant_id) : undefined,
      actor: actorOf(event, actors, principals),
    };
  });
}

/** The words for each kind of actor; the page's messages supply them. */
export interface ActorWords {
  systemActor: string;
  operatorActor: string;
  principalActor: (name: string) => string;
  principalViaCi: (principal: string, ciActor: string) => string;
}

/** The first characters of an id, enough to tell service principals apart. */
const shortId = (id: string) => id.slice(0, 8);

/** How the Actor column and the detail name an event's actor. */
export function actorText(row: ActivityRow, m: ActorWords): string {
  const a = row.actor;
  switch (a.kind) {
    case "system":
      return m.systemActor;
    case "operator":
      return m.operatorActor;
    case "principal": {
      const principal = m.principalActor(a.name ?? shortId(a.id));
      return a.ciActor ? m.principalViaCi(principal, a.ciActor) : principal;
    }
    case "person":
      return a.name ?? a.id;
  }
}

/** The tenant's name, its id when the name is unknown, or the given label for an organization-level event. */
export const tenantLabel = (row: ActivityRow, organizationLevel: string) =>
  row.event.tenant_id
    ? (row.tenantName ?? row.event.tenant_id)
    : organizationLevel;

export const rowLabel = (
  row: ActivityRow,
  label: (action: string, when: string) => string,
) =>
  label(
    formatAuditAction(row.event.action),
    formatUtcTimestamp(row.event.created_at),
  );
