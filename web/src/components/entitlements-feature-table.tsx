import { Check, X } from "lucide-react";

import type { Entitlements } from "@/lib/types";
import { FEATURE_CATALOG } from "@/lib/entitlements";
import {
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
} from "@/components/ui/table";

// EntitlementsFeatureTable renders FEATURE_CATALOG against a fetched
// Entitlements response — the Included/Not-included row shape usage.tsx
// originated. Shared with org/index.tsx's own Entitlements card so the
// two "what does this org's license enable" surfaces (org-wide, on Org
// settings; this tenant's own view of it, on Usage & entitlements) stay
// pixel-identical instead of drifting into two slightly different tables.
export function EntitlementsFeatureTable({
  entitlements,
}: {
  entitlements: Entitlements;
}) {
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Feature</TableHead>
          <TableHead>Included</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {FEATURE_CATALOG.map((feature) => {
          const enabled = Boolean(entitlements[feature.key]);
          return (
            <TableRow key={feature.key}>
              <TableCell>
                <div className="font-medium text-text">{feature.label}</div>
                <div className="text-xs text-text-muted">{feature.description}</div>
              </TableCell>
              <TableCell>
                {enabled ? (
                  <span
                    className="inline-flex items-center gap-1.5 text-sm font-medium text-success"
                    aria-label={`${feature.label}: included`}
                  >
                    <Check className="h-4 w-4" aria-hidden="true" />
                    Included
                  </span>
                ) : (
                  <span
                    className="inline-flex items-center gap-1.5 text-sm text-text-muted"
                    aria-label={`${feature.label}: not included`}
                  >
                    <X className="h-4 w-4" aria-hidden="true" />
                    Not included
                  </span>
                )}
              </TableCell>
            </TableRow>
          );
        })}
      </TableBody>
    </Table>
  );
}
