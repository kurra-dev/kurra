import { Chip } from "@/components/chip-scoped-label";
import {
  Drawer,
  DrawerBody,
  DrawerContent,
  DrawerDescription,
  DrawerHeader,
  DrawerPageLink,
  DrawerTitle,
} from "@/components/drawer";
import { InlineAlert } from "@/components/inline-alert";
import { Skeleton } from "@/components/skeleton";

import { APIError } from "../../lib/api";
import { useAdvisoryRow } from "../../lib/queries/advisories";
import { useAdvisoriesMessages } from "./advisories.messages";
import { AdvisoryList } from "./advisory-list";
import {
  coordinate,
  isImage,
  packageHref,
  parseRowId,
  type AdvisoryRow,
} from "./rows";

export interface AdvisoriesDrawerProps {
  tenantID: string;
  tenantName: string;
  /** The row the URL names (its `rowId`). */
  id: string;
  /** That row, when it is on the page loaded: its header shows while every advisory loads. */
  row: AdvisoryRow | undefined;
  onClose: () => void;
  /** Go to a page of this app (the row's package page). */
  onOpen: (href: string) => void;
}

/**
 * One row's advisories in a drawer beside the list, with a link to its package page. The list carries only a row's
 * most severe advisories, so the drawer reads them all.
 */
export function AdvisoriesDrawer({
  tenantID,
  tenantName,
  id,
  row,
  onClose,
  onOpen,
}: AdvisoriesDrawerProps) {
  const t = useAdvisoriesMessages();
  const full = useAdvisoryRow(tenantID, parseRowId(id));
  const r = full.data?.data ?? row?.row;
  const status = full.isPending ? "loading" : full.isError ? "error" : "ready";
  const missing = full.error instanceof APIError && full.error.status === 404;
  const href = r ? packageHref(r) : undefined;
  return (
    <Drawer
      variant="inspector"
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DrawerContent data-slot="advisories-drawer" dismissOnOutsidePress>
        <DrawerHeader scope={<Chip>{t.drawerScope(tenantName)}</Chip>}>
          <DrawerTitle className="font-mono wrap-anywhere">
            {r ? coordinate(r) : t.drawerFallbackTitle}
          </DrawerTitle>
          {r ? (
            <DrawerDescription>
              {t.drawerDescription(r.advisory_count)}
            </DrawerDescription>
          ) : null}
          {href ? (
            <DrawerPageLink
              href={href}
              onClick={(e) => {
                if (e.button === 0 && !e.metaKey && !e.ctrlKey && !e.shiftKey) {
                  e.preventDefault();
                  onOpen(href);
                }
              }}
            >
              {t.openPackage}
            </DrawerPageLink>
          ) : null}
        </DrawerHeader>
        <DrawerBody>
          {r && status === "ready" ? (
            <div className="flex min-w-0 flex-col gap-3">
              {isImage(r) && r.stale ? (
                <p className="m-0 text-small text-fg-muted">{t.detailStale}</p>
              ) : null}
              <AdvisoryList
                advisories={r.advisories ?? []}
                total={r.advisory_count}
                caption={coordinate(r)}
              />
            </div>
          ) : missing ? (
            <p className="m-0 text-body text-fg-muted">{t.drawerMissing}</p>
          ) : status === "loading" ? (
            <div
              role="status"
              aria-label={t.drawerLoading}
              className="grid gap-2"
            >
              <Skeleton style={{ width: "60%" }} />
              <Skeleton style={{ width: "80%" }} />
              <Skeleton style={{ width: "40%" }} />
            </div>
          ) : status === "error" ? (
            <InlineAlert tone="error" title={t.loadErrorTitle} />
          ) : (
            <p className="m-0 text-body text-fg-muted">{t.drawerMissing}</p>
          )}
        </DrawerBody>
      </DrawerContent>
    </Drawer>
  );
}
