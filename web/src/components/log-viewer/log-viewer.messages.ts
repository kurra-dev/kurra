import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

import { useFormat } from "@/lib/i18n";

import type { LogViewerMessages } from "./log-viewer.types";

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useLogViewerMessages(): LogViewerMessages {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(
    () => ({
      levelLabel: {
        neutral: t({
          id: "log-viewer.level-neutral",
          message: "DBG",
          comment:
            "Abbreviation of Debug, the lowest log level, in a narrow column. Keep to 3 characters, uppercase.",
        }),
        info: t({
          id: "log-viewer.level-info",
          message: "INF",
          comment:
            "Abbreviation of Info, an informational log level, in a narrow column. Keep to 3 characters, uppercase.",
        }),
        success: t({
          id: "log-viewer.level-success",
          message: "OK",
          comment:
            "Log level for a step that succeeded, in a narrow column. Keep to 3 characters, uppercase.",
        }),
        warning: t({
          id: "log-viewer.level-warning",
          message: "WRN",
          comment:
            "Abbreviation of Warning, a log level, in a narrow column. Keep to 3 characters, uppercase.",
        }),
        error: t({
          id: "log-viewer.level-error",
          message: "ERR",
          comment:
            "Abbreviation of Error, a log level, in a narrow column. Keep to 3 characters, uppercase.",
        }),
      },
      searchLabel: t({
        id: "log-viewer.search",
        message: "Search output",
        comment: "Accessible name of the box that searches the log lines.",
      }),
      matchCount: (current, total) =>
        t({
          id: "log-viewer.match-count",
          message: `${{ current: format.number(current) }} of ${{ total: format.number(total) }}`,
          comment:
            "Which search match is current and how many there are, for example 3 of 12.",
        }),
      followLabel: t({
        id: "log-viewer.follow",
        message: "Follow",
        comment:
          "Toggle that keeps the view at the newest line as lines arrive. Follow is a verb.",
      }),
      wrapLabel: t({
        id: "log-viewer.wrap",
        message: "Wrap lines",
        comment:
          "Toggle that wraps long lines instead of scrolling sideways. Wrap is a verb.",
      }),
      timestampsLabel: t({
        id: "log-viewer.timestamps",
        message: "Include timestamps when copying",
        comment:
          "Toggle that decides whether copied lines start with their time.",
      }),
      downloadLabel: t({
        id: "log-viewer.download",
        message: "Download raw output",
        comment:
          "Button that downloads the log as it was received. Download is a verb.",
      }),
      copyLabel: t({
        id: "log-viewer.copy",
        message: "Copy selected lines",
        comment:
          "Button that copies the lines the reader selected. Copy is a verb.",
      }),
      moreActionsLabel: t({
        id: "log-viewer.more-actions",
        message: "More actions",
        comment:
          "Accessible name of the menu button that holds the log toolbar's extra actions.",
      }),
      newLines: (count) =>
        t({
          id: "log-viewer.new-lines",
          message: plural(count, { one: "# new line", other: "# new lines" }),
          comment:
            "Button that jumps to lines that arrived while the reader was looking at older ones, for example 12 new lines.",
        }),
      lineCount: (count) =>
        t({
          id: "log-viewer.line-count",
          message: plural(count, { one: "# line", other: "# lines" }),
          comment: "How many lines the log holds.",
        }),
      followingStatus: t({
        id: "log-viewer.following",
        message: "Following",
        comment:
          "Status shown while the view stays at the newest line as lines arrive.",
      }),
      pausedStatus: t({
        id: "log-viewer.paused",
        message: "Paused",
        comment:
          "Status shown while the view stays where it is although new lines arrive.",
      }),
      emptyLabel: t({
        id: "log-viewer.empty",
        message: "No output yet",
        comment: "Shown when the log has no lines.",
      }),
      summaryAnnouncement: (count) =>
        t({
          id: "log-viewer.summary-announcement",
          message: plural(count, { one: "# new line", other: "# new lines" }),
          comment:
            "Announced to screen readers when new lines arrive, for example 3 new lines.",
        }),
      redacted: t({
        id: "log-viewer.redacted",
        message: "[redacted]",
        comment:
          "Replaces a secret that the viewer hides in a line. Keep the square brackets.",
      }),
      retryLabel: t({
        id: "log-viewer.retry",
        message: "Try again",
        comment: "Button that reconnects a log stream that failed.",
      }),
      loadingLabel: t({
        id: "log-viewer.loading",
        message: "Loading output",
        comment: "Screen reader text while the log loads.",
      }),
    }),
    [t, format],
  );
}
