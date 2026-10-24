import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";
import { Link } from "@/components/link";
import { safeKevLinks, type KevEntry } from "@/lib/kev";
import { useKevMessages } from "@/lib/kev.messages";
import { cn } from "@/lib/utils";

/**
 * One catalogue entry's facts in CISA's own words: the CVE, what it is, when CISA listed it, the action it asks for
 * and, when set, its due date for US federal agencies and the ransomware flag. The links are shown as anchors only
 * when they are https links without credentials, each with its host so a look-alike is visible, and say they lead to
 * other sites.
 */
export function KevDetail({
  entry,
  className,
}: {
  entry: KevEntry;
  className?: string;
}) {
  const m = useKevMessages();
  const links = safeKevLinks(entry.reference_urls);
  return (
    <div
      data-slot="kev-detail"
      className={cn("flex min-w-0 flex-col gap-2", className)}
    >
      <DescriptionList variant="grid" density="compact">
        <DescriptionListItem term={m.labelCve} mono>
          {entry.cve}
        </DescriptionListItem>
        <DescriptionListItem term={m.labelVulnerability}>
          {entry.vulnerability_name}
          <span className="block text-small text-fg-muted">
            {m.vendorProduct(entry.vendor_project, entry.product)}
          </span>
        </DescriptionListItem>
        <DescriptionListItem term={m.labelAdded}>
          {m.date(entry.date_added)}
        </DescriptionListItem>
        <DescriptionListItem term={m.labelAction}>
          {entry.required_action}
        </DescriptionListItem>
      </DescriptionList>
      {entry.due_date ? (
        <p data-slot="kev-due" className="m-0 text-small text-fg-muted">
          {m.due(entry.due_date)}
        </p>
      ) : null}
      {entry.known_ransomware_use ? (
        <p data-slot="kev-ransomware" className="m-0 text-body-medium">
          {m.ransomware}
        </p>
      ) : null}
      {links.length > 0 ? (
        <div data-slot="kev-links" className="flex min-w-0 flex-col gap-1">
          <span className="text-small-strong text-fg-default">
            {m.linksLabel}
          </span>
          <ul className="m-0 flex list-none flex-wrap gap-x-4 gap-y-1 p-0">
            {links.map((l) => (
              <li key={l.href} className="min-w-0">
                <Link href={l.href} external>
                  {l.host}
                </Link>
              </li>
            ))}
          </ul>
          <span className="text-small text-fg-muted">{m.linksThirdParty}</span>
        </div>
      ) : null}
    </div>
  );
}
