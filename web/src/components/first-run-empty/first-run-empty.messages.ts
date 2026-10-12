import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

import { useFormat } from "@/lib/i18n";

import type { FirstRunStepId } from "./first-run-empty.model";

export type FirstRunEmptyMessages = {
  panelTitle: string;
  progress: (done: number, total: number) => string;
  stepTitle: (id: FirstRunStepId) => string;
  stepDescription: (id: FirstRunStepId) => string;
  lockedNeeds: (id: FirstRunStepId) => string;
  doneLabel: string;
  viewUpstreams: string;
  viewTokens: string;
  requires: (permission: string) => string;
  askAdmin: string;
  endpointLabel: string;
  verifyHint: string;
  moreLabel: string;
  firstPackageCached: string;
};

/** Default copy in the active locale. The three step descriptions stay at 90 characters or fewer in English. */
export function useFirstRunEmptyMessages(): FirstRunEmptyMessages {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(() => {
    const titles: Record<FirstRunStepId, string> = {
      "add-upstream": t({
        id: "first-run-empty.step-title.add-upstream",
        message: "Create mirror",
        comment:
          "Title of the first setup step and the label of its button. A mirror is a registry that caches packages from an upstream.",
      }),
      "create-token": t({
        id: "first-run-empty.step-title.create-token",
        message: "Create service principal",
        comment:
          "Title of the second setup step and the label of its button. A service principal is a machine identity that owns tokens for clients and CI jobs.",
      }),
      "point-client": t({
        id: "first-run-empty.step-title.point-client",
        message: "Connect your client",
        comment:
          "Title of the third setup step. The step shows commands that point a package manager at kurra.",
      }),
    };
    const descriptions: Record<FirstRunStepId, string> = {
      "add-upstream": t({
        id: "first-run-empty.step-description.add-upstream",
        message:
          "Create a mirror that caches packages from an upstream such as npmjs or PyPI.",
        comment:
          "Description of the first setup step. Keep it under 90 characters. npmjs and PyPI are product names.",
      }),
      "create-token": t({
        id: "first-run-empty.step-description.create-token",
        message:
          "Create a service principal and give it a token for your client and CI.",
        comment:
          "Description of the second setup step. Keep it under 90 characters. A service principal is a machine identity. CI means continuous integration.",
      }),
      "point-client": t({
        id: "first-run-empty.step-description.point-client",
        message: "Run the command for your package manager.",
        comment:
          "Description of the third setup step, shown with commands for each package manager.",
      }),
    };
    const needs: Record<FirstRunStepId, string> = {
      "add-upstream": "",
      "create-token": t({
        id: "first-run-empty.needs.create-token",
        message: "Create a mirror first.",
        comment:
          "Shown on the second setup step while the first step is not done. The same text, without the period, is the reason on the unavailable button.",
      }),
      "point-client": t({
        id: "first-run-empty.needs.point-client",
        message: "Create a service principal first.",
        comment:
          "Shown on the third setup step while the second step is not done. A sentence follows it that says what the step does.",
      }),
    };
    return {
      panelTitle: t({
        id: "first-run-empty.panel-title",
        message: "Get started",
        comment:
          "Heading of the setup checklist shown before the first install.",
      }),
      progress: (done, total) =>
        t({
          id: "first-run-empty.progress",
          message: `${{ done: format.number(done) }} of ${{ total: format.number(total) }} steps done`,
          comment:
            "Progress through the setup checklist, for example 1 of 3 steps done.",
        }),
      stepTitle: (id) => titles[id],
      stepDescription: (id) => descriptions[id],
      lockedNeeds: (id) => needs[id],
      doneLabel: t({
        id: "first-run-empty.done-label",
        message: "Done",
        comment:
          "Status of a completed setup step. A period and a short summary of what was done may follow it.",
      }),
      viewUpstreams: t({
        id: "first-run-empty.view-upstreams",
        message: "View registries",
        comment:
          "Link shown on the completed first step. It opens the registries list.",
      }),
      viewTokens: t({
        id: "first-run-empty.view-tokens",
        message: "View service principals",
        comment:
          "Link shown on the completed second step. It opens the service principals list.",
      }),
      requires: (permission) =>
        t({
          id: "first-run-empty.requires",
          message: `Needs the ${{ permission }} permission.`,
          comment:
            "Says which permission a setup action needs. The placeholder is a permission key such as registries:admin and stays untranslated.",
        }),
      askAdmin: t({
        id: "first-run-empty.ask-admin",
        message: "Ask an admin to grant the permission.",
        comment:
          "Next step when a setup action is unavailable because the permission is missing. Admin is a role name.",
      }),
      endpointLabel: t({
        id: "first-run-empty.endpoint-label",
        message: "kurra address",
        comment:
          "Label before the address that package managers use to reach kurra. kurra is a product name and stays lowercase.",
      }),
      verifyHint: t({
        id: "first-run-empty.verify-hint",
        message: "Run one install through kurra. The request shows in Usage.",
        comment:
          "Tip on the last setup step. Usage is the name of a page that counts requests per ecosystem.",
      }),
      moreLabel: t({
        id: "first-run-empty.more-label",
        message: "More",
        comment:
          "Menu button that lists the package managers that do not fit in the tab bar.",
      }),
      firstPackageCached: t({
        id: "first-run-empty.first-package-cached",
        message: "Your first package was cached.",
        comment:
          "Banner shown once the first package has been stored by kurra. Cached means stored in the tenant's bucket.",
      }),
    };
  }, [t, format]);
}
