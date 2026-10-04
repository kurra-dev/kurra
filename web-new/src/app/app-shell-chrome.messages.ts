import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

export type NotFoundMessages = {
  title: string;
  body: string;
  link: string;
};

/** Copy of the page shown for an address that matches no route. */
export function useNotFoundMessages(): NotFoundMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      title: t({
        id: "app-shell-chrome.not-found-title",
        message: "Page not found",
        comment:
          "Heading of the page shown when the address matches no page of the console.",
      }),
      body: t({
        id: "app-shell-chrome.not-found-body",
        message: "The address may be wrong, or the page may have moved.",
        comment:
          "Explains the page not found heading. It is shown above a link to the Search page.",
      }),
      link: t({
        id: "app-shell-chrome.not-found-link",
        message: "Go to Search",
        comment:
          "Link on the page not found screen. It opens the Search page, the start page of the console. Search is a page name.",
      }),
    }),
    [t],
  );
}
