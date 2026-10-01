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
import { activityApi } from "../../lib/queries/activity";
import type {
  ActivityRequestFilters,
  ExportFormat,
} from "../../lib/types-activity";
import { activityMessages as t } from "./activity.messages";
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
  const announce = useAnnounce();
  const toast = useToast();
  const [format, setFormat] = useState<ExportFormat>("ndjson");
  const [scope, setScope] = useState<Scope>("filtered");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string | null>(null);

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
      const reason =
        err instanceof APIError && err.status === 403
          ? t.exportForbidden
          : err instanceof Error && err.message
            ? err.message
            : t.exportFailedFallback;
      setError(t.exportFailed(reason));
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
            <InlineAlert tone="error" insertion="dynamic">
              {error}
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
