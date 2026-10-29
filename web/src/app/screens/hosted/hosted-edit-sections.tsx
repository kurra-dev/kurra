import type { Registry } from "../../lib/types-registries";
import { ClientIpRangesSection } from "../registry-common/client-ip-ranges";
import { EditSectionsNote } from "../registry-common/edit-section";
import { SigningKeysSection } from "../registry-common/signing-keys-section";
import { ReservationsSection } from "./reservations-section";

/**
 * What a hosted registry's Edit page has below its form: the reserved names, the signing keys and the client IP ranges,
 * whose changes are made on the spot rather than saved with the form. The drawer shows the registry and nothing more.
 * `focusKey` is the signing key a link pointed at: the page scrolls to the keys and marks it.
 */
export function HostedEditSections({
  registry,
  tenantId,
  tenantName,
  canAdmin,
  canAccess,
  licensedClientIp,
  focusKey,
}: {
  registry: Registry;
  tenantId: string;
  tenantName: string;
  canAdmin: boolean;
  /** Holds `upstream_access:write`: the client IP ranges' routes need it. */
  canAccess: boolean;
  /** The license includes client IP ranges. */
  licensedClientIp: boolean;
  focusKey?: string | undefined;
}) {
  return (
    <div className="grid min-w-0 gap-6">
      <EditSectionsNote />
      <ReservationsSection
        registry={registry}
        tenantId={tenantId}
        tenantName={tenantName}
        canAdmin={canAdmin}
      />
      <SigningKeysSection
        registry={registry}
        tenantId={tenantId}
        tenantName={tenantName}
        canAdmin={canAdmin}
        focusKey={focusKey}
      />
      <ClientIpRangesSection
        registry={registry}
        tenantId={tenantId}
        tenantName={tenantName}
        canManage={canAccess}
        licensed={licensedClientIp}
      />
    </div>
  );
}
