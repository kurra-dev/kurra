import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

import { TTL_DEFAULT, TTL_MAX, TTL_MIN } from "./limits-model";

/** Copy of the Operational limits section of Organization > Settings. */
export function useLimitsMessages() {
  const { t } = useLingui();
  return useMemo(
    () => ({
      formLabel: t({
        id: "org-settings.limits.form-label",
        message: "Token and workload identity limits",
        comment:
          "Accessible name of the panel that holds the organization's token lifetime and workload identity settings.",
      }),
      ceilingLabel: t({
        id: "org-settings.limits.ceiling-label",
        message: "Token lifetime ceiling",
        comment:
          "Label of the setting that caps how long any API token in the organization may live.",
      }),
      ceilingHelp: t({
        id: "org-settings.limits.ceiling-help",
        message:
          "The longest an API token may live, in days, in every tenant. Empty means no ceiling: tokens may live any length or never expire. A tenant may set a shorter ceiling of its own, never a longer one.",
        comment:
          "Help under the token lifetime ceiling field. A tenant is a team or business unit inside the organization.",
      }),
      ceilingUnit: t({
        id: "org-settings.limits.ceiling-unit",
        message: "days",
        comment: "Unit shown inside the token lifetime ceiling field.",
      }),
      ceilingInvalid: t({
        id: "org-settings.limits.ceiling-invalid",
        message: "Enter a whole number of days, 1 or more, or leave it empty.",
        comment: "Error under the token lifetime ceiling field.",
      }),
      ttlLabel: t({
        id: "org-settings.limits.ttl-label",
        message: "Workload identity token lifetime",
        comment:
          "Label of the setting for how long a token issued to a CI job through workload identity lives. Workload identity lets a CI job exchange its own identity for a short-lived kurra token.",
      }),
      ttlHelp: t({
        id: "org-settings.limits.ttl-help",
        message: `How long a token issued to a CI job lives, in seconds: ${{ min: TTL_MIN }} to ${{ max: TTL_MAX }}. Empty means ${{ fallback: TTL_DEFAULT }} seconds (15 minutes). Tokens already issued keep their lifetime.`,
        comment:
          "Help under the workload identity token lifetime field. The numbers are seconds: the lowest allowed, the highest allowed and the default used when the field is empty.",
      }),
      ttlUnit: t({
        id: "org-settings.limits.ttl-unit",
        message: "seconds",
        comment:
          "Unit shown inside the workload identity token lifetime field.",
      }),
      ttlInvalid: t({
        id: "org-settings.limits.ttl-invalid",
        message: `Enter a whole number of seconds from ${{ min: TTL_MIN }} to ${{ max: TTL_MAX }}, or leave it empty.`,
        comment:
          "Error under the workload identity token lifetime field. The numbers are the lowest and highest allowed seconds.",
      }),
      ttlFeature: t({
        id: "org-settings.limits.ttl-feature",
        message: "Workload identity",
        comment:
          "Name of the feature (letting CI jobs sign in with their own identity) that the plan lacks, shown on a locked setting.",
      }),
      readOnlyReason: t({
        id: "org-settings.limits.read-only-reason",
        message:
          "Only an organization owner can change this. Your organization role is read-only.",
        comment:
          "Reason shown on a setting the person can read but not change.",
      }),
      saved: t({
        id: "org-settings.limits.saved",
        message: "Operational limits saved",
        comment: "Confirmation shown after the operational limits are saved.",
      }),
      loading: t({
        id: "org-settings.limits.loading",
        message: "Loading operational limits",
        comment: "Shown while the organization's settings load.",
      }),
      loadFailed: t({
        id: "org-settings.limits.load-failed",
        message: "Couldn't load the operational limits.",
        comment:
          "Title of the error shown when the organization's settings fail to load. The reason follows.",
      }),
      policiesNote: t({
        id: "org-settings.limits.policies-note",
        message:
          "Rules about which packages are allowed, such as vulnerability thresholds and minimum release age, are set under Compliance, Policies.",
        comment:
          "Note under the operational limits saying where package rules live. Compliance and Policies are menu names.",
      }),
    }),
    [t],
  );
}
