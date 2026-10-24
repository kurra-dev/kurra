import { Trans } from "@lingui/react/macro";

import { Link } from "@/components/link";
import { isStale } from "@/lib/epss";
import { useFormat } from "@/lib/i18n";
import { cn } from "@/lib/utils";

import { Timestamp } from "./timestamp";

const EPSS_HOME = "https://www.first.org/epss";

export interface EpssFooterProps {
  /** Feed date of the scores in use (YYYY-MM-DD). */
  epssAsOf?: string;
  /** When the scores were last confirmed current; the staleness test uses it over `epssAsOf`. */
  epssSyncedAt?: string;
  /** Newest advisory-data sync activity. */
  osvCheckedAt?: string;
  className?: string;
}

/**
 * The source line for everything that shows exploit likelihood: FIRST's attribution with the score date, the
 * advisory data's own date, and a warning when either is more than three days old. Renders nothing when neither
 * date is known.
 */
export function EpssFooter({
  epssAsOf,
  epssSyncedAt,
  osvCheckedAt,
  className,
}: EpssFooterProps) {
  const format = useFormat();
  if (!epssAsOf && !osvCheckedAt) return null;
  const asOf = epssAsOf
    ? format.dateTime(new Date(`${epssAsOf}T00:00:00Z`), {
        dateStyle: "medium",
        timeZone: "UTC",
      })
    : "";
  const stale =
    (!!epssAsOf && isStale(epssSyncedAt ?? epssAsOf)) ||
    (!!osvCheckedAt && isStale(osvCheckedAt));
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
