import { DescriptionListItem } from "@/components/description-list";
import { Link } from "@/components/link";

import type { ArtifactUpstream } from "../../lib/types-package-detail";
import { packageDetailMessages as t } from "./package-detail.messages";
import {
  sourcePackageUrl,
  upstreamConfigUrl,
  upstreamLabel,
} from "./upstream-source";

/** Header link back to the package's page on the public registry; nothing when there is no such page. */
export function SourceLink({
  ecosystem,
  name,
  upstream,
  version,
}: {
  ecosystem: string;
  name: string;
  upstream?: ArtifactUpstream;
  version?: string;
}) {
  const href = sourcePackageUrl(ecosystem, name, upstream, version);
  if (!href || !upstream) return null;
  return (
    <Link
      href={href}
      external
      data-slot="source-link"
      aria-label={t.viewOnSource(name, upstream.name)}
    >
      {t.viewOn(upstream.name)}
    </Link>
  );
}

/**
 * The Cached section's upstream row. Always present: a well-known registry by name and host (linked to the package's
 * page there when the ecosystem has one), a custom upstream by its configured name and host (a mirror: linked to its
 * page under Registry > Mirrors), or an honest "not recorded". A mirror that points at a public host is well-known and
 * also gets an "Open mirror" link.
 */
export function UpstreamFact({
  ecosystem,
  name,
  upstream,
  version,
  ready = true,
}: {
  ecosystem: string;
  name: string;
  upstream?: ArtifactUpstream;
  /** Not needed since a custom upstream is a mirror with an id (no tenant-setting fallback); callers still pass it. */
  tenantId?: string;
  version?: string;
  ready?: boolean;
}) {
  if (!ready) return <DescriptionListItem term={t.upstream} />;
  if (!upstream) {
    return (
      <DescriptionListItem term={t.upstream}>
        <span data-slot="upstream-unknown" className="text-fg-muted">
          {t.upstreamUnknown}
        </span>
      </DescriptionListItem>
    );
  }
  const label = upstreamLabel(upstream);
  const source = sourcePackageUrl(ecosystem, name, upstream, version);
  const config = upstreamConfigUrl(upstream);
  return (
    <DescriptionListItem term={t.upstream}>
      <span data-slot="upstream-source" data-well-known={upstream.well_known}>
        {source ? (
          <Link href={source} external aria-label={t.viewOnSource(name, label)}>
            {label}
          </Link>
        ) : config ? (
          <Link href={config} aria-label={t.openMirror(upstream.name)}>
            {label}
          </Link>
        ) : (
          label
        )}
        {source && config ? (
          <>
            {" "}
            <Link href={config} aria-label={t.openMirror(upstream.name)}>
              {t.openMirrorShort}
            </Link>
          </>
        ) : null}
      </span>
    </DescriptionListItem>
  );
}
