/* eslint-disable lingui/no-unlocalized-strings -- the only strings here are component names in developer errors */
import { useId, type ComponentProps } from "react";

import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";
import {
  DrawerBody,
  DrawerFooter,
  DrawerHeader,
  DrawerTitle,
} from "@/components/drawer";
import { ECOSYSTEM_NAMES, EcosystemTile } from "@/components/ecosystem-tile";
import type { Ecosystem } from "@/components/ecosystem-tile";
import {
  Field,
  FieldDescription,
  FieldFormScope,
  FieldLabel,
} from "@/components/field";
import { Icon } from "@/components/icon";
import { InlineAlert } from "@/components/inline-alert";
import { Kbd, useAriaKeyShortcuts } from "@/components/kbd";
import { Link } from "@/components/link";
import { TextareaControl } from "@/components/textarea";
import { VerdictPill } from "@/components/verdict-pill";
import { cn } from "@/lib/utils";

import { useInternal } from "./governance-review.context";
import {
  REGISTRY_ID,
  ageText,
  ecosystemProps,
} from "./governance-review.logic";
import {
  MIN_REASON_LENGTH,
  type GovernanceDecision,
  type GovernanceItem,
} from "./governance-review.types";

function DecisionButton({ decision }: { decision: GovernanceDecision }) {
  const g = useInternal("GovernanceDetail");
  const m = g.messages;
  const approve = decision === "approve";
  const registryId = approve ? REGISTRY_ID.approve : REGISTRY_ID.block;
  const keyShortcuts = useAriaKeyShortcuts(registryId);
  const empty = g.reason.trim() === "";
  const busy = g.pending === decision;
  const other = g.pending !== null && !busy;
  const unavailable =
    g.unavailable ?? (empty ? { reason: m.addReasonFirst } : undefined);
  const staged = g.staged === decision;
  return (
    <Button
      type="button"
      variant={approve ? "secondary" : "danger"}
      loading={busy}
      disabled={other}
      {...(unavailable ? { unavailable } : {})}
      aria-pressed={staged}
      aria-keyshortcuts={keyShortcuts}
      data-selected={staged ? "" : undefined}
      onClick={() => g.submit(decision)}
    >
      {approve ? m.approveLabel : m.blockLabel}
      <Kbd
        shortcut={registryId}
        hostState={g.unavailable ? "unavailable" : "available"}
      />
    </Button>
  );
}

function DecisionRow() {
  const g = useInternal("GovernanceDetail");
  return (
    <div
      data-slot="governance-decision"
      className="flex flex-wrap items-center gap-2 @max-cq-xs/x-governance-review:grid @max-cq-xs/x-governance-review:[&>button]:w-full"
    >
      <DecisionButton decision="approve" />
      <DecisionButton decision="block" />
      <span className="text-small text-fg-muted pointer-coarse:hidden">
        {g.messages.submitHint}
      </span>
    </div>
  );
}

function ReasonField({ item }: { item: GovernanceItem }) {
  const g = useInternal("GovernanceDetail");
  const m = g.messages;
  return (
    <FieldFormScope submitted={g.showTooShort} busy={false}>
      <Field
        required
        error={g.showTooShort ? m.reasonTooShort(MIN_REASON_LENGTH) : undefined}
        className="max-w-[720px]"
      >
        <FieldLabel>{m.reasonLabel}</FieldLabel>
        <FieldDescription>{m.reasonRequired}</FieldDescription>
        <TextareaControl
          key={item.id}
          ref={g.reasonRef}
          value={g.reason}
          onValueChange={g.setReason}
          onBlur={g.blurReason}
          onSubmitShortcut={g.submitStaged}
          minRows={3}
          maxRows={8}
          placeholder={m.reasonPlaceholder(g.staged ?? "approve")}
        />
      </Field>
    </FieldFormScope>
  );
}

function Alerts({ item }: { item: GovernanceItem }) {
  const g = useInternal("GovernanceDetail");
  const a = g.alert && g.alert.id === item.id ? g.alert : null;
  if (!a) return null;
  return (
    <InlineAlert tone="error" insertion="after-action">
      {a.kind === "conflict" ? g.messages.conflict(a.decidedBy) : a.message}
    </InlineAlert>
  );
}

/** The detail of the selected Quarantined version: evidence, diff, reason, decision (GVR-02). */
export function GovernanceDetail({
  backHref,
  className,
  ref,
  ...rest
}: ComponentProps<"section"> & { backHref?: string }) {
  const g = useInternal("GovernanceDetail");
  const m = g.messages;
  const headingId = useId();
  const item = g.item;
  if (!item) return null;

  const inDrawer = g.variant === "drawer";
  const heading = (
    <>
      <span>{item.name}</span> <span>{item.version}</span>
    </>
  );
  const headingClass =
    "m-0 min-w-0 wrap-anywhere text-page-mono text-fg-default focus-visible:outline-none";
  const diff = g.renderDiff(item as never);
  const showBack = g.variant === "page";
  const back = showBack ? (
    backHref ? (
      <Link href={backHref} onClick={g.closeDetail}>
        <Icon name="chevron-left" size={12} />
        {m.backToQueue}
      </Link>
    ) : (
      <Button type="button" variant="ghost" onClick={g.closeDetail}>
        <Icon name="chevron-left" size={12} />
        {m.backToQueue}
      </Button>
    )
  ) : null;

  const title = inDrawer ? (
    <DrawerTitle ref={g.headingRef} tabIndex={-1} className={headingClass}>
      {heading}
    </DrawerTitle>
  ) : (
    <h2
      ref={g.headingRef}
      id={headingId}
      tabIndex={-1}
      className={headingClass}
    >
      {heading}
    </h2>
  );

  const body = (
    <div className="grid min-w-0 gap-4">
      <div className="grid min-w-0 items-start gap-4 @min-[1600px]/x-governance-review:grid-cols-2">
        <div className="grid gap-2">
          <h3 className="m-0 text-overline text-fg-muted">{m.evidenceLabel}</h3>
          <DescriptionList>
            <DescriptionListItem term={m.upstreamLabel}>
              {item.upstream}
            </DescriptionListItem>
            <DescriptionListItem term={m.columnAge}>
              {item.age}
            </DescriptionListItem>
          </DescriptionList>
          {g.renderEvidence(item as never)}
        </div>
        <div
          data-slot="governance-diff"
          className="grid min-w-0 content-start gap-2 [&_[data-slot=diff-view-region]]:max-h-[320px]"
        >
          {diff === null ? (
            <p className="m-0 text-body text-fg-muted">{m.noApprovedVersion}</p>
          ) : (
            diff
          )}
        </div>
      </div>
      <ReasonField item={item} />
      <Alerts item={item} />
      {inDrawer ? null : <DecisionRow />}
    </div>
  );

  const tenantChip = (
    <Chip variant="scoped" label={m.tenantLabel} mono>
      {item.tenant}
    </Chip>
  );
  const ecosystemChip = (
    <Chip
      leading={
        <EcosystemTile
          variant="glyph"
          size="sm"
          {...ecosystemProps(item.ecosystem)}
        />
      }
    >
      {ECOSYSTEM_NAMES[item.ecosystem as Ecosystem] ?? item.ecosystem}
    </Chip>
  );
  const header = (
    <div className="flex min-w-0 flex-wrap items-center gap-2">
      {inDrawer ? null : title}
      <VerdictPill verdict="quarantined" />
      <span className="min-w-0 text-small text-fg-muted">
        {ageText(item.age, m.ageInQuarantine)}
      </span>
      {ecosystemChip}
      {inDrawer ? null : tenantChip}
    </div>
  );

  if (inDrawer) {
    return (
      <>
        <DrawerHeader scope={tenantChip}>{title}</DrawerHeader>
        <DrawerBody>
          <section
            data-slot="governance-detail"
            role="region"
            aria-label={`${item.name} ${item.version}`}
            {...rest}
            ref={ref}
            className={cn("grid min-w-0 gap-4", className)}
          >
            {header}
            {body}
          </section>
        </DrawerBody>
        <DrawerFooter>
          <DecisionRow />
        </DrawerFooter>
      </>
    );
  }

  return (
    <section
      data-slot="governance-detail"
      role="region"
      aria-labelledby={headingId}
      {...rest}
      ref={ref}
      className={cn(
        "grid min-w-0 content-start gap-4 rounded-panel border border-border-default bg-bg-surface p-4",
        className,
      )}
    >
      {back}
      {header}
      {body}
    </section>
  );
}
