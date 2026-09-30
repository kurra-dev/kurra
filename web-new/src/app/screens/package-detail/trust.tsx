import type { ReactNode } from "react";

import { Badge } from "@/components/badge";
import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import { Skeleton } from "@/components/skeleton";
import { VerdictPill } from "@/components/verdict-pill";

import type {
  ArtifactDetail,
  Decision,
  GovernanceStatus,
} from "../../lib/types-package-detail";
import { packageDetailMessages as t } from "./package-detail.messages";
import { Section, Time } from "./parts";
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
  if (decision === "allow")
    return <VerdictPill variant={variant} verdict="allowed" />;
  const reason =
    reasons && reasons.length > 0
      ? reasons.join("; ")
      : t.verdictReasonFallback[decision];
  return (
    <VerdictPill
      variant={variant}
      verdict={decision === "block" ? "blocked" : "quarantined"}
      reason={reason}
    />
  );
}

/** The chip on the Governance row: only a stored override or an automated decision earns one, never the default. */
export function governanceKind(
  source: GovernanceStatus["source"],
): string | undefined {
  if (source === "manual") return t.govKindManual;
  if (source === "automated") return t.govKindAutomated;
  return undefined;
}

/** One signal of the trust ledger. Locked rows say which Enterprise feature is missing, never hide it. */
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
  /** The Enterprise feature this row needs, when the org lacks it. */
  locked?: string;
  loading?: boolean;
  children?: ReactNode;
}) {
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
          <span>{locked} is an Enterprise feature.</span>
          <Link href={t.pricingHref} external>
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
function GovernanceRow({ a }: { a: ArtifactDetail }) {
  const g = a.governance;
  if (g.decision === "allow") return null;
  const reason =
    g.reasons && g.reasons.length > 0
      ? g.reasons.join("; ")
      : t.verdictReasonFallback[g.decision];
  return (
    <LedgerRow
      id="governance-panel"
      name={t.govName}
      kind={governanceKind(g.source)}
      description={
        <>
          <span className="sr-only">{t.govReasonRecorded}: </span>
          {reason}
        </>
      }
      verdict={<DecisionPill decision={g.decision} reasons={g.reasons} />}
    />
  );
}

function ReputationRow({ m, a }: { m: PackageDetailModel; a: ArtifactDetail }) {
  const rep = a.reputation;
  if (!rep) return null;
  const evaluated = rep.status === "evaluated";
  return (
    <LedgerRow
      id="reputation-panel"
      name={t.repName}
      kind={t.repKind}
      description={
        evaluated
          ? rep.decision === "allow"
            ? t.repClear
            : t.repEvaluated
          : rep.status === "error"
            ? t.repError
            : rep.reason
      }
      verdict={
        evaluated && rep.decision !== a.governance.decision ? (
          <DecisionPill decision={rep.decision} reasons={rep.reasons} />
        ) : undefined
      }
      locked={
        m.entitlements.data?.typosquat_detection
          ? undefined
          : t.lockedUpsell.reputation
      }
      loading={m.entitlements.isLoading}
    />
  );
}

function AdvisoryRow({ m, a }: { m: PackageDetailModel; a: ArtifactDetail }) {
  const matched = m.advisoryVerdict?.matched_advisory_ids ?? [];
  return (
    <LedgerRow
      id="advisory-quarantine-panel"
      name={t.aqName}
      kind={t.aqKind}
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
      locked={
        m.entitlements.data?.advisory_quarantine
          ? undefined
          : t.lockedUpsell.advisory
      }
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
          <>
            {t.aqEvaluated} <Time iso={m.advisoryVerdict.evaluated_at} />.
          </>
        ) : (
          t.aqNotEvaluated
        )}
      </p>
    </LedgerRow>
  );
}

function ProvenanceRow({ m, a }: { m: PackageDetailModel; a: ArtifactDetail }) {
  const att = a.attestations;
  // Narrowed once, so slsa and verified_at stay type-safe.
  const slsa = att.kind === "slsa_provenance" ? att : undefined;
  const verified = slsa?.status === "verified";
  const failed = slsa?.status === "failed";
  return (
    <LedgerRow
      id="provenance-panel"
      name={t.provName}
      kind={t.provKind}
      description={
        verified
          ? t.provVerifiedBuild(slsa?.slsa?.source_repository)
          : failed
            ? slsa?.reason || t.provFailed
            : t.provNone
      }
      verdict={
        verified ? (
          <Badge>{t.provVerified}</Badge>
        ) : failed ? (
          <Badge>{t.sbomFailed}</Badge>
        ) : undefined
      }
      locked={
        m.entitlements.data?.slsa_provenance
          ? undefined
          : t.lockedUpsell.provenance
      }
      loading={m.entitlements.isLoading}
    >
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
          {verified ? t.provVerified : t.provChecked}{" "}
          <Time iso={slsa.verified_at} />.
        </p>
      ) : null}
    </LedgerRow>
  );
}

/**
 * governance.decision is the one enforcement outcome (an automated advisory-quarantine decision flows into the same
 * field), so it drives the pane header's verdict; this panel lists the signals behind it.
 */
export function TrustSection({
  m,
  artifact: a,
}: {
  m: PackageDetailModel;
  artifact: ArtifactDetail;
}) {
  const att = a.attestations;
  // A real signature check gets its own card (SignatureSection); otherwise one muted line here.
  const noSignature =
    att.kind === "not_available" && m.ecosystem !== "terraform";
  return (
    <Section title={t.trustPanel} id="trust-panel">
      <ul className="m-0 list-none p-0 flex flex-col divide-y divide-border-default">
        <GovernanceRow a={a} />
        {a.reputation ? <ReputationRow m={m} a={a} /> : null}
        {m.isNpm ? <AdvisoryRow m={m} a={a} /> : null}
        {m.isNpmPublished ? <ProvenanceRow m={m} a={a} /> : null}
        {noSignature ? (
          <LedgerRow
            id="signature-panel"
            name={t.sigName}
            description={att.reason}
          />
        ) : null}
      </ul>
    </Section>
  );
}
