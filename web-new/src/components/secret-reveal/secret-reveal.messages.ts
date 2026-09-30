import type {
  SecretRevealKind,
  SecretRevealMessages,
} from "./secret-reveal.types";

const NOUN: Record<SecretRevealKind, string> = {
  token: "token",
  "upstream-credential": "credential",
  "signing-key": "signing key",
};
const sentence = (text: string) => text.charAt(0).toUpperCase() + text.slice(1);

// Default English copy (CC-36). None of it ever carries the secret (OSR-02, OSR-09).
export const secretRevealMessages: SecretRevealMessages = {
  oneTimeNotice: (kind) =>
    kind === "signing-key"
      ? "This signing key is shown once. Download or copy it now and store it securely."
      : `This ${NOUN[kind]} is shown once. Copy it now and store it securely.`,
  revealLabel: "Reveal",
  hideLabel: "Hide",
  copyLabel: "Copy",
  copySnippetLabel: "Copy snippet",
  copiedAnnouncement: (kind) => `${sentence(NOUN[kind])} copied`,
  copyFailed: "Couldn't copy. Reveal the token and copy it manually.",
  clipboardReminder:
    "A copied secret stays on your clipboard until you copy something else.",
  moreLabel: "More",
  acknowledgeLabel: (kind) =>
    `I have copied this ${NOUN[kind]} and stored it securely`,
  doneLabel: "Done",
  doneUnavailableReason: () => "Tick the box to enable Done",
  dismissWarning: (kind) =>
    `This ${NOUN[kind]} can't be shown again. Tick the box to confirm before closing.`,
  downloadLabel: "Download",
  downloadedReason: "Already downloaded. It can't be downloaded again.",
  storedConfirmation:
    "The credential is stored. It can't be shown again; replace it to change it.",
  fieldLabel: (kind) => sentence(NOUN[kind]),
  noun: (kind) => NOUN[kind],
  fieldMaskedName: (kind) => `${sentence(NOUN[kind])}, masked`,
  snippetsLabel: "Client configuration",
  snippetNote: "Uses $KURRA_TOKEN, never the token itself",
};
