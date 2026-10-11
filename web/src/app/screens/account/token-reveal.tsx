import { Chip } from "@/components/chip-scoped-label";
import { SecretRevealDialog } from "@/components/secret-reveal";

import { Timestamp } from "../../lib/timestamp";
import type { MyToken } from "../../lib/types-account";
import { useAccountMessages } from "./account.messages";
import { useTokenMessages } from "./tokens.messages";

const TOKEN_PREFIX = "kurra_";

/**
 * A new token's secret, shown once in its own dialog after the form page closes. The summary is the access the server
 * recorded, not what the form asked for, and the real expiry.
 */
export function TokenReveal({
  token,
  tenantName,
  zone,
  onDone,
}: {
  token: MyToken;
  tenantName: string;
  zone: string;
  onDone: () => void;
}) {
  const t = useAccountMessages();
  const access = useTokenMessages();
  const { permissions, registry_scope, registry_ids } = token.scope;
  return (
    <SecretRevealDialog
      open
      onOpenChange={(open) => {
        if (!open) onDone();
      }}
      kind="token"
      title={t.revealTitle}
      secret={token.plaintext ?? ""}
      prefix={TOKEN_PREFIX}
      tenant={<Chip>{t.createScope(tenantName)}</Chip>}
      meta={{
        name: token.name,
        scope:
          registry_scope === "selected"
            ? access.accessSelected(permissions.length, registry_ids.length)
            : access.accessAll(permissions.length),
        expiry: token.expires_at ? (
          <Timestamp iso={token.expires_at} timeZone={zone} />
        ) : (
          t.noExpiry
        ),
      }}
      metaLabels={{
        name: t.summaryName,
        scope: access.revealAccessLabel,
        expiry: t.summaryExpires,
      }}
      hideClipboardReminder
      messages={{
        oneTimeNotice: () => t.revealNotice,
        doneUnavailableReason: () => t.revealDoneReason,
      }}
      snippets={[]}
      onCleared={() => undefined}
      onDone={onDone}
    />
  );
}
