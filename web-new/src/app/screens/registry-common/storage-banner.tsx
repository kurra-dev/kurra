import { InlineAlert } from "@/components/inline-alert";

import { useRegistryCommonMessages } from "./registry-common.messages";

/**
 * Shown on the pages that need the tenant's object storage when it has none. Someone who can change storage (bucket:write)
 * gets a link to set it up; everyone else gets a notice to ask an admin. Nothing can be fetched or published meanwhile.
 */
export function StorageBanner({
  canWrite,
  href,
}: {
  canWrite: boolean;
  href: string;
}) {
  const t = useRegistryCommonMessages();
  return (
    <InlineAlert
      tone="warning"
      insertion="static"
      title={t.storageBannerTitle}
      {...(canWrite
        ? { action: { label: t.storageBannerAction, href } }
        : {})}
    >
      {canWrite ? t.storageBannerBody : `${t.storageBannerBody} ${t.storageBannerNoWrite}`}
    </InlineAlert>
  );
}
