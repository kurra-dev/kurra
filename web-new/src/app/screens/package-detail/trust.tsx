import type { ReactNode } from "react";
import { Trans } from "@lingui/react/macro";

import { Badge } from "@/components/badge";
import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import { Skeleton } from "@/components/skeleton";
import { VerdictPill } from "@/components/verdict-pill";

import type { ArtifactDetail, Decision } from "../../lib/types-package-detail";
import { governanceKind } from "./governance-entries";
import {
  PRICING_HREF,
  usePackageDetailMessages,
} from "./package-detail.messages";
import { DateOnly, Section, Time } from "./parts";
import type { PackageDetailModel } from "./use-package-detail";

export function DecisionPill({
  decision,
  reasons,
  variant,
}: {
  decision: Decision;
  reasons?: readonly string[];
  variant?: "standard" | "header";
}) {
  const t = usePackageDetailMessages();
  if (decision === "allow")
    return <VerdictPill variant={variant} verdict="allowed" />;
  const reason =
    reasons && reasons.length > 0 ? reasons.join("; ") : t.noReason;
  return (
    <VerdictPill variant={variant} verdict="blocked" reason={reason} />
  );
}

/** One signal of the trust ledger. Locked rows say which plan feature is missing, never hide it. */
function LedgerRow({
  id,
  name,
  kind,
  description,
  verdict,
  locked,
  loading,
  children,
}: {
  id?: string;
  name: string;
  /** A short chip, only when it says something the row does not (who decided, how). */
  kind?: string;
  description: ReactNode;
  verdict?: ReactNode;
  /** The sentence that says which Enterprise feature this row needs, when the org lacks it. */
  locked?: string;
  loading?: boolean;
  children?: ReactNode;
}) {
  const t = usePackageDetailMessages();
  return (
    <li id={id} className="flex flex-col gap-1 py-3 first:pt-0 last:pb-0">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        <h4 className="m-0 text-body-strong text-fg-default">{name}</h4>
        {kind ? <Badge>{kind}</Badge> : null}
        {!loading && !locked && verdict ? (
          <span className="ms-auto">{verdict}</span>
        ) : null}
      </div>
      {loading ? (
        <Skeleton className="h-2.5 w-48" />
      ) : locked ? (
        <p className="m-0 flex flex-wrap items-center gap-2 text-small text-fg-muted">
          <Icon name="lock" size={16} />
          <span>{locked}</span>
          <Link href={PRICING_HREF} external>
            {t.viewPlans}
          </Link>
        </p>
      ) : (
        <>
          <p className="m-0 text-small text-fg-muted">{description}</p>
          {children}
        </>
      )}
    </li>
  );
}

/** Only a recorded decision shows here: its reason. Acting on it is in the header's Actions menu. */
function DecisionRow({ a }: { a: ArtifactDetail }) {
  const t = usePackageDetailMessages();
  const g = a.governance;
  if (g.decision === "allow") return null;
  const reason =
    g.reasons && g.reasons.length > 0
      ? g.reasons.join("; ")
      : t.noReason;
  return (
    <LedgerRow
      id="governance-panel"
      name={t.decisionName}
      kind={governanceKind(g.source, t)}
      description={
        <>
          <span className="sr-only">{t.reasonRecorded}: </span>
          {reason}
        </>
      }
      verdict={<DecisionPill decision={g.decision} reasons={g.reasons} />}
    />
  );
}

function ReputationRow({ m, a }: { m: PackageDetailModel; a: ArtifactDetail }) {
  const t = usePackageDetailMessages();
  const rep = a.reputation;
  if (!rep) return null;
  const evaluated = rep.status === "evaluated";
  return (
    <LedgerRow
      id="reputation-panel"
      name={t.repName}
      kind={t.kindAutomatic}
      description={
        evaluated
          ? rep.decision === "allow"
            ? t.repClear
            : rep.decision === "block"
              ? t.repMalicious
              : t.repSuspicious
          : rep.status === "error"
            ? t.repError
            : t.repNotAvailable
      }
      verdict={
        evaluated &&
        rep.decision !== "warn" &&
        rep.decision !== a.governance.decision ? (
          <DecisionPill decision={rep.decision} reasons={rep.reasons} />
        ) : undefined
      }
      locked={
        m.entitled("typosquat_detection") ? undefined : t.lockedReputation
      }
      loading={m.entitlements.isLoading}
    />
  );
}

// Registries whose reported release time is set by the publisher.
const BACKDATABLE = new Set(["go", "composer"]);

function MinimumAgeRow({ m, a }: { m: PackageDetailModel; a: ArtifactDetail }) {
  const t = usePackageDetailMessages();
  const ra = a.release_age;
  if (!ra) return null;
  const blockedPill = (
    <VerdictPill verdict="blocked" reason={ra.reason ?? t.maBlockedFallback} />
  );
  let description: ReactNode;
  let verdict: ReactNode;
  switch (ra.state) {
    case "allowed":
      description = ra.reason ?? t.maAllowed;
      verdict = <VerdictPill verdict="allowed" />;
      break;
    case "blocked":
      description = ra.reason ?? t.maBlockedFallback;
      verdict = blockedPill;
      break;
    case "unknown":
      description = ra.blocked ? t.maUnknownBlocks : t.maUnknownAllows;
      verdict = ra.blocked ? blockedPill : undefined;
      break;
    case "no_policy":
      description = t.maNoPolicy;
      break;
    case "not_applicable":
      description = t.maNotApplicable;
      break;
    case "error":
      description = t.maError;
      break;
    case "locked":
      description = undefined;
      break;
  }
  const locked =
    ra.state === "locked" || !m.entitlements.data?.minimum_age
      ? t.lockedMinimumAge
      : undefined;
  return (
    <LedgerRow
      id="minimum-age-panel"
      name={t.maName}
      kind={t.kindAutomatic}
      description={description}
      verdict={verdict}
      locked={locked}
      loading={m.entitlements.isLoading}
    >
      {ra.state === "allowed" && ra.waived ? (
        <p className="m-0 text-small text-fg-muted">{t.maWaived(ra.waived)}</p>
      ) : null}
      {ra.state === "blocked" && ra.available_at ? (
        <p className="m-0 text-small text-fg-muted">
          <Trans
            id="package-detail.trust.ma-available"
            comment="Says when a version that is too new clears the minimum release age. The placeholder is a calendar date."
          >
            Available from <DateOnly iso={ra.available_at} />.
          </Trans>
        </p>
      ) : null}
      {ra.state === "not_applicable" && BACKDATABLE.has(a.ecosystem) ? (
        <p className="m-0 text-small text-fg-muted">{t.maBackdatable}</p>
      ) : null}
    </LedgerRow>
  );
}

// Ecosystems whose versions are checked against advisories.
const ADVISORY_ECOSYSTEMS = new Set([
  "npm",
  "cargo",
  "go",
  "maven",
  "nuget",
  "pypi",
  "rubygems",
]);

function AdvisoryRow({ m, a }: { m: PackageDetailModel; a: ArtifactDetail }) {
  const t = usePackageDetailMessages();
  const matched = m.advisoryVerdict?.matched_advisory_ids ?? [];
  return (
    <LedgerRow
      id="advisory-panel"
      name={t.aqName}
      kind={t.kindAutomatic}
      description={
        m.advisoryVerdict?.decision === "allow" ? t.aqClear : t.aqDescription
      }
      verdict={
        m.advisoryVerdict &&
        m.advisoryVerdict.decision !== a.governance.decision ? (
          <DecisionPill
            decision={m.advisoryVerdict.decision}
            reasons={m.advisoryVerdict.reasons}
          />
        ) : undefined
      }
      locked={m.entitled("advisory_block") ? undefined : t.lockedAdvisory}
      loading={m.entitlements.isLoading}
    >
      {a.governance.source === "manual" ? (
        <p className="m-0 text-small text-fg-muted">{t.aqOverridden}</p>
      ) : null}
      {matched.length > 0 ? (
        <p className="m-0 flex flex-wrap items-center gap-2 text-small text-fg-muted">
          <span>{t.aqMatched}:</span>
          {matched.map((id) => (
            <Link
              key={id}
              href={`#advisory-${id}`}
              onClick={(e) => {
                e.preventDefault();
                document
                  .getElementById(`advisory-${id}`)
                  ?.scrollIntoView({ block: "start" });
              }}
            >
              {`#${id}`}
            </Link>
          ))}
        </p>
      ) : null}
      <p className="m-0 text-small text-fg-muted">
        {m.advisoryVerdict ? (
          <Trans
            id="package-detail.trust.aq-evaluated"
            comment="Says when the advisory check last ran for this version. The placeholder is a relative time, for example 5 minutes ago."
          >
            Last evaluated <Time iso={m.advisoryVerdict.evaluated_at} />.
          </Trans>
        ) : (
          t.aqNotEvaluated
        )}
      </p>
    </LedgerRow>
  );
}

function ProvenanceRow({ m, a }: { m: PackageDetailModel; a: ArtifactDetail }) {
  const t = usePackageDetailMessages();
  const att = a.attestations;
  // Narrowed once, so slsa and verified_at stay type-safe.
  const slsa = att.kind === "slsa_provenance" ? att : undefined;
  const verified = slsa?.status === "verified";
  const failed = slsa?.status === "failed";
  const repo = slsa?.slsa?.source_repository;
  return (
    <LedgerRow
      id="provenance-panel"
      name={t.provName}
      kind={t.provKind}
      description={
        verified
          ? repo
            ? t.provVerifiedBuild(repo)
            : t.provVerifiedPlain
          : failed
            ? t.provFailed
            : t.provNone
      }
      verdict={
        verified ? (
          <Badge>{t.provBadgeVerified}</Badge>
        ) : failed ? (
          <Badge>{t.provBadgeFailed}</Badge>
        ) : undefined
      }
      locked={m.entitled("slsa_provenance") ? undefined : t.lockedProvenance}
      loading={m.entitlements.isLoading}
    >
      {failed && slsa?.reason ? (
        <p className="m-0 text-small text-fg-muted">{slsa.reason}</p>
      ) : null}
      {verified && slsa?.slsa ? (
        <DescriptionList>
          <DescriptionListItem term={t.provBuilder}>
            {slsa.slsa.builder_id}
          </DescriptionListItem>
          {slsa.slsa.source_ref ? (
            <DescriptionListItem term={t.provRef} mono>
              {slsa.slsa.source_ref}
            </DescriptionListItem>
          ) : null}
          {slsa.slsa.workflow_ref ? (
            <DescriptionListItem term={t.provWorkflow} mono>
              {slsa.slsa.workflow_ref}
            </DescriptionListItem>
          ) : null}
          <DescriptionListItem term={t.provTrustRoot}>
            {slsa.slsa.trust_root}
          </DescriptionListItem>
        </DescriptionList>
      ) : null}
      {slsa?.verified_at ? (
        <p className="m-0 text-small text-fg-muted">
          {verified ? (
            <Trans
              id="package-detail.trust.prov-verified-at"
              comment="Says when provenance was verified. The placeholder is a relative time, for example 5 minutes ago."
            >
              Verified <Time iso={slsa.verified_at} />.
            </Trans>
          ) : (
            <Trans
              id="package-detail.trust.prov-checked-at"
              comment="Says when provenance was last checked and failed. The placeholder is a relative time, for example 5 minutes ago."
            >
              Last checked <Time iso={slsa.verified_at} />.
            </Trans>
          )}
        </p>
      ) : null}
    </LedgerRow>
  );
}

/**
 * governance.decision is the one enforcement outcome (an automatic advisory decision flows into the same field), so
 * it drives the pane header's decision; this panel lists the signals behind it.
 */
export function TrustSection({
  m,
  artifact: a,
}: {
  m: PackageDetailModel;
  artifact: ArtifactDetail;
}) {
  const t = usePackageDetailMessages();
  const att = a.attestations;
  // A real signature check gets its own card (SignatureSection); otherwise one muted line here.
  const noSignature =
    att.kind === "not_available" && m.ecosystem !== "terraform";
  return (
    <Section title={t.trustPanel} id="trust-panel">
      <ul className="m-0 list-none p-0 flex flex-col divide-y divide-border-default">
        <DecisionRow a={a} />
        {a.reputation ? <ReputationRow m={m} a={a} /> : null}
        {a.release_age ? <MinimumAgeRow m={m} a={a} /> : null}
        {ADVISORY_ECOSYSTEMS.has(m.ecosystem) ? (
          <AdvisoryRow m={m} a={a} />
        ) : null}
        {m.isNpmPublished ? <ProvenanceRow m={m} a={a} /> : null}
        {noSignature ? (
          <LedgerRow
            id="signature-panel"
            name={t.sigName}
            description={t.sigNone}
          />
        ) : null}
      </ul>
    </Section>
  );
}
