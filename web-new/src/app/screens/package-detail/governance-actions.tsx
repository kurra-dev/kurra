import { useState } from "react";

import { Button } from "@/components/button";
import { ConfirmDialog } from "@/components/confirm-dialog";
import {
  Dialog,
  DialogBody,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/dialog";
import { Field, FieldDescription, FieldLabel } from "@/components/field";
import { InlineAlert } from "@/components/inline-alert";
import { Textarea } from "@/components/textarea";
import { toast } from "@/components/toast";

import {
  useClearGovernanceOverride,
  useSetGovernanceOverride,
} from "../../lib/queries/package-detail";
import type { ArtifactDetail } from "../../lib/types-package-detail";
import type { GovernanceAction } from "./governance-entries";
import { packageDetailMessages as t } from "./package-detail.messages";
import type { PackageDetailModel } from "./use-package-detail";

function ReasonForm({
  kind,
  a,
  version,
  noun,
  run,
  onDone,
}: {
  kind: "block" | "quarantine";
  a: ArtifactDetail;
  version: string;
  noun: string;
  run: (reason: string) => Promise<unknown>;
  onDone: () => void;
}) {
  const [reason, setReason] = useState("");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const block = kind === "block";
  const submit = async () => {
    setPending(true);
    setError(null);
    try {
      await run(reason);
      toast.success(block ? t.govBlocked : t.govQuarantined);
      onDone();
    } catch (err) {
      setError(t.govFailed((err as Error).message));
      setPending(false);
    }
  };
  return (
    <>
      <DialogHeader scope={version === "" ? t.govScopeAll : t.govClearScope}>
        <DialogTitle>
          {block ? t.govBlockTitle(noun) : t.govQuarantineTitle(noun)}
        </DialogTitle>
        <DialogDescription>
          {block
            ? t.govBlockEffect(a.name, version)
            : t.govQuarantineEffect(a.name, version)}
        </DialogDescription>
      </DialogHeader>
      <DialogBody>
        {error ? (
          <InlineAlert tone="error" insertion="dynamic">
            {error}
          </InlineAlert>
        ) : null}
        <Field optional>
          <FieldLabel>{t.govReasonLabel}</FieldLabel>
          <Textarea
            value={reason}
            onValueChange={setReason}
            placeholder={t.govReasonPlaceholder}
          />
          <FieldDescription>{t.govReasonHelp}</FieldDescription>
        </Field>
      </DialogBody>
      <DialogFooter>
        <DialogClose asChild>
          <Button>{t.govCancel}</Button>
        </DialogClose>
        <Button
          variant={block ? "danger" : "primary"}
          loading={pending}
          onClick={() => void submit()}
        >
          {block ? t.govBlockAction(noun) : t.govQuarantineAction(noun)}
        </Button>
      </DialogFooter>
    </>
  );
}

/** The dialogs behind the Actions menu's governance entries. One is open at a time (`action`). */
export function GovernanceDialogs({
  m,
  a,
  action,
  onClose,
}: {
  m: PackageDetailModel;
  a: ArtifactDetail;
  action: GovernanceAction | null;
  onClose: () => void;
}) {
  const setOverride = useSetGovernanceOverride(m.tenantID);
  const clearOverride = useClearGovernanceOverride(m.tenantID);
  const [error, setError] = useState<string | null>(null);
  const { ecosystem, name } = a;
  const version = m.selected?.version ?? a.version;
  const noun = version === "" ? t.scopePackage : t.scopeVersion;
  const scope = version === "" ? t.govScopeAll : t.govClearScope;
  const reasonKind =
    action === "block" || action === "quarantine" ? action : null;

  const change = (decision: "block" | "quarantine", reason: string) =>
    setOverride.mutateAsync({ ecosystem, name, version, decision, reason });

  const confirmProps = (a2: "escalate" | "clear") => ({
    open: action === a2,
    onOpenChange: (next: boolean) => {
      if (!next) {
        setError(null);
        onClose();
      }
    },
    scope,
    target: { kind: "single", name } as const,
    impact: { tenantCount: 1, cachedItemCount: 0, credentialLastUsedAt: null },
    error: error ? (
      <InlineAlert tone="error" insertion="dynamic">
        {error}
      </InlineAlert>
    ) : null,
  });

  return (
    <>
      <Dialog
        open={reasonKind !== null}
        onOpenChange={(next) => {
          if (!next) onClose();
        }}
      >
        <DialogContent size="sm" scoped data-slot="governance-dialog">
          {reasonKind ? (
            <ReasonForm
              kind={reasonKind}
              a={a}
              version={version}
              noun={noun}
              run={(reason) => change(reasonKind, reason)}
              onDone={onClose}
            />
          ) : null}
        </DialogContent>
      </Dialog>
      <ConfirmDialog
        {...confirmProps("escalate")}
        title={t.govBlockTitle(noun)}
        effect={t.govBlockEffect(name, version)}
        confirmLabel={t.govBlockAction(noun)}
        onConfirm={async () => {
          setError(null);
          await change("block", a.governance.reasons?.join("; ") ?? "");
          toast.success(t.govEscalated);
        }}
        onError={(err) => setError(t.govEscalateFailed((err as Error).message))}
      />
      <ConfirmDialog
        {...confirmProps("clear")}
        title={t.govClearTitle}
        effect={t.govClearEffect(name, version)}
        confirmLabel={t.govClearConfirm}
        onConfirm={async () => {
          setError(null);
          await clearOverride.mutateAsync({ ecosystem, name, version });
          toast.success(t.govCleared);
        }}
        onError={(err) => setError(t.govClearFailed((err as Error).message))}
      />
    </>
  );
}
