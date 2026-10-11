import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

import { useFormat } from "@/lib/i18n";

export type AvatarMessages = {
  removedMember: string;
  machineKind: string;
  moreLabel: (count: number, label: string) => string;
  moreText: (count: number) => string;
  loadingLabel: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useAvatarMessages(): AvatarMessages {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(
    () => ({
      removedMember: t({
        id: "avatar.removed-member",
        message: "Removed member",
        comment:
          "Accessible name for the avatar of a person who is no longer a member.",
      }),
      machineKind: t({
        id: "avatar.machine-kind",
        message: "Machine identity",
        comment:
          "Names the kind of an avatar that stands for an automated caller, not a person. Read before its name, for example Machine identity, github-actions.",
      }),
      moreLabel: (count, label) =>
        t({
          id: "avatar.more-label",
          message: `Show ${{ count: format.number(count) }} more ${{ label }}`,
          comment:
            "Accessible name of the control that reveals hidden avatars. The label is a plural noun supplied by the screen, for example Show 3 more members.",
        }),
      moreText: (count) =>
        t({
          id: "avatar.more-text",
          message: `+${{ count: format.number(count) }}`,
          comment:
            "Visible count of hidden avatars in a stack, for example +3. Hidden from screen readers.",
        }),
      loadingLabel: t({
        id: "avatar.loading",
        message: "Loading",
        comment:
          "Screen reader text on an avatar whose image is still loading.",
      }),
    }),
    [t, format],
  );
}
