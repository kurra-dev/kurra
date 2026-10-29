import { useEffect, useRef, useState } from "react";

import { Button } from "@/components/button";
import { Icon } from "@/components/icon";

import type { Registry } from "../../lib/types-registries";
import { EditSection } from "./edit-section";
import { AddKeyDialog } from "./signing-keys-form";
import { SigningKeysPanel } from "./signing-keys-page";
import { useSigningKeysMessages } from "./signing-keys.messages";

/**
 * A registry's signing keys as a section of its Edit page, below the form: the keys are registered and revoked on the
 * spot rather than saved with the form. `focusKey` is the signing key a link pointed at (a verified file's Trust row, or
 * the tenant's Signing keys page): the page scrolls here and marks it.
 */
export function SigningKeysSection({
  registry,
  tenantId,
  tenantName,
  canAdmin,
  focusKey,
}: {
  registry: Registry;
  tenantId: string;
  tenantName: string;
  canAdmin: boolean;
  focusKey?: string | undefined;
}) {
  const t = useSigningKeysMessages();
  const section = useRef<HTMLElement>(null);
  const [adding, setAdding] = useState(false);
  useEffect(() => {
    if (focusKey) section.current?.scrollIntoView?.({ block: "start" });
  }, [focusKey]);
  // Keys can be revoked in any state, but a removed registry takes no new one.
  const addUnavailable =
    registry.state === "active" ? undefined : t.addInactive;
  return (
    <EditSection
      ref={section}
      id="registry-signing-keys"
      title={t.title}
      description={registry.kind === "hosted" ? t.introHosted : t.introMirror}
      action={
        canAdmin ? (
          <Button
            leading={<Icon name="plus" size={16} />}
            onClick={() => setAdding(true)}
            {...(addUnavailable
              ? { unavailable: { reason: addUnavailable } }
              : {})}
          >
            {t.add}
          </Button>
        ) : null
      }
    >
      <SigningKeysPanel
        registry={registry}
        tenantId={tenantId}
        tenantName={tenantName}
        canAdmin={canAdmin}
        focusKey={focusKey}
      />
      {canAdmin ? (
        <AddKeyDialog
          open={adding}
          onOpenChange={setAdding}
          registry={registry}
          tenantId={tenantId}
          tenantName={tenantName}
        />
      ) : null}
    </EditSection>
  );
}
