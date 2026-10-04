import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

export type FieldMessages = {
  optionalMarker: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useFieldMessages(): FieldMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      optionalMarker: t({
        id: "field.optional-marker",
        message: "Optional",
        comment:
          "Shown beside the label of a form field that can be left empty.",
      }),
    }),
    [t],
  );
}
