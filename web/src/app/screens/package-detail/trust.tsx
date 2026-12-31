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
import { useEpssMessages } from "@/lib/epss.messages";
import { useKevMessages } from "@/lib/kev.messages";
import { useFormat } from "@/lib/i18n";

import type {
  ArtifactDetail,
  RegistrySignature,
} from "../../lib/types-package-detail";
import { revealAdvisory } from "./advisory-reveal";
import {
  MATCHED_ADVISORIES_SHOWN,
  summariseMatched,
  type MatchedAdvisories,
} from "./advisory-summary";
import { useSigningKeys } from "../../lib/queries/signing-keys";
import {
  findSigningKey,
  hostedKeyUrl,
  registryIdOfStorageKey,
  signingKeyName,
} from "../registry-common/signing-keys-model";
import { isEcosystem } from "./format";
import { governanceKind } from "./governance-entries";
import {
  PRICING_HREF,
  usePackageDetailMessages,
  type PackageDetailMessages,
} from "./package-detail.messages";
import { DateOnly, Section, Time } from "./parts";
import type { PackageDetailModel } from "./use-package-detail";

export function DecisionPill({
  decision,
  variant,
}: {
  /** Anything but "allow" reads as blocked. */
  decision: string;
  variant?: "standard" | "header";
}) {
  if (decision === "allow")
    return <VerdictPill variant={variant} verdict="allowed" />;
  return <VerdictPill variant={variant} verdict="blocked" />;
}

/**
 * A check that did not run or had nothing to decide. Neutral, not a verdict; `warn` adds a warning glyph when the row
 * says what the skipped check would have looked at (known advisories), without changing the colour.
 */
function SkippedPill({ warn = false }: { warn?: boolean }) {
  const t = usePackageDetailMessages();
  return (
    <Badge leading={warn ? <Icon name="warning" size={12} /> : undefined}>
      {t.skipped}
    </Badge>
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

/** The matching advisories counted by severity, as words: "8 critical and 3 high". */
function breakdownText(
  summary: MatchedAdvisories,
  t: PackageDetailMessages,
  format: ReturnType<typeof useFormat>,
): string {
  return format.list(
    summary.byLevel.map((b) => t.aqLevelCount(b.level, b.count)),
  );
}

/**
 * Only a recorded decision shows here: its reason. Acting on it is in the header's Actions menu. An automatic block
 * by many advisories would list a title each, so it is a count with a severity breakdown instead (the advisory
 * check row and the Advisories panel have the detail).
 */
function DecisionRow({ m, a }: { m: PackageDetailModel; a: ArtifactDetail }) {
  const t = usePackageDetailMessages();
  const format = useFormat();
  const g = a.governance;
  if (g.decision === "allow") return null;
  const verdict = m.advisoryVerdict;
  const matched = verdict?.matched_advisory_ids ?? [];
  const advisories = a.vulnerabilities.advisories ?? [];
  const summarised =
    g.decision === "block" &&
    g.source === "automated" &&
    verdict?.decision === "block" &&
    matched.length > MATCHED_ADVISORIES_SHOWN;
  if (summarised) {
    const summary = summariseMatched(matched, advisories);
    const covered = new Set([
      ...(verdict.reasons ?? []),
      ...advisories.map((x) => x.title),
    ]);
    const others = (g.reasons ?? []).filter((r) => !covered.has(r));
    return (
      <LedgerRow
        id="governance-panel"
        name={t.decisionName}
        kind={governanceKind(g.source, t)}
        description={
          <>
            <span className="sr-only">{t.reasonRecorded}: </span>
            {t.decisionByAdvisories(
              summary.total,
              breakdownText(summary, t, format),
            )}
            {others.length > 0 ? (
              <span className="mt-1 block">{others.join("; ")}</span>
            ) : null}
          </>
        }
        verdict={<DecisionPill decision={g.decision} />}
      />
    );
  }
  const reason =
    g.reasons && g.reasons.length > 0 ? g.reasons.join("; ") : t.noReason;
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
      verdict={<DecisionPill decision={g.decision} />}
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
            : rep.status === "no_data"
              ? t.repNoData
              : t.repNotAvailable
      }
      verdict={
        evaluated ? (
          <DecisionPill
            decision={rep.decision === "block" ? "block" : "allow"}
          />
        ) : (
          <SkippedPill />
        )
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
  const blockedPill = <VerdictPill verdict="blocked" />;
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
      verdict = ra.blocked ? blockedPill : <VerdictPill verdict="allowed" />;
      break;
    case "no_policy":
      description = t.maNoPolicy;
      verdict = <SkippedPill />;
      break;
    case "not_applicable":
      description = t.maNotApplicable;
      verdict = <SkippedPill />;
      break;
    case "error":
      description = t.maError;
      verdict = <SkippedPill />;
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
      {ra.state === "not_applicable" &&
      !a.hosted &&
      BACKDATABLE.has(a.ecosystem) ? (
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
  "homebrew",
]);

function AdvisoryRow({ m, a }: { m: PackageDetailModel; a: ArtifactDetail }) {
  const t = usePackageDetailMessages();
  const epss = useEpssMessages();
  const kev = useKevMessages();
  // With blocking off a stored verdict was not checked against any threshold.
  const off = a.advisory_check?.enabled === false;
  const verdict = off ? undefined : m.advisoryVerdict;
  const skipped = !verdict;
  const known = a.vulnerabilities.advisories?.length ?? 0;
  const matched = verdict?.matched_advisory_ids ?? [];
  const summary = summariseMatched(matched, a.vulnerabilities.advisories ?? []);
  const shownIds = summary.ids.slice(0, MATCHED_ADVISORIES_SHOWN);
  const hidden = summary.total - shownIds.length;
  return (
    <LedgerRow
      id="advisory-panel"
      name={t.aqName}
      kind={t.kindAutomatic}
      description={
        off
          ? t.aqOff
          : skipped && a.advisory_check
            ? t.aqPending
            : verdict?.decision === "allow"
              ? t.aqClear
              : summary.total > 0
                ? t.aqMatchedDescription(summary.total)
                : t.aqDescription
      }
      verdict={
        verdict ? (
          <DecisionPill decision={verdict.decision} />
        ) : (
          <SkippedPill warn={known > 0} />
        )
      }
      locked={m.entitled("advisory_block") ? undefined : t.lockedAdvisory}
      loading={m.entitlements.isLoading}
    >
      {skipped && known > 0 ? (
        <p
          data-slot="advisory-known"
          className="m-0 flex flex-wrap items-center gap-x-2 gap-y-1 text-small text-fg-muted"
        >
          <span>{t.aqKnownAdvisories(known)}</span>
          <Link
            href="#advisories-panel"
            onClick={(e) => {
              e.preventDefault();
              document
                .getElementById("advisories-panel")
                ?.scrollIntoView({ block: "start" });
            }}
          >
            {t.aqSeeAdvisories}
          </Link>
        </p>
      ) : null}
      {a.governance.source === "manual" ? (
        <p className="m-0 text-small text-fg-muted">{t.aqOverridden}</p>
      ) : null}
      {summary.kevCount > 0 ? (
        <p data-slot="advisory-kev" className="m-0 text-small text-fg-muted">
          {kev.summaryCount(summary.kevCount)}
        </p>
      ) : null}
      {summary.elevated > 0 ? (
        <p
          data-slot="advisory-elevated"
          className="m-0 text-small text-fg-muted"
        >
          {epss.elevatedCount(summary.elevated)}
        </p>
      ) : null}
      {matched.length > 0 ? (
        <p className="m-0 flex flex-wrap items-center gap-x-2 gap-y-1 text-small text-fg-muted">
          {hidden > 0 ? <span>{t.aqMostSevere}:</span> : null}
          {shownIds.map((id) => (
            <Link
              key={id}
              href={`#advisory-${id}`}
              onClick={(e) => {
                e.preventDefault();
                revealAdvisory(id);
              }}
            >
              {`#${id}`}
            </Link>
          ))}
          {hidden > 0 ? (
            <Link
              href="#advisories-panel"
              onClick={(e) => {
                e.preventDefault();
                document
                  .getElementById("advisories-panel")
                  ?.scrollIntoView({ block: "start" });
              }}
            >
              {t.aqMoreInPanel(hidden)}
            </Link>
          ) : null}
        </p>
      ) : null}
      {verdict ? (
        <p className="m-0 text-small text-fg-muted">
          <Trans
            id="package-detail.trust.aq-evaluated"
            comment="Says when the advisory check last ran for this version. The placeholder is a relative time, for example 5 minutes ago."
          >
            Last evaluated <Time iso={verdict.evaluated_at} />.
          </Trans>
        </p>
      ) : a.advisory_check ? null : (
        <p className="m-0 text-small text-fg-muted">{t.aqNotEvaluated}</p>
      )}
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
      {failed && slsa?.claimed ? (
        <>
          <p className="m-0 text-small text-fg-muted">{t.provClaimedIntro}</p>
          <DescriptionList>
            {slsa.claimed.builder_id ? (
              <DescriptionListItem term={t.provBuilder}>
                {slsa.claimed.builder_id}
              </DescriptionListItem>
            ) : null}
            {slsa.claimed.source_repository ? (
              <DescriptionListItem term={t.provTermRepository}>
                {slsa.claimed.source_repository}
              </DescriptionListItem>
            ) : null}
            {slsa.claimed.source_ref ? (
              <DescriptionListItem term={t.provRef} mono>
                {slsa.claimed.source_ref}
              </DescriptionListItem>
            ) : null}
            {slsa.claimed.workflow_ref ? (
              <DescriptionListItem term={t.provWorkflow} mono>
                {slsa.claimed.workflow_ref}
              </DescriptionListItem>
            ) : null}
          </DescriptionList>
        </>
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
 * What the upstream registry publishes for a version, and whether the file matches it. Generic: any ecosystem whose
 * upstream publishes something to check gets this row from the API's `registry_signature`, and the state is shown to
 * everyone. The `scheme` says what was compared and so how the row reads: a signature over the registry's metadata
 * (npm), or the file's hash against a signed public log (Go). Only enforcing it is a plan feature, so the lock is a
 * footnote rather than a hidden row.
 */
/**
 * The key that verified a hosted file, with what the tenant registered it as when the caller can read the registry's
 * keys: its label and fingerprint, a note if it was revoked since, and a link to it on the registry.
 */
function VerifyingKey({
  m,
  rs,
  registryId,
  term,
}: {
  m: PackageDetailModel;
  rs: RegistrySignature;
  registryId: string;
  term: string;
}) {
  const t = usePackageDetailMessages();
  const keys = useSigningKeys(m.tenantID, registryId, true);
  const key = findSigningKey(keys.data?.data ?? [], rs.key_id);
  return (
    <>
      <DescriptionList>
        <DescriptionListItem term={term} mono>
          {rs.key_id}
        </DescriptionListItem>
        {key?.label ? (
          <DescriptionListItem term={t.hsKeyLabel}>
            {key.label}
          </DescriptionListItem>
        ) : null}
        {key ? (
          <DescriptionListItem term={t.hsKeyFingerprint} mono>
            <span className="break-all">{key.fingerprint}</span>
          </DescriptionListItem>
        ) : null}
      </DescriptionList>
      {key?.revoked_at ? (
        <p className="m-0 text-small text-fg-muted">{t.hsKeyRevoked}</p>
      ) : null}
      {key ? (
        <Link href={hostedKeyUrl(registryId, key.id)}>
          {t.hsKeyView(signingKeyName(key))}
        </Link>
      ) : null}
    </>
  );
}

function RegistrySignatureRow({
  m,
  rs,
  id = "registry-signature-panel",
  registryId,
}: {
  m: PackageDetailModel;
  rs: RegistrySignature;
  /** A second row of this kind (the build attestation) needs an id of its own. */
  id?: string;
  /** The hosted registry the file is in, when known: its keys are looked up to say more about the one that verified. */
  registryId?: string | undefined;
}) {
  const t = usePackageDetailMessages();
  const checksum = rs.scheme === "checksum_database";
  // A hosted registry judged the file when it was published; no tenant policy rules on it.
  const hosted = rs.enforced_at === "publish";
  // What carried the signature differs by ecosystem, and the sentence says so.
  const hostedVerified = isEcosystem(m.ecosystem, "terraform")
    ? t.hsVerifiedTerraform
    : isEcosystem(m.ecosystem, "maven")
      ? t.hsVerifiedMaven
      : isEcosystem(m.ecosystem, "helm")
        ? t.hsVerifiedHelm
        : t.hsVerified;
  const words = hosted
    ? {
        name: t.hsName,
        verified: hostedVerified,
        unsigned: t.hsUnsigned,
        invalid: t.hsInvalid,
        unverifiable: t.hsUnverifiable,
        notApplicable: t.hsUnverifiable,
        notRecorded: t.hsNotRecorded,
        notRecordedPending: t.hsNotRecorded,
        key: t.rsKey,
        invalidBadge: t.rsBadgeInvalid,
      }
    : rs.scheme === "attestation"
      ? {
          name: t.atName,
          verified: t.atVerified,
          unsigned: t.atUnsigned,
          invalid: t.atInvalid,
          unverifiable: t.atUnverifiable,
          notApplicable: t.atNotApplicable,
          notRecorded: t.atNotRecorded,
          notRecordedPending: t.atNotRecordedPending,
          // Who built the file is in the Provenance panel, so this row has no key box.
          key: undefined,
          invalidBadge: t.rsBadgeInvalid,
        }
      : checksum
        ? {
            name: t.cdName,
            verified: t.cdVerified,
            // A log has no "unsigned": a version it does not list simply could not be checked.
            unsigned: t.cdUnverifiable,
            invalid: t.cdInvalid,
            unverifiable: t.cdUnverifiable,
            notApplicable: t.cdNotApplicable,
            notRecorded: t.cdNotRecorded,
            notRecordedPending: t.cdNotRecordedPending,
            // The log's name is not shown: nobody needs to read it, so this scheme has no key box.
            key: undefined,
            invalidBadge: t.cdBadgeMismatch,
          }
        : {
            name: t.rsName,
            verified: t.rsVerified,
            unsigned: t.rsUnsigned,
            invalid: t.rsInvalid,
            unverifiable: t.rsUnverifiable,
            notApplicable: t.rsNotApplicable,
            notRecorded: t.rsNotRecorded,
            notRecordedPending: t.rsNotRecordedPending,
            key: t.rsKey,
            invalidBadge: t.rsBadgeInvalid,
          };
  let description: ReactNode;
  let verdict: ReactNode;
  switch (rs.state) {
    case "verified":
      description = words.verified;
      verdict = <VerdictPill verdict="allowed" />;
      break;
    case "unsigned":
      description = words.unsigned;
      verdict = (
        <Badge>
          {rs.scheme === "attestation"
            ? t.atBadgeUnattested
            : checksum
              ? t.rsBadgeUnverified
              : t.rsBadgeUnsigned}
        </Badge>
      );
      break;
    case "invalid":
      description = words.invalid;
      verdict = <Badge>{words.invalidBadge}</Badge>;
      break;
    case "unverifiable":
      description = words.unverifiable;
      verdict = <Badge>{t.rsBadgeUnverified}</Badge>;
      break;
    case "not_applicable":
      description = words.notApplicable;
      verdict = <SkippedPill />;
      break;
    case "not_recorded":
      description = rs.pending ? words.notRecordedPending : words.notRecorded;
      verdict = <Badge>{t.rsBadgeNotChecked}</Badge>;
      break;
    case "error":
      description = t.rsError;
      verdict = <SkippedPill />;
      break;
  }
  if (rs.blocked) verdict = <VerdictPill verdict="blocked" />;

  const attestation = rs.scheme === "attestation";
  const policyLine =
    rs.policy === "require"
      ? attestation
        ? t.atPolicyRequire
        : t.rsPolicyRequire
      : rs.policy === "warn"
        ? attestation
          ? t.atPolicyWarn
          : t.rsPolicyWarn
        : rs.policy === "off"
          ? attestation
            ? t.atPolicyOff
            : t.rsPolicyOff
          : undefined;
  // Only a caller who can read the plan sees it lock; the policy itself needs governance:read.
  const locked =
    !hosted && !m.entitlements.isLoading && !m.entitled("registry_signatures");
  // A failing state says why in the server's words, when they add something.
  const reasonLine =
    rs.reason && (rs.state === "invalid" || rs.state === "unverifiable")
      ? rs.reason
      : undefined;
  return (
    <LedgerRow
      id={id}
      name={words.name}
      description={
        policyLine ? (
          <>
            {description} {policyLine}
          </>
        ) : (
          description
        )
      }
      verdict={verdict}
    >
      {reasonLine ? (
        <p className="m-0 text-small text-fg-muted">{reasonLine}</p>
      ) : null}
      {rs.state === "verified" && rs.key_id && words.key ? (
        hosted && registryId && m.canAdminRegistries ? (
          <VerifyingKey
            m={m}
            rs={rs}
            registryId={registryId}
            term={words.key}
          />
        ) : (
          <DescriptionList>
            <DescriptionListItem term={words.key} mono>
              {rs.key_id}
            </DescriptionListItem>
          </DescriptionList>
        )
      ) : null}
      {rs.verified_at ? (
        <p className="m-0 text-small text-fg-muted">
          <Trans
            id="package-detail.trust.rs-verified-at"
            comment="Says when a version was last checked against what its upstream publishes. The placeholder is a relative time, for example 5 minutes ago."
          >
            Last checked <Time iso={rs.verified_at} />.
          </Trans>
        </p>
      ) : null}
      {rs.policy_reason && (rs.blocked || rs.policy === "warn") ? (
        <p className="m-0 text-small text-fg-muted">{rs.policy_reason}</p>
      ) : null}
      {locked ? (
        <p className="m-0 flex flex-wrap items-center gap-2 text-small text-fg-muted">
          <Icon name="lock" size={16} />
          <span>
            {attestation ? t.lockedAttestations : t.lockedRegistrySignatures}
          </span>
          <Link href={PRICING_HREF} external>
            {t.viewPlans}
          </Link>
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
  // A real signature check gets its own card (SignatureSection); otherwise one muted line here, unless the registry's
  // own signature has a row of its own.
  const noSignature =
    att.kind === "not_available" &&
    !isEcosystem(m.ecosystem, "terraform") &&
    !a.registry_signature;
  return (
    <Section title={t.trustPanel} id="trust-panel">
      <ul className="m-0 list-none p-0 flex flex-col divide-y divide-border-default">
        <DecisionRow m={m} a={a} />
        {a.reputation ? <ReputationRow m={m} a={a} /> : null}
        {a.release_age ? <MinimumAgeRow m={m} a={a} /> : null}
        {ADVISORY_ECOSYSTEMS.has(m.ecosystem) ? (
          <AdvisoryRow m={m} a={a} />
        ) : null}
        {a.registry_signature ? (
          <RegistrySignatureRow
            m={m}
            rs={a.registry_signature}
            registryId={
              a.hosted ? registryIdOfStorageKey(a.storage_key) : undefined
            }
          />
        ) : null}
        {a.upstream_attestation ? (
          <RegistrySignatureRow
            m={m}
            rs={a.upstream_attestation}
            id="upstream-attestation-panel"
          />
        ) : null}
        {m.hasPublishedProvenance ? <ProvenanceRow m={m} a={a} /> : null}
        {noSignature ? (
          <LedgerRow
            id="signature-panel"
            name={t.sigName}
            description={
              isEcosystem(m.ecosystem, "homebrew")
                ? t.sigHomebrewAttestation
                : t.sigNone
            }
            verdict={<SkippedPill />}
          />
        ) : null}
      </ul>
    </Section>
  );
}
