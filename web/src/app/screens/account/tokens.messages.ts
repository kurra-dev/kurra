import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

import { useFormat } from "@/lib/i18n";

// Copy for creating a personal token (the form page) and for describing what a token can do (the table and the
// summary shown once after creation). The list, revoke and reveal copy stays in account.messages.ts.
export function useTokenMessages() {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(
    () => ({
      formTitle: t({
        id: "tokens.form-title",
        message: "Create personal token",
        comment:
          "Heading of the page for creating a personal token. A token is a secret that authenticates you to kurra.",
      }),
      formDocumentTitle: t({
        id: "tokens.form-document-title",
        message: "Create personal token | kurra",
        comment:
          "Browser tab title of the create personal token page. kurra is the product name and stays lowercase.",
      }),
      formDescription: t({
        id: "tokens.form-description",
        message:
          "Choose what this token can do and which registries it can reach.",
        comment:
          "Subtitle of the create personal token page. A registry is where kurra serves packages from.",
      }),
      permissionsHelp: t({
        id: "tokens.permissions-help",
        message:
          "A token can't do more than you can, so only permissions you hold are listed.",
        comment:
          "Note under the Permissions heading on the create token page. It explains why some permissions are missing from the list.",
      }),
      submit: t({
        id: "tokens.submit",
        message: "Create token",
        comment: "Button that creates the personal token on the form page.",
      }),

      loadingPermissions: t({
        id: "tokens.loading-permissions",
        message: "Loading permissions",
        comment:
          "Label of the spinner shown while the list of permissions loads on the create token page.",
      }),
      catalogLoadFailed: t({
        id: "tokens.catalog-load-failed",
        message: "Couldn't load permissions",
        comment:
          "Title of the error shown when the list of permissions fails to load on the create token page.",
      }),
      retry: t({
        id: "tokens.retry",
        message: "Try again",
        comment:
          "Button that loads the list of permissions again after it failed.",
      }),

      startFromLabel: t({
        id: "tokens.start-from-label",
        message: "Start from",
        comment:
          "Label of the choice that fills in a starting set of permissions for the token.",
      }),
      startFromHelp: t({
        id: "tokens.start-from-help",
        message:
          "Pick a starting set of permissions, then add or remove any below.",
        comment: "Helper text under the Start from choice.",
      }),
      presetPull: t({
        id: "tokens.preset-pull",
        message: "Install and pull",
        comment:
          "Starting set of permissions that lets a client install or pull packages and nothing else. Pull is what Docker clients do.",
      }),
      presetPublish: t({
        id: "tokens.preset-publish",
        message: "Install, pull, and publish",
        comment:
          "Starting set of permissions that lets a client install, pull, and publish packages.",
      }),
      presetPublishUnavailable: t({
        id: "tokens.preset-publish-unavailable",
        message:
          "You hold no permission that publishes, so this token can only install and pull.",
        comment:
          "Helper text under the Start from choice when the person holds no publish permission, so the Install, pull, and publish starting set is turned off.",
      }),
      presetNone: t({
        id: "tokens.preset-none",
        message: "No permissions",
        comment: "Starting set of permissions that selects nothing.",
      }),

      permissionsLegend: t({
        id: "tokens.permissions-legend",
        message: "Permissions",
        comment: "Heading of the list of permissions to give a token.",
      }),
      selectedSummary: (n: number, total: number) =>
        t({
          id: "tokens.selected-summary",
          message: `${{ n: format.number(n) }} of ${{ total: format.number(total) }} selected`,
          comment:
            "How many permissions are chosen out of all that can be chosen for the token.",
        }),
      registryOnly: t({
        id: "tokens.registry-only",
        message:
          "Only permissions that apply to one registry are listed, because you chose registries.",
        comment:
          "Note above the permission list when specific registries are chosen for the token.",
      }),
      setAsideNote: (n: number) =>
        t({
          id: "tokens.set-aside-note",
          message: plural(n, {
            one: "# selected permission applies to the whole tenant, so it can't be used with chosen registries. It comes back if you clear the registries.",
            other:
              "# selected permissions apply to the whole tenant, so they can't be used with chosen registries. They come back if you clear the registries.",
          }),
          comment:
            "Shown when registries are chosen after some permissions that apply to the whole tenant were selected. The number is how many are set aside.",
        }),
      nothingToGive: t({
        id: "tokens.nothing-to-give",
        message: "Your account has no permissions that a token can have.",
        comment:
          "Shown instead of the permission list when you hold no permission to give a token.",
      }),
      noPermissions: t({
        id: "tokens.no-permissions",
        message: "Choose at least one permission.",
        comment:
          "Error shown when you try to create a token with no permissions chosen.",
      }),

      createFailed: (reason: string) =>
        t({
          id: "tokens.create-failed",
          message: `Couldn't create the token. ${{ reason }}`,
          comment:
            "Error above the create token form. The placeholder is the reason the server gave, written for a person.",
        }),
      escalationTitle: t({
        id: "tokens.escalation-title",
        message: "Can't create this token",
        comment:
          "Title of the error shown when a token would have permissions you don't hold yourself.",
      }),
      escalationSummary: t({
        id: "tokens.escalation-summary",
        message: "The token would have permissions you don't hold.",
        comment:
          "Error summary at the top of the create token form when the server refuses a token for having permissions you don't hold yourself.",
      }),
      escalationBody: (n: number) =>
        t({
          id: "tokens.escalation-body",
          message: plural(n, {
            one: "You can only give a token permissions you hold yourself. Remove this permission and try again.",
            other:
              "You can only give a token permissions you hold yourself. Remove these permissions and try again.",
          }),
          comment:
            "Body of the error shown when a token would have permissions you don't hold yourself. The permission keys follow. The number is how many.",
        }),
      // Without tokens:self, the permission POST /me/tokens needs.
      createNeedsSelf: t({
        id: "tokens.create-needs-self",
        message: "Creating a personal token needs the tokens:self permission.",
        comment:
          "Reason the Create token button isn't available. tokens:self is a permission key and stays in English.",
      }),
      selfMissing: t({
        id: "tokens.self-missing",
        message:
          "Your role doesn’t include the tokens:self permission, so you can’t create personal tokens. You can still revoke the ones you have. A tenant admin can give you a role that includes it.",
        comment:
          "Note in the Personal tokens section and on the create token page for someone whose role can't create tokens, for example the Auditor role. tokens:self is a permission key and stays in English.",
      }),
      emptyNoSelf: t({
        id: "tokens.empty-no-self",
        message:
          "Personal tokens appear here once your role lets you create them.",
        comment:
          "Body of the empty personal tokens table for someone whose role can't create tokens.",
      }),
      formNoSelfTitle: t({
        id: "tokens.form-no-self-title",
        message: "You can’t create personal tokens",
        comment:
          "Title shown on the create personal token page to someone whose role can't create tokens.",
      }),
      backToAccount: t({
        id: "tokens.back-to-account",
        message: "Back to account",
        comment:
          "Button that leaves the create personal token page and returns to the account page.",
      }),

      registryRejected: t({
        id: "tokens.registry-rejected",
        message: "Choose registries that exist in this tenant.",
        comment:
          "Error shown at the registries field when the server rejects one of the chosen registries, for example because it was removed.",
      }),

      // What a token can do, in the table and in the one-time summary.
      colScope: t({
        id: "tokens.col-scope",
        message: "Scope",
        comment:
          "Column header: what a token is limited to, which is its permissions and the registries it can reach.",
      }),
      revealAccessLabel: t({
        id: "tokens.reveal-access-label",
        message: "Scope",
        comment:
          "Label in the new token summary: what the token is limited to, which is its permissions and the registries it can reach.",
      }),
      accessAll: (permissions: number) =>
        t({
          id: "tokens.access-all",
          message: `${plural(permissions, { one: "# permission", other: "# permissions" })} on all registries`,
          comment:
            "Summary of a new token's access when it can reach every registry. The number is how many permissions it has.",
        }),
      accessSelected: (permissions: number, registries: number) =>
        t({
          id: "tokens.access-selected",
          message: `${plural(permissions, { one: "# permission", other: "# permissions" })} on ${plural(registries, { one: "# registry", other: "# registries" })}`,
          comment:
            "Summary of a new token's access when it is limited to chosen registries. The first number is how many permissions, the second how many registries.",
        }),
    }),
    [t, format],
  );
}

export type TokenMessages = ReturnType<typeof useTokenMessages>;
