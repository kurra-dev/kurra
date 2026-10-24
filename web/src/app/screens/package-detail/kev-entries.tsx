import { useKevMessages } from "@/lib/kev.messages";

import { KevDetail } from "../../lib/kev-detail";
import type { AdvisoryDetail } from "../../lib/types-package-detail";

/**
 * The catalogue's entry for each advisory that has one, under the advisories table: the table carries only the badge,
 * and the facts (what CISA asks for, the due date, the links) live here. Nothing renders when no advisory is on the
 * list, so a version without one is unchanged.
 */
export function KevEntries({
  advisories,
}: {
  advisories: readonly AdvisoryDetail[];
}) {
  const m = useKevMessages();
  const known = advisories.filter((a) => a.kev?.length);
  if (known.length === 0) return null;
  return (
    <section
      aria-label={m.badgeLabel}
      data-slot="kev-entries"
      className="flex min-w-0 flex-col gap-4 border-t border-border-default px-4 py-3"
    >
      <h3 className="m-0 text-small-strong text-fg-default">{m.badgeLabel}</h3>
      {known.map((a) => (
        <div key={a.id} className="flex min-w-0 flex-col gap-2">
          <p className="m-0 text-body-medium">
            {a.title} <span className="font-mono text-fg-muted">{a.id}</span>
          </p>
          {(a.kev ?? []).map((e) => (
            <KevDetail key={e.cve} entry={e} />
          ))}
        </div>
      ))}
    </section>
  );
}
