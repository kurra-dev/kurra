// The organization's private-network allowlist (enterprise/netallowlist): ranges and hostnames a licensed organization
// excepts from the default block on private addresses.

/** One entry. `prefix` is the canonical form the server stores. */
export interface AllowlistEntry {
  id: string;
  organization_id: string;
  /** A CIDR (`10.20.0.0/16`) or a hostname pattern (`artifactory.corp`, `*.corp`). */
  prefix: string;
  /** May be empty. */
  description: string;
  /** The user who added it; empty when there was none. */
  created_by: string;
  /** Their display name (their email without a name); empty without a user. */
  created_by_name: string;
  /** RFC 3339, UTC. */
  created_at: string;
}

/** The list, oldest first. It is bounded by `meta.limit`, so it comes whole. */
export interface AllowlistList {
  data: AllowlistEntry[];
  meta: { total: number; limit: number };
}

export interface AddAllowlistBody {
  prefix: string;
  description?: string;
}
