import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

import type { PublicEndpointStatus } from "../../lib/types-storage";
import type { StoragePublicEndpointProblem } from "./storage-model";

// The route key is an identifier, not copy.
export const STORAGE_ROUTE_KEY = "registry/storage";

// Copy for Registry > Object storage.
export function useStorageMessages() {
  const { t } = useLingui();
  return useMemo(
    () => ({
      pageTitle: t({
        id: "object-storage.page-title",
        message: "Object storage",
        comment:
          "Heading of the Object storage page. Object storage is the tenant's S3-compatible bucket where Kurra keeps packages.",
      }),
      documentTitle: t({
        id: "object-storage.document-title",
        message: "Object storage | Kurra",
        comment:
          "Browser tab title of the Object storage page. Keep the vertical bar. Kurra is the product name and stays untranslated.",
      }),
      // Gates and states.
      noPermissionTitle: t({
        id: "object-storage.no-permission-title",
        message: "You can't view object storage",
        comment:
          "Heading shown when the person lacks the permission to read the tenant's object storage.",
      }),
      noPermissionDescription: t({
        id: "object-storage.no-permission-description",
        message:
          "Viewing object storage requires the bucket:read permission. Ask a tenant admin to give you a role that includes it.",
        comment:
          "Shown when the person lacks the permission to read object storage. The permission key is shown as written.",
      }),
      needsWrite: t({
        id: "object-storage.needs-write",
        message: "Needs the bucket:write permission.",
        comment:
          "Shown next to an action the person can't use. The permission key is shown as written.",
      }),
      needsTest: t({
        id: "object-storage.needs-test",
        message: "Needs the bucket:test permission.",
        comment:
          "Shown next to the test connection action when the person can't use it. The permission key is shown as written.",
      }),
      loading: t({
        id: "object-storage.loading",
        message: "Loading object storage",
        comment: "Accessible name of the spinner while object storage loads.",
      }),
      loadError: t({
        id: "object-storage.load-error",
        message: "Couldn't load object storage.",
        comment: "Error shown when reading the tenant's object storage fails.",
      }),
      retry: t({
        id: "object-storage.retry",
        message: "Try again",
        comment: "Button that loads object storage again after an error.",
      }),
      noneTitle: t({
        id: "object-storage.none-title",
        message: "No object storage is configured",
        comment:
          "Title of a warning on the Object storage page when the tenant has none yet.",
      }),
      noneBodyWrite: t({
        id: "object-storage.none-body-write",
        message:
          "Nothing can be fetched or published until you save a configuration below.",
        comment:
          "Body of the no object storage warning for someone who can change it. Fetched means a mirror downloaded from its upstream. Published means someone pushed a package to a hosted registry.",
      }),
      noneBodyReadOnly: t({
        id: "object-storage.none-body-read-only",
        message:
          "Nothing can be fetched or published until a tenant admin sets it up. Changing object storage requires the bucket:write permission.",
        comment:
          "Body of the no object storage warning for someone who can't change it. The permission key is shown as written.",
      }),
      canPresign: t({
        id: "object-storage.can-presign",
        message:
          "This bucket has a public endpoint, so registries can use redirect delivery.",
        comment:
          "Status line on the Object storage page. The public endpoint is the address clients reach storage at. Redirect delivery sends clients to download from storage.",
      }),
      cannotPresign: t({
        id: "object-storage.cannot-presign",
        message:
          "This bucket has no public endpoint, so registries stream downloads through Kurra. Add one to let clients download from storage directly.",
        comment:
          "Status line on the Object storage page. The public endpoint is the address clients reach storage at; without it Kurra never sends clients to storage.",
      }),
      hasContent: t({
        id: "object-storage.has-content",
        message:
          "This tenant has stored content, so the bucket can't change. Switching to a different bucket isn't supported.",
        comment:
          "Helper text under the bucket field once the tenant has stored packages. Stored content means cached or published packages.",
      }),

      // The form.
      scope: (tenant: string) =>
        t({
          id: "object-storage.scope",
          message: `Tenant ${tenant}`,
          comment:
            "Chip that names the tenant the object storage belongs to. The placeholder is the tenant name.",
        }),
      submitCreate: t({
        id: "object-storage.submit-create",
        message: "Save object storage",
        comment: "Button that saves the object storage for the first time.",
      }),
      submitEdit: t({
        id: "object-storage.submit-edit",
        message: "Save changes",
        comment: "Button that saves changes to the object storage.",
      }),
      saved: t({
        id: "object-storage.saved",
        message: "Saved object storage",
        comment: "Notification after the object storage is saved.",
      }),
      saveFailed: (reason: string) =>
        t({
          id: "object-storage.save-failed",
          message: `Couldn't save object storage. ${reason}`,
          comment:
            "Error above the form. The placeholder is a sentence that says why and what to do.",
        }),
      authModeLabel: t({
        id: "object-storage.auth-mode-label",
        message: "Authentication",
        comment:
          "Label of the field that picks how Kurra signs in to the bucket.",
      }),
      authModeAssumeRole: t({
        id: "object-storage.auth-mode-assume-role",
        message: "Assume an AWS role",
        comment:
          "Option of the authentication field: Kurra assumes an IAM role in the tenant's own AWS account.",
      }),
      authModeStatic: t({
        id: "object-storage.auth-mode-static",
        message: "Access key",
        comment:
          "Option of the authentication field: Kurra signs in with a long-lived access key and secret.",
      }),
      authModeGcp: t({
        id: "object-storage.auth-mode-gcp",
        message: "Google service account",
        comment:
          "Option of the authentication field: Kurra reaches a Google Cloud Storage bucket by acting as a service account, with no key stored. Google is a product name.",
      }),
      authModeHelp: t({
        id: "object-storage.auth-mode-help",
        message:
          "Assuming a role reaches a bucket in your AWS account without a long-lived key. An access key reaches AWS or any S3-compatible storage, such as MinIO or RustFS. A Google service account reaches a Google Cloud Storage bucket without a key.",
        comment:
          "Helper text of the authentication field. AWS, S3 and Google Cloud Storage are product and protocol names and stay as written.",
      }),
      serviceAccountLabel: t({
        id: "object-storage.service-account-label",
        message: "Service account",
        comment:
          "Label of the field for the Google service account Kurra acts as to reach the bucket.",
      }),
      serviceAccountHelp: t({
        id: "object-storage.service-account-help",
        message:
          "The Google service account Kurra acts as, such as kurra-storage@my-project.iam.gserviceaccount.com. Run the setup commands beside the form before you save.",
        comment:
          "Helper text of the service account field. The email is an example and stays as written.",
      }),
      serviceAccountInvalid: t({
        id: "object-storage.service-account-invalid",
        message:
          "Enter a service account email that ends in .gserviceaccount.com.",
        comment:
          "Validation error when the service account field isn't a Google service account email. The domain stays as written.",
      }),
      gcpSetupTitle: t({
        id: "object-storage.gcp-setup-title",
        message: "Google Cloud setup",
        comment:
          "Heading of the panel with the commands that prepare a Google Cloud Storage bucket for Kurra. Google Cloud is a product name.",
      }),
      gcpSetupDescription: t({
        id: "object-storage.gcp-setup-description",
        message:
          "Run these commands as someone who administers the bucket and the service account, then save. Kurra refuses the bucket until the claim object is in it: only the bucket's owner can write it, so it proves the bucket is this tenant's.",
        comment:
          "Description of the Google Cloud setup panel before the bucket is saved. A claim object is a small file holding the tenant's ID.",
      }),
      gcpSetupSavedDescription: t({
        id: "object-storage.gcp-setup-saved-description",
        message:
          "The grants and the claim object this bucket uses. Keep them in place: without them Kurra can't reach the bucket.",
        comment:
          "Description of the Google Cloud setup panel once the bucket is saved.",
      }),
      gcpSetupGet: t({
        id: "object-storage.gcp-setup-get",
        message: "Get the setup commands",
        comment:
          "Button that asks the server for the setup commands for the bucket and service account in the form. Changes nothing.",
      }),
      gcpSetupNeedsFields: t({
        id: "object-storage.gcp-setup-needs-fields",
        message: "Enter the bucket and a service account in the form first",
        comment: "Why the get setup commands button is unavailable.",
      }),
      gcpSetupFailed: (reason: string) =>
        t({
          id: "object-storage.gcp-setup-failed",
          message: `Couldn't get the setup commands. ${reason}`,
          comment:
            "Error in the Google Cloud setup panel. The placeholder is a sentence that says why and what to do.",
        }),
      gcpSetupCommandsLabel: t({
        id: "object-storage.gcp-setup-commands-label",
        message: "Setup commands",
        comment:
          "Accessible name of the block of gcloud commands. gcloud is a command name.",
      }),
      bucketLabel: t({
        id: "object-storage.bucket-label",
        message: "Bucket",
        comment: "Label of the field for the name of the storage bucket.",
      }),
      bucketHelp: t({
        id: "object-storage.bucket-help",
        message:
          "One bucket belongs to one tenant. Kurra refuses a bucket that another tenant uses.",
        comment: "Helper text of the bucket field.",
      }),
      bucketRequired: t({
        id: "object-storage.bucket-required",
        message: "Enter a bucket name.",
        comment: "Validation error when the bucket field is empty.",
      }),
      regionLabel: t({
        id: "object-storage.region-label",
        message: "Region",
        comment: "Label of the field for the storage region.",
      }),
      regionHelp: t({
        id: "object-storage.region-help",
        message:
          "For example us-east-1. Self-hosted storage usually takes the region name its setup uses.",
        comment:
          "Helper text of the region field. us-east-1 is an example region name and stays as written.",
      }),
      regionRequired: t({
        id: "object-storage.region-required",
        message: "Enter a region.",
        comment: "Validation error when the region field is empty.",
      }),
      roleArnLabel: t({
        id: "object-storage.role-arn-label",
        message: "Role ARN",
        comment:
          "Label of the field for the AWS IAM role that Kurra assumes. ARN stands for Amazon Resource Name and stays as written.",
      }),
      roleArnHelp: t({
        id: "object-storage.role-arn-help",
        message:
          "The IAM role in your AWS account that Kurra assumes, such as arn:aws:iam::123456789012:role/kurra. Create the role first, then paste the policies shown after you save.",
        comment:
          "Helper text of the role field. IAM is the AWS permission service. The ARN is an example and stays as written.",
      }),
      roleArnInvalid: t({
        id: "object-storage.role-arn-invalid",
        message: "Enter an ARN such as arn:aws:iam::123456789012:role/kurra.",
        comment:
          "Validation error when the role is not shaped like an AWS role ARN. The ARN is an example and stays as written.",
      }),
      endpointLabel: t({
        id: "object-storage.endpoint-label",
        message: "Endpoint",
        comment:
          "Label of the field for the address Kurra uses to reach the storage.",
      }),
      endpointHelp: t({
        id: "object-storage.endpoint-help",
        message:
          "The address Kurra uses to reach storage. Leave it empty for AWS.",
        comment: "Helper text of the endpoint field. AWS stays as written.",
      }),
      endpointInvalid: t({
        id: "object-storage.endpoint-invalid",
        message: "Enter an address such as https://s3.example.com.",
        comment:
          "Validation error when the endpoint is not a web address. The address is an example and stays as written.",
      }),
      publicEndpointLabel: t({
        id: "object-storage.public-endpoint-label",
        message: "Public endpoint",
        comment:
          "Label of the field for the address that clients use to download from storage.",
      }),
      publicEndpointHelp: t({
        id: "object-storage.public-endpoint-help",
        message:
          "The address your clients use to download directly, if it differs from the address Kurra uses. For example, an external load balancer in front of storage that runs inside your cluster.",
        comment:
          "Helper text of the public endpoint field. A load balancer spreads traffic across servers. A cluster is a group of servers that runs software together.",
      }),
      publicEndpointHttp: t({
        id: "object-storage.public-endpoint-http",
        message:
          "This address uses http. Most deployments refuse it, and clients such as apt and go refuse a redirect from https to http. The server decides when you save.",
        comment:
          "Warning under the public endpoint field when the address starts with http. apt and go are tool names and stay as written.",
      }),
      publicEndpointProblem: (
        problem: Exclude<StoragePublicEndpointProblem, null>,
      ) => {
        switch (problem) {
          case "scheme":
            return t({
              id: "object-storage.public-endpoint-scheme",
              message: "Use an https address.",
              comment:
                "Validation error when the public endpoint is not an http or https address.",
            });
          case "credentials":
            return t({
              id: "object-storage.public-endpoint-credentials",
              message: "Remove the user name and password from the address.",
              comment:
                "Validation error when the public endpoint carries a user name or password.",
            });
          case "path":
            return t({
              id: "object-storage.public-endpoint-path",
              message:
                "Remove the path, query and fragment. Signed links cover the request path, so storage must sit at the root of the address.",
              comment:
                "Validation error when the public endpoint has more than a host. A fragment is the part of an address after a hash sign.",
            });
          default:
            return t({
              id: "object-storage.public-endpoint-invalid",
              message: "Enter an address such as https://storage.example.com.",
              comment:
                "Validation error when the public endpoint is not an address. The address is an example and stays as written.",
            });
        }
      },
      forcePathStyleLabel: t({
        id: "object-storage.force-path-style-label",
        message: "Use path-style addresses",
        comment:
          "Label of the switch that puts the bucket name in the path of storage addresses, not in the host name.",
      }),
      forcePathStyleHelp: t({
        id: "object-storage.force-path-style-help",
        message:
          "Most self-hosted S3-compatible storage needs this. The bucket name then goes in the path, not in the host name.",
        comment: "Helper text of the path-style switch.",
      }),
      accessKeyIdLabel: t({
        id: "object-storage.access-key-id-label",
        message: "Access key ID",
        comment:
          "Label of the field for the public identifier of an access key. ID stands for identifier.",
      }),
      accessKeyIdHelp: t({
        id: "object-storage.access-key-id-help",
        message: "The identifier of the access key. It isn't secret.",
        comment: "Helper text of the access key ID field.",
      }),
      accessKeyIdRequired: t({
        id: "object-storage.access-key-id-required",
        message: "Enter the access key ID.",
        comment: "Validation error when the access key ID field is empty.",
      }),
      secretLabel: t({
        id: "object-storage.secret-label",
        message: "Secret access key",
        comment: "Label of the field for the secret half of an access key.",
      }),
      secretHelp: t({
        id: "object-storage.secret-help",
        message:
          "Kurra never shows the secret again. Enter it every time you save, because a save replaces the stored key.",
        comment: "Helper text of the secret access key field.",
      }),
      secretSet: t({
        id: "object-storage.secret-set",
        message: "A secret access key is saved.",
        comment:
          "Shown next to the secret access key field when one is already stored. The value itself is never shown.",
      }),
      secretRequired: t({
        id: "object-storage.secret-required",
        message: "Enter the secret access key.",
        comment: "Validation error when the secret access key field is empty.",
      }),
      secretRequiredAgain: t({
        id: "object-storage.secret-required-again",
        message:
          "Enter the secret access key again. Kurra doesn't show the saved one, and a save replaces it.",
        comment:
          "Validation error when the secret access key is empty while changing saved object storage.",
      }),

      // Policies (assume role).
      policiesTitle: t({
        id: "object-storage.policies-title",
        message: "AWS policies",
        comment:
          "Heading of the panel that shows the policies to paste into the tenant's AWS account. AWS stays as written.",
      }),
      policiesDescription: t({
        id: "object-storage.policies-description",
        message:
          "Paste the trust policy on the role and the bucket policy on the bucket, in your AWS account.",
        comment:
          "Description of the AWS policies panel. A trust policy says who may assume a role. A bucket policy says who may use a bucket.",
      }),
      trustPolicyTitle: t({
        id: "object-storage.trust-policy-title",
        message: "Trust policy",
        comment:
          "Heading of the AWS policy that lets Kurra assume the tenant's role.",
      }),
      trustPolicyLabel: t({
        id: "object-storage.trust-policy-label",
        message: "Trust policy JSON",
        comment:
          "Accessible name of the code block that holds the trust policy. JSON is a data format and stays as written.",
      }),
      bucketPolicyTitle: t({
        id: "object-storage.bucket-policy-title",
        message: "Bucket policy",
        comment:
          "Heading of the AWS policy that gives the tenant's role access to the bucket.",
      }),
      // Switching a bucket with content from an access key to a role.
      switchNotice: t({
        id: "object-storage.switch-notice",
        message:
          "This bucket already holds content, so Kurra checks it can read the bucket through the role before it switches. Apply the AWS policies for this role first, then save.",
        comment:
          "Shown under the role field when a bucket that holds packages is being switched from an access key to an AWS role. AWS stays as written.",
      }),
      switchTitle: t({
        id: "object-storage.switch-title",
        message: "AWS policies for the switch",
        comment:
          "Heading of the panel that gets the AWS policies a role needs before the bucket switches to it. AWS stays as written.",
      }),
      switchDescription: t({
        id: "object-storage.switch-description",
        message:
          "Get the trust policy and bucket policy for the role in the form. They use this bucket's external ID, which stays the same after the switch.",
        comment:
          "Description of the panel before the policies are shown. An external ID is the value AWS checks before it lets Kurra assume the role; it stays as written.",
      }),
      switchPoliciesDescription: t({
        id: "object-storage.switch-policies-description",
        message:
          "Paste the trust policy on the role and the bucket policy on the bucket, in your AWS account. Then save the form to switch.",
        comment:
          "Description of the AWS policies panel during a switch to a role. A trust policy says who may assume a role. A bucket policy says who may use a bucket.",
      }),
      switchGet: t({
        id: "object-storage.switch-get",
        message: "Get the policies",
        comment:
          "Button that asks the server for the AWS policies of the role typed in the form. Changes nothing.",
      }),
      switchNeedsRole: t({
        id: "object-storage.switch-needs-role",
        message: "Enter a role ARN in the form first",
        comment:
          "Why the get-policies button is unavailable. ARN is an AWS identifier and stays as written.",
      }),
      switchFailed: (reason: string) =>
        t({
          id: "object-storage.switch-failed",
          message: `Couldn't get the policies. ${reason}`,
          comment:
            "Error in the switch panel. The placeholder is a sentence that says why and what to do.",
        }),
      bucketPolicyLabel: t({
        id: "object-storage.bucket-policy-label",
        message: "Bucket policy JSON",
        comment:
          "Accessible name of the code block that holds the bucket policy. JSON is a data format and stays as written.",
      }),
      conditionsTitle: t({
        id: "object-storage.conditions-title",
        message: "Limit signed links (optional)",
        comment:
          "Heading of the group of optional rules that are added to the bucket policy shown on the page. A signed link is a short-lived download link.",
      }),
      conditionsNote: t({
        id: "object-storage.conditions-note",
        message:
          "These rules apply only to signed links, not to Kurra's own requests. They change the policy shown here and nothing else: copy it to your AWS account to use it.",
        comment:
          "Note above the optional rules. Nothing is sent to AWS from this page.",
      }),
      maxAgeSwitch: t({
        id: "object-storage.max-age-switch",
        message: "Limit the age of a signed link",
        comment:
          "Label of the switch that adds a maximum age for signed links to the bucket policy.",
      }),
      maxAgeHelp: t({
        id: "object-storage.max-age-help",
        message:
          "Adds a rule on s3:signatureAge. Storage refuses a link older than this, so keep it longer than a download takes.",
        comment:
          "Helper text of the maximum age switch. s3:signatureAge is an AWS condition key and stays as written.",
      }),
      maxAgeLabel: t({
        id: "object-storage.max-age-label",
        message: "Maximum age in seconds",
        comment:
          "Label of the field for the longest age of a signed link, in seconds.",
      }),
      maxAgeInvalid: t({
        id: "object-storage.max-age-invalid",
        message: "Enter a whole number of seconds, 1 or more.",
        comment: "Validation error for the maximum age of a signed link.",
      }),
      cidrSwitch: t({
        id: "object-storage.cidr-switch",
        message: "Limit signed links to network ranges",
        comment:
          "Label of the switch that adds a network range rule for signed links to the bucket policy.",
      }),
      cidrHelp: t({
        id: "object-storage.cidr-help",
        message:
          "Adds a rule on aws:SourceIp. Storage refuses a signed link used from anywhere else, so include every network your clients download from.",
        comment:
          "Helper text of the network ranges switch. aws:SourceIp is an AWS condition key and stays as written.",
      }),
      cidrLabel: t({
        id: "object-storage.cidr-label",
        message: "Network ranges",
        comment:
          "Label of the field for the network ranges that may use signed links.",
      }),
      cidrFieldHelp: t({
        id: "object-storage.cidr-field-help",
        message:
          "Separate ranges with commas, such as 203.0.113.0/24, 198.51.100.0/24.",
        comment:
          "Helper text of the network ranges field. The range is an example in CIDR notation and stays as written.",
      }),
      cidrInvalid: t({
        id: "object-storage.cidr-invalid",
        message: "Enter ranges such as 203.0.113.0/24.",
        comment:
          "Validation error when a network range isn't valid. The range is an example in CIDR notation and stays as written.",
      }),
      cidrRequired: t({
        id: "object-storage.cidr-required",
        message: "Enter at least one range.",
        comment:
          "Validation error when the network ranges switch is on and the field is empty.",
      }),

      // Test connection.
      testTitle: t({
        id: "object-storage.test-title",
        message: "Test connection",
        comment: "Heading of the panel that tests the saved object storage.",
      }),
      testDescription: t({
        id: "object-storage.test-description",
        message:
          "Checks the saved configuration, not what is in the form. Save your changes first.",
        comment: "Description of the test connection panel.",
      }),
      testAction: t({
        id: "object-storage.test-action",
        message: "Test connection",
        comment: "Button that tests the saved object storage. Verb and object.",
      }),
      testFailed: (reason: string) =>
        t({
          id: "object-storage.test-failed",
          message: `Couldn't run the test. ${reason}`,
          comment:
            "Error when the test itself fails. The placeholder is a sentence that says why and what to do.",
        }),
      testEndpointTitle: t({
        id: "object-storage.test-endpoint-title",
        message: "Storage endpoint",
        comment:
          "Heading of the first test result: whether Kurra can reach its bucket.",
      }),
      testEndpointOk: t({
        id: "object-storage.test-endpoint-ok",
        message: "Kurra can connect to the configured storage bucket.",
        comment:
          "Test result when Kurra reached the bucket. Kurra is the product name and stays untranslated.",
      }),
      testEndpointFailed: t({
        id: "object-storage.test-endpoint-failed",
        message: "Kurra couldn't reach the bucket.",
        comment:
          "Test result when Kurra could not reach the bucket. A reason from the server follows it.",
      }),
      testPublicTitle: t({
        id: "object-storage.test-public-title",
        message: "Public endpoint",
        comment:
          "Heading of the second test result: whether a signed link works for clients.",
      }),
      testPublicHost: (host: string) =>
        t({
          id: "object-storage.test-public-host",
          message: `Signed links are made for ${host}.`,
          comment:
            "Line in the public endpoint test result. The placeholder is a host name.",
        }),
      testPublicStatus: (status: PublicEndpointStatus) => {
        switch (status) {
          case "signed":
            return t({
              id: "object-storage.test-status-signed",
              message: "Test link signed",
              comment:
                "Result of the public endpoint check: Kurra made a signed test link but did not open it, because clients may reach storage over a network Kurra can't.",
            });
          case "not_checked":
            return t({
              id: "object-storage.test-status-not-checked",
              message: "Not checked",
              comment:
                "Result of the public endpoint check: it didn't run because the storage endpoint check failed first.",
            });
          case "cannot_presign":
            return t({
              id: "object-storage.test-status-cannot-presign",
              message: "No public endpoint",
              comment:
                "Result of the public endpoint check: the bucket has no public endpoint, so Kurra signs no links for it.",
            });
          default:
            return t({
              id: "object-storage.test-status-error",
              message: "Check failed",
              comment: "Result of the public endpoint check.",
            });
        }
      },
      testCurlLabel: t({
        id: "object-storage.test-curl-label",
        message: "curl command",
        comment:
          "Accessible name of the code block that holds a curl command. curl is a command line tool and stays as written.",
      }),
      testCurlNote: t({
        id: "object-storage.test-curl-note",
        message:
          "Run this command from a client network. A 200 means clients can reach the storage medium. Anyone who has the link can download a small test file from the bucket until it expires.",
        comment:
          "Note under the curl command. 200 is an HTTP status code and stays as written.",
      }),
      testCurlExpires: t({
        id: "object-storage.test-curl-expires",
        message:
          "The link in this command expires a few minutes after the test. Click test connection again for a new one.",
        comment:
          "Note under the curl command about how long the link in it works.",
      }),
      testCanPresign: t({
        id: "object-storage.test-can-presign",
        message: "This storage medium supports pre-signed download links.",
        comment: "Line in the test result.",
      }),
      testCannotPresign: t({
        id: "object-storage.test-cannot-presign",
        message:
          "This bucket has no public endpoint, so Kurra signs no links for it.",
        comment: "Line in the test result.",
      }),

      // Remove.
      removeTitle: t({
        id: "object-storage.remove-title",
        message: "Remove object storage",
        comment: "Heading of the panel that removes the object storage.",
      }),
      removeDescription: t({
        id: "object-storage.remove-description",
        message:
          "Removing the configuration stops this tenant's registries from fetching and publishing. Kurra doesn't delete anything in the bucket.",
        comment: "Description of the remove object storage panel.",
      }),
      removeBlocked: t({
        id: "object-storage.remove-blocked",
        message:
          "This tenant has stored content, so its object storage can't be removed.",
        comment:
          "Shown when removing object storage is refused because the tenant has stored packages.",
      }),
      removeAction: t({
        id: "object-storage.remove-action",
        message: "Remove object storage",
        comment:
          "Button that opens the dialog that removes the object storage.",
      }),
      removeDialogTitle: t({
        id: "object-storage.remove-dialog-title",
        message: "Remove object storage?",
        comment: "Heading of the dialog that removes the object storage.",
      }),
      removeConsequenceStop: t({
        id: "object-storage.remove-consequence-stop",
        message:
          "Every registry in this tenant stops fetching and publishing until you save a configuration again.",
        comment: "Consequence line in the remove object storage dialog.",
      }),
      removeConsequenceKeep: t({
        id: "object-storage.remove-consequence-keep",
        message: "Kurra doesn't delete anything in the bucket.",
        comment:
          "Consequence line in the remove object storage dialog. Kurra is the product name and stays untranslated.",
      }),
      removeConfirm: t({
        id: "object-storage.remove-confirm",
        message: "Remove object storage",
        comment:
          "Button that confirms removing the object storage. Verb and object.",
      }),
      removed: t({
        id: "object-storage.removed",
        message: "Removed object storage",
        comment: "Notification after the object storage is removed.",
      }),
      removeFailed: (reason: string) =>
        t({
          id: "object-storage.remove-failed",
          message: `Couldn't remove object storage. ${reason}`,
          comment:
            "Error in the remove dialog. The placeholder is a sentence that says why and what to do.",
        }),
    }),
    [t],
  );
}

export type StorageMessages = ReturnType<typeof useStorageMessages>;
