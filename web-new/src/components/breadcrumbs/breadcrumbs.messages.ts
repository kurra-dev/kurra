import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

export type BreadcrumbsMessages = {
  navLabel: string;
  showMoreLabel: (hiddenCount: number) => string;
  parentLinkName: (label: string) => string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useBreadcrumbsMessages(): BreadcrumbsMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      navLabel: t({
        id: "breadcrumbs.nav-label",
        message: "Breadcrumb",
        comment:
          "Accessible name of the navigation that shows where the current page sits in the site, from the top level down to the page. Singular, a noun.",
      }),
      showMoreLabel: (hiddenCount) =>
        t({
          id: "breadcrumbs.show-more-label",
          message: plural(hiddenCount, {
            one: "Show # more level",
            other: "Show # more levels",
          }),
          comment:
            "Accessible name of the button that opens a menu with the levels of the breadcrumb that were collapsed to save space, for example Show 2 more levels.",
        }),
      parentLinkName: (label) =>
        t({
          id: "breadcrumbs.parent-link-name",
          message: `Back to ${{ label }}`,
          comment:
            "Accessible name of a link to the parent page, for example Back to Upstreams. The placeholder is the name of the parent page.",
        }),
    }),
    [t],
  );
}
