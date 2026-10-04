import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

import { useFormat } from "@/lib/i18n";

import { formatFileSize } from "./file-upload.format";

export type FileUploadMessages = {
  zoneLabel: string;
  dropLabel: string;
  dragOverLabel: string;
  browseLabel: string;
  constraint: (limits: {
    accept: readonly string[];
    maxSize: number;
  }) => string;
  fileTooLarge: (size: string, limit: string) => string;
  fileWrongType: (accept: readonly string[]) => string;
  tooManyFiles: (max: number) => string;
  listLabel: string;
  uploadingLabel: (name: string) => string;
  /** Status of a finished row beside its size, for example "Uploaded, 1.2 MB". */
  doneLabel: (size: string) => string;
  removeLabel: (name: string) => string;
  cancelLabel: (name: string) => string;
  retryLabel: (name: string) => string;
  addedAnnouncement: (name: string) => string;
  uploadedAnnouncement: (name: string) => string;
  failedAnnouncement: (name: string, reason: string) => string;
  /** Reason shown on a failed upload whose consumer message is not text (announcement only). */
  uploadFailed: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useFileUploadMessages(): FileUploadMessages {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(
    () => ({
      zoneLabel: t({
        id: "file-upload.zone-label",
        message: "Upload files",
        comment:
          "Accessible name of the file chooser when the page gives it no label. Upload is a verb.",
      }),
      dropLabel: t({
        id: "file-upload.drop-label",
        message: "Drop files here",
        comment:
          "Instruction in the drop zone, shown next to the Browse files button.",
      }),
      dragOverLabel: t({
        id: "file-upload.drag-over-label",
        message: "Drop to add files",
        comment:
          "Replaces the drop zone instruction while files are dragged over it. Should be about as long as the instruction it replaces.",
      }),
      browseLabel: t({
        id: "file-upload.browse-label",
        message: "Browse files",
        comment:
          "Button that opens the system file chooser. Browse is a verb. Files is a noun.",
      }),
      constraint: ({ accept, maxSize }) =>
        t({
          id: "file-upload.constraint",
          message: `Accepts ${{ types: format.list(accept) }} files up to ${{ size: formatFileSize(maxSize) }}.`,
          comment:
            "Limits under the drop zone. The first placeholder is a list of file extensions or types, for example .zip and .tgz. The second is the largest allowed file size, for example 50 MB.",
        }),
      fileTooLarge: (size, limit) =>
        t({
          id: "file-upload.file-too-large",
          message: `The file is ${size}. The limit is ${limit}.`,
          comment:
            "Error on a file that was not added because it is too big. Both placeholders are file sizes, for example 12 MB.",
        }),
      fileWrongType: (accept) =>
        t({
          id: "file-upload.file-wrong-type",
          message: `This file type isn’t accepted. Use ${{ types: format.list(accept, { type: "disjunction" }) }}.`,
          comment:
            "Error on a file that was not added because of its type. The placeholder is a list of allowed extensions or types joined with or, for example .zip or .tgz.",
        }),
      tooManyFiles: (max) =>
        t({
          id: "file-upload.too-many-files",
          message: plural(max, {
            one: "You can add only # file. Remove a file to add another.",
            other: "You can add up to # files. Remove a file to add another.",
          }),
          comment:
            "Error when more files are chosen than the field allows. The number is the most files allowed.",
        }),
      listLabel: t({
        id: "file-upload.list-label",
        message: "Selected files",
        comment: "Accessible name of the list of files the person chose.",
      }),
      uploadingLabel: (name) =>
        t({
          id: "file-upload.uploading-label",
          message: `Uploading ${name}`,
          comment:
            "Accessible name of a file's progress bar. The placeholder is the file name.",
        }),
      doneLabel: (size) =>
        t({
          id: "file-upload.done-label",
          message: `Uploaded, ${size}`,
          comment:
            "Status of a file that finished uploading, beside its size, for example Uploaded, 1.2 MB.",
        }),
      removeLabel: (name) =>
        t({
          id: "file-upload.remove-label",
          message: `Remove ${name}`,
          comment:
            "Accessible name of the button that takes a file out of the list before it is uploaded. The placeholder is the file name.",
        }),
      cancelLabel: (name) =>
        t({
          id: "file-upload.cancel-label",
          message: `Cancel upload of ${name}`,
          comment:
            "Accessible name of the button that stops an upload in progress. The placeholder is the file name.",
        }),
      retryLabel: (name) =>
        t({
          id: "file-upload.retry-label",
          message: `Retry upload of ${name}`,
          comment:
            "Accessible name of the button that tries a failed upload again. The placeholder is the file name.",
        }),
      addedAnnouncement: (name) =>
        t({
          id: "file-upload.added-announcement",
          message: `Added ${name}`,
          comment:
            "Announced to screen readers when a file is added to the list. The placeholder is the file name.",
        }),
      uploadedAnnouncement: (name) =>
        t({
          id: "file-upload.uploaded-announcement",
          message: `Uploaded ${name}`,
          comment:
            "Announced to screen readers when an upload finishes. The placeholder is the file name.",
        }),
      failedAnnouncement: (name, reason) =>
        reason
          ? t({
              id: "file-upload.failed-announcement-with-reason",
              message: `Couldn’t upload ${name}. ${reason}`,
              comment:
                "Announced to screen readers when an upload fails. The first placeholder is the file name. The second is the reason, a full sentence.",
            })
          : t({
              id: "file-upload.failed-announcement",
              message: `Couldn’t upload ${name}.`,
              comment:
                "Announced to screen readers when an upload fails and no reason is known. The placeholder is the file name.",
            }),
      uploadFailed: t({
        id: "file-upload.upload-failed",
        message: "Try again.",
        comment:
          "Reason announced after Couldn't upload and a file name when the failure has no text of its own.",
      }),
    }),
    [t, format],
  );
}
