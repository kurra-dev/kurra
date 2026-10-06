// Rules for the Object storage form, and the bucket policy the page shows (internal/api/bucket.go). The server stays the
// authority: these only catch a mistake before the request, and warn about what the server alone can decide.
import type { PublicEndpointStatus } from "../../lib/types-storage";

export type StoragePublicEndpointProblem =
  | "invalid"
  | "credentials"
  | "path"
  | "scheme"
  | "own-host"
  | null;

/**
 * The address clients download from, when it differs from the one kurra uses. Refused here: not an absolute http(s) URL, a
 * user or password in it, a path, query or fragment, and this console's own host or a subdomain of it. http is only warned
 * about (see `publicEndpointUsesHttp`): a deployment may allow it, and only the server knows.
 */
export function validatePublicEndpoint(
  raw: string,
  ownHost: string,
): StoragePublicEndpointProblem {
  const value = raw.trim();
  if (!value) return null;
  let url: URL;
  try {
    url = new URL(value);
  } catch {
    return "invalid";
  }
  if (url.hostname === "") return "invalid";
  if (url.protocol !== "https:" && url.protocol !== "http:") return "scheme";
  if (url.username !== "" || url.password !== "") return "credentials";
  if (
    (url.pathname !== "" && url.pathname !== "/") ||
    url.search !== "" ||
    url.hash !== "" ||
    /[?#]/.test(value)
  )
    return "path";
  const host = url.hostname.toLowerCase().replace(/\.$/, "");
  const own = ownHost.toLowerCase().replace(/\.$/, "");
  if (own && (host === own || host.endsWith(`.${own}`))) return "own-host";
  return null;
}

/** An address that is valid but plain http: signed links would travel unencrypted, and apt and go refuse the redirect. */
export function publicEndpointUsesHttp(raw: string): boolean {
  return /^http:\/\//i.test(raw.trim());
}

/** The S3 endpoint kurra dials: an absolute http(s) URL with a host. The server checks where it resolves. */
export function validateEndpoint(raw: string): "invalid" | null {
  const value = raw.trim();
  if (!value) return null;
  try {
    const url = new URL(value);
    return (url.protocol === "https:" || url.protocol === "http:") &&
      url.hostname !== ""
      ? null
      : "invalid";
  } catch {
    return "invalid";
  }
}

/** arn:aws:iam::<account>:role/<name>, as coarse as the server's own check. */
export function validateRoleArn(raw: string): boolean {
  const value = raw.trim();
  return value.startsWith("arn:aws:iam::") && value.includes(":role/");
}

export const SIGNATURE_AGE_DEFAULT_SECONDS = 600;

export interface PolicyConditions {
  /** Refuse a signed URL older than this many seconds (`s3:signatureAge`). Undefined: no statement. */
  maxAgeSeconds?: number | undefined;
  /** Refuse a signed URL used from outside these ranges (`aws:SourceIp`). Empty: no statement. */
  cidrs?: readonly string[] | undefined;
}

/**
 * The generated bucket policy with the optional conditions added as deny statements. Both apply to presigned URLs only
 * (`s3:authType`), so kurra's own requests keep working. A policy that isn't JSON is returned as it came.
 */
export function composeBucketPolicy(
  policy: string,
  bucket: string,
  { maxAgeSeconds, cidrs = [] }: PolicyConditions,
): string {
  if (maxAgeSeconds === undefined && cidrs.length === 0) return policy;
  let doc: { Statement?: unknown[] };
  try {
    doc = JSON.parse(policy) as { Statement?: unknown[] };
  } catch {
    return policy;
  }
  if (!doc || !Array.isArray(doc.Statement)) return policy;
  const objects = `arn:aws:s3:::${bucket}/*`;
  const presigned = { "s3:authType": "REST-QUERY-STRING" };
  const extra: unknown[] = [];
  if (maxAgeSeconds !== undefined)
    extra.push({
      Sid: "KurraMaxSignedUrlAge",
      Effect: "Deny",
      Principal: "*",
      Action: "s3:GetObject",
      Resource: objects,
      Condition: {
        StringEquals: presigned,
        NumericGreaterThan: { "s3:signatureAge": maxAgeSeconds * 1000 },
      },
    });
  if (cidrs.length > 0)
    extra.push({
      Sid: "KurraSignedUrlSourceIp",
      Effect: "Deny",
      Principal: "*",
      Action: "s3:GetObject",
      Resource: objects,
      Condition: {
        StringEquals: presigned,
        NotIpAddress: { "aws:SourceIp": [...cidrs] },
      },
    });
  return JSON.stringify({ ...doc, Statement: [...doc.Statement, ...extra] }, null, 2);
}

/** A comma, space or newline separated list of ranges, trimmed, in order and without repeats. */
export function parseCidrs(raw: string): string[] {
  return [
    ...new Set(
      raw
        .split(/[\s,]+/)
        .map((s) => s.trim())
        .filter(Boolean),
    ),
  ];
}

/** A whole number of seconds from 1 up; an empty value is "not set". */
export function parseMaxAge(raw: string): number | "invalid" | undefined {
  const value = raw.trim();
  if (!value) return undefined;
  if (!/^\d+$/.test(value)) return "invalid";
  const n = Number(value);
  return n >= 1 ? n : "invalid";
}

/** Whether the public endpoint check passed outright. */
export const publicCheckPassed = (status: PublicEndpointStatus) =>
  status === "ok";
