import { Trans } from "@lingui/react/macro";

import { Link } from "@/components/link";
import { isStale } from "@/lib/epss";
import { useFormat } from "@/lib/i18n";
import { cn } from "@/lib/utils";

import { Timestamp } from "./timestamp";

const EPSS_HOME = "https://www.first.org/epss";
const KEV_HOME = "https://www.cisa.gov/known-exploited-vulnerabilities-catalog";

export interface EpssFooterProps {
  /** Feed date of the scores in use (YYYY-MM-DD). */
  epssAsOf?: string;
  /** When the scores were last confirmed current; the staleness test uses it over `epssAsOf`. */
  epssSyncedAt?: string;
  /** Newest advisory-data sync activity. */
  osvCheckedAt?: string;
  /** UTC date of the CISA known-exploited catalogue in use (YYYY-MM-DD). */
  kevAsOf?: string;
  /** When the catalogue was last confirmed current; the staleness test uses it over `kevAsOf`. */
  kevSyncedAt?: string;
  className?: string;
}

/**
 * The source line for everything that shows exploit signals: FIRST's attribution with the score date, CISA's with the
 * catalogue date and how it is matched, the advisory data's own date, and a warning when any is more than three days
 * old. A source whose date is unknown is left out (it is not reported as unavailable), and nothing renders when none is
 * known.
 */
export function EpssFooter({
  epssAsOf,
  epssSyncedAt,
  osvCheckedAt,
  kevAsOf,
  kevSyncedAt,
  className,
}: EpssFooterProps) {
  const format = useFormat();
  if (!epssAsOf && !osvCheckedAt && !kevAsOf) return null;
  const day = (iso: string) =>
    format.dateTime(new Date(`${iso}T00:00:00Z`), {
      dateStyle: "medium",
      timeZone: "UTC",
    });
  const asOf = epssAsOf ? day(epssAsOf) : "";
  const kevDay = kevAsOf ? day(kevAsOf) : "";
  // The catalogue syncs every four hours, so a sync that has not confirmed it for three days means it is failing.
  const stale =
    (!!epssAsOf && isStale(epssSyncedAt ?? epssAsOf)) ||
    (!!osvCheckedAt && isStale(osvCheckedAt)) ||
    (!!kevAsOf && isStale(kevSyncedAt ?? kevAsOf));
  return (
    <p
      data-slot="epss-footer"
      className={cn("m-0 text-small text-fg-muted", className)}
    >
      {epssAsOf ? (
        <span>
          <Trans
            id="epss.footer.attribution"
            comment="Credits the source of the exploit-likelihood scores and says which day's scores are shown. FIRST.org is a name and links to FIRST's EPSS page. The placeholder is a date such as Oct 22, 2026."
          >
            EPSS scores from{" "}
            <Link href={EPSS_HOME} external>
              FIRST.org
            </Link>
            , as of {asOf}.
          </Trans>{" "}
        </span>
      ) : null}
      {kevAsOf ? (
        <span>
          <Trans
            id="kev.footer.attribution"
            comment="Credits the source of the known-exploited flags, says which day's catalogue is shown and that advisories are matched to it by CVE id. CISA is the US Cybersecurity and Infrastructure Security Agency and links to its catalogue. The placeholder is a date such as Oct 23, 2026."
          >
            KEV catalog from{" "}
            <Link href={KEV_HOME} external>
              CISA
            </Link>
            , as of {kevDay}, matched by CVE id.
          </Trans>{" "}
        </span>
      ) : null}
      {osvCheckedAt ? (
        <span>
          <Trans
            id="epss.footer.advisory-data"
            comment="Says when the advisory data was last synced. The placeholder is a date and time."
          >
            Advisory data as of <Timestamp iso={osvCheckedAt} />.
          </Trans>{" "}
        </span>
      ) : null}
      {stale ? (
        <span data-slot="epss-footer-stale">
          <Trans
            id="epss.footer.stale"
            comment="Warns that the scores or the advisory data are more than three days old."
          >
            Data may be out of date.
          </Trans>
        </span>
      ) : null}
    </p>
  );
}
