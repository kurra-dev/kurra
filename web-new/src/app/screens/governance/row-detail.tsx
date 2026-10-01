import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";
import { Link } from "@/components/link";

import { Timestamp } from "../../lib/timestamp";
import { ecosystemName } from "../package-detail/ecosystem";
import { packageHref } from "./columns";
import { governanceMessages as t } from "./governance.messages";
import {
  isAutomated,
  setByLabel,
  type GovernanceRow,
} from "./governance-state";

/** The expanded row: every field of the override whole (the reason is clipped in the table), and the way to the package. */
export function RowDetail({ row, zone }: { row: GovernanceRow; zone: string }) {
  return (
    <DescriptionList variant="grid" density="compact">
      <DescriptionListItem
        term={t.detailPackage}
        mono
        copy={{ value: row.name, label: t.copyName }}
      >
        {row.name}
      </DescriptionListItem>
      <DescriptionListItem term={t.detailEcosystem}>
        {ecosystemName(row.ecosystem)}
      </DescriptionListItem>
      <DescriptionListItem term={t.detailScope}>
        {row.version ? t.detailScopeOne(row.version) : t.detailScopeAll}
      </DescriptionListItem>
      <DescriptionListItem term={t.detailSource}>
        {isAutomated(row) ? t.sourceAutomated : t.sourceManual}
      </DescriptionListItem>
      <DescriptionListItem term={t.detailSetBy}>
        {setByLabel(row) || t.automated}
      </DescriptionListItem>
      <DescriptionListItem term={t.detailSetAt}>
        <Timestamp iso={row.set_at} timeZone={zone} />
      </DescriptionListItem>
      <DescriptionListItem term={t.detailReason} className="col-span-full">
        <span className="whitespace-pre-wrap break-words">
          {row.reason || t.noReason}
        </span>
      </DescriptionListItem>
      <DescriptionListItem term={t.detailPage} className="col-span-full">
        <Link href={packageHref(row)}>{t.openPackage}</Link>
      </DescriptionListItem>
    </DescriptionList>
  );
}
