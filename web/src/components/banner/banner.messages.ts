import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

export type BannerMessages = {
  infoLabel: string;
  warningLabel: string;
  criticalLabel: string;
  dismissLabel: (name: string) => string;
  moreLabel: (count: number) => string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useBannerMessages(): BannerMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      infoLabel: t({
        id: "banner.info-label",
        message: "Information",
        comment:
          "Lead word of an informational banner, followed by a period. Also read by screen readers.",
      }),
      warningLabel: t({
        id: "banner.warning-label",
        message: "Warning",
        comment:
          "Lead word of a warning banner, followed by a period. Also read by screen readers.",
      }),
      criticalLabel: t({
        id: "banner.critical-label",
        message: "Action required",
        comment:
          "Lead words of a banner about something that needs the reader to act before they can continue, followed by a period.",
      }),
      dismissLabel: (name) =>
        t({
          id: "banner.dismiss-label",
          message: `Dismiss ${{ name }}`,
          comment:
            "Accessible name of the button that closes a banner. The placeholder is the banner's short name, for example Dismiss storage notice.",
        }),
      moreLabel: (count) =>
        t({
          id: "banner.more-label",
          message: plural(count, { one: "# more", other: "# more" }),
          comment:
            "Link at the end of a banner that shows the other messages that were merged into it, for example 3 more.",
        }),
    }),
    [t],
  );
}
