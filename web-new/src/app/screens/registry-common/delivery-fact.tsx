import {
  DescriptionListItem,
} from "@/components/description-list";

import type { Registry } from "../../lib/types-registries";
import { useRegistryCommonMessages } from "./registry-common.messages";

/**
 * The details panel's Delivery fact: the configured mode and where it comes from, and, when the mode actually used differs,
 * what happens instead and why. Draws nothing for a response with no delivery answer (an older server).
 */
export function DeliveryFact({ registry }: { registry: Registry }) {
  const t = useRegistryCommonMessages();
  const d = registry.delivery;
  if (!d) return null;
  return (
    <DescriptionListItem term={t.factDelivery}>
      <span className="grid gap-1">
        <span>{t.deliveryValue(d.mode, t.deliverySource(d.source))}</span>
        {d.effective !== d.mode ? (
          <span className="text-small text-fg-muted">
            {t.deliveryEffective(d.effective)}
            {d.reason ? ` ${d.reason}` : ""}
          </span>
        ) : null}
      </span>
    </DescriptionListItem>
  );
}
