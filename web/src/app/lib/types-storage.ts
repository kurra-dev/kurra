// Shapes of the tenant's object storage API (internal/api/bucket.go), from the generated schema: the S3-compatible
// bucket a tenant keeps its cached and published artifacts in.
import type { Schema } from "./api-types";

/** GET and PUT /api/v1/tenants/{id}/bucket. Nothing in it is secret: the secret access key is write-only. */
export type TenantBucket = Schema<"Bucket">;

export type BucketAuthMode = Schema<"BucketAuthMode">;

/** The body of PUT /api/v1/tenants/{id}/bucket. `secret_access_key` is write-only and needed on every PUT in static mode. */
export type SetBucketInput = Schema<"SetBucketRequest">;

export type PublicEndpointStatus = Schema<"BucketPublicEndpointStatus">;

/** The public-endpoint half of a connection test. */
export type PublicEndpointCheck = Schema<"BucketPublicEndpointCheck">;

/** POST /api/v1/tenants/{id}/bucket/test-connection. Always a 200: `ok` says whether the endpoint check passed. */
export type BucketConnectionTest = Schema<"BucketConnectionTestResult">;

/** POST /api/v1/tenants/{id}/bucket/assume-role-policies: the policies a role needs before the saved bucket can switch to it. */
export type AssumeRolePolicies = Schema<"AssumeRolePolicies">;

/** POST /api/v1/tenants/{id}/bucket/gcp-setup: the grants and claim object a Google Cloud Storage bucket needs before it saves. */
export type GCPBucketSetup = Schema<"GCPBucketSetup">;
