// Copy for known-exploited (CISA KEV) entries, in the active locale. Every "exploited in the wild" claim is CISA's
// and says so; it never says "blocked" (kurra does not block on the catalogue), never "attack", and never implies
// that CISA endorses kurra. Call the hook once per component.
import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

import { useFormat } from "@/lib/i18n";

export function useKevMessages() {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(() => {
    // Dates arrive as YYYY-MM-DD with no time zone: read them as UTC so a viewer's zone cannot shift the day.
    const date = (iso: string): string =>
      format.dateTime(new Date(`${iso}T00:00:00Z`), {
        dateStyle: "medium",
        timeZone: "UTC",
      });

    return {
      date,
      badgeLabel: t({
        id: "kev.badge.label",
        message: "Known exploited (CISA)",
        comment:
          "Badge on an advisory whose CVE is on CISA's Known Exploited Vulnerabilities list. CISA is the US Cybersecurity and Infrastructure Security Agency; keep the name.",
      }),
      /** "+2" after the badge when the advisory has more than one entry. */
      more: (count: number): string =>
        t({
          id: "kev.badge.more",
          message: `+${{ count }}`,
          comment:
            "Appended to the known-exploited badge when an advisory has several catalogue entries. The placeholder is how many more there are beyond the one shown.",
        }),
      /** What a screen reader hears first, before the visible label. */
      srName: (cve: string, more: number): string =>
        more > 0
          ? t({
              id: "kev.badge.sr-more",
              message: `CISA Known Exploited Vulnerabilities list: ${{ cve }} and ${{ count: more }} more`,
              comment:
                "Spoken name of the known-exploited badge when an advisory has several entries. The first placeholder is a CVE id, the second how many more entries there are.",
            })
          : t({
              id: "kev.badge.sr",
              message: `CISA Known Exploited Vulnerabilities list: ${{ cve }}`,
              comment:
                "Spoken name of the known-exploited badge. The placeholder is a CVE id.",
            }),
      tooltip: (cve: string): string =>
        t({
          id: "kev.tooltip",
          message: `CISA lists ${{ cve }} as exploited in the wild.`,
          comment:
            "Tooltip of the known-exploited badge. The placeholder is a CVE id; CISA is the US Cybersecurity and Infrastructure Security Agency.",
        }),
      labelCve: t({
        id: "kev.label.cve",
        message: "CVE",
        comment:
          "Label of the CVE id in the known-exploited details. CVE is the standard name for a published vulnerability id; keep it.",
      }),
      labelVulnerability: t({
        id: "kev.label.vulnerability",
        message: "Vulnerability",
        comment:
          "Label of the vulnerability's title in the known-exploited details, for example a vendor and product followed by the kind of flaw.",
      }),
      labelAdded: t({
        id: "kev.label.added",
        message: "On CISA's list since",
        comment:
          "Label of the date CISA added a vulnerability to its Known Exploited Vulnerabilities list.",
      }),
      labelAction: t({
        id: "kev.action.label",
        message: "Required action (CISA)",
        comment:
          "Label of the remediation CISA asks for. It is CISA's text and Kurra does not enforce it.",
      }),
      // CISA's own vendor and product names, side by side: names, not copy, so there is nothing to translate.
      vendorProduct: (vendor: string, product: string): string =>
        `${vendor} ${product}`,
      ransomware: t({
        id: "kev.ransomware",
        message: "Known to be used in ransomware campaigns.",
        comment:
          "Shown when CISA's catalogue says a vulnerability is known to be used in ransomware campaigns.",
      }),
      due: (iso: string): string =>
        t({
          id: "kev.due",
          message: `CISA's due date for US federal agencies: ${{ date: date(iso) }}`,
          comment:
            "CISA's remediation due date, which applies to US federal civilian agencies and not to anyone else. The placeholder is a date.",
        }),
      linksLabel: t({
        id: "kev.links.label",
        message: "Links from the catalogue",
        comment:
          "Heading above the links CISA's catalogue lists for a vulnerability. They include CISA's own pages and other sites'.",
      }),
      linksThirdParty: t({
        id: "kev.links.third-party",
        message: "These links go to other sites.",
        comment:
          "Note under the catalogue links: most of them lead away from Kurra and CISA.",
      }),
      /** The extra line under "Patch first" when the advisory is on the catalogue. */
      priorityReason: t({
        id: "kev.priority.reason",
        message: "Listed as exploited in the wild by CISA.",
        comment:
          "Reason shown under the Patch first advice when an advisory's CVE is on CISA's Known Exploited Vulnerabilities list.",
      }),
      /** The row detail's pointer to per-advisory facts, which only the package page carries. */
      perAdvisoryHint: t({
        id: "kev.per-advisory-hint",
        message: "The package page shows the catalogue entry of each advisory.",
        comment:
          "Note in a security-advisories row detail: the entry shown is the row's most significant one, and each advisory's own is on the package page.",
      }),
      columnHeader: t({
        id: "kev.column-signals",
        message: "Exploit signals",
        comment:
          "Column header of the advisories table: how likely an advisory is to be exploited (EPSS) and whether CISA lists it as exploited.",
      }),
      summaryCount: (count: number): string =>
        t({
          id: "kev.summary.count",
          message: plural(count, {
            one: "# advisory has a CVE on CISA's Known Exploited Vulnerabilities list",
            other:
              "# advisories have CVEs on CISA's Known Exploited Vulnerabilities list",
          }),
          comment:
            "Summary in the package's trust rows: how many matched advisories have a CVE on CISA's Known Exploited Vulnerabilities list. The match is by CVE id.",
        }),
    };
  }, [t, format]);
}
