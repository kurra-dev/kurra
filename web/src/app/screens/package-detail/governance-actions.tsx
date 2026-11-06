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

import { useApiErrorCopy } from "../../lib/api-error-copy";
import {
  useClearGovernanceOverride,
  useSetGovernanceOverride,
} from "../../lib/queries/package-detail";
import type { ArtifactDetail } from "../../lib/types-package-detail";
import { isEcosystem } from "./format";
import type { GovernanceAction } from "./governance-entries";
import {
  usePackageDetailMessages,
  type DecisionScope,
} from "./package-detail.messages";
import type { PackageDetailModel } from "./use-package-detail";

type Failure = { title: string; reason: string };

function ErrorAlert({ error }: { error: Failure }) {
  return (
    <InlineAlert tone="error" insertion="dynamic" title={error.title}>
      {error.reason}
    </InlineAlert>
  );
}

function ReasonForm({
  kind,
  ecosystem,
  name,
  version,
  scope,
  run,
  onDone,
}: {
  kind: "block" | "exception";
  ecosystem: string;
  name: string;
  version: string;
  scope: DecisionScope;
  run: (reason: string) => Promise<unknown>;
  onDone: () => void;
}) {
  const t = usePackageDetailMessages();
  const apiError = useApiErrorCopy();
  const [reason, setReason] = useState("");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<Failure | null>(null);
  const block = kind === "block";
  const subject = version ? `${name} ${version}` : name;
  const submit = async () => {
    setPending(true);
    setError(null);
    try {
      await run(reason);
      toast.success(block ? t.blockedDone : t.exceptionDone);
      onDone();
    } catch (err) {
      setError({
        title: block
          ? t.blockFailedTitle(scope)
          : t.exceptionFailedTitle(scope),
        reason: apiError(err).reason,
      });
      setPending(false);
    }
  };
  return (
    <>
      <DialogHeader
        scope={scope === "package" ? t.scopePackage : t.scopeVersion}
      >
        <DialogTitle>
          {block ? t.blockTitle(scope) : t.exceptionTitle(scope)}
        </DialogTitle>
        <DialogDescription>
          {block ? t.blockEffect(subject) : t.exceptionEffect(subject)}
        </DialogDescription>
      </DialogHeader>
      <DialogBody>
        {error ? <ErrorAlert error={error} /> : null}
        {scope === "version" && isEcosystem(ecosystem, "homebrew") ? (
          <p
            data-slot="single-version-note"
            className="m-0 text-small text-fg-muted"
          >
            {t.homebrewSingleVersion}
          </p>
        ) : null}
        <Field optional={block}>
          <FieldLabel>{t.reasonLabel}</FieldLabel>
          <Textarea
            value={reason}
            onValueChange={setReason}
            placeholder={t.reasonPlaceholder}
          />
          <FieldDescription>
            {block ? t.reasonHelp : t.exceptionReasonHelp}
          </FieldDescription>
        </Field>
      </DialogBody>
      <DialogFooter>
        <DialogClose asChild>
          <Button>{t.cancel}</Button>
        </DialogClose>
        <Button
          variant={block ? "danger" : "primary"}
          loading={pending}
          disabled={!block && reason.trim() === ""}
          onClick={() => void submit()}
        >
          {block ? t.blockAction(scope) : t.exceptionAction}
        </Button>
      </DialogFooter>
    </>
  );
}

/** The block-with-reason dialog for one version, for screens that list versions outside the package page. */
export function BlockVersionDialog({
  tenantID,
  target,
  onClose,
}: {
  tenantID: string;
  /** The version to block; null keeps the dialog closed. */
  target: { ecosystem: string; name: string; version: string } | null;
  onClose: () => void;
}) {
  const setOverride = useSetGovernanceOverride(tenantID);
  return (
    <Dialog
      open={target !== null}
      onOpenChange={(next) => {
        if (!next) onClose();
      }}
    >
      <DialogContent size="sm" scoped data-slot="governance-dialog">
        {target ? (
          <ReasonForm
            kind="block"
            ecosystem={target.ecosystem}
            name={target.name}
            version={target.version}
            scope="version"
            run={(reason) =>
              setOverride.mutateAsync({
                ecosystem: target.ecosystem,
                name: target.name,
                version: target.version,
                decision: "block",
                reason,
              })
            }
            onDone={onClose}
          />
        ) : null}
      </DialogContent>
    </Dialog>
  );
}

/** The dialogs behind the Actions menu's decision entries. One is open at a time (`action`). */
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
  const t = usePackageDetailMessages();
  const apiError = useApiErrorCopy();
  const setOverride = useSetGovernanceOverride(m.tenantID);
  const clearOverride = useClearGovernanceOverride(m.tenantID);
  const [error, setError] = useState<Failure | null>(null);
  const { ecosystem, hosted, name } = a;
  const version = m.selected?.version ?? a.version;
  const scope: DecisionScope = version === "" ? "package" : "version";
  const scopeLabel = scope === "package" ? t.scopePackage : t.scopeVersion;
  const subject = version ? `${name} ${version}` : name;
  const reasonKind =
    action === "block" || action === "exception" ? action : null;

  const change = (kind: "block" | "exception", reason: string) =>
    setOverride.mutateAsync(
      kind === "block"
        ? { ecosystem, hosted, name, version, decision: "block", reason }
        : {
            ecosystem,
            hosted,
            name,
            version,
            decision: "allow",
            scope: "all",
            reason: reason.trim(),
          },
    );

  const confirmProps = (a2: "clear") => ({
    open: action === a2,
    onOpenChange: (next: boolean) => {
      if (!next) {
        setError(null);
        onClose();
      }
    },
    scope: scopeLabel,
    target: { kind: "single", name } as const,
    impact: { tenantCount: 1, cachedItemCount: 0, credentialLastUsedAt: null },
    error: error ? <ErrorAlert error={error} /> : null,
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
              ecosystem={ecosystem}
              name={name}
              version={version}
              scope={scope}
              run={(reason) => change(reasonKind, reason)}
              onDone={onClose}
            />
          ) : null}
        </DialogContent>
      </Dialog>
      <ConfirmDialog
        {...confirmProps("clear")}
        title={t.clearTitle}
        effect={t.clearEffect(subject)}
        confirmLabel={t.clearAction}
        onConfirm={async () => {
          setError(null);
          await clearOverride.mutateAsync({ ecosystem, hosted, name, version });
          toast.success(t.clearedDone);
        }}
        onError={(err) =>
          setError({ title: t.clearFailedTitle, reason: apiError(err).reason })
        }
      />
    </>
  );
}
