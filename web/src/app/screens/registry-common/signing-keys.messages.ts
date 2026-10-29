import { useMemo } from "react";
import { plural } from "@lingui/core/macro";
import { useLingui } from "@lingui/react/macro";

import type { SigningKeyType } from "../../lib/types-registries";

/** Copy for a registry's signing keys section, in the active locale. No literal text lives in the components. */
export function useSigningKeysMessages() {
  const { t } = useLingui();
  return useMemo(() => {
    const typeName = (type: SigningKeyType) => {
      switch (type) {
        case "openpgp":
          return t({
            id: "signing-keys.type-openpgp",
            message: "OpenPGP key",
            comment:
              "Name of a kind of signing key: an OpenPGP public key, as gpg makes.",
          });
        case "rsa":
          return t({
            id: "signing-keys.type-rsa",
            message: "RSA key",
            comment:
              "Name of a kind of signing key: an RSA public key, the kind Alpine's apk uses to sign an index.",
          });
        case "cosign":
          return t({
            id: "signing-keys.type-cosign",
            message: "Cosign key",
            comment:
              "Name of a kind of signing key: a public key made by cosign, which signs container images.",
          });
        case "notation":
          return t({
            id: "signing-keys.type-notation",
            message: "Notation certificate",
            comment:
              "Name of a kind of signing key: an X.509 certificate that a Notation signature of a container image is trusted from.",
          });
      }
    };

    /** The hint under the public key field, one per kind of key. */
    const publicKeyHelp = (type: SigningKeyType) => {
      switch (type) {
        case "openpgp":
          return t({
            id: "signing-keys.public-key-help-openpgp",
            message:
              "An armored OpenPGP public key, or a base64 binary keyring. A private key is refused.",
            comment:
              "Hint under the field that takes a public key. OpenPGP and gpg are product names.",
          });
        case "rsa":
          return t({
            id: "signing-keys.public-key-help-rsa",
            message:
              "One RSA public key as PEM, at least 2048 bits. A private key is refused.",
            comment:
              "Hint under the field that takes a public key. PEM is a file format.",
          });
        case "cosign":
          return t({
            id: "signing-keys.public-key-help-cosign",
            message:
              "A cosign public key as PEM (cosign.pub): ECDSA P-256, or RSA of 2048 bits or more.",
            comment:
              "Hint under the field that takes a public key. cosign.pub is a file name.",
          });
        case "notation":
          return t({
            id: "signing-keys.public-key-help-notation",
            message:
              "One or more X.509 certificates as PEM. Each may be a CA, an intermediate or a signing certificate.",
            comment:
              "Hint under the field that takes certificates. X.509 and PEM are standards.",
          });
      }
    };

    const labelHelp = (type: SigningKeyType) =>
      type === "rsa"
        ? t({
            id: "signing-keys.label-help-rsa",
            message:
              "The key name apk looks the key up by, for example corp@example.com-5f3a9c10.rsa.pub.",
            comment:
              "Hint under the label field of an Alpine registry. The example is a file name and stays as written.",
          })
        : t({
            id: "signing-keys.label-help",
            message: "A name to recognize the key by, for example release.",
            comment: "Hint under the optional label field of a signing key.",
          });

    return {
      title: t({
        id: "signing-keys.title",
        message: "Signing keys",
        comment: "Heading of the section that lists a registry's signing keys.",
      }),
      linked: t({
        id: "signing-keys.linked",
        message: "Linked",
        comment:
          "Badge on the signing key that the page was opened for, from the file it verified.",
      }),
      active: t({
        id: "signing-keys.active",
        message: "Active",
        comment:
          "Status of a signing key that is in use: not revoked, not expired.",
      }),
      colLabel: t({
        id: "signing-keys.col-label",
        message: "Label",
        comment: "Column heading: the name a signing key was registered under.",
      }),
      colStatus: t({
        id: "signing-keys.col-status",
        message: "Status",
        comment:
          "Column heading: whether a signing key is active, expired or revoked.",
      }),
      colKind: t({
        id: "signing-keys.col-kind",
        message: "Kind",
        comment:
          "Column heading: what kind of key it is, such as an OpenPGP key or a cosign key.",
      }),
      colActions: t({
        id: "signing-keys.col-actions",
        message: "Actions",
        comment: "Column heading of the buttons that act on one signing key.",
      }),
      summary: (active: number, revoked: number) =>
        revoked > 0
          ? t({
              id: "signing-keys.summary-with-revoked",
              message: `${plural(active, { one: "# active key", other: "# active keys" })}, ${revoked} revoked`,
              comment:
                "What a registry's panel says about its signing keys when some are revoked. The first part is a count of active keys, the second a number of revoked ones.",
            })
          : active > 0
            ? t({
                id: "signing-keys.summary-active",
                message: plural(active, {
                  one: "# active key",
                  other: "# active keys",
                }),
                comment:
                  "What a registry's panel says about its signing keys when none is revoked.",
              })
            : t({
                id: "signing-keys.summary-none",
                message: "No keys are registered.",
                comment:
                  "What a registry's panel says about its signing keys when it has none.",
              }),
      introHosted: t({
        id: "signing-keys.intro-hosted",
        message:
          "Public keys this registry checks signatures against when a file is published. Kurra never holds a private key and never signs anything.",
        comment:
          "Opening line of the signing keys section of a hosted registry.",
      }),
      introMirror: t({
        id: "signing-keys.intro-mirror",
        message:
          "Public keys this mirror checks its upstream's signatures against. Kurra never holds a private key and never signs anything.",
        comment: "Opening line of the signing keys section of a mirror.",
      }),
      needsAdmin: t({
        id: "signing-keys.needs-admin",
        message: "Listing signing keys needs the registries:admin permission.",
        comment: "registries:admin is a permission key and stays in English.",
      }),
      loading: t({
        id: "signing-keys.loading",
        message: "Loading signing keys",
        comment: "Shown while the list of signing keys loads.",
      }),
      loadError: (reason: string) =>
        t({
          id: "signing-keys.load-error",
          message: `Couldn't load signing keys. ${{ reason }}`,
          comment:
            "Error shown in place of the list. The placeholder is a full sentence that says why and what to do.",
        }),
      retry: t({
        id: "signing-keys.retry",
        message: "Try again",
        comment: "Button that repeats a request that failed.",
      }),
      emptyHosted: t({
        id: "signing-keys.empty-hosted",
        message:
          "No signing keys are registered, so a signature on a published file can't be verified.",
        comment: "Shown when a hosted registry has no signing keys.",
      }),
      emptyMirror: t({
        id: "signing-keys.empty-mirror",
        message:
          "No signing keys are registered, so what this mirror's upstream publishes can't be verified.",
        comment: "Shown when a mirror has no signing keys.",
      }),
      listLabel: t({
        id: "signing-keys.list-label",
        message: "Registered signing keys",
        comment: "Accessible name of the list of signing keys.",
      }),
      revoked: t({
        id: "signing-keys.revoked",
        message: "Revoked",
        comment: "Badge on a signing key that has been revoked.",
      }),
      expired: t({
        id: "signing-keys.expired",
        message: "Expired",
        comment: "Badge on a signing key whose own expiry date has passed.",
      }),
      typeName,
      factKeyId: t({
        id: "signing-keys.fact-key-id",
        message: "Key ID",
        comment: "Label of a signing key's short identifier.",
      }),
      factFingerprint: t({
        id: "signing-keys.fact-fingerprint",
        message: "Fingerprint",
        comment: "Label of a signing key's fingerprint.",
      }),
      factAlgorithm: t({
        id: "signing-keys.fact-algorithm",
        message: "Algorithm",
        comment:
          "Label of a signing key's algorithm and size, for example RSA 4096.",
      }),
      factAdded: t({
        id: "signing-keys.fact-added",
        message: "Added",
        comment: "Label of the time a signing key was registered.",
      }),
      factExpires: t({
        id: "signing-keys.fact-expires",
        message: "Expires",
        comment: "Label of the time a signing key expires.",
      }),
      factRevoked: t({
        id: "signing-keys.fact-revoked",
        message: "Revoked",
        comment: "Label of the time a signing key was revoked.",
      }),
      noExpiry: t({
        id: "signing-keys.no-expiry",
        message: "Never",
        comment: "Shown where a signing key has no expiry date.",
      }),
      // An algorithm's name and size, for example RSA 4096: technical, never translated.
      algorithm: (name: string, bits: number) =>
        bits > 0 ? `${name} ${bits}` : name,
      revoke: (name: string) =>
        t({
          id: "signing-keys.revoke",
          message: `Revoke ${{ name }}`,
          comment:
            "Accessible name of the button that revokes one signing key. The placeholder is the key's name.",
        }),
      scope: (tenant: string) =>
        t({
          id: "signing-keys.scope",
          message: `Tenant ${{ tenant }}`,
          comment:
            "Chip that names the tenant a dialog belongs to. The placeholder is a tenant name.",
        }),
      revokeButton: t({
        id: "signing-keys.revoke-button",
        message: "Revoke key",
        comment: "Button that revokes a signing key.",
      }),
      revokeTitle: (name: string) =>
        t({
          id: "signing-keys.revoke-title",
          message: `Revoke ${{ name }}?`,
          comment:
            "Title of the dialog that revokes a signing key. The placeholder is the key's name.",
        }),
      revokeConsequenceKeepsFiles: t({
        id: "signing-keys.revoke-consequence-keeps-files",
        message:
          "Files already published stay as they are and keep the result of the check made when they were published.",
        comment:
          "One consequence listed in the dialog that revokes a signing key.",
      }),
      revokeConsequenceRefuses: t({
        id: "signing-keys.revoke-consequence-refuses",
        message:
          "Uploads and signatures made with this key are refused from now on.",
        comment:
          "One consequence listed in the dialog that revokes a signing key.",
      }),
      revokeConsequenceFinal: t({
        id: "signing-keys.revoke-consequence-final",
        message:
          "You can't register this key again. Register a new key to replace it.",
        comment:
          "One consequence listed in the dialog that revokes a signing key.",
      }),
      revokedToast: (name: string) =>
        t({
          id: "signing-keys.revoked-toast",
          message: `Revoked ${{ name }}`,
          comment:
            "Notification after a signing key was revoked. The placeholder is the key's name.",
        }),
      revokeFailed: (name: string, reason: string) =>
        t({
          id: "signing-keys.revoke-failed",
          message: `Couldn't revoke ${{ name }}. ${{ reason }}`,
          comment:
            "Error in the dialog that revokes a signing key. The first placeholder is the key's name, the second a sentence that says why.",
        }),
      addTitle: t({
        id: "signing-keys.add-title",
        message: "Register a key",
        comment: "Title of the dialog that registers a signing key.",
      }),
      addDescription: t({
        id: "signing-keys.add-description",
        message:
          "Kurra stores the public key and checks signatures against it. It never holds a private key.",
        comment:
          "Description under the title of the dialog that registers a signing key.",
      }),
      emptyTitle: t({
        id: "signing-keys.empty-title",
        message: "No signing keys",
        comment:
          "Title of the empty state of a registry's table of signing keys.",
      }),
      done: t({
        id: "signing-keys.done",
        message: "Done",
        comment:
          "Button that closes the dialog after a signing key was registered, once the notice about what that changes has been read.",
      }),
      typeLabel: t({
        id: "signing-keys.type-label",
        message: "Kind of key",
        comment: "Label of the field that picks what kind of key to register.",
      }),
      labelLabel: t({
        id: "signing-keys.label-label",
        message: "Label",
        comment: "Label of the field that names a signing key.",
      }),
      labelRequired: t({
        id: "signing-keys.label-required",
        message: "Enter the key name apk looks the key up by.",
        comment:
          "Error under the label field of an Alpine registry when it is empty.",
      }),
      labelHelp,
      publicKeyLabel: t({
        id: "signing-keys.public-key-label",
        message: "Public key",
        comment: "Label of the field that takes the public key to register.",
      }),
      publicKeyRequired: t({
        id: "signing-keys.public-key-required",
        message: "Paste the public key.",
        comment: "Error under the public key field when it is empty.",
      }),
      publicKeyHelp,
      add: t({
        id: "signing-keys.add",
        message: "Register key",
        comment: "Button that registers a signing key.",
      }),
      added: (count: number) =>
        t({
          id: "signing-keys.added",
          message: `Registered ${plural(count, { one: "# key", other: "# keys" })}`,
          comment:
            "Notification after signing keys were registered. The placeholder is a count of keys.",
        }),
      addFailedTitle: t({
        id: "signing-keys.add-failed-title",
        message: "Couldn't register the key",
        comment:
          "Title of the error shown when registering a signing key failed.",
      }),
      warningsTitle: (n: number) =>
        t({
          id: "signing-keys.warnings-title",
          message: plural(n, {
            one: "# thing to know",
            other: "# things to know",
          }),
          comment:
            "Title of the notice listing what registering a key changes. The placeholder is a count.",
        }),
      addInactive: t({
        id: "signing-keys.add-inactive",
        message: "Restore this registry to register keys on it.",
        comment: "Shown instead of the form while a registry is removed.",
      }),
    };
  }, [t]);
}

export type SigningKeysMessages = ReturnType<typeof useSigningKeysMessages>;
