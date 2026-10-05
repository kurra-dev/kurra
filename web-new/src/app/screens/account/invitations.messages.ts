import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

// Copy of the Invitations section of the Account page.
export function useInvitationsMessages() {
  const { t } = useLingui();
  return useMemo(
    () => ({
      description: t({
        id: "account.invitations-description",
        message:
          "Organizations and tenants that invited you to join. Accepting adds you to the tenant with the role shown.",
        comment:
          "Subtitle of the Invitations section of the Account page. A tenant is a team or business unit inside an organization. A role is a named set of permissions.",
      }),
      tableLabel: t({
        id: "account.invitations-table-label",
        message: "Invitations",
        comment: "Accessible name of the table that lists pending invitations.",
      }),
      colTenant: t({
        id: "account.invitations-col-tenant",
        message: "Tenant",
        comment: "Column heading for the tenant an invitation is for.",
      }),
      colRole: t({
        id: "account.invitations-col-role",
        message: "Role",
        comment:
          "Column heading for the role (a named set of permissions) an invitation grants.",
      }),
      colInvitedBy: t({
        id: "account.invitations-col-invited-by",
        message: "Invited by",
        comment: "Column heading for who sent an invitation.",
      }),
      colExpires: t({
        id: "account.invitations-col-expires",
        message: "Expires",
        comment: "Column heading for when an invitation stops working.",
      }),
      colActions: t({
        id: "account.invitations-col-actions",
        message: "Actions",
        comment: "Column heading for the buttons on each invitation.",
      }),
      invitedByUnknown: t({
        id: "account.invitations-invited-by-unknown",
        message: "An administrator",
        comment:
          "Shown in the Invited by column when the sender's email address is not known.",
      }),
      tenantInOrganization: (tenant: string, organization: string) =>
        t({
          id: "account.invitations-tenant-in-organization",
          message: `${{ tenant }} in ${{ organization }}`,
          comment:
            "Names an invitation's target. The first placeholder is a tenant (a team or business unit), the second its organization.",
        }),
      accept: t({
        id: "account.invitations-accept",
        message: "Accept",
        comment: "Button that accepts one invitation.",
      }),
      acceptName: (tenant: string) =>
        t({
          id: "account.invitations-accept-name",
          message: `Accept invitation to ${{ tenant }}`,
          comment:
            "Accessible name of the Accept button on one row. The placeholder is the tenant name.",
        }),
      decline: t({
        id: "account.invitations-decline",
        message: "Decline",
        comment: "Button that declines one invitation.",
      }),
      declineName: (tenant: string) =>
        t({
          id: "account.invitations-decline-name",
          message: `Decline invitation to ${{ tenant }}`,
          comment:
            "Accessible name of the Decline button on one row. The placeholder is the tenant name.",
        }),
      emptyTitle: t({
        id: "account.invitations-empty-title",
        message: "No invitations",
        comment: "Heading shown when nobody has invited you to join anything.",
      }),
      emptyDescription: t({
        id: "account.invitations-empty-description",
        message:
          "When an administrator invites your GitHub account to another organization or tenant, it appears here.",
        comment:
          "Explains the empty Invitations section. A tenant is a team or business unit.",
      }),
      errorTitle: t({
        id: "account.invitations-error-title",
        message: "Couldn't load your invitations.",
        comment:
          "Start of the error shown when the invitation list fails to load. A sentence that says why and what to do follows it.",
      }),

      // Accepting.
      acceptedTitle: (tenant: string) =>
        t({
          id: "account.invitations-accepted-title",
          message: `You joined ${{ tenant }}`,
          comment:
            "Heading of the notice shown after accepting an invitation. The placeholder is the tenant name.",
        }),
      acceptedBody: (organization: string, role: string) =>
        t({
          id: "account.invitations-accepted-body",
          message: `You're now a member of ${{ organization }} with the ${{ role }} role. Switch to it now, or keep working here.`,
          comment:
            "Explains the joined notice. The first placeholder is the organization name, the second the role (a named set of permissions).",
        }),
      switchTo: (tenant: string) =>
        t({
          id: "account.invitations-switch-to",
          message: `Switch to ${{ tenant }}`,
          comment:
            "Button that moves this browser session into the tenant that was just joined. The placeholder is the tenant name.",
        }),
      stayHere: t({
        id: "account.invitations-stay-here",
        message: "Stay here",
        comment:
          "Button that closes the joined notice and keeps the current tenant.",
      }),
      acceptFailed: (reason: string) =>
        t({
          id: "account.invitations-accept-failed",
          message: `Couldn't accept the invitation. ${{ reason }}`,
          comment:
            "Notification when accepting an invitation fails. The placeholder is a sentence that says why and what to do.",
        }),
      acceptGone: t({
        id: "account.invitations-accept-gone",
        message:
          "It was withdrawn, has expired, or isn't yours. Ask an administrator to invite you again.",
        comment:
          "Reason shown when accepting an invitation that no longer exists.",
      }),
      seatLimit: t({
        id: "account.invitations-seat-limit",
        message:
          "That organization has no free seats. Ask an administrator there to make room, then try again.",
        comment:
          "Reason shown when accepting an invitation fails because the organization reached its member limit.",
      }),
      switchFailed: (reason: string) =>
        t({
          id: "account.invitations-switch-failed",
          message: `Couldn't switch tenants. ${{ reason }}`,
          comment:
            "Notification when moving into the newly joined tenant fails. The placeholder is a sentence that says why and what to do.",
        }),

      // Declining.
      declineTitle: t({
        id: "account.invitations-decline-title",
        message: "Decline this invitation?",
        comment: "Title of the confirmation for declining an invitation.",
      }),
      declineEffect: (tenant: string, organization: string) =>
        t({
          id: "account.invitations-decline-effect",
          message: `Declining removes your invitation to ${{ tenant }} in ${{ organization }}. It can't be undone here: an administrator has to invite you again.`,
          comment:
            "Consequence in the decline confirmation. The first placeholder is the tenant name, the second the organization name.",
        }),
      declineScope: (organization: string) =>
        t({
          id: "account.invitations-decline-scope",
          message: `Invitation from ${{ organization }}`,
          comment:
            "Label of the chip in the decline confirmation. The placeholder is the organization name.",
        }),
      declineConfirm: t({
        id: "account.invitations-decline-confirm",
        message: "Decline invitation",
        comment: "Confirm button of the decline confirmation.",
      }),
      declineFailed: (reason: string) =>
        t({
          id: "account.invitations-decline-failed",
          message: `Couldn't decline the invitation. ${{ reason }}`,
          comment:
            "Error inside the decline confirmation. The placeholder is a sentence that says why and what to do.",
        }),
      declined: (tenant: string) =>
        t({
          id: "account.invitations-declined",
          message: `Declined the invitation to ${{ tenant }}`,
          comment:
            "Notification after an invitation is declined. The placeholder is the tenant name.",
        }),
    }),
    [t],
  );
}
