import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";
import { Timestamp } from "../../lib/timestamp";
import { useActivityMessages } from "./activity.messages";
import { metadataRows } from "./metadata";
import { actorText, tenantLabel, type ActivityRow } from "./rows";

/** A long raw value (a resource path, a detail line): the whole width, a height limit and its own scroll (keyboard reachable). */
export function Raw({ label, children }: { label: string; children: string }) {
  return (
    <div
      tabIndex={0}
      role="group"
      aria-label={label}
      className="focus-ring max-h-32 min-w-0 max-w-full overflow-auto whitespace-pre-wrap break-all rounded-control"
    >
      {children}
    </div>
  );
}

/** The expanded row: every field the API returns, whole, with the ids and the action code copyable. */
export function RowDetail({ row }: { row: ActivityRow }) {
  const t = useActivityMessages();
  const { event } = row;
  const minutes = Math.floor(
    (Date.now() - Date.parse(event.created_at)) / 60000,
  );
  // Recent events also read as "5 minutes ago"; older ones show the exact time only.
  const recent = minutes >= 0 && minutes < 24 * 60;
  return (
    <DescriptionList variant="grid" density="compact">
      <DescriptionListItem term={t.detailTime}>
        <span className="flex min-w-0 items-baseline gap-2">
          <Timestamp iso={event.created_at} />
          {recent ? (
            <span className="text-fg-muted">{t.relativeAgo(minutes)}</span>
          ) : null}
        </span>
      </DescriptionListItem>
      <DescriptionListItem term={t.detailAction} mono>
        {event.action}
      </DescriptionListItem>
      <DescriptionListItem
        term={t.detailActor}
        copy={
          event.actor
            ? { value: actorText(row, t), label: t.copyActor }
            : undefined
        }
      >
        {actorText(row, t)}
      </DescriptionListItem>
      {row.actor.kind === "principal" && row.actor.ciActor ? (
        <DescriptionListItem term={t.detailCiActor}>
          {row.actor.ciActor}
        </DescriptionListItem>
      ) : null}
      {event.actor ? (
        <DescriptionListItem
          term={t.detailActorId}
          mono
          copy={{ value: event.actor, label: t.copyActorId }}
        >
          {event.actor}
        </DescriptionListItem>
      ) : null}
      <DescriptionListItem term={t.detailTenant}>
        {tenantLabel(row, t.organizationLevel)}
      </DescriptionListItem>
      {event.tenant_id ? (
        <DescriptionListItem
          term={t.detailTenantId}
          mono
          copy={{ value: event.tenant_id, label: t.copyTenantId }}
        >
          {event.tenant_id}
        </DescriptionListItem>
      ) : null}
      {event.organization_id ? (
        <DescriptionListItem
          term={t.detailOrganizationId}
          mono
          copy={{ value: event.organization_id, label: t.copyOrganizationId }}
        >
          {event.organization_id}
        </DescriptionListItem>
      ) : null}
      <DescriptionListItem
        term={t.detailResource}
        mono
        className="col-span-full"
      >
        {event.artifact ? (
          <Raw label={t.detailResource}>{event.artifact}</Raw>
        ) : undefined}
      </DescriptionListItem>
      <DescriptionListItem
        term={t.detailDetails}
        mono
        className="col-span-full"
      >
        {event.detail ? (
          <Raw label={t.detailDetails}>{event.detail}</Raw>
        ) : undefined}
      </DescriptionListItem>
      {metadataRows(event.metadata, {
        decision: t.metaDecision,
        ecosystem: t.metaEcosystem,
        package: t.metaPackage,
        appliesTo: t.metaAppliesTo,
        version: t.metaVersion,
        reason: t.metaReason,
        scope: t.metaScope,
        acceptedAdvisories: t.metaAcceptedAdvisories,
        expires: t.metaExpires,
        thisVersion: t.metaThisVersion,
        everyVersion: t.metaEveryVersion,
        anyAdvisory: t.metaAnyAdvisory,
        never: t.metaNever,
        scopes: {
          all: t.metaScopeAll,
          advisory: t.metaScopeAdvisory,
          license: t.metaScopeLicense,
          min_age: t.metaScopeMinAge,
          reputation: t.metaScopeReputation,
          signature: t.metaScopeSignature,
          attestation: t.metaScopeAttestation,
        },
      }).map((row) => (
        <DescriptionListItem
          key={row.key}
          term={row.label}
          className="col-span-full"
        >
          {row.kind === "time" ? (
            <Timestamp iso={row.iso} />
          ) : row.kind === "list" ? (
            <span className="font-mono wrap-anywhere">
              {row.items.join(", ")}
            </span>
          ) : (
            <span className="wrap-anywhere">{row.text}</span>
          )}
        </DescriptionListItem>
      ))}
    </DescriptionList>
  );
}
