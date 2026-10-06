import { Trans } from "@lingui/react/macro";
import { useState } from "react";

import { Button } from "@/components/button";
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
import { InlineAlert } from "@/components/inline-alert";
import { Radio, RadioGroup, RadioGroupLabel } from "@/components/radio";
import { useToast } from "@/components/toast";
import { useAnnounce } from "@/hooks";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import { activityApi } from "../../lib/queries/activity";
import type {
  ActivityRequestFilters,
  ExportFormat,
} from "../../lib/types-activity";
import { useActivityMessages } from "./activity.messages";
import { downloadFile } from "./download";

type Scope = "filtered" | "all";

/**
 * Format and scope, then download. Progress is the Download button's spinner plus one polite announcement;
 * success closes the dialog and toasts the file name; failure stays in the dialog so the choice is kept and
 * Download is the retry.
 */
export function ExportDialog({
  open,
  onOpenChange,
  orgID,
  getFilters,
  filteredUnavailable,
  periodLabel,
  otherFilters,
  save,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  orgID: string;
  /** The filters as of the click: a relative period is resolved then, not when the page loaded. */
  getFilters: () => ActivityRequestFilters;
  /** An older server (no `meta.multi_filter`) takes one value per filter, so the filtered scope is not offered for several. */
  filteredUnavailable: boolean;
  /** The period in words ("Last 24 hours"), for the scope line. */
  periodLabel: string;
  /** How many filters besides the period are set. */
  otherFilters: number;
  /** Test seam: where the blob goes. */
  save?: (blob: Blob, filename: string) => void;
}) {
  const t = useActivityMessages();
  const apiError = useApiErrorCopy();
  const announce = useAnnounce();
  const toast = useToast();
  const [format, setFormat] = useState<ExportFormat>("ndjson");
  const [scope, setScope] = useState<Scope>("filtered");
  const [pending, setPending] = useState(false);
  // A refused export (403) is a permission or plan problem; anything else shows the reason for its error code.
  const [error, setError] = useState<
    { forbidden: true } | { forbidden: false; reason: string } | null
  >(null);

  const run = async () => {
    setPending(true);
    setError(null);
    announce(t.exportPreparing, {
      politeness: "polite",
      key: "activity:export",
    });
    try {
      const { filename } = await downloadFile(
        activityApi.exportURL(
          orgID,
          scope === "filtered" && !filteredUnavailable ? getFilters() : {},
          format,
        ),
        t.exportFilenameFallback(orgID, format),
        save,
      );
      toast.success(t.exportDone(filename));
      onOpenChange(false);
    } catch (err) {
      setError(
        err instanceof APIError && err.status === 403
          ? { forbidden: true }
          : { forbidden: false, reason: apiError(err).reason },
      );
    } finally {
      setPending(false);
    }
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (pending) return;
        if (!next) setError(null);
        onOpenChange(next);
      }}
    >
      <DialogContent loading={pending}>
        <DialogHeader>
          <DialogTitle>{t.exportTitle}</DialogTitle>
          <DialogDescription>{t.exportDescription}</DialogDescription>
        </DialogHeader>
        <DialogBody>
          {error ? (
            <InlineAlert
              tone="error"
              insertion="dynamic"
              title={t.exportFailedTitle}
            >
              {error.forbidden ? (
                <Trans id="activity.export-forbidden">
                  Exporting needs the Enterprise plan and the{" "}
                  <code>org_audit:read</code> permission, which the owner and
                  auditor roles of this organization include.
                </Trans>
              ) : (
                error.reason
              )}
            </InlineAlert>
          ) : null}
          <RadioGroup
            value={format}
            onValueChange={(v) => v && setFormat(v as ExportFormat)}
          >
            <RadioGroupLabel>{t.exportFormatLabel}</RadioGroupLabel>
            <Radio value="ndjson" description={t.exportFormatNdjsonHelp}>
              {t.exportFormatNdjson}
            </Radio>
            <Radio value="csv" description={t.exportFormatCsvHelp}>
              {t.exportFormatCsv}
            </Radio>
          </RadioGroup>
          <RadioGroup
            value={filteredUnavailable ? "all" : scope}
            onValueChange={(v) => v && setScope(v as Scope)}
          >
            <RadioGroupLabel>{t.exportScopeLabel}</RadioGroupLabel>
            <Radio
              value="filtered"
              unavailable={
                filteredUnavailable
                  ? { reason: t.exportMultiReason }
                  : undefined
              }
              description={t.exportScopeFilteredHelp(periodLabel, otherFilters)}
            >
              {t.exportScopeFiltered}
            </Radio>
            <Radio value="all" description={t.exportScopeAllHelp}>
              {t.exportScopeAll}
            </Radio>
          </RadioGroup>
        </DialogBody>
        <DialogFooter>
          <DialogClose asChild>
            <Button disabled={pending}>{t.exportCancel}</Button>
          </DialogClose>
          <Button
            variant="primary"
            loading={pending}
            onClick={() => void run()}
          >
            {t.exportDownload}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
