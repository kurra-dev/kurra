// Response shapes of the tenant's object storage API (internal/api/bucket.go): the S3-compatible bucket a tenant keeps its
// cached and published artifacts in.

export type BucketAuthMode = "assume_role" | "static";

/** GET and PUT /api/v1/tenants/{id}/bucket. Nothing in it is secret: the secret access key is write-only. */
export interface TenantBucket {
  tenant_id: string;
  bucket: string;
  region: string;
  auth_mode: BucketAuthMode;
  endpoint?: string;
  force_path_style?: boolean;
  /** The address presigned URLs are signed for, when clients reach storage at a different address than kurra does. */
  public_endpoint?: string;
  allow_private_endpoint?: boolean;
  /** assume_role only. */
  role_arn?: string;
  external_id?: string;
  /** static only: an identifier, not a credential. */
  access_key_id?: string;
  created_at: string;
  /** assume_role only: paste as the role's trust policy. */
  trust_policy?: string;
  /** assume_role only: paste as the bucket's own policy (already includes s3:ListBucket). */
  bucket_policy?: string;
  /** Whether this storage can mint presigned URLs, which the redirect delivery mode needs. */
  can_presign: boolean;
  /** Whether the tenant has stored anything. Once it has, the bucket name is fixed and the config can't be deleted. */
  has_content: boolean;
}

/** The body of PUT /api/v1/tenants/{id}/bucket. `secret_access_key` is write-only and needed on every PUT in static mode. */
export interface SetBucketInput {
  bucket: string;
  region: string;
  auth_mode: BucketAuthMode;
  endpoint?: string;
  public_endpoint?: string;
  allow_private_endpoint?: boolean;
  force_path_style?: boolean;
  role_arn?: string;
  access_key_id?: string;
  secret_access_key?: string;
}

export type PublicEndpointStatus =
  | "ok"
  | "signature_mismatch"
  | "access_denied"
  | "tls_error"
  | "dns_error"
  | "timeout"
  | "unreachable"
  | "error"
  | "not_checked"
  | "cannot_presign";

/** The public-endpoint half of a connection test. */
export interface PublicEndpointCheck {
  status: PublicEndpointStatus;
  host?: string;
  /** A sentence from the server that explains `status`. */
  message: string;
  /** A presigned GET of a small object: a bearer URL that expires at `probe_expires_at`. */
  probe_url?: string;
  probe_expires_at?: string;
  curl_command?: string;
}

/** POST /api/v1/tenants/{id}/bucket/test-connection. Always a 200: `ok` says whether the endpoint check passed. */
export interface BucketConnectionTest {
  ok: boolean;
  /** Why the endpoint check failed. */
  reason?: string;
  can_presign: boolean;
  public_endpoint: PublicEndpointCheck;
}
