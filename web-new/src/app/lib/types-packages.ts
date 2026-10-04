// Search page types, copied from web/src/lib/types.ts (the response shapes of internal/api's handlers).

// The ecosystems the search filter accepts, as the server names them (docker, not oci).
export const PACKAGE_SEARCH_ECOSYSTEMS = [
  "apk",
  "cargo",
  "composer",
  "docker",
  "go",
  "helm",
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
export interface PackageSummary {
  ecosystem: string;
  name: string;
  version_count: number;
  last_accessed_at: string;
  download_count: number;
}

export interface ListMeta {
  next_cursor?: string;
  has_more: boolean;
}

export interface PackagesPage {
  data: PackageSummary[];
  meta: ListMeta;
}

// The cold start only needs to know whether these exist, so only the fields it reads are typed.
export interface CredentialRow {
  id: string;
  ecosystem: string;
}

export interface TokenRow {
  id: string;
  name: string;
}

// GET /tenants/{id}/bucket: a 404 (not_found) means no bucket is configured.
export interface BucketInfo {
  bucket: string;
}
