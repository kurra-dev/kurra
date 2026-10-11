import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

import { useFormat } from "@/lib/i18n";

export type WizardStepState =
  "complete" | "current" | "upcoming" | "error" | "skipped" | "locked";

export type WizardMessages = {
  progressLabel: string;
  stepName: (index: number, label: string, state: WizardStepState) => string;
  stepAnnouncement: (index: number, total: number, label: string) => string;
  compactLabel: (index: number, total: number, label: string) => string;
  backLabel: string;
  continueLabel: string;
  skipLabel: string;
  optionalLabel: string;
  cancelLabel: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useWizardMessages(): WizardMessages {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(
    () => ({
      progressLabel: t({
        id: "wizard.progress-label",
        message: "Step progress",
        comment:
          "Accessible name of the list of steps at the top of a multi-step flow.",
      }),
      stepName: (index, label, state) => {
        const n = format.number(index);
        switch (state) {
          case "complete":
            return t({
              id: "wizard.step-name-complete",
              message: `Step ${{ n }}, ${{ label }}, complete`,
              comment:
                "Accessible name of a finished step in the list of steps. The first placeholder is the step number, the second is the step title.",
            });
          case "current":
            return t({
              id: "wizard.step-name-current",
              message: `Step ${{ n }}, ${{ label }}, current`,
              comment:
                "Accessible name of the step the person is on. The first placeholder is the step number, the second is the step title.",
            });
          case "upcoming":
            return t({
              id: "wizard.step-name-upcoming",
              message: `Step ${{ n }}, ${{ label }}, not started`,
              comment:
                "Accessible name of a step that comes later. The first placeholder is the step number, the second is the step title.",
            });
          case "locked":
            return t({
              id: "wizard.step-name-locked",
              message: `Step ${{ n }}, ${{ label }}, complete, read only`,
              comment:
                "Accessible name of a finished step whose values can no longer be changed. The first placeholder is the step number, the second is the step title.",
            });
          case "error":
            return t({
              id: "wizard.step-name-error",
              message: `Step ${{ n }}, ${{ label }}, has errors`,
              comment:
                "Accessible name of a step with fields that need fixing. The first placeholder is the step number, the second is the step title.",
            });
          case "skipped":
            return t({
              id: "wizard.step-name-skipped",
              message: `Step ${{ n }}, ${{ label }}, skipped`,
              comment:
                "Accessible name of an optional step the person chose to skip. The first placeholder is the step number, the second is the step title.",
            });
        }
      },
      stepAnnouncement: (index, total, label) =>
        t({
          id: "wizard.step-announcement",
          message: `Step ${{ n: format.number(index) }} of ${{ total: format.number(total) }}, ${{ label }}`,
          comment:
            "Announced to screen readers when the person moves to another step. The placeholders are the step number, the number of steps and the step title.",
        }),
      compactLabel: (index, total, label) =>
        t({
          id: "wizard.compact-label",
          message: `Step ${{ n: format.number(index) }} of ${{ total: format.number(total) }}: ${{ label }}`,
          comment:
            "Progress text on a small screen in place of the full list of steps. The placeholders are the step number, the number of steps and the step title.",
        }),
      backLabel: t({
        id: "wizard.back-label",
        message: "Back",
        comment: "Button that returns to the previous step.",
      }),
      continueLabel: t({
        id: "wizard.continue-label",
        message: "Next step",
        comment:
          "Button that saves the current step and moves to the next one. It is not shown on the last step, which uses its own label.",
      }),
      skipLabel: t({
        id: "wizard.skip-label",
        message: "Skip step",
        comment:
          "Button that skips an optional step and moves to the next one.",
      }),
      optionalLabel: t({
        id: "wizard.optional-label",
        message: "Optional",
        comment: "Tag next to the title of a step that can be skipped.",
      }),
      cancelLabel: t({
        id: "wizard.cancel-label",
        message: "Cancel",
        comment: "Button that leaves the multi-step flow without finishing it.",
      }),
    }),
    [t, format],
  );
}
