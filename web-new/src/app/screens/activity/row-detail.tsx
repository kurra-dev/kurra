import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";
import { formatUtcLabel } from "../../lib/time";
import { Timestamp } from "../../lib/timestamp";
import { activityMessages as t } from "./activity.messages";
import { actorLabel, tenantLabel, type ActivityRow } from "./rows";

/** A long raw value (a resource path, a detail line): the whole width, a height limit and its own scroll (keyboard reachable). */
function Raw({ label, children }: { label: string; children: string }) {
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
  const { event } = row;
  return (
    <DescriptionList variant="grid" density="compact">
      <DescriptionListItem term={t.detailTime}>
        <Timestamp iso={event.created_at} />
      </DescriptionListItem>
      <DescriptionListItem term={t.detailTimeUtc} mono>
        {formatUtcLabel(event.created_at)}
      </DescriptionListItem>
      <DescriptionListItem
        term={t.detailAction}
        mono
        copy={{ value: event.action, label: t.copyActionCode }}
      >
        {event.action}
      </DescriptionListItem>
      <DescriptionListItem term={t.detailActor}>
        {actorLabel(row) ?? t.systemActor}
      </DescriptionListItem>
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
        {tenantLabel(row)}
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
    </DescriptionList>
  );
}
