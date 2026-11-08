import { useState } from "react";

import { Button } from "@/components/button";
import { InlineAlert } from "@/components/inline-alert";

import type { ImageEvaluation } from "../../lib/types-package-detail";
import { notCheckedGroups, purlLabel } from "./image-evaluation-model";
import { usePackageDetailMessages } from "./package-detail.messages";

/**
 * Reasons whose detail names something the package line does not: the OS package that installed it, or the
 * distribution or release with no usable data. Elsewhere it repeats the name or says "missing".
 */
const DETAIL_NAMES_SOURCE = new Set([
  "covered_by_os_package",
  "no_advisory_source",
  "unmatchable",
  "unknown_release",
]);

/** Said above a container image's advisories while it is checked again. */
export function ImageStaleNote() {
  const t = usePackageDetailMessages();
  return (
    <div className="px-4 pt-3">
      <InlineAlert tone="info">{t.imageStale}</InlineAlert>
    </div>
  );
}

/**
 * The packages of a container image that were not checked against advisory data, by reason, so an image is never
 * read as clean for packages nothing is known about. The packages themselves are listed on request.
 */
export function ImageNotChecked({ image }: { image: ImageEvaluation }) {
  const t = usePackageDetailMessages();
  const [open, setOpen] = useState(false);
  const groups = notCheckedGroups(image);
  if (groups.length === 0) return null;
  const total = groups.reduce((n, g) => n + g.packages.length, 0);
  const listId = "image-not-checked-packages";
  return (
    <section
      data-slot="image-not-checked"
      aria-labelledby="image-not-checked-heading"
      className="flex flex-col gap-2 border-t border-border-default px-4 py-3"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h4
          id="image-not-checked-heading"
          className="m-0 text-small-strong text-fg-default"
        >
          {t.imageNotChecked}{" "}
          <span className="font-normal text-fg-muted">{total}</span>
        </h4>
        <Button
          aria-expanded={open}
          aria-controls={listId}
          onClick={() => setOpen((o) => !o)}
        >
          {open ? t.imageHidePackages : t.imageShowPackages}
        </Button>
      </div>
      <ul id={listId} className="m-0 flex list-none flex-col gap-2 p-0">
        {groups.map((g) => (
          <li key={g.code} className="text-small text-fg-muted">
            {t.imageNotCheckedReason(g.code, g.packages.length)}
            {open ? (
              <ul className="m-0 mt-1 flex list-none flex-col gap-0.5 ps-4 font-mono">
                {g.packages.map((p) => (
                  <li key={p.purl} title={p.purl}>
                    {purlLabel(p.purl)}
                    {p.detail && DETAIL_NAMES_SOURCE.has(g.code) ? (
                      <span className="font-sans"> ({p.detail})</span>
                    ) : null}
                  </li>
                ))}
              </ul>
            ) : null}
          </li>
        ))}
      </ul>
    </section>
  );
}
