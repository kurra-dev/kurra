import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

// All copy for the page where a person approves `terraform login` or `tofu login`.
export function useTerraformAuthorizeMessages() {
  const { t } = useLingui();
  return useMemo(
    () => ({
      documentTitle: t({
        id: "terraform-authorize.document-title",
        message: "Authorize Terraform CLI | kurra",
        comment:
          "Browser tab title of the page where a person approves the Terraform or OpenTofu command line tool. kurra is the product name and stays lowercase.",
      }),
      signedInAs: (name: string) =>
        t({
          id: "terraform-authorize.signed-in-as",
          message: `Signed in as ${{ name }}`,
          comment:
            "Names the person who is signed in to kurra and is about to approve the request. The placeholder is their name.",
        }),
      title: t({
        id: "terraform-authorize.title",
        message: "Authorize Terraform CLI",
        comment:
          "Heading of the page where a person approves the Terraform or OpenTofu command line tool.",
      }),
      intro: t({
        id: "terraform-authorize.intro",
        message:
          "A terminal is asking for access to kurra because someone ran terraform login or tofu login. Only continue if that was you.",
        comment:
          "Explains the request. terraform login and tofu login are commands typed in a terminal and are not translated.",
      }),

      // What the person is approving.
      detailsLabel: t({
        id: "terraform-authorize.details-label",
        message: "What you're approving",
        comment:
          "Accessible name of the list that says exactly what approving creates and where it goes.",
      }),
      termApplication: t({
        id: "terraform-authorize.term-application",
        message: "Application",
        comment: "Label of the row naming the program that asks for access.",
      }),
      valueApplication: t({
        id: "terraform-authorize.value-application",
        message: "Terraform or OpenTofu command line",
        comment:
          "Names the program that asks for access. Terraform and OpenTofu are product names.",
      }),
      termRegistry: t({
        id: "terraform-authorize.term-registry",
        message: "Registry",
        comment:
          "Label of the row naming the Terraform registry the login is for.",
      }),
      termTenant: t({
        id: "terraform-authorize.term-tenant",
        message: "Tenant",
        comment:
          "Label of the row naming the tenant (a team or business unit) the token belongs to.",
      }),
      termRole: t({
        id: "terraform-authorize.term-role",
        message: "Role",
        comment:
          "Label of the row naming the role (a named set of permissions) the token carries.",
      }),
      termPermissions: t({
        id: "terraform-authorize.term-permissions",
        message: "Permissions",
        comment: "Label of the row saying what the token is allowed to do.",
      }),
      permissionsValue: (n: number) =>
        t({
          id: "terraform-authorize.permissions-value",
          message: plural(n, {
            one: "The same as your own, # permission",
            other: "The same as your own, # permissions",
          }),
          comment:
            "Says the token can do what the signed in person can do. The number counts their permissions.",
        }),
      termToken: t({
        id: "terraform-authorize.term-token",
        message: "Token name",
        comment:
          "Label of the row giving the name of the token that is created.",
      }),
      tokenName: t({
        id: "terraform-authorize.token-name",
        message: "terraform login",
        comment:
          "The name given to the token that is created. It is also shown in the list of personal tokens, so it stays the same in every language.",
      }),
      termLifetime: t({
        id: "terraform-authorize.term-lifetime",
        message: "Lifetime",
        comment: "Label of the row saying how long the token works.",
      }),
      lifetimeDays: (n: number) =>
        t({
          id: "terraform-authorize.lifetime-days",
          message: plural(n, {
            one: "Expires after # day",
            other: "Expires after # days",
          }),
          comment: "How long the token works before it expires, in whole days.",
        }),
      lifetimePolicy: t({
        id: "terraform-authorize.lifetime-policy",
        message: "Set by your organization's token policy",
        comment:
          "Says the token lifetime follows the organization's rules when the exact number of days is not known here.",
      }),
      termCallback: t({
        id: "terraform-authorize.term-callback",
        message: "Sent to",
        comment:
          "Label of the row saying where the result of the request is delivered.",
      }),
      callbackValue: (host: string) =>
        t({
          id: "terraform-authorize.callback-value",
          message: `${{ host }} on this computer`,
          comment:
            "Says the result goes to a program on the same computer as the browser. The placeholder is the address, such as localhost:10000.",
        }),
      afterNote: t({
        id: "terraform-authorize.after-note",
        message:
          "The token is created when the command line collects it. You can revoke it at any time under Account, then Personal tokens.",
        comment:
          "Says when the token is created and where to revoke it. Account and Personal tokens are names of console sections.",
      }),

      // Tenant choice.
      tenantLabel: t({
        id: "terraform-authorize.tenant-label",
        message: "Tenant for the token",
        comment:
          "Label of the field for choosing which tenant (a team or business unit) the token belongs to.",
      }),
      tenantDescription: t({
        id: "terraform-authorize.tenant-description",
        message:
          "Choosing another tenant also switches the tenant you're working in.",
        comment:
          "Help text under the tenant field: the choice changes the person's current tenant everywhere in the console.",
      }),
      tenantSwitchFailed: t({
        id: "terraform-authorize.tenant-switch-failed",
        message: "Couldn't switch tenant",
        comment: "Heading of the error shown when switching tenant fails.",
      }),

      // Actions.
      authorize: t({
        id: "terraform-authorize.authorize",
        message: "Authorize Terraform CLI",
        comment:
          "Button that approves the request and sends the person back to the terminal.",
      }),
      deny: t({
        id: "terraform-authorize.deny",
        message: "Deny access",
        comment:
          "Button that refuses the request and tells the terminal it was refused.",
      }),
      openConsole: t({
        id: "terraform-authorize.open-console",
        message: "Open kurra",
        comment:
          "Button on the error page that leaves for the console's home page. kurra is the product name.",
      }),
      returning: t({
        id: "terraform-authorize.returning",
        message: "Returning to your terminal",
        comment:
          "Accessible name of the loading indicator while the browser hands the result back to the terminal.",
      }),
      returningApproved: t({
        id: "terraform-authorize.returning-approved",
        message: "Access authorized. Returning to your terminal.",
        comment:
          "Status shown after the person approved the request, while the browser hands the result back to the terminal.",
      }),
      returningDenied: t({
        id: "terraform-authorize.returning-denied",
        message: "Access denied. Returning to your terminal.",
        comment:
          "Status shown after the person denied the request, while the browser tells the terminal.",
      }),

      // Failures.
      authorizeFailedTitle: t({
        id: "terraform-authorize.authorize-failed-title",
        message: "Couldn't authorize Terraform CLI",
        comment: "Heading of the error shown when approving the request fails.",
      }),
      deniedFailedTitle: t({
        id: "terraform-authorize.denied-failed-title",
        message: "Couldn't return to your terminal",
        comment:
          "Heading of the error shown when the browser can't tell the terminal the request was denied.",
      }),
      deniedFailedBody: t({
        id: "terraform-authorize.denied-failed-body",
        message:
          "The request was not approved. Close this tab and stop the command in your terminal.",
        comment: "Explains that nothing was approved and what to do next.",
      }),
      handOffFailedBody: t({
        id: "terraform-authorize.hand-off-failed-body",
        message:
          "The address to return to wasn't one kurra can trust, so the browser stayed here. Run the command again.",
        comment:
          "Shown when the answer from the server pointed anywhere other than the terminal's own address.",
      }),

      // A request that can't be used.
      invalidTitle: t({
        id: "terraform-authorize.invalid-title",
        message: "This login request can't be used",
        comment:
          "Heading shown when the link from the terminal is missing information or is not valid.",
      }),
      invalidMissing: t({
        id: "terraform-authorize.invalid-missing",
        message:
          "The link is missing required information. Go back to your terminal and run terraform login or tofu login again.",
        comment:
          "Explains an incomplete link. terraform login and tofu login are commands and are not translated.",
      }),
      invalidClient: t({
        id: "terraform-authorize.invalid-client",
        message:
          "The link names an application that kurra doesn't recognize. Go back to your terminal and run terraform login or tofu login again.",
        comment:
          "Explains a link from an unknown application. terraform login and tofu login are commands and are not translated.",
      }),
      invalidPkce: t({
        id: "terraform-authorize.invalid-pkce",
        message:
          "The link doesn't include the security check kurra requires. Update Terraform or OpenTofu, then run the command again.",
        comment:
          "Explains a link that lacks the PKCE code challenge, a security check that stops a stolen code from being used.",
      }),
      invalidCallback: t({
        id: "terraform-authorize.invalid-callback",
        message:
          "The link asks kurra to send access to an address that isn't on this computer. Nothing was approved. If you didn't run a login command, close this tab.",
        comment:
          "Explains a link whose return address is not a program on the same computer. This can be an attack, so it says nothing was approved.",
      }),
      invalidRefused: t({
        id: "terraform-authorize.invalid-refused",
        message:
          "kurra refused the request. Go back to your terminal and run terraform login or tofu login again.",
        comment:
          "Shown when the server rejects the request as invalid. terraform login and tofu login are commands and are not translated.",
      }),
    }),
    [t],
  );
}
