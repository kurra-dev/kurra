import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import {
  Drawer,
  DrawerBody,
  DrawerClose,
  DrawerContent,
  DrawerDescription,
  DrawerFooter,
  DrawerHeader,
  DrawerTitle,
} from "@/components/drawer";

import type { BlockedEntry } from "../../lib/types-blocked";
import {
  BlockDecisionPill,
  EntryDetail,
  packageIdentity,
  useBlockedMessages,
} from "../blocked-packages";
import { useOrgBlockedMessages } from "./org-blocked-packages.messages";

export interface OrgEntryDrawerProps {
  entry: BlockedEntry;
  tenantName: string;
  zone: string;
  onClose: () => void;
}

/** One refused version from the organization list: read-only, built from the row (the org API has no single-entry read). */
export function OrgEntryDrawer({
  entry,
  tenantName,
  zone,
  onClose,
}: OrgEntryDrawerProps) {
  const t = useBlockedMessages();
  const o = useOrgBlockedMessages();
  return (
    <Drawer
      variant="inspector"
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DrawerContent data-slot="org-blocked-drawer" dismissOnOutsidePress>
        <DrawerHeader scope={<Chip>{t.scope(tenantName)}</Chip>}>
          <DrawerTitle>{packageIdentity(entry)}</DrawerTitle>
          <DrawerDescription>{o.drawerDescription}</DrawerDescription>
          <BlockDecisionPill decision={entry.decision} gate={entry.gate} />
        </DrawerHeader>
        <DrawerBody>
          <EntryDetail entry={entry} zone={zone} />
        </DrawerBody>
        <DrawerFooter>
          <DrawerClose asChild>
            <Button variant="secondary">{t.closeAction}</Button>
          </DrawerClose>
        </DrawerFooter>
      </DrawerContent>
    </Drawer>
  );
}
