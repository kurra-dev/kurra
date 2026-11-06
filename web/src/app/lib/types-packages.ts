// Shapes of the package search endpoint and the cold-start probes (internal/api/artifacts.go), from the generated schema.
import type { Schema } from "./api-types";

// The ecosystems the search filter accepts, as the server names them (docker, not oci). The schema types an
// ecosystem as a plain string, so this list is the UI's own.
export const PACKAGE_SEARCH_ECOSYSTEMS = [
  "apk",
  "apt",
  "cargo",
  "composer",
  "docker",
  "go",
  "helm",
  "homebrew",
  "maven",
  "npm",
  "nuget",
  "pypi",
  "rpm",
  "rubygems",
  "terraform",
] as const;

// Wire-level query of GET /tenants/{id}/artifacts: one snake_case field per catalog filter field. Every field
// is a comma-separated OR list except the min_/max_/*_after/*_before ranges. not_ fields exclude.
export interface PackageSearchParams {
  ecosystem?: string;
  not_ecosystem?: string;
  // Narrow to the packages published to a hosted registry (hosted) or cached by a mirror (mirror). One of the two
  // at most: the server refuses both, since mirror=true is hosted=false.
  hosted?: boolean;
  mirror?: boolean;
  name?: string;
  not_name?: string;
  version?: string;
  not_version?: string;
  platform?: string;
  not_platform?: string;
  path?: string;
  not_path?: string;
  upstream?: string;
  not_upstream?: string;
  sha256?: string;
  sha1?: string;
  sha?: string;
  min_size_bytes?: number;
  max_size_bytes?: number;
  min_download_count?: number;
  max_download_count?: number;
  // *_after/*_before are RFC3339 timestamps.
  cached_after?: string;
  cached_before?: string;
  accessed_after?: string;
  accessed_before?: string;
  limit?: number;
}

// One result row: one per (ecosystem, name) however many versions are cached.
export type PackageSummary = Schema<"PackageSummary">;

export type ListMeta = Schema<"PaginationMeta">;

// The spec has no schema for the list envelope (the handler documents an inline object).
export interface PackagesPage {
  data: PackageSummary[];
  meta: ListMeta;
}

// The cold start only needs to know whether these exist, so only the fields it reads are typed.
export type CredentialRow = Pick<Schema<"UpstreamCredential">, "id">;

// GET /tenants/{id}/bucket: a 404 (not_found) means no bucket is configured.
export type BucketInfo = Pick<Schema<"Bucket">, "bucket">;
