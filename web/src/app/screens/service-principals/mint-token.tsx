import { Button } from "@/components/button";
import type { NavigationBlocker } from "@/components/create-edit-form";
import { InlineAlert } from "@/components/inline-alert";
import { Spinner } from "@/components/loading-indicator";
import { StickyScope } from "@/components/sticky-regions";

import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useTenantMe } from "../../lib/auth";
import { usePermissionCatalog, useTenantRoles } from "../../lib/queries/roles";
import { useMintServicePrincipalToken } from "../../lib/queries/service-principals";
import type { MyToken } from "../../lib/types-account";
import type { ServicePrincipal } from "../../lib/types-service-principals";
import { KeyList, TokenForm } from "../account/token-form";
import { policyFromMe } from "../account/token-lifetime";
import { useTokenMessages } from "../account/tokens.messages";
import {
  mintCatalog,
  mintRefusal,
  roleRegistryKeys,
} from "./service-principals-model";
import { useServicePrincipalsMessages } from "./service-principals.messages";

export interface MintTokenProps {
  principal: ServicePrincipal;
  canWrite: boolean;
  navigationBlocker?: NavigationBlocker;
  onCancel: () => void;
  /** Created: the page closes and the secret is shown once. */
  onCreated: (token: MyToken) => void;
}

/**
 * Create a token owned by a service principal, with the personal token form: only registry permissions within the
 * principal's role and held by the caller are offered, and the server's refusals land where they can be fixed.
 */
export function MintToken({
  principal,
  canWrite,
  navigationBlocker,
  onCancel,
  onCreated,
}: MintTokenProps) {
  const t = useServicePrincipalsMessages();
  const tokenCopy = useTokenMessages();
  const apiCopy = useApiErrorCopy();
  const me = useTenantMe();
  const usable = canWrite && !principal.disabled;
  const catalog = usePermissionCatalog(usable);
  const roles = useTenantRoles(
    me.tenant.id,
    usable && me.permissions.includes("roles:read"),
  );
  const mint = useMintServicePrincipalToken(me.tenant.id, principal.id);

  if (!canWrite || principal.disabled) {
    return (
      <InlineAlert
        tone={canWrite ? "warning" : "info"}
        title={canWrite ? t.mintOffTitle : t.mintNoWriteTitle}
        action={{ label: t.backToPrincipal, onClick: onCancel }}
      >
        {canWrite ? t.createTokenOff : t.needsWrite}
      </InlineAlert>
    );
  }
  if (catalog.isError) {
    return (
      <InlineAlert tone="error" insertion="dynamic">
        <strong>{tokenCopy.catalogLoadFailed}.</strong>{" "}
        <span>{apiCopy(catalog.error).reason}</span>{" "}
        <Button onClick={() => void catalog.refetch()}>{t.retry}</Button>
      </InlineAlert>
    );
  }
  // Custom roles are read only to learn a custom ceiling's permissions; publisher and reader come from the catalog.
  if (!catalog.data || roles.isLoading) {
    return (
      <div className="flex min-h-40 items-center justify-center">
        <Spinner label={tokenCopy.loadingPermissions} />
      </div>
    );
  }
  const roleKeys = roleRegistryKeys(principal.role, roles.data, catalog.data);

  return (
    <StickyScope>
      <TokenForm
        catalog={mintCatalog(catalog.data, roleKeys)}
        held={me.permissions}
        tenantId={me.tenant.id}
        tenantName={me.tenant.name}
        policy={policyFromMe(me)}
        {...(navigationBlocker ? { navigationBlocker } : {})}
        copy={{
          nameHelp: t.mintNameHelp,
          permissionsHelp: t.mintPermissionsHelp,
          nothingToGive: t.mintNothingToGive,
          publishUnavailable: t.mintPublishUnavailable,
          registryNote: false,
        }}
        note={
          roleKeys === null ? (
            <InlineAlert tone="info">{t.mintRoleUnknown}</InlineAlert>
          ) : null
        }
        explainError={(error) => {
          const r = mintRefusal(error);
          switch (r?.kind) {
            case "outside-role":
              return {
                message: (
                  <>
                    <strong>{t.outsideRoleTitle}</strong>
                    <span className="block">{t.outsideRole(r.keys.length)}</span>
                    <KeyList keys={r.keys} />
                  </>
                ),
              };
            case "not-registry":
              return {
                message: (
                  <>
                    <span className="block">
                      {t.notRegistry(r.keys.length)}
                    </span>
                    <KeyList keys={r.keys} />
                  </>
                ),
              };
            case "disabled":
              return { message: t.mintOff };
            case "gone":
              return { message: t.gone };
            case "registry-not-held":
              return {
                message: t.registryNotHeld,
                fields: { registries: t.registryNotHeld },
              };
            default:
              return null;
          }
        }}
        onCreate={async (input) => {
          const token = await mint.mutateAsync(input);
          return { ...token, tenant_name: me.tenant.name };
        }}
        onCancel={onCancel}
        onCreated={onCreated}
      />
    </StickyScope>
  );
}
