import type { ComponentProps, ReactNode, Ref } from "react";

export const REVEAL_TIMEOUT_MS = 60_000;
export const MASK_LENGTH = 32;
export const MAX_VISIBLE_SNIPPET_TABS = 6;

export type SecretSnippet = {
  ecosystem: string;
  label: string;
  language: string;
  code: string;
};
export type SecretRevealDismissGuard = {
  register: (blocks: () => boolean) => () => void;
};
export type SecretRevealKind = "token" | "upstream-credential" | "signing-key";

export type SecretRevealMessages = {
  oneTimeNotice: (kind: SecretRevealKind) => string;
  revealLabel: string;
  hideLabel: string;
  copyLabel: string;
  copySnippetLabel: string;
  /** Never includes the value. */
  copiedAnnouncement: (kind: SecretRevealKind) => string;
  copyFailed: string;
  clipboardReminder: string;
  moreLabel: string;
  acknowledgeLabel: (kind: SecretRevealKind) => string;
  doneLabel: string;
  doneUnavailableReason: (kind: SecretRevealKind) => string;
  dismissWarning: (kind: SecretRevealKind) => string;
  downloadLabel: string;
  downloadedReason: string;
  storedConfirmation: string;
  /** Additions to the contract: visible field label, noun for control names, masked name, snippet strip copy. */
  fieldLabel: (kind: SecretRevealKind) => string;
  noun: (kind: SecretRevealKind) => string;
  fieldMaskedName: (kind: SecretRevealKind) => string;
  /** Accessible names of the Reveal, Hide and Copy buttons. Each starts with its visible text. */
  revealName: (kind: SecretRevealKind) => string;
  hideName: (kind: SecretRevealKind) => string;
  copyName: (kind: SecretRevealKind) => string;
  snippetsLabel: string;
  snippetNote: string;
};

type SecretRevealCommon = Omit<
  ComponentProps<"div">,
  "title" | "ref" | "children"
> & {
  title: ReactNode;
  prefix: string;
  meta: { name: string; scope: ReactNode; expiry: ReactNode };
  /**
   * Additive: term labels for `meta`. Given, the summary is a labelled description list (Name, Permissions,
   * Expires) instead of three unlabelled chips.
   */
  metaLabels?: { name: string; scope: string; expiry: string };
  /** Additive: omit the clipboard reminder line under the field (default shown). */
  hideClipboardReminder?: boolean;
  tenant: ReactNode;
  onDone: () => void;
  onCleared: () => void;
  dismissGuard: SecretRevealDismissGuard;
  onAcknowledgedChange?: (acknowledged: boolean) => void;
  onError?: (error: unknown) => void;
  messages?: Partial<SecretRevealMessages>;
  ref?: Ref<HTMLDivElement>;
};

export type SecretRevealStepProps =
  | (SecretRevealCommon & {
      kind: "token";
      secret: string;
      snippets: readonly SecretSnippet[];
      onDownload?: never;
    })
  | (SecretRevealCommon & {
      kind: "signing-key";
      secret: string;
      onDownload: () => void | Promise<void>;
      snippets?: never;
    })
  | (SecretRevealCommon & {
      kind: "upstream-credential";
      secret?: string;
      snippets?: never;
      onDownload?: never;
    });

type DistributiveOmit<T, K extends PropertyKey> = T extends unknown
  ? Omit<T, K>
  : never;

export type SecretRevealDialogProps = DistributiveOmit<
  SecretRevealStepProps,
  "dismissGuard"
> & {
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
};
