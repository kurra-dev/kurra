// The organization's private-network allowlist (enterprise/netallowlist), from the generated schema: ranges and
// hostnames a licensed organization excepts from the default block on private addresses.
import type { Schema } from "./api-types";

/** One entry. `prefix` is the canonical form the server stores: a CIDR (`10.20.0.0/16`) or a hostname pattern (`*.corp`). */
export type AllowlistEntry = Schema<"NetworkAllowlistEntry">;

/** The list, oldest first. It is bounded by `meta.limit`, so it comes whole. */
export type AllowlistList = Schema<"NetworkAllowlistList">;

export type AddAllowlistBody = Schema<"CreateNetworkAllowlistEntryRequest">;
