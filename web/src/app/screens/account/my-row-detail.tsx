import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";

import { Timestamp } from "../../lib/timestamp";
import type { MyActivityEvent } from "../../lib/types-account";
import { Raw } from "../activity/row-detail";
import { useAccountMessages } from "./account.messages";

/**
 * The expanded row, as the organization Activity page draws it (same grid, same `Raw` scroll box for long values, the
 * time once with the exact UTC time on hover, the raw action code without a copy button). It shows every field
 * `/me/activity` returns; there is no actor because every row is the person's own.
 */
export function MyRowDetail({
  event,
  zone,
}: {
  event: MyActivityEvent;
  zone: string;
}) {
  const t = useAccountMessages();
  return (
    <DescriptionList variant="grid" density="compact">
      <DescriptionListItem term={t.rowDetailTime}>
        <Timestamp iso={event.created_at} timeZone={zone} />
      </DescriptionListItem>
      <DescriptionListItem term={t.rowDetailAction} mono>
        {event.action}
      </DescriptionListItem>
      <DescriptionListItem term={t.rowDetailTenant}>
        {event.tenant_name}
      </DescriptionListItem>
      <DescriptionListItem
        term={t.rowDetailResource}
        mono
        className="col-span-full"
        copy={
          event.artifact
            ? { value: event.artifact, label: t.copyResource }
            : undefined
        }
      >
        {event.artifact ? (
          <Raw label={t.rowDetailResource}>{event.artifact}</Raw>
        ) : undefined}
      </DescriptionListItem>
      <DescriptionListItem
        term={t.rowDetailDetails}
        mono
        className="col-span-full"
      >
        {event.detail ? (
          <Raw label={t.rowDetailDetails}>{event.detail}</Raw>
        ) : undefined}
      </DescriptionListItem>
    </DescriptionList>
  );
}
