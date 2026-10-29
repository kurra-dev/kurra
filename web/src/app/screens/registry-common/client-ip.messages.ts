import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

/** Copy for a registry's client IP ranges, shared by Registry > Mirrors and Registry > Hosted, in the active locale. */
export type ClientIpMessages = ReturnType<typeof useClientIpMessages>;

export function useClientIpMessages() {
  const { t } = useLingui();
  return useMemo(
    () => ({
      title: t({
        id: "client-ip.title",
        message: "Client IP ranges",
        comment:
          "Heading of the section that limits which client IP addresses can use the registry.",
      }),
      intro: t({
        id: "client-ip.intro",
        message:
          "Limit which client IP addresses can use this registry. With no ranges, any address can. After you add a range, Kurra refuses requests from addresses outside the listed ranges.",
        comment:
          "Introduction to the client IP ranges section of the Edit page.",
      }),
      drawerNote: t({
        id: "client-ip.drawer-note",
        message: "Change the ranges on the Edit page.",
        comment:
          "Note under the client IP ranges in a registry's details panel. Edit is the name of the button that opens the Edit page.",
      }),
      loadError: (reason: string) =>
        t({
          id: "client-ip.load-error",
          message: `Couldn't load the client IP ranges. ${reason}`,
          comment:
            "Error in the client IP ranges section. The placeholder is a sentence that says why and what to do.",
        }),
      retry: t({
        id: "client-ip.retry",
        message: "Try again",
        comment: "Button that repeats a failed load.",
      }),
      loading: t({
        id: "client-ip.loading",
        message: "Loading client IP ranges",
        comment: "Shown while the client IP ranges load.",
      }),
      empty: t({
        id: "client-ip.empty",
        message: "No ranges yet. Any IP address can use this registry.",
        comment: "Empty state of the client IP ranges list.",
      }),
      listLabel: t({
        id: "client-ip.list-label",
        message: "Client IP ranges",
        comment: "Accessible name of the list of client IP ranges.",
      }),
      addTitle: t({
        id: "client-ip.add-title",
        message: "Add a client IP range",
        comment: "Heading of the dialog that adds a client IP range.",
      }),
      addDescription: t({
        id: "client-ip.add-description",
        message:
          "Requests from addresses outside the listed ranges are refused.",
        comment:
          "Description under the heading of the dialog that adds a client IP range.",
      }),
      cidrLabel: t({
        id: "client-ip.cidr-label",
        message: "CIDR range",
        comment:
          "Label of the field for an IP range written in CIDR notation, such as 10.0.0.0/8. CIDR is a networking term and stays as written.",
      }),
      cidrHelp: t({
        id: "client-ip.cidr-help",
        message: "For example 10.0.0.0/8 or 2001:db8::/32.",
        comment:
          "Helper text of the CIDR range field. The examples are IPv4 and IPv6 ranges.",
      }),
      cidrInvalid: t({
        id: "client-ip.cidr-invalid",
        message: "Enter a range in CIDR notation, for example 10.0.0.0/8.",
        comment: "Validation error for the CIDR range field.",
      }),
      add: t({
        id: "client-ip.add",
        message: "Add range",
        comment: "Button that adds a client IP range.",
      }),
      added: (cidr: string) =>
        t({
          id: "client-ip.added",
          message: `Added ${cidr}`,
          comment:
            "Notification after a client IP range is added. The placeholder is the range.",
        }),
      addFailed: (reason: string) =>
        t({
          id: "client-ip.add-failed",
          message: `Couldn't add the range. ${reason}`,
          comment:
            "Error when adding a client IP range fails. The placeholder is a sentence that says why.",
        }),
      remove: (cidr: string) =>
        t({
          id: "client-ip.remove",
          message: `Remove ${cidr}`,
          comment:
            "Accessible name of the button that removes a client IP range. The placeholder is the range.",
        }),
      removed: (cidr: string) =>
        t({
          id: "client-ip.removed",
          message: `Removed ${cidr}`,
          comment:
            "Notification after a client IP range is removed. The placeholder is the range.",
        }),
      removeFailed: (cidr: string, reason: string) =>
        t({
          id: "client-ip.remove-failed",
          message: `Couldn't remove ${cidr}. ${reason}`,
          comment:
            "Error when removing a client IP range fails. The first placeholder is the range, the second a sentence that says why.",
        }),
      lastWarning: t({
        id: "client-ip.last-warning",
        message:
          "This is the last range. If you remove it, any address can use the registry again.",
        comment: "Warning shown when the list has exactly one client IP range.",
      }),
      firstWarning: t({
        id: "client-ip.first-warning",
        message:
          "After you add the first range, only addresses in it can use the registry. You could lock out your own address.",
        comment:
          "Helper text of the CIDR range field while the client IP range list is empty.",
      }),
    }),
    [t],
  );
}
