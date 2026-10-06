import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

// All copy for the status pages (404, 401, 403, 500, 503). Plain words: no codes, no stack traces, no jargon.
export function useErrorPagesMessages() {
  const { t } = useLingui();
  return useMemo(
    () => ({
      productName: t({
        id: "error-pages.product-name",
        message: "kurra",
        comment:
          "The product name, shown beside the logo mark on pages that have no menu. It stays lowercase and is not translated.",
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
        message: "Page not found | kurra",
        comment:
          "Browser tab title of the page shown when the address matches no page. kurra is the product name and stays lowercase.",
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
      selectOrganizationDocumentTitle: t({
        id: "error-pages.select-organization-document-title",
        message: "Choosing an organization | kurra",
        comment:
          "Browser tab title of the page shown when sign-in finds several organizations and this console cannot yet let the person pick one. kurra is the product name and stays lowercase.",
      }),
      selectOrganizationTitle: t({
        id: "error-pages.select-organization-title",
        message: "Choosing an organization isn't available yet",
        comment:
          "Heading shown after sign-in when the person belongs to more than one organization. An organization is the top-level group that owns teams and settings in kurra.",
      }),
      selectOrganizationBody: t({
        id: "error-pages.select-organization-body",
        message:
          "You belong to more than one organization, and this version can't ask which one to open. Ask an administrator to help, or sign in with another GitHub account.",
        comment:
          "Explains the heading above and what the person can do. An administrator is a person who manages kurra for their organization. GitHub is a product name.",
      }),

      // 401.
      unauthorizedDocumentTitle: t({
        id: "error-pages.unauthorized-document-title",
        message: "Signed out | kurra",
        comment:
          "Browser tab title of the page shown when the session has ended. kurra is the product name and stays lowercase.",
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
        message: "No access | kurra",
        comment:
          "Browser tab title of the page shown when a signed in person may not use a page. kurra is the product name and stays lowercase.",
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
            "Explains the no access heading when the page is known. The placeholder is the name of a page or area, such as Governance. An administrator is a person in the organization who manages access.",
        }),
      forbiddenPermission: (permission: string) =>
        t({
          id: "error-pages.forbidden-permission",
          message: `Permission needed: ${permission}`,
          comment:
            "Names the permission the person is missing, to pass on to an administrator. The placeholder is a permission name such as governance:read and is not translated.",
        }),

      // 500.
      serverErrorDocumentTitle: t({
        id: "error-pages.server-error-document-title",
        message: "Something went wrong | kurra",
        comment:
          "Browser tab title of the page shown after an unexpected error. kurra is the product name and stays lowercase.",
      }),
      serverErrorTitle: t({
        id: "error-pages.server-error-title",
        message: "Something went wrong",
        comment: "Heading of the page shown after an unexpected error.",
      }),
      serverErrorBody: t({
        id: "error-pages.server-error-body",
        message:
          "kurra ran into a problem it didn't expect. Reload the page to try again. If it keeps happening, send the reference below to your administrator.",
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
        message: "Can't reach the server | kurra",
        comment:
          "Browser tab title of the page shown when the server cannot be reached. kurra is the product name and stays lowercase.",
      }),
      unavailableTitle: t({
        id: "error-pages.unavailable-title",
        message: "kurra can't reach the server",
        comment:
          "Heading of the page shown when the server is down, restarting or not answering. kurra is the product name and stays lowercase.",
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
