import { useMemo } from "react";
import { plural } from "@lingui/core/macro";
import { useLingui } from "@lingui/react/macro";

import type { FailedCondition } from "../../../lib/types-workload-identity";
import type { FieldProblem } from "./workload-identity-model";

export type WorkloadIdentityMessages = ReturnType<
  typeof useWorkloadIdentityMessages
>;

/**
 * Copy of the Workload identity section of Organization > Settings. Workload identity: a CI job proves who it is with the
 * token its own platform issues and trades it for a short-lived kurra token, so no secret is stored in CI. A trust policy
 * names the jobs that may do that and what the token they get can do.
 */
export function useWorkloadIdentityMessages() {
  const { t } = useLingui();
  return useMemo(
    () => ({
      // The section's own intro and ledger.
      intro: t({
        id: "org-settings.workload-identity.intro",
        message:
          "A CI job proves who it is with the token its own platform issues, and Kurra trades it for a short-lived Kurra token. Nothing secret is stored in CI. A trust policy says which jobs are trusted and what the token they get may do.",
        comment:
          "Explains workload identity at the top of its section of the Organization settings page. CI is continuous integration, the build system that runs jobs for a repository.",
      }),
      tenantNote: (tenant: string) =>
        t({
          id: "org-settings.workload-identity.tenant-note",
          message: `A policy belongs to the tenant you are working in, ${{ tenant }}, and runs as one of its service principals. To add or change a policy for another tenant, switch to that tenant first. This list shows the policies of every tenant.`,
          comment:
            "Note above the trust policy list. A tenant is a team or business unit inside the organization. The placeholder is the name of the tenant the person is working in.",
        }),
      needsTenant: t({
        id: "org-settings.workload-identity.needs-tenant",
        message:
          "A trust policy belongs to a tenant and runs as one of its service principals. Switch to a tenant you belong to, in the top bar, to see and manage its policies.",
        comment:
          "Shown in place of the trust policy list when the person is signed in to the organization but works in no tenant. A tenant is a team or business unit inside the organization.",
      }),
      lifetimeNote: (lifetime: string) =>
        t({
          id: "org-settings.workload-identity.lifetime-note",
          message: `Tokens issued to CI jobs last ${{ lifetime }}.`,
          comment:
            "Sentence above the trust policy list about how long a token issued to a CI job lives. The placeholder is a length of time such as 15 minutes.",
        }),
      lifetimeLink: t({
        id: "org-settings.workload-identity.lifetime-link",
        message: "Change it under Operational limits",
        comment:
          "Link next to the sentence about the CI token lifetime. It jumps to the Operational limits section of the same page.",
      }),
      lifetimeMinutes: (n: number) =>
        t({
          id: "org-settings.workload-identity.lifetime-minutes",
          message: plural(n, { one: "# minute", other: "# minutes" }),
          comment: "A length of time in minutes. The number is how many.",
        }),
      lifetimeSeconds: (n: number) =>
        t({
          id: "org-settings.workload-identity.lifetime-seconds",
          message: plural(n, { one: "# second", other: "# seconds" }),
          comment: "A length of time in seconds. The number is how many.",
        }),
      featureName: t({
        id: "org-settings.workload-identity.feature-name",
        message: "Workload identity",
        comment:
          "Name of the feature in the locked state shown when the server says the plan does not include it.",
      }),
      tableLabel: t({
        id: "org-settings.workload-identity.table-label",
        message: "Trust policies",
        comment: "Accessible name of the table of CI trust policies.",
      }),
      resultsHeading: t({
        id: "org-settings.workload-identity.results-heading",
        message: "Trust policy list",
        comment:
          "Hidden heading above the table of CI trust policies, for screen readers.",
      }),
      filtersLabel: t({
        id: "org-settings.workload-identity.filters-label",
        message: "Filter trust policies",
        comment: "Accessible name of the toolbar that filters trust policies.",
      }),
      searchLabel: t({
        id: "org-settings.workload-identity.search-label",
        message: "Search trust policies",
        comment: "Accessible name of the search box above the trust policies.",
      }),
      searchPlaceholder: t({
        id: "org-settings.workload-identity.search-placeholder",
        message: "Search repository, ref, service principal or tenant",
        comment: "Placeholder in the search box above the trust policies.",
      }),
      searchChip: (q: string) =>
        t({
          id: "org-settings.workload-identity.search-chip",
          message: `Search: ${{ q }}`,
          comment:
            "Chip showing the search text that narrows the trust policies. The placeholder is the text typed.",
        }),
      filterProvider: t({
        id: "org-settings.workload-identity.filter-provider",
        message: "Provider",
        comment:
          "Label of the filter that keeps only the policies of some CI providers.",
      }),
      providerChip: (names: string) =>
        t({
          id: "org-settings.workload-identity.provider-chip",
          message: `Provider: ${{ names }}`,
          comment:
            "Chip showing the CI providers the list is narrowed to. The placeholder is their names, separated by commas.",
        }),
      filterTenant: t({
        id: "org-settings.workload-identity.filter-tenant",
        message: "Tenant",
        comment:
          "Label of the filter that keeps only the policies of one tenant.",
      }),
      filterTenantOption: (tenant: string) =>
        t({
          id: "org-settings.workload-identity.filter-tenant-option",
          message: `Only ${{ tenant }}`,
          comment:
            "Option of the tenant filter that keeps only the policies of the tenant the person is working in. The placeholder is its name.",
        }),
      tenantChip: (tenant: string) =>
        t({
          id: "org-settings.workload-identity.tenant-chip",
          message: `Tenant: ${{ tenant }}`,
          comment:
            "Chip showing the list is narrowed to one tenant. The placeholder is the tenant's name.",
        }),
      addAction: t({
        id: "org-settings.workload-identity.add-action",
        message: "Add policy",
        comment: "Button that opens the form to add a CI trust policy.",
      }),
      needsWrite: t({
        id: "org-settings.workload-identity.needs-write",
        message:
          "Needs the workload identity write permission, held by owners.",
        comment:
          "Reason a trust policy action is not available to a person who may only read.",
      }),
      needsPrincipals: t({
        id: "org-settings.workload-identity.needs-principals",
        message:
          "Needs permission to manage service principals in this tenant.",
        comment:
          "Reason a trust policy action is not available to a person without the service principals write permission in the current tenant.",
      }),
      loadMore: t({
        id: "org-settings.workload-identity.load-more",
        message: "Load more",
        comment: "Button that loads the next page of trust policies.",
      }),
      loadErrorTitle: t({
        id: "org-settings.workload-identity.load-error-title",
        message: "Couldn't load the trust policies.",
        comment:
          "Title of the error shown when the trust policies cannot be read.",
      }),
      retry: t({
        id: "org-settings.workload-identity.retry",
        message: "Try again",
        comment: "Button that repeats a failed request.",
      }),
      noMatchTitle: t({
        id: "org-settings.workload-identity.no-match-title",
        message: "No trust policy matches",
        comment:
          "Title of the empty state when the search or filters leave no trust policy.",
      }),
      emptyTitle: t({
        id: "org-settings.workload-identity.empty-title",
        message: "No trust policies yet",
        comment:
          "Title of the empty state when the organization has no CI trust policy.",
      }),
      emptyDescription: t({
        id: "org-settings.workload-identity.empty-description",
        message:
          "Until you add one, no CI job can get a Kurra token this way. A policy names a repository, a service principal and what its token may do.",
        comment:
          "Explains the empty list of trust policies for a person who can add one. A service principal is a machine identity that belongs to a tenant.",
      }),
      emptyReadOnly: t({
        id: "org-settings.workload-identity.empty-read-only",
        message:
          "No CI job can get a Kurra token this way until an organization owner adds a trust policy.",
        comment:
          "Explains the empty list of trust policies for a person who cannot add one.",
      }),
      noProvidersTitle: t({
        id: "org-settings.workload-identity.no-providers-title",
        message: "No CI provider is available",
        comment:
          "Title of a note shown when the server lists no CI provider a policy could name.",
      }),
      noProvidersReason: t({
        id: "org-settings.workload-identity.no-providers-reason",
        message: "No CI provider is available on this server.",
        comment:
          "Reason Add policy is not available when the server registered no CI provider.",
      }),
      noProvidersDescription: t({
        id: "org-settings.workload-identity.no-providers-description",
        message:
          "This Kurra server could not reach any CI platform's token issuer when it started, so no policy can be added. Ask the operator to check the server's network access and logs.",
        comment:
          "Explains why Add policy is not available when the server registered no CI provider.",
      }),
      forbiddenTitle: t({
        id: "org-settings.workload-identity.forbidden-title",
        message: "You can't see trust policies",
        comment: "Title shown when the server refuses to list trust policies.",
      }),
      forbiddenDescription: t({
        id: "org-settings.workload-identity.forbidden-description",
        message:
          "Seeing trust policies needs the workload identity permission on the organization, which owners and auditors hold.",
        comment: "Explains why the trust policies cannot be shown.",
      }),
      resultAnnouncement: (n: number) =>
        t({
          id: "org-settings.workload-identity.result-announcement",
          message: plural(n, {
            0: "No trust policies match",
            one: "# trust policy matches",
            other: "# trust policies match",
          }),
          comment:
            "Spoken after the search changes the list. The number is how many policies match.",
        }),
      notFoundTitle: t({
        id: "org-settings.workload-identity.not-found-title",
        message: "That trust policy no longer exists",
        comment:
          "Title of a note shown when the address names a trust policy that is gone.",
      }),
      notFoundDescription: t({
        id: "org-settings.workload-identity.not-found-description",
        message: "It may have been deleted. Close this to go back to the list.",
        comment: "Explains the note about a trust policy that is gone.",
      }),
      notFoundAction: t({
        id: "org-settings.workload-identity.not-found-action",
        message: "Close",
        comment: "Button of the note about a trust policy that is gone.",
      }),

      // Columns and cells.
      colPolicy: t({
        id: "org-settings.workload-identity.col-policy",
        message: "Policy",
        comment:
          "Column header: the repository a trust policy names, with its CI provider.",
      }),
      colTrusts: t({
        id: "org-settings.workload-identity.col-trusts",
        message: "Trusts",
        comment:
          "Column header: which jobs of the repository a trust policy accepts.",
      }),
      colRunsAs: t({
        id: "org-settings.workload-identity.col-runs-as",
        message: "Runs as",
        comment:
          "Column header: the service principal and tenant the jobs of a policy act as.",
      }),
      colAccess: t({
        id: "org-settings.workload-identity.col-access",
        message: "Can do",
        comment:
          "Column header: how many permissions and which registries the token of a policy has.",
      }),
      colCreated: t({
        id: "org-settings.workload-identity.col-created",
        message: "Added",
        comment: "Column header: when a trust policy was added.",
      }),
      colActions: t({
        id: "org-settings.workload-identity.col-actions",
        message: "Actions",
        comment: "Column header of the row action menu.",
      }),
      rowLabel: (repository: string, provider: string) =>
        t({
          id: "org-settings.workload-identity.row-label",
          message: `${{ repository }} on ${{ provider }}`,
          comment:
            "Accessible name of a trust policy row. The first placeholder is the repository, the second the CI provider.",
        }),
      refAny: t({
        id: "org-settings.workload-identity.ref-any",
        message: "Any branch or tag",
        comment:
          "Part of what a policy trusts: no ref is named, so every branch and tag counts.",
      }),
      refExact: (ref: string) =>
        t({
          id: "org-settings.workload-identity.ref-exact",
          message: `Only ${{ ref }}`,
          comment:
            "Part of what a policy trusts: exactly one ref. The placeholder is the ref, such as refs/heads/main.",
        }),
      refPattern: (ref: string) =>
        t({
          id: "org-settings.workload-identity.ref-pattern",
          message: `Refs matching ${{ ref }}`,
          comment:
            "Part of what a policy trusts: every ref that fits a pattern with wildcards. The placeholder is the pattern.",
        }),
      environmentOnly: (environment: string) =>
        t({
          id: "org-settings.workload-identity.environment-only",
          message: `Environment ${{ environment }}`,
          comment:
            "Part of what a policy trusts: jobs that target one deployment environment. The placeholder is its name.",
        }),
      repositoryPatternTag: t({
        id: "org-settings.workload-identity.repository-pattern-tag",
        message: "Pattern",
        comment:
          "Small tag next to a repository that contains wildcards, meaning the policy covers every repository that fits.",
      }),
      boundTag: t({
        id: "org-settings.workload-identity.bound-tag",
        message: "Bound to ids",
        comment:
          "Small tag on a policy tied to the numeric ids of the repository and its owner, so a renamed repository cannot take its place.",
      }),
      deadTag: t({
        id: "org-settings.workload-identity.dead-tag",
        message: "Principal deleted",
        comment:
          "Small tag on a policy whose service principal was deleted, so it matches nothing.",
      }),
      permissionCount: (n: number) =>
        t({
          id: "org-settings.workload-identity.permission-count",
          message: plural(n, { one: "# permission", other: "# permissions" }),
          comment: "How many permissions the token of a policy holds.",
        }),
      allRegistries: t({
        id: "org-settings.workload-identity.all-registries",
        message: "All registries",
        comment:
          "The token of a policy reaches every registry of the tenant, including ones added later.",
      }),
      someRegistries: (n: number) =>
        t({
          id: "org-settings.workload-identity.some-registries",
          message: plural(n, { one: "# registry", other: "# registries" }),
          comment:
            "The token of a policy reaches only this many chosen registries.",
        }),
      createdBy: (who: string) =>
        t({
          id: "org-settings.workload-identity.created-by",
          message: `by ${{ who }}`,
          comment:
            "Who added a trust policy. The placeholder is their email address.",
        }),
      unknownProvider: (id: string) =>
        t({
          id: "org-settings.workload-identity.unknown-provider",
          message: `${{ id }} (not available on this server)`,
          comment:
            "Name of a CI provider this server no longer offers, still named by an old policy. The placeholder is the provider's id.",
        }),

      // Row actions.
      openDetails: t({
        id: "org-settings.workload-identity.open-details",
        message: "View details",
        comment: "Row action: opens the inspector of a trust policy.",
      }),
      editAction: t({
        id: "org-settings.workload-identity.edit-action",
        message: "Edit",
        comment:
          "Row action and button: opens the form to change a trust policy.",
      }),
      deleteAction: t({
        id: "org-settings.workload-identity.delete-action",
        message: "Delete",
        comment:
          "Row action and button: opens the confirmation to delete a trust policy.",
      }),
      switchToEdit: t({
        id: "org-settings.workload-identity.switch-to-edit",
        message: "Belongs to another tenant. Switch to that tenant to edit it.",
        comment:
          "Reason Edit is not available for a policy of a tenant the person is not working in.",
      }),

      // The inspector.
      drawerDescription: t({
        id: "org-settings.workload-identity.drawer-description",
        message:
          "A CI trust policy: which jobs may get a Kurra token, and what the token can do.",
        comment: "Description under the title of the trust policy inspector.",
      }),
      deadBanner: t({
        id: "org-settings.workload-identity.dead-banner",
        message:
          "The service principal of this policy was deleted, so no job can match it. Edit it to choose another service principal, or delete it.",
        comment:
          "Warning in the trust policy inspector when the policy's service principal no longer exists.",
      }),
      factProvider: t({
        id: "org-settings.workload-identity.fact-provider",
        message: "Provider",
        comment: "Label in the trust policy inspector: the CI platform.",
      }),
      factRef: t({
        id: "org-settings.workload-identity.fact-ref",
        message: "Ref",
        comment:
          "Label in the trust policy inspector: the branch or tag the policy accepts.",
      }),
      factEnvironment: t({
        id: "org-settings.workload-identity.fact-environment",
        message: "Environment",
        comment:
          "Label in the trust policy inspector: the deployment environment the policy accepts.",
      }),
      anyValue: t({
        id: "org-settings.workload-identity.any-value",
        message: "Any",
        comment:
          "Value in the trust policy inspector when a field is empty and so accepts anything.",
      }),
      factRepositoryId: t({
        id: "org-settings.workload-identity.fact-repository-id",
        message: "Repository id",
        comment:
          "Label in the trust policy inspector: the numeric id of the repository the policy is bound to.",
      }),
      factOwnerId: t({
        id: "org-settings.workload-identity.fact-owner-id",
        message: "Owner id",
        comment:
          "Label in the trust policy inspector: the numeric id of the account that owns the repository.",
      }),
      boundNote: t({
        id: "org-settings.workload-identity.bound-note",
        message:
          "The policy only accepts the repository with these ids, so a repository renamed or recreated under the same name does not inherit it.",
        comment:
          "Explains the numeric ids shown in the trust policy inspector.",
      }),
      factTenant: t({
        id: "org-settings.workload-identity.fact-tenant",
        message: "Tenant",
        comment:
          "Label in the trust policy inspector: the tenant the policy belongs to.",
      }),
      factPrincipal: t({
        id: "org-settings.workload-identity.fact-principal",
        message: "Service principal",
        comment:
          "Label in the trust policy inspector: the machine identity that owns the tokens.",
      }),
      deletedPrincipal: t({
        id: "org-settings.workload-identity.deleted-principal",
        message: "Deleted service principal",
        comment:
          "Shown in place of a service principal's name when it has been deleted.",
      }),
      factPermissions: t({
        id: "org-settings.workload-identity.fact-permissions",
        message: "Permissions",
        comment: "Label in the trust policy inspector: what the token can do.",
      }),
      factRegistries: t({
        id: "org-settings.workload-identity.fact-registries",
        message: "Registries",
        comment:
          "Label in the trust policy inspector: which registries the token reaches.",
      }),
      factCreated: t({
        id: "org-settings.workload-identity.fact-created",
        message: "Added",
        comment:
          "Label in the trust policy inspector: when the policy was added.",
      }),
      factCreatedBy: t({
        id: "org-settings.workload-identity.fact-created-by",
        message: "Added by",
        comment: "Label in the trust policy inspector: who added the policy.",
      }),
      factId: t({
        id: "org-settings.workload-identity.fact-id",
        message: "Policy id",
        comment:
          "Label in the trust policy inspector: the policy's identifier.",
      }),
      copyId: t({
        id: "org-settings.workload-identity.copy-id",
        message: "Copy policy id",
        comment: "Accessible name of the button that copies the policy id.",
      }),
      copyValue: (what: string) =>
        t({
          id: "org-settings.workload-identity.copy-value",
          message: `Copy ${{ what }}`,
          comment:
            "Accessible name of a copy button. The placeholder says what it copies, for example the exchange address.",
        }),
      unknownRegistry: (id: string) =>
        t({
          id: "org-settings.workload-identity.unknown-registry",
          message: `Registry ${{ id }}`,
          comment:
            "Name of a registry the person can't see or that no longer exists, shown by the start of its id.",
        }),
      useHeading: t({
        id: "org-settings.workload-identity.use-heading",
        message: "Use it from CI",
        comment:
          "Heading in the trust policy inspector over the facts a CI job needs to ask for a token.",
      }),
      useIntro: t({
        id: "org-settings.workload-identity.use-intro",
        message:
          "The job asks its CI platform for an identity token with this audience, then sends it to this address with the provider's id. Kurra answers with a short-lived token.",
        comment:
          "Explains how a CI job uses a trust policy, in the trust policy inspector.",
      }),
      useExchange: t({
        id: "org-settings.workload-identity.use-exchange",
        message: "Exchange address",
        comment: "Label: the web address a CI job posts its identity token to.",
      }),
      useAudience: t({
        id: "org-settings.workload-identity.use-audience",
        message: "Audience",
        comment:
          "Label: the exact audience the CI job must request its identity token with.",
      }),
      useIssuer: t({
        id: "org-settings.workload-identity.use-issuer",
        message: "Issuer",
        comment:
          "Label: the address that issues the CI platform's identity tokens.",
      }),
      useProviderId: t({
        id: "org-settings.workload-identity.use-provider-id",
        message: "Provider id to send",
        comment:
          "Label: the provider id a CI job sends along with its identity token.",
      }),
      useSubject: t({
        id: "org-settings.workload-identity.use-subject",
        message: "Subject looks like",
        comment:
          "Label: an example of the subject claim a CI platform puts in its identity tokens.",
      }),
      useUnavailable: t({
        id: "org-settings.workload-identity.use-unavailable",
        message:
          "This server no longer offers this provider, so there is nothing to look up here.",
        comment:
          "Shown in the trust policy inspector when the policy names a provider the server does not list.",
      }),

      // Test this policy.
      testHeading: t({
        id: "org-settings.workload-identity.test-heading",
        message: "Test this policy",
        comment:
          "Heading of the panel that checks sample job details against the policies.",
      }),
      testIntro: t({
        id: "org-settings.workload-identity.test-intro",
        message:
          "Enter what a job would present and see which policy would be used. Nothing is issued and nothing is recorded.",
        comment: "Explains the test panel in the trust policy inspector.",
      }),
      testRun: t({
        id: "org-settings.workload-identity.test-run",
        message: "Test",
        comment: "Button that runs the test of sample job details.",
      }),
      testFailed: (reason: string) =>
        t({
          id: "org-settings.workload-identity.test-failed",
          message: `The test could not run. ${{ reason }}`,
          comment:
            "Error when the test of sample job details fails. The placeholder is the reason.",
        }),
      verdictUsed: t({
        id: "org-settings.workload-identity.verdict-used",
        message: "This policy would be used. The job would get a token.",
        comment:
          "Result of the test: the sample job is accepted by this policy.",
      }),
      verdictShadowed: t({
        id: "org-settings.workload-identity.verdict-shadowed",
        message:
          "This policy matches, but a more specific policy is used instead, so its service principal and permissions apply.",
        comment:
          "Result of the test: the sample job fits this policy, but another, more specific policy wins.",
      }),
      verdictOther: t({
        id: "org-settings.workload-identity.verdict-other",
        message: "Another policy would be used",
        comment:
          "Heading of the policy that wins when the tested policy does not.",
      }),
      verdictNone: t({
        id: "org-settings.workload-identity.verdict-none",
        message:
          "No policy matches these details, so the job would be refused.",
        comment: "Result of the test: nothing accepts the sample job.",
      }),
      verdictNoMatch: (condition: string, pattern: string, actual: string) =>
        t({
          id: "org-settings.workload-identity.verdict-no-match",
          message: `This policy does not match: it wants ${{ condition }} ${{ pattern }}, the job has ${{ actual }}.`,
          comment:
            "Result of the test: the first thing the sample job gets wrong. The placeholders are the name of the field, what the policy requires and what the sample has.",
        }),
      verdictNoMatchEmpty: (condition: string, pattern: string) =>
        t({
          id: "org-settings.workload-identity.verdict-no-match-empty",
          message: `This policy does not match: it wants ${{ condition }} ${{ pattern }}, and the job has none.`,
          comment:
            "Result of the test: the sample job leaves empty a field the policy requires. The placeholders are the name of the field and what the policy requires.",
        }),
      verdictDeadPrincipal: t({
        id: "org-settings.workload-identity.verdict-dead-principal",
        message:
          "This policy does not match: its service principal was deleted.",
        comment:
          "Result of the test: the policy can never match because its service principal is gone.",
      }),
      testSampleLabel: t({
        id: "org-settings.workload-identity.test-sample-label",
        message: "Job details to test",
        comment:
          "Accessible name of the group of fields that describe the sample job.",
      }),
      condition: (c: FailedCondition) => {
        switch (c) {
          case "provider":
            return t({
              id: "org-settings.workload-identity.condition-provider",
              message: "provider",
              comment:
                "Name of the provider field, used inside a sentence about a failed match.",
            });
          case "service_principal_deleted":
            return t({
              id: "org-settings.workload-identity.condition-principal",
              message: "service principal",
              comment:
                "Name of the service principal field, used inside a sentence about a failed match.",
            });
          case "repository":
            return t({
              id: "org-settings.workload-identity.condition-repository",
              message: "repository",
              comment:
                "Name of the repository field, used inside a sentence about a failed match.",
            });
          case "ref":
            return t({
              id: "org-settings.workload-identity.condition-ref",
              message: "ref",
              comment:
                "Name of the ref field, used inside a sentence about a failed match.",
            });
          case "environment":
            return t({
              id: "org-settings.workload-identity.condition-environment",
              message: "environment",
              comment:
                "Name of the environment field, used inside a sentence about a failed match.",
            });
          case "repository_id":
            return t({
              id: "org-settings.workload-identity.condition-repository-id",
              message: "repository id",
              comment:
                "Name of the repository id field, used inside a sentence about a failed match.",
            });
          case "repository_owner_id":
            return t({
              id: "org-settings.workload-identity.condition-owner-id",
              message: "owner id",
              comment:
                "Name of the owner id field, used inside a sentence about a failed match.",
            });
        }
      },

      // The form.
      addTitle: t({
        id: "org-settings.workload-identity.add-title",
        message: "Add trust policy",
        comment: "Title of the form that adds a CI trust policy.",
      }),
      addDescription: t({
        id: "org-settings.workload-identity.add-description",
        message:
          "Choose which CI jobs are trusted and what the token they get can do. A token is issued only when a job matches a policy.",
        comment:
          "Description under the title of the form that adds a CI trust policy.",
      }),
      editTitle: t({
        id: "org-settings.workload-identity.edit-title",
        message: "Edit trust policy",
        comment: "Title of the form that changes a CI trust policy.",
      }),
      editDescription: t({
        id: "org-settings.workload-identity.edit-description",
        message:
          "The provider and the tenant can't change. Delete the policy and add another to change them. Tokens already issued keep what they were given until they expire.",
        comment:
          "Description under the title of the form that changes a CI trust policy.",
      }),
      scope: (tenant: string) =>
        t({
          id: "org-settings.workload-identity.scope",
          message: `Tenant: ${{ tenant }}`,
          comment:
            "Scope tag at the top of the trust policy form: the tenant the policy belongs to. The placeholder is its name.",
        }),
      submitAdd: t({
        id: "org-settings.workload-identity.submit-add",
        message: "Add policy",
        comment: "Button that adds the trust policy.",
      }),
      submitSave: t({
        id: "org-settings.workload-identity.submit-save",
        message: "Save policy",
        comment: "Button that saves the changes to the trust policy.",
      }),
      added: (repository: string) =>
        t({
          id: "org-settings.workload-identity.added",
          message: `Trust policy for ${{ repository }} added`,
          comment:
            "Confirmation after a trust policy is added. The placeholder is its repository.",
        }),
      saved: (repository: string) =>
        t({
          id: "org-settings.workload-identity.saved",
          message: `Trust policy for ${{ repository }} saved`,
          comment:
            "Confirmation after a trust policy is changed. The placeholder is its repository.",
        }),
      noChanges: t({
        id: "org-settings.workload-identity.no-changes",
        message: "There is nothing to save yet. Change a field first.",
        comment:
          "Error when Save is pressed on the trust policy form without any change.",
      }),
      saveFailed: (reason: string) =>
        t({
          id: "org-settings.workload-identity.save-failed",
          message: `Couldn't save the trust policy. ${{ reason }}`,
          comment:
            "Error when saving a trust policy fails. The placeholder is the reason.",
        }),
      providerLabel: t({
        id: "org-settings.workload-identity.provider-label",
        message: "CI provider",
        comment: "Label of the field that picks the CI platform.",
      }),
      providerHelp: (issuer: string) =>
        t({
          id: "org-settings.workload-identity.provider-help",
          message: `Tokens from this platform are checked against its issuer, ${{ issuer }}.`,
          comment:
            "Help under the CI provider field. The placeholder is the address of the platform's token issuer.",
        }),
      providerFixed: t({
        id: "org-settings.workload-identity.provider-fixed",
        message:
          "The provider can't change. Delete the policy and add another to use a different one.",
        comment:
          "Help under the CI provider field when editing, where it is read only.",
      }),
      providerPlaceholder: t({
        id: "org-settings.workload-identity.provider-placeholder",
        message: "Choose a provider",
        comment: "Placeholder of the CI provider field before one is chosen.",
      }),
      providerRequired: t({
        id: "org-settings.workload-identity.provider-required",
        message: "Choose a CI provider.",
        comment: "Error when no CI provider is chosen.",
      }),
      repositoryHelp: (claim: string, example: string) =>
        t({
          id: "org-settings.workload-identity.repository-help",
          message: `From the token's ${{ claim }} claim, such as ${{ example }}. * and ? are wildcards that never cross a /.`,
          comment:
            "Help under the repository field. The first placeholder is the name of the token claim it is read from, the second an example value.",
        }),
      repositoryHelpNoProvider: t({
        id: "org-settings.workload-identity.repository-help-no-provider",
        message: "Choose a provider first to see what to enter here.",
        comment: "Help under the repository field before a provider is chosen.",
      }),
      refLabel: (label: string) =>
        t({
          id: "org-settings.workload-identity.ref-label",
          message: `${{ label }} (optional)`,
          comment:
            "Label of the optional ref field. The placeholder is the platform's word for it, such as Ref.",
        }),
      refHelp: (claim: string, example: string) =>
        t({
          id: "org-settings.workload-identity.ref-help",
          message: `From the token's ${{ claim }} claim, such as ${{ example }}. Empty trusts every ref.`,
          comment:
            "Help under the optional ref field. The first placeholder is the claim it is read from, the second an example.",
        }),
      environmentLabel: (label: string) =>
        t({
          id: "org-settings.workload-identity.environment-label",
          message: `${{ label }} (optional)`,
          comment:
            "Label of the optional environment field. The placeholder is the platform's word for it.",
        }),
      environmentHelp: (claim: string, example: string) =>
        t({
          id: "org-settings.workload-identity.environment-help",
          message: `From the token's ${{ claim }} claim, such as ${{ example }}. Exact match only; empty trusts every environment.`,
          comment:
            "Help under the optional environment field. The first placeholder is the claim, the second an example.",
        }),
      patternAny: t({
        id: "org-settings.workload-identity.pattern-any",
        message: "Matches anything.",
        comment:
          "Live hint under a pattern field that is empty: it accepts every value.",
      }),
      patternExact: t({
        id: "org-settings.workload-identity.pattern-exact",
        message: "Matches exactly this value.",
        comment: "Live hint under a pattern field with no wildcard.",
      }),
      patternWildcard: t({
        id: "org-settings.workload-identity.pattern-wildcard",
        message:
          "Matches every value that fits. A pattern is less specific than an exact value.",
        comment: "Live hint under a pattern field that contains a wildcard.",
      }),
      repositoryIdLabel: t({
        id: "org-settings.workload-identity.repository-id-label",
        message: "Repository id (optional)",
        comment:
          "Label of the optional field for the numeric id of the repository.",
      }),
      ownerIdLabel: t({
        id: "org-settings.workload-identity.owner-id-label",
        message: "Owner id (optional)",
        comment:
          "Label of the optional field for the numeric id of the account that owns the repository.",
      }),
      idsHelp: t({
        id: "org-settings.workload-identity.ids-help",
        message:
          "The platform's numbers for the repository and its owner. Empty: an exact repository records them on first use.",
        comment:
          "Help under the optional numeric id fields of the trust policy form.",
      }),
      idsHelpEdit: t({
        id: "org-settings.workload-identity.ids-help-edit",
        message:
          "Empty them to unbind. Changing the repository drops the old ids; an exact repository records new ones on first use.",
        comment:
          "Help under the numeric id fields when editing a trust policy.",
      }),
      tenantLabel: t({
        id: "org-settings.workload-identity.tenant-label",
        message: "Tenant",
        comment:
          "Label of the read only field that shows the tenant of the policy.",
      }),
      tenantHelp: (tenant: string) =>
        t({
          id: "org-settings.workload-identity.tenant-help",
          message: `Always the tenant you are working in, ${{ tenant }}. Switch tenant first to add a policy for another.`,
          comment:
            "Reason the tenant of a new trust policy cannot be chosen. The placeholder is the current tenant's name.",
        }),
      principalLabel: t({
        id: "org-settings.workload-identity.principal-label",
        message: "Service principal",
        comment:
          "Label of the field that picks the machine identity the jobs run as.",
      }),
      principalHelp: t({
        id: "org-settings.workload-identity.principal-help",
        message:
          "Tokens belong to this service principal. Its role limits what they can hold; turning it off stops the policy.",
        comment:
          "Help under the service principal field of the trust policy form.",
      }),
      principalPlaceholder: t({
        id: "org-settings.workload-identity.principal-placeholder",
        message: "Choose a service principal",
        comment: "Placeholder of the service principal field.",
      }),
      principalRequired: t({
        id: "org-settings.workload-identity.principal-required",
        message: "Choose a service principal.",
        comment: "Error when no service principal is chosen.",
      }),
      principalOption: (name: string, role: string) =>
        t({
          id: "org-settings.workload-identity.principal-option",
          message: `${{ name }} (${{ role }})`,
          comment:
            "Option of the service principal field. The first placeholder is its name, the second its role.",
        }),
      principalDisabled: (name: string) =>
        t({
          id: "org-settings.workload-identity.principal-disabled",
          message: `${{ name }} (turned off)`,
          comment:
            "Option of the service principal field for one that is turned off and so cannot be chosen.",
        }),
      principalsEmpty: t({
        id: "org-settings.workload-identity.principals-empty",
        message:
          "This tenant has no service principal yet. Create one under Access, then come back to add the policy.",
        comment:
          "Note in the trust policy form when the tenant has no service principal to choose.",
      }),
      formLoading: t({
        id: "org-settings.workload-identity.form-loading",
        message: "Loading the form",
        comment:
          "Accessible name of the spinner shown while the trust policy form loads its choices.",
      }),
      principalsLoadFailed: t({
        id: "org-settings.workload-identity.principals-load-failed",
        message: "Couldn't load the service principals.",
        comment:
          "Error in the trust policy form when the list of service principals cannot be read.",
      }),
      registriesLabel: t({
        id: "org-settings.workload-identity.registries-label",
        message: "Registries the token can reach",
        comment:
          "Legend of the choice between every registry and chosen registries.",
      }),
      scopeAll: t({
        id: "org-settings.workload-identity.scope-all",
        message: "All registries of the tenant",
        comment: "Option: the token reaches every registry of the tenant.",
      }),
      scopeAllHelp: t({
        id: "org-settings.workload-identity.scope-all-help",
        message: "Includes registries added later.",
        comment: "Help under the option that gives the token every registry.",
      }),
      scopeSelected: t({
        id: "org-settings.workload-identity.scope-selected",
        message: "Only chosen registries",
        comment: "Option: the token reaches only the registries picked below.",
      }),
      scopeSelectedHelp: t({
        id: "org-settings.workload-identity.scope-selected-help",
        message: "Later registries are not included.",
        comment:
          "Help under the option that limits the token to chosen registries.",
      }),
      chooseRegistries: t({
        id: "org-settings.workload-identity.choose-registries",
        message: "Registries",
        comment:
          "Label of the field that picks the registries a token may reach.",
      }),
      registriesRequired: t({
        id: "org-settings.workload-identity.registries-required",
        message: "Choose at least one registry, or allow all registries.",
        comment:
          "Error when only chosen registries is picked but none is chosen.",
      }),
      permissionsLegend: t({
        id: "org-settings.workload-identity.permissions-legend",
        message: "Permissions of the token",
        comment:
          "Legend of the group of permissions a token of the policy holds.",
      }),
      permissionsHelp: t({
        id: "org-settings.workload-identity.permissions-help",
        message:
          "Only registry permissions that you hold yourself and that the service principal's role grants are offered. Give the CI job the least it needs.",
        comment: "Explains the permission list of the trust policy form.",
      }),
      permissionsRequired: t({
        id: "org-settings.workload-identity.permissions-required",
        message: "Choose at least one permission.",
        comment: "Error when no permission is chosen for the token.",
      }),
      permissionsNeedPrincipal: t({
        id: "org-settings.workload-identity.permissions-need-principal",
        message:
          "Choose a service principal to see which permissions its role allows.",
        comment:
          "Shown in place of the permission list until a service principal is chosen.",
      }),
      roleUnknown: t({
        id: "org-settings.workload-identity.role-unknown",
        message:
          "Kurra can't read the principal's role, so every registry permission you hold is offered. The server refuses any the role does not grant.",
        comment:
          "Note in the trust policy form when the role of the service principal cannot be read.",
      }),
      startFrom: t({
        id: "org-settings.workload-identity.start-from",
        message: "Start from",
        comment:
          "Label of the field that fills the permissions with a common starting set.",
      }),
      presetPull: t({
        id: "org-settings.workload-identity.preset-pull",
        message: "Install and pull only",
        comment: "Starting set: the permissions to download packages only.",
      }),
      presetPublish: t({
        id: "org-settings.workload-identity.preset-publish",
        message: "Install, pull and publish",
        comment:
          "Starting set: the permissions to download and upload packages.",
      }),
      presetPublishUnavailable: t({
        id: "org-settings.workload-identity.preset-publish-unavailable",
        message: "The service principal's role allows no publishing.",
        comment:
          "Reason the starting set with publish permissions is not available.",
      }),
      presetNone: t({
        id: "org-settings.workload-identity.preset-none",
        message: "Nothing",
        comment: "Starting set: no permission chosen.",
      }),
      selectedSummary: (n: number, total: number) =>
        t({
          id: "org-settings.workload-identity.selected-summary",
          message: `${{ n }} of ${plural(total, { one: "# permission", other: "# permissions" })} chosen`,
          comment:
            "Summary above the permission list. The first number is how many are chosen, the second how many are offered.",
        }),
      setAside: (n: number) =>
        t({
          id: "org-settings.workload-identity.set-aside",
          message: plural(n, {
            one: "# chosen permission is not offered for this service principal and will not be sent:",
            other:
              "# chosen permissions are not offered for this service principal and will not be sent:",
          }),
          comment:
            "Warning listing permissions that were chosen but are not allowed for the picked service principal. The number is how many.",
        }),
      escalationTitle: t({
        id: "org-settings.workload-identity.escalation-title",
        message: "You can't give permissions you don't have",
        comment:
          "Title of the error when the policy would give a token permissions the person does not hold themselves.",
      }),
      escalationBody: (n: number) =>
        t({
          id: "org-settings.workload-identity.escalation-body",
          message: plural(n, {
            one: "The server refused this permission because you don't hold it:",
            other:
              "The server refused these permissions because you don't hold them:",
          }),
          comment:
            "Explains the error about permissions the person does not hold. The number is how many.",
        }),
      escalationRegistries: t({
        id: "org-settings.workload-identity.escalation-registries",
        message:
          "You can't give a token a registry you can't use yourself. Choose registries you can use.",
        comment:
          "Error on the registries field when the person may not use a chosen registry.",
      }),
      outsideRoleTitle: t({
        id: "org-settings.workload-identity.outside-role-title",
        message: "The service principal's role doesn't allow these",
        comment:
          "Title of the error when permissions go beyond the role of the chosen service principal.",
      }),
      outsideRoleBody: (n: number) =>
        t({
          id: "org-settings.workload-identity.outside-role-body",
          message: plural(n, {
            one: "Remove this permission, or choose a service principal whose role grants it:",
            other:
              "Remove these permissions, or choose a service principal whose role grants them:",
          }),
          comment:
            "Explains the error about permissions outside the service principal's role. The number is how many.",
        }),
      notRegistryBody: (n: number) =>
        t({
          id: "org-settings.workload-identity.not-registry-body",
          message: plural(n, {
            one: "A policy's token can only hold registry permissions. Remove this one:",
            other:
              "A policy's token can only hold registry permissions. Remove these:",
          }),
          comment:
            "Explains the error about permissions that do not act on a registry. The number is how many.",
        }),
      conflict: t({
        id: "org-settings.workload-identity.conflict",
        message:
          "Another policy already trusts the same jobs at the same level of detail, so Kurra couldn't tell which to use. Make this one more specific, for example name a ref or an environment, or change the other policy.",
        comment:
          "Error when a new trust policy overlaps an existing one with the same specificity.",
      }),
      wrongTenant: t({
        id: "org-settings.workload-identity.wrong-tenant",
        message:
          "This policy belongs to another tenant. Switch to that tenant to change it.",
        comment:
          "Error when the person tries to change a policy of a tenant they are not working in.",
      }),
      forbidden: t({
        id: "org-settings.workload-identity.forbidden",
        message: "You don't have permission to change trust policies here.",
        comment:
          "Error when the server refuses a change to a trust policy for lack of permission.",
      }),
      gone: t({
        id: "org-settings.workload-identity.gone",
        message: "This policy no longer exists. It may have been deleted.",
        comment: "Error when the policy being changed or deleted is gone.",
      }),
      problem: (
        p:
          | FieldProblem
          | "principal-required"
          | "permissions-required"
          | "registries-required",
      ) => {
        switch (p) {
          case "repository-required":
            return t({
              id: "org-settings.workload-identity.problem-repository-required",
              message: "Enter the repository this policy trusts.",
              comment: "Error when the repository field is empty.",
            });
          case "repository-only-wildcards":
            return t({
              id: "org-settings.workload-identity.problem-repository-wildcards",
              message:
                "Name a repository or its owner. A policy of only wildcards would trust every job of the provider.",
              comment:
                "Error when the repository field holds nothing but wildcards.",
            });
          case "too-long":
            return t({
              id: "org-settings.workload-identity.problem-too-long",
              message: "Use 255 characters or fewer.",
              comment: "Error when a pattern field is too long.",
            });
          case "spaces":
            return t({
              id: "org-settings.workload-identity.problem-spaces",
              message: "Remove the spaces.",
              comment:
                "Error when a pattern field contains a space or other blank character.",
            });
          case "brackets":
            return t({
              id: "org-settings.workload-identity.problem-brackets",
              message:
                "Remove the brackets and backslashes. Only * and ? are wildcards.",
              comment:
                "Error when a pattern field contains brackets or a backslash.",
            });
          case "environment-wildcard":
            return t({
              id: "org-settings.workload-identity.problem-environment-wildcard",
              message: "An environment must be exact. Remove the wildcards.",
              comment: "Error when the environment field contains a wildcard.",
            });
          case "not-numeric":
            return t({
              id: "org-settings.workload-identity.problem-not-numeric",
              message: "Enter the number the platform shows, digits only.",
              comment: "Error when an id field is not made of digits.",
            });
          case "principal-required":
            return t({
              id: "org-settings.workload-identity.problem-principal",
              message: "Choose a service principal.",
              comment: "Error when no service principal is chosen.",
            });
          case "permissions-required":
            return t({
              id: "org-settings.workload-identity.problem-permissions",
              message: "Choose at least one permission.",
              comment: "Error when no permission is chosen.",
            });
          case "registries-required":
            return t({
              id: "org-settings.workload-identity.problem-registries",
              message: "Choose at least one registry, or allow all registries.",
              comment:
                "Error when only chosen registries is picked but none is chosen.",
            });
        }
      },

      // Delete.
      deleteTitle: (repository: string) =>
        t({
          id: "org-settings.workload-identity.delete-title",
          message: `Delete the trust policy for ${{ repository }}?`,
          comment:
            "Title of the confirmation that deletes a trust policy. The placeholder is its repository.",
        }),
      deleteScope: (organization: string) =>
        t({
          id: "org-settings.workload-identity.delete-scope",
          message: `Organization: ${{ organization }}`,
          comment:
            "Scope tag of the delete confirmation. The placeholder is the organization's name.",
        }),
      deleteConfirm: t({
        id: "org-settings.workload-identity.delete-confirm",
        message: "Delete policy",
        comment: "Button that confirms deleting a trust policy.",
      }),
      deleteConsequenceJobs: t({
        id: "org-settings.workload-identity.delete-consequence-jobs",
        message:
          "CI jobs that match this policy stop getting Kurra tokens. Their builds fail when they ask for one.",
        comment:
          "Consequence listed in the delete confirmation of a trust policy.",
      }),
      deleteConsequenceIssued: (lifetime: string) =>
        t({
          id: "org-settings.workload-identity.delete-consequence-issued",
          message: `Tokens it already issued keep working until they expire, within ${{ lifetime }}. To stop one sooner, revoke it from its service principal.`,
          comment:
            "Consequence listed in the delete confirmation. The placeholder is a length of time such as 15 minutes.",
        }),
      deleteConsequenceOther: t({
        id: "org-settings.workload-identity.delete-consequence-other",
        message:
          "A less specific policy of the same repository, if there is one, would apply instead.",
        comment:
          "Consequence listed in the delete confirmation of a trust policy.",
      }),
      deleteConsequenceAudit: t({
        id: "org-settings.workload-identity.delete-consequence-audit",
        message:
          "The deletion is recorded in the audit trail with what the policy trusted.",
        comment:
          "Consequence listed in the delete confirmation of a trust policy.",
      }),
      deleteClientImpact: t({
        id: "org-settings.workload-identity.delete-client-impact",
        message: "You can add the policy again, but it gets a new id.",
        comment:
          "Note in the delete confirmation about what a client sees or must do.",
      }),
      deleted: (repository: string) =>
        t({
          id: "org-settings.workload-identity.deleted",
          message: `Trust policy for ${{ repository }} deleted`,
          comment:
            "Confirmation after a trust policy is deleted. The placeholder is its repository.",
        }),
      deleteFailed: (repository: string) =>
        t({
          id: "org-settings.workload-identity.delete-failed",
          message: `Couldn't delete the trust policy for ${{ repository }}.`,
          comment:
            "Error when deleting a trust policy fails. The placeholder is its repository.",
        }),
    }),
    [t],
  );
}
