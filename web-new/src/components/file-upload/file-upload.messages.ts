import { formatFileSize } from "./file-upload.format";

// Default English copy (CC-36).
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
  doneLabel: string;
  removeLabel: (name: string) => string;
  cancelLabel: (name: string) => string;
  retryLabel: (name: string) => string;
  addedAnnouncement: (name: string) => string;
  uploadedAnnouncement: (name: string) => string;
  failedAnnouncement: (name: string, reason: string) => string;
  /** Reason shown on a failed upload whose consumer message is not text (announcement only). */
  uploadFailed: string;
};

const list = (items: readonly string[]): string => {
  if (items.length <= 1) return items.join("");
  return `${items.slice(0, -1).join(", ")} and ${items[items.length - 1]}`;
};
const either = (items: readonly string[]): string => {
  if (items.length <= 1) return items.join("");
  return `${items.slice(0, -1).join(", ")} or ${items[items.length - 1]}`;
};

export const fileUploadMessages: FileUploadMessages = {
  zoneLabel: "Upload package",
  dropLabel: "Drop a file here or",
  dragOverLabel: "Release to add",
  browseLabel: "Browse files",
  constraint: ({ accept, maxSize }) =>
    `Accepts ${list(accept)} up to ${formatFileSize(maxSize)}`,
  fileTooLarge: (size, limit) => `File is ${size}. The limit is ${limit}.`,
  fileWrongType: (accept) =>
    `This file type is not accepted. Use ${either(accept)}.`,
  tooManyFiles: (max) =>
    `Only ${max} files can be added. Remove a file to add another.`,
  listLabel: "Selected files",
  uploadingLabel: (name) => `Uploading ${name}`,
  doneLabel: "Uploaded",
  removeLabel: (name) => `Remove ${name}`,
  cancelLabel: (name) => `Cancel upload of ${name}`,
  retryLabel: (name) => `Retry upload of ${name}`,
  addedAnnouncement: (name) => `Added ${name}`,
  uploadedAnnouncement: (name) => `Uploaded ${name}`,
  failedAnnouncement: (name, reason) =>
    reason ? `${name} failed. ${reason}` : `${name} failed`,
  uploadFailed: "Upload failed.",
};
