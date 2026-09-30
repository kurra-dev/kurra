import { useState, type ReactNode, type Ref } from "react";

import { Badge } from "@/components/badge";
import { Button } from "@/components/button";
import { ConfirmDialog, ConfirmDialogTrigger } from "@/components/confirm-dialog";
import { DescriptionList, DescriptionListItem } from "@/components/description-list";
import { Field, FieldDescription, FieldLabel } from "@/components/field";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import { Skeleton } from "@/components/skeleton";
import { TextInput } from "@/components/text-input";
import { toast } from "@/components/toast";
import { VerdictPill } from "@/components/verdict-pill";

import {
  useClearGovernanceOverride,
  useSetGovernanceOverride,
} from "../../lib/queries/package-detail";
import type {
  ArtifactDetail,
  Decision,
  GovernanceDecision,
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
  if (decision === "allow") return <VerdictPill variant={variant} verdict="allowed" />;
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
  kind: string;
  description: ReactNode;
  verdict?: ReactNode;
  /** The Enterprise feature this row needs, when the org lacks it. */
  locked?: string;
  loading?: boolean;
  children?: ReactNode;
}) {
  return (
    <li
      id={id}
      className="flex flex-col gap-1 py-3 first:pt-0 last:pb-0"
    >
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        <h4 className="text-body-strong text-fg-default">{name}</h4>
        <Badge>{kind}</Badge>
        {!loading && !locked && verdict ? (
          <span className="ms-auto">{verdict}</span>
        ) : null}
      </div>
      {loading ? (
        <Skeleton className="h-2.5 w-48" />
      ) : locked ? (
        <p className="flex flex-wrap items-center gap-2 text-small text-fg-muted">
          <Icon name="lock" size={16} />
          <span>{locked} is an Enterprise feature.</span>
          <Link href={t.pricingHref} external>
            {t.viewPlans}
          </Link>
        </p>
      ) : (
        <>
          <p className="text-small text-fg-muted">{description}</p>
          {children}
        </>
      )}
    </li>
  );
}

function GovernanceRow({
  m,
  a,
  reasonRef,
}: {
  m: PackageDetailModel;
  a: ArtifactDetail;
  reasonRef?: Ref<HTMLInputElement>;
}) {
  const setOverride = useSetGovernanceOverride(m.tenantID);
  const clearOverride = useClearGovernanceOverride(m.tenantID);
  const [reason, setReason] = useState("");
  const [clearError, setClearError] = useState<string | null>(null);
  const [open, setOpen] = useState(false);
  const { ecosystem, name } = a;
  const version = m.selected?.version ?? a.version;
  const g = a.governance;
  const unlocked = m.entitlements.data?.artifact_governance;
  const unavailable = m.canWriteGovernance
    ? undefined
    : { reason: t.needGovernanceWrite };

  const apply = (decision: GovernanceDecision) =>
    setOverride.mutate(
      { ecosystem, name, version, decision, reason },
      {
        onSuccess: () => {
          toast.success(decision === "block" ? t.govDenylisted : t.govIsolated);
          setReason("");
        },
        onError: (err) => toast.error(t.govFailed((err as Error).message)),
      },
    );

  // A quarantine becomes a permanent denylist, carrying the original reasons forward.
  const escalate = () =>
    setOverride.mutate(
      {
        ecosystem,
        name,
        version,
        decision: "block",
        reason: g.reasons?.join("; ") ?? "",
      },
      {
        onSuccess: () => toast.success(t.govEscalated),
        onError: (err) => toast.error(t.govEscalateFailed((err as Error).message)),
      },
    );

  const clear = async () => {
    setClearError(null);
    await clearOverride.mutateAsync({ ecosystem, name, version });
    toast.success(t.govCleared);
  };

  const busy = setOverride.isPending;
  return (
    <LedgerRow
      id="governance-panel"
      name={t.govName}
      kind={t.govKind}
      description={t.govDescription}
      verdict={<DecisionPill decision={g.decision} reasons={g.reasons} />}
      locked={unlocked ? undefined : t.lockedUpsell.governance}
      loading={m.entitlements.isLoading}
    >
      {g.decision === "allow" ? (
        <div className="mt-2 flex flex-col gap-3">
          <Field optional>
            <FieldLabel>{t.govReasonLabel}</FieldLabel>
            <TextInput
              ref={reasonRef}
              value={reason}
              onValueChange={setReason}
              placeholder={t.govReasonPlaceholder}
              unavailable={unavailable}
            />
            {version === "" ? (
              <FieldDescription>{t.govScopeAll}</FieldDescription>
            ) : null}
          </Field>
          <div className="flex flex-wrap items-center gap-2">
            <Button
              variant="danger"
              loading={busy && setOverride.variables?.decision === "block"}
              disabled={busy}
              unavailable={unavailable}
              onClick={() => apply("block")}
            >
              {t.govDenylistAction}
            </Button>
            <Button
              loading={busy && setOverride.variables?.decision === "quarantine"}
              disabled={busy}
              unavailable={unavailable}
              onClick={() => apply("quarantine")}
            >
              {t.govIsolateAction}
            </Button>
          </div>
        </div>
      ) : (
        <div className="mt-2 flex flex-wrap items-center gap-2">
          {g.decision === "quarantine" ? (
            <Button
              variant="danger"
              loading={busy}
              unavailable={unavailable}
              onClick={escalate}
            >
              {t.govEscalate}
            </Button>
          ) : null}
          {g.source === "manual" ? (
            <ConfirmDialog
              open={open}
              onOpenChange={setOpen}
              title={t.govClearTitle}
              effect={t.govClearEffect(a.name, version)}
              scope={version === "" ? t.govScopeAll : t.govClearScope}
              confirmLabel={t.govClearConfirm}
              target={{ kind: "single", name: a.name }}
              impact={{ tenantCount: 1, cachedItemCount: 0, credentialLastUsedAt: null }}
              error={clearError}
              onConfirm={clear}
              onError={(err) => setClearError(t.govClearFailed((err as Error).message))}
            >
              <ConfirmDialogTrigger asChild>
                <Button unavailable={unavailable}>{t.govClear}</Button>
              </ConfirmDialogTrigger>
            </ConfirmDialog>
          ) : (
            <span className="text-small text-fg-muted">{t.govAutomatedNote}</span>
          )}
        </div>
      )}
    </LedgerRow>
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
        evaluated ? t.repEvaluated : rep.status === "error" ? t.repError : rep.reason
      }
      verdict={
        evaluated ? (
          <DecisionPill decision={rep.decision} reasons={rep.reasons} />
        ) : undefined
      }
      locked={m.entitlements.data?.typosquat_detection ? undefined : t.lockedUpsell.reputation}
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
      description={t.aqDescription}
      verdict={<DecisionPill decision={a.governance.decision} reasons={a.governance.reasons} />}
      locked={m.entitlements.data?.advisory_quarantine ? undefined : t.lockedUpsell.advisory}
      loading={m.entitlements.isLoading}
    >
      {a.governance.source === "manual" ? (
        <p className="text-small text-fg-muted">{t.aqOverridden}</p>
      ) : null}
      {matched.length > 0 ? (
        <p className="flex flex-wrap items-center gap-2 text-small text-fg-muted">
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
      <p className="text-small text-fg-muted">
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
      locked={m.entitlements.data?.slsa_provenance ? undefined : t.lockedUpsell.provenance}
      loading={m.entitlements.isLoading}
    >
      {verified && slsa?.slsa ? (
        <DescriptionList>
          <DescriptionListItem term={t.provBuilder}>{slsa.slsa.builder_id}</DescriptionListItem>
          {slsa.slsa.source_ref ? (
            <DescriptionListItem term={t.provRef} mono>{slsa.slsa.source_ref}</DescriptionListItem>
          ) : null}
          {slsa.slsa.workflow_ref ? (
            <DescriptionListItem term={t.provWorkflow} mono>{slsa.slsa.workflow_ref}</DescriptionListItem>
          ) : null}
          <DescriptionListItem term={t.provTrustRoot}>{slsa.slsa.trust_root}</DescriptionListItem>
        </DescriptionList>
      ) : null}
      {slsa?.verified_at ? (
        <p className="text-small text-fg-muted">
          {verified ? t.provVerified : t.provChecked} <Time iso={slsa.verified_at} />.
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
  reasonRef,
}: {
  m: PackageDetailModel;
  artifact: ArtifactDetail;
  reasonRef?: Ref<HTMLInputElement>;
}) {
  const rows = 1 + (a.reputation ? 1 : 0) + (m.isNpm ? 1 : 0) + (m.isNpmPublished ? 1 : 0);
  return (
    <Section
      title={t.trustPanel}
      id="trust-panel"
      description={t.trustSignals(rows)}
    >
      <ul className="flex flex-col divide-y divide-border-default">
        <GovernanceRow m={m} a={a} reasonRef={reasonRef} />
        {a.reputation ? <ReputationRow m={m} a={a} /> : null}
        {m.isNpm ? <AdvisoryRow m={m} a={a} /> : null}
        {m.isNpmPublished ? <ProvenanceRow m={m} a={a} /> : null}
      </ul>
    </Section>
  );
}
