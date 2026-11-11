import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

// All copy for the status pages (404, 401, 403, 500, 503). Plain words: no codes, no stack traces, no jargon.
export function useErrorPagesMessages() {
  const { t } = useLingui();
  return useMemo(
    () => ({
      productName: t({
        id: "error-pages.product-name",
        message: "Kurra",
        comment:
          "The product name, shown beside the logo mark on pages that have no menu. It is not translated.",
      }),
      statusCaption: (code: number) =>
        t({
          id: "error-pages.status-caption",
          message: `Error ${code}`,
          comment:
            "Small label above the page heading that shows the HTTP status code. The placeholder is a number such as 404.",
        }),

      // Actions.
      goToSearch: t({
        id: "error-pages.go-to-search",
        message: "Go to Search",
        comment:
          "Button on an error page. It opens the Search page, the start page of the console. Search is a page name.",
      }),
      goBack: t({
        id: "error-pages.go-back",
        message: "Go back",
        comment:
          "Button on an error page. It returns to the page the person came from.",
      }),
      signIn: t({
        id: "error-pages.sign-in",
        message: "Sign in",
        comment:
          "Button on the signed out page. It opens the sign in page and returns here afterwards.",
      }),
      reloadPage: t({
        id: "error-pages.reload-page",
        message: "Reload page",
        comment:
          "Button on the unexpected error page. It loads the current page again.",
      }),
      tryAgain: t({
        id: "error-pages.try-again",
        message: "Try again",
        comment:
          "Button on the server unavailable page. It asks the server again.",
      }),

      // 404.
      notFoundDocumentTitle: t({
        id: "error-pages.not-found-document-title",
        message: "Page not found | Kurra",
        comment:
          "Browser tab title of the page shown when the address matches no page. Kurra is the product name.",
      }),
      notFoundTitle: t({
        id: "error-pages.not-found-title",
        message: "Page not found",
        comment:
          "Heading of the page shown when the address matches no page of the console.",
      }),
      notFoundBody: t({
        id: "error-pages.not-found-body",
        message: "The address may be wrong, or the page may have moved.",
        comment: "Explains the page not found heading.",
      }),

      // 401.
      unauthorizedDocumentTitle: t({
        id: "error-pages.unauthorized-document-title",
        message: "Signed out | Kurra",
        comment:
          "Browser tab title of the page shown when the session has ended. Kurra is the product name.",
      }),
      unauthorizedTitle: t({
        id: "error-pages.unauthorized-title",
        message: "You're signed out",
        comment:
          "Heading of the page shown when the person has no session or it has ended.",
      }),
      unauthorizedBody: t({
        id: "error-pages.unauthorized-body",
        message:
          "Your session has ended, or you haven't signed in yet. Sign in to continue, and you'll come back to this page.",
        comment: "Explains the signed out heading.",
      }),

      // 403.
      forbiddenDocumentTitle: t({
        id: "error-pages.forbidden-document-title",
        message: "No access | Kurra",
        comment:
          "Browser tab title of the page shown when a signed in person may not use a page. Kurra is the product name.",
      }),
      forbiddenTitle: t({
        id: "error-pages.forbidden-title",
        message: "You don't have access to this page",
        comment:
          "Heading of the page shown when a signed in person may not use the page they opened.",
      }),
      forbiddenBody: t({
        id: "error-pages.forbidden-body",
        message:
          "Your account can't use this page. Ask an administrator to give you access.",
        comment:
          "Explains the no access heading when the page is not named. An administrator is a person in the organization who manages access.",
      }),
      forbiddenBodyArea: (area: string) =>
        t({
          id: "error-pages.forbidden-body-area",
          message: `Your account can't use ${area}. Ask an administrator to give you access.`,
          comment:
            "Explains the no access heading when the page is known. The placeholder is the name of a page or area, such as Blocked packages. An administrator is a person in the organization who manages access.",
        }),
      forbiddenPermission: (permission: string) =>
        t({
          id: "error-pages.forbidden-permission",
          message: `Permission needed: ${permission}`,
          comment:
            "Names the permission the person is missing, to pass on to an administrator. The placeholder is a permission name such as governance:read and is not translated.",
        }),

      // No tenant: signed in to the organization, working in no tenant.
      noTenantDocumentTitle: t({
        id: "error-pages.no-tenant-document-title",
        message: "No tenant | Kurra",
        comment:
          "Browser tab title of the page shown when a person signed in to the organization opens a page that needs a tenant, and works in none. Kurra is the product name.",
      }),
      noTenantTitle: t({
        id: "error-pages.no-tenant-title",
        message: "You're not in a tenant yet",
        comment:
          "Heading of the page shown when a person signed in to the organization opens a page that needs a tenant. A tenant is a team or business unit inside the organization.",
      }),
      noTenantBody: t({
        id: "error-pages.no-tenant-body",
        message:
          "Registries, packages and members live in tenants. An organization owner can add you to one, or create one under Organization > Tenants.",
        comment:
          "Explains the not in a tenant heading. Organization > Tenants is the menu path to the Tenants page.",
      }),
      noTenantSwitchIntro: t({
        id: "error-pages.no-tenant-switch-intro",
        message: "You can now work in these tenants:",
        comment:
          "Shown on the not in a tenant page above the tenants the person was added to since signing in. Each one is a button that switches into it.",
      }),
      switchToTenant: (tenant: string) =>
        t({
          id: "error-pages.switch-to-tenant",
          message: `Switch to ${tenant}`,
          comment:
            "Button on the not in a tenant page. It switches the session into that tenant. The placeholder is a tenant name.",
        }),
      goToOrganizationSettings: t({
        id: "error-pages.go-to-organization-settings",
        message: "Go to Organization settings",
        comment:
          "Button on the not in a tenant page. It opens the settings page of the organization.",
      }),

      // 500.
      serverErrorDocumentTitle: t({
        id: "error-pages.server-error-document-title",
        message: "Something went wrong | Kurra",
        comment:
          "Browser tab title of the page shown after an unexpected error. Kurra is the product name.",
      }),
      serverErrorTitle: t({
        id: "error-pages.server-error-title",
        message: "Something went wrong",
        comment: "Heading of the page shown after an unexpected error.",
      }),
      serverErrorBody: t({
        id: "error-pages.server-error-body",
        message:
          "Kurra ran into a problem it didn't expect. Reload the page to try again. If it keeps happening, send the reference below to your administrator.",
        comment:
          "Explains the unexpected error heading. The reference is a short code shown below this text.",
      }),
      referenceLabel: t({
        id: "error-pages.reference-label",
        message: "Reference",
        comment:
          "Label of a short code that identifies an unexpected error, shown next to a copy button.",
      }),
      referenceNoun: t({
        id: "error-pages.reference-noun",
        message: "reference",
        comment:
          "Noun for the copy button of the error reference. The button reads Copy reference.",
      }),

      // 503.
      unavailableDocumentTitle: t({
        id: "error-pages.unavailable-document-title",
        message: "Can't reach the server | Kurra",
        comment:
          "Browser tab title of the page shown when the server cannot be reached. Kurra is the product name.",
      }),
      unavailableTitle: t({
        id: "error-pages.unavailable-title",
        message: "Kurra can't reach the server",
        comment:
          "Heading of the page shown when the server is down, restarting or not answering. Kurra is the product name.",
      }),
      unavailableBody: t({
        id: "error-pages.unavailable-body",
        message:
          "The server may be restarting or busy. Wait a moment, then try again.",
        comment: "Explains the can't reach the server heading.",
      }),
      unavailableNote: t({
        id: "error-pages.unavailable-note",
        message: "Changes you already saved are not affected.",
        comment:
          "Reassures the person that work already saved on the server is safe while the server is unreachable.",
      }),
    }),
    [t],
  );
}

export type ErrorPagesMessages = ReturnType<typeof useErrorPagesMessages>;
