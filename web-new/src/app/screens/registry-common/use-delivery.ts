import { useAuth } from "../../lib/auth";
import {
  useDeliveryCapabilities,
  useInheritedDeliveryMode,
} from "../../lib/queries/registries";
import { storageStateOf, useTenantBucket } from "../../lib/queries/storage";
import type {
  DeliveryCapability,
  RegistryAddressing,
  RegistryKind,
} from "../../lib/types-registries";
import type { DeliveryContext } from "./settings-model";

/** The permissions the delivery mode control reads its surroundings with. */
export const DELIVERY_PERM = {
  bucket: "bucket:read",
  settings: "settings:read",
} as const;

/**
 * The tenant side of the delivery mode control: its default (settings:read) and whether its storage can presign
 * (bucket:read). Someone without a permission gets no hint from it, and the server decides on save.
 */
export function useDeliveryContext(
  tenantId: string,
  capability: DeliveryCapability | undefined,
): DeliveryContext {
  const { me } = useAuth();
  const bucket = useTenantBucket(
    tenantId,
    me.permissions.includes(DELIVERY_PERM.bucket),
  );
  const inherited = useInheritedDeliveryMode(
    tenantId,
    me.permissions.includes(DELIVERY_PERM.settings),
  );
  const state = storageStateOf(bucket);
  return {
    capability,
    inherited: inherited.data,
    storage:
      state === "ready"
        ? bucket.data?.can_presign === false
          ? "cannot-presign"
          : "ready"
        : state,
  };
}

/** What the capability table says about a registry that doesn't exist yet (the Add form). */
export function useCreateCapability(
  ecosystem: string,
  kind: RegistryKind,
  addressing: RegistryAddressing,
): DeliveryCapability | undefined {
  const table = useDeliveryCapabilities();
  return table.data?.find(
    (e) =>
      e.ecosystem === ecosystem &&
      e.kind === kind &&
      e.addressing === addressing,
  )?.capability;
}
