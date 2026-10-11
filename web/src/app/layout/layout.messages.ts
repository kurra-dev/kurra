import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

export type LayoutMessages = {
  logoLabel: string;
  docsLabel: string;
  helpLabel: string;
  accountItem: string;
  accountItemWithInvites: (count: number) => string;
  themeToLight: string;
  themeToDark: string;
  signOut: string;
  lockedName: (label: string) => string;
  noTenantInOrganization: string;
  switchTenantFailed: (reason: string) => string;
};

/** Copy of the application frame: the logo, the account menu, the locked marks and the scope switcher errors. */
export function useLayoutMessages(): LayoutMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      logoLabel: t({
        id: "navigation.logo-label",
        message: "kurra home",
        comment:
          "Accessible name of the kurra logo in the top bar. It links to the Search page, the start page. kurra is a product name and stays lowercase.",
      }),
      docsLabel: t({
        id: "navigation.docs-label",
        message: "API reference",
        comment:
          "Link at the bottom of the menu that opens the reference documentation of the kurra API.",
      }),
      helpLabel: t({
        id: "navigation.help-label",
        message: "Keyboard shortcuts",
        comment:
          "Accessible name of the help button in the top bar. It opens the list of keyboard shortcuts.",
      }),
      accountItem: t({
        id: "navigation.account-item",
        message: "Account",
        comment:
          "Item in the account menu that opens the page with the person's own tokens, sessions and activity.",
      }),
      accountItemWithInvites: (n: number) =>
        t({
          id: "navigation.account-item-with-invites",
          message: plural(n, {
            one: "Account, # invitation waiting",
            other: "Account, # invitations waiting",
          }),
          comment:
            "Item in the account menu that opens the Account page, while invitations to join other organizations are waiting. The number is how many.",
        }),
      themeToLight: t({
        id: "navigation.theme-to-light",
        message: "Switch to light theme",
        comment:
          "Item in the account menu, shown while the dark color theme is on. Theme means the light or dark colors.",
      }),
      themeToDark: t({
        id: "navigation.theme-to-dark",
        message: "Switch to dark theme",
        comment:
          "Item in the account menu, shown while the light color theme is on. Theme means the light or dark colors.",
      }),
      signOut: t({
        id: "navigation.sign-out",
        message: "Sign out",
        comment:
          "Item in the account menu. Ends the session of the signed-in person.",
      }),
      lockedName: (label) =>
        t({
          id: "navigation.locked-name",
          message: `${{ label }}, requires Enterprise`,
          comment:
            "Accessible name of a menu link whose page needs the Enterprise plan. The label, for example Custom roles, comes first.",
        }),
      noTenantInOrganization: t({
        id: "navigation.no-tenant-in-organization",
        message:
          "Couldn't switch organization. You don't have access to a tenant in it.",
        comment:
          "Error shown when the person picks an organization in which they have no tenant.",
      }),
      switchTenantFailed: (reason) =>
        t({
          id: "navigation.switch-tenant-failed",
          message: `Couldn't switch tenant. ${{ reason }}`,
          comment:
            "Error shown when switching tenant fails. The reason is a full sentence that says why and what to do.",
        }),
    }),
    [t],
  );
}
