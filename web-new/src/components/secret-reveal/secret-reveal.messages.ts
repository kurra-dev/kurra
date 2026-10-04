import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

import type {
  SecretRevealKind,
  SecretRevealMessages,
} from "./secret-reveal.types";

/** Default copy in the active locale, never carrying the secret. Callers override single entries through the `messages` prop. */
export function useSecretRevealMessages(): SecretRevealMessages {
  const { t } = useLingui();
  return useMemo<SecretRevealMessages>(() => {
    // One message per kind: the noun changes the grammar of a whole sentence in many languages.
    const byKind = <T>(
      kind: SecretRevealKind,
      values: Record<SecretRevealKind, T>,
    ) => values[kind];
    return {
      oneTimeNotice: (kind) =>
        byKind(kind, {
          token: t({
            id: "secret-reveal.one-time-notice-token",
            message:
              "This token is shown once. Copy it now and store it securely.",
            comment:
              "Warning above a newly created token. The first sentence is shown in bold, so keep a period after it.",
          }),
          "upstream-credential": t({
            id: "secret-reveal.one-time-notice-upstream-credential",
            message:
              "This upstream credential is shown once. Copy it now and store it securely.",
            comment:
              "Warning above an upstream credential that is shown one time. The first sentence is shown in bold, so keep a period after it.",
          }),
          "signing-key": t({
            id: "secret-reveal.one-time-notice-signing-key",
            message: "This signing key is shown once. Copy or download it now.",
            comment:
              "Warning above a signing key that is shown one time. The first sentence is shown in bold, so keep a period after it.",
          }),
        }),
      revealLabel: t({
        id: "secret-reveal.reveal-label",
        message: "Reveal",
        comment:
          "Visible text of the button that shows the secret in plain text. A verb.",
      }),
      hideLabel: t({
        id: "secret-reveal.hide-label",
        message: "Hide",
        comment:
          "Visible text of the button that masks the secret again. A verb.",
      }),
      copyLabel: t({
        id: "secret-reveal.copy-label",
        message: "Copy",
        comment: "Visible text of the button that copies the secret. A verb.",
      }),
      copySnippetLabel: t({
        id: "secret-reveal.copy-snippet-label",
        message: "Copy snippet",
        comment:
          "Accessible name of the button that copies a client configuration snippet. A verb.",
      }),
      copiedAnnouncement: (kind) =>
        byKind(kind, {
          token: t({
            id: "secret-reveal.copied-announcement-token",
            message: "Token copied",
            comment:
              "Announced to screen readers after the token is copied. Never includes the token.",
          }),
          "upstream-credential": t({
            id: "secret-reveal.copied-announcement-upstream-credential",
            message: "Upstream credential copied",
            comment:
              "Announced to screen readers after the upstream credential is copied. Never includes the credential.",
          }),
          "signing-key": t({
            id: "secret-reveal.copied-announcement-signing-key",
            message: "Signing key copied",
            comment:
              "Announced to screen readers after the signing key is copied. Never includes the key.",
          }),
        }),
      copyFailed: t({
        id: "secret-reveal.copy-failed",
        message: "Couldn't copy. Reveal the value and copy it manually.",
        comment:
          "Error shown when the clipboard can't be written. The value is the secret on this screen.",
      }),
      clipboardReminder: t({
        id: "secret-reveal.clipboard-reminder",
        message:
          "A copied secret stays on your clipboard until you copy something else.",
        comment: "Reminder under the secret field after it can be copied.",
      }),
      moreLabel: t({
        id: "secret-reveal.more-label",
        message: "More",
        comment:
          "Tab that opens a menu with the remaining client configuration snippets, one per ecosystem.",
      }),
      acknowledgeLabel: (kind) =>
        byKind(kind, {
          token: t({
            id: "secret-reveal.acknowledge-label-token",
            message: "I've copied this token and stored it securely",
            comment:
              "Checkbox label the reader selects to confirm, written in the first person.",
          }),
          "upstream-credential": t({
            id: "secret-reveal.acknowledge-label-upstream-credential",
            message:
              "I've copied this upstream credential and stored it securely",
            comment:
              "Checkbox label the reader selects to confirm, written in the first person.",
          }),
          "signing-key": t({
            id: "secret-reveal.acknowledge-label-signing-key",
            message: "I've copied this signing key and stored it securely",
            comment:
              "Checkbox label the reader selects to confirm, written in the first person.",
          }),
        }),
      doneLabel: t({
        id: "secret-reveal.done-label",
        message: "Done",
        comment:
          "Button that closes the dialog once the secret is copied. The secret can't be shown again afterward.",
      }),
      doneUnavailableReason: () =>
        t({
          id: "secret-reveal.done-unavailable-reason",
          message: "Select the checkbox to confirm before closing.",
          comment:
            "Shown beside the Done button while the confirmation checkbox is not selected.",
        }),
      dismissWarning: (kind) =>
        byKind(kind, {
          token: t({
            id: "secret-reveal.dismiss-warning-token",
            message:
              "This token can't be shown again. Select the checkbox to confirm before closing.",
            comment:
              "Warning shown when the reader tries to close the dialog without confirming.",
          }),
          "upstream-credential": t({
            id: "secret-reveal.dismiss-warning-upstream-credential",
            message:
              "This upstream credential can't be shown again. Select the checkbox to confirm before closing.",
            comment:
              "Warning shown when the reader tries to close the dialog without confirming.",
          }),
          "signing-key": t({
            id: "secret-reveal.dismiss-warning-signing-key",
            message:
              "This signing key can't be shown again. Select the checkbox to confirm before closing.",
            comment:
              "Warning shown when the reader tries to close the dialog without confirming.",
          }),
        }),
      downloadLabel: t({
        id: "secret-reveal.download-label",
        message: "Download",
        comment: "Button that saves the signing key as a file. A verb.",
      }),
      downloadedReason: t({
        id: "secret-reveal.downloaded-reason",
        message: "Already downloaded. It can't be downloaded again.",
        comment:
          "Why the Download button isn't available after the signing key was saved once.",
      }),
      storedConfirmation: t({
        id: "secret-reveal.stored-confirmation",
        message:
          "kurra stored the upstream credential. It can't be shown again. To change it, replace it.",
        comment:
          "Confirmation that replaces the one-time notice when the upstream credential was saved but is not shown.",
      }),
      fieldLabel: (kind) =>
        byKind(kind, {
          token: t({
            id: "secret-reveal.field-label-token",
            message: "Token",
            comment: "Label of the field that holds the new token.",
          }),
          "upstream-credential": t({
            id: "secret-reveal.field-label-upstream-credential",
            message: "Upstream credential",
            comment: "Label of the field that holds the upstream credential.",
          }),
          "signing-key": t({
            id: "secret-reveal.field-label-signing-key",
            message: "Signing key",
            comment: "Label of the field that holds the signing key.",
          }),
        }),
      noun: (kind) =>
        byKind(kind, {
          token: t({
            id: "secret-reveal.noun-token",
            message: "token",
            comment:
              "Lowercase noun that completes the Copy button name, for example Copy token.",
          }),
          "upstream-credential": t({
            id: "secret-reveal.noun-upstream-credential",
            message: "upstream credential",
            comment:
              "Lowercase noun that completes the Copy button name, for example Copy upstream credential.",
          }),
          "signing-key": t({
            id: "secret-reveal.noun-signing-key",
            message: "signing key",
            comment:
              "Lowercase noun that completes the Copy button name, for example Copy signing key.",
          }),
        }),
      fieldMaskedName: (kind) =>
        byKind(kind, {
          token: t({
            id: "secret-reveal.masked-name-token",
            message: "Token, masked",
            comment:
              "Accessible name of the token field while its value is hidden.",
          }),
          "upstream-credential": t({
            id: "secret-reveal.masked-name-upstream-credential",
            message: "Upstream credential, masked",
            comment:
              "Accessible name of the upstream credential field while its value is hidden.",
          }),
          "signing-key": t({
            id: "secret-reveal.masked-name-signing-key",
            message: "Signing key, masked",
            comment:
              "Accessible name of the signing key field while its value is hidden.",
          }),
        }),
      revealName: (kind) =>
        byKind(kind, {
          token: t({
            id: "secret-reveal.reveal-name-token",
            message: "Reveal token",
            comment:
              "Accessible name and tooltip of the button that shows the token. Must start with the visible text Reveal.",
          }),
          "upstream-credential": t({
            id: "secret-reveal.reveal-name-upstream-credential",
            message: "Reveal upstream credential",
            comment:
              "Accessible name and tooltip of the button that shows the upstream credential. Must start with the visible text Reveal.",
          }),
          "signing-key": t({
            id: "secret-reveal.reveal-name-signing-key",
            message: "Reveal signing key",
            comment:
              "Accessible name and tooltip of the button that shows the signing key. Must start with the visible text Reveal.",
          }),
        }),
      hideName: (kind) =>
        byKind(kind, {
          token: t({
            id: "secret-reveal.hide-name-token",
            message: "Hide token",
            comment:
              "Accessible name and tooltip of the button that masks the token. Must start with the visible text Hide.",
          }),
          "upstream-credential": t({
            id: "secret-reveal.hide-name-upstream-credential",
            message: "Hide upstream credential",
            comment:
              "Accessible name and tooltip of the button that masks the upstream credential. Must start with the visible text Hide.",
          }),
          "signing-key": t({
            id: "secret-reveal.hide-name-signing-key",
            message: "Hide signing key",
            comment:
              "Accessible name and tooltip of the button that masks the signing key. Must start with the visible text Hide.",
          }),
        }),
      copyName: (kind) =>
        byKind(kind, {
          token: t({
            id: "secret-reveal.copy-name-token",
            message: "Copy token",
            comment:
              "Accessible name of the button that copies the token. Must start with the visible text Copy.",
          }),
          "upstream-credential": t({
            id: "secret-reveal.copy-name-upstream-credential",
            message: "Copy upstream credential",
            comment:
              "Accessible name of the button that copies the upstream credential. Must start with the visible text Copy.",
          }),
          "signing-key": t({
            id: "secret-reveal.copy-name-signing-key",
            message: "Copy signing key",
            comment:
              "Accessible name of the button that copies the signing key. Must start with the visible text Copy.",
          }),
        }),
      snippetsLabel: t({
        id: "secret-reveal.snippets-label",
        message: "Client configuration",
        comment:
          "Accessible name of the tab list of client configuration snippets, one tab per ecosystem.",
      }),
      snippetNote: t({
        id: "secret-reveal.snippet-note",
        message:
          "These snippets read the token from the $KURRA_TOKEN environment variable and never contain it.",
        comment:
          "Note above each client configuration snippet. $KURRA_TOKEN is an environment variable name and must not be translated.",
      }),
    };
  }, [t]);
}
