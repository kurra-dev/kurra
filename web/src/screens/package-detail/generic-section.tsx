import type { ArtifactDetail } from "@/lib/types";
import { formatBytes } from "@/lib/utils";
import { Card, CardTitle } from "@/components/ui/card";
import { NotAvailableBanner } from "@/components/not-available-banner";
import { LocalDateTime } from "@/components/local-time";
import { ChecksumRow, VulnerabilitiesCard, type FileDetailsQuery } from "./cells";
import { displayPath } from "./format";
import { PyPIFilesTable, type PyPIRow } from "./file-tables";

// GenericSection is PackageDetail's fallback shape — every ecosystem that
// isn't docker/helm's digest-addressed manifest view (OCISection) or one
// of the real-Version multi-file ecosystems (MultiFileSection): npm,
// nuget, cargo, and PyPI's own client-side reconstruction of the same
// two-card grid (see parsePyPIFilename's doc).
export function GenericSection({
  isPyPI,
  pypiRows,
  multiFileDetails,
  selected,
  onSelect,
  artifact: a,
}: {
  isPyPI: boolean;
  pypiRows: PyPIRow[];
  multiFileDetails: FileDetailsQuery[];
  selected?: { version: string; path: string };
  onSelect: (version: string, path: string) => void;
  artifact?: ArtifactDetail;
}) {
  return (
    <div className={isPyPI ? "grid gap-4 lg:grid-cols-[1.35fr_0.65fr]" : "grid gap-4 lg:grid-cols-[1.1fr_0.9fr]"}>
      <div className="min-w-0 space-y-4">
        {isPyPI && (
          <Card>
            <CardTitle className="mb-3">Files</CardTitle>
            <PyPIFilesTable rows={pypiRows} details={multiFileDetails} selected={selected} onSelect={onSelect} />
          </Card>
        )}
        {a && !isPyPI && (
          <Card>
            <CardTitle className="mb-3">Metadata</CardTitle>
            <dl className="grid grid-cols-2 gap-3 text-sm">
              {/* Versionless ecosystems (npm/PyPI's version already
                  lives in the filename below; docker/helm have no
                  version at all) have nothing else identifying this
                  exact row — Path is a container image's manifest/
                  blob digest, the one thing that actually names what's
                  on screen. Spans both columns: it can run long (a
                  "sha256:…" digest, a full Terraform provider archive
                  URL). */}
              <div className="col-span-2">
                <dt className="text-text-muted">Path</dt>
                <dd className="break-all font-mono text-xs">{a.path ? displayPath(a.path) : "(none)"}</dd>
              </div>
              <div>
                <dt className="text-text-muted">Size</dt>
                <dd>{formatBytes(a.size_bytes)}</dd>
              </div>
              {a.platform && (
                <div>
                  <dt className="text-text-muted">Platform</dt>
                  <dd className="font-mono">{a.platform}</dd>
                </div>
              )}
              <div>
                <dt className="text-text-muted">Downloads</dt>
                <dd>{a.download_count.toLocaleString()}</dd>
              </div>
              <div>
                <dt className="text-text-muted">Cached</dt>
                <dd><LocalDateTime iso={a.cached_at} /></dd>
              </div>
              <div>
                <dt className="text-text-muted">Last accessed</dt>
                <dd><LocalDateTime iso={a.last_accessed_at} /></dd>
              </div>
            </dl>

            <div className="mt-4 space-y-2">
              <ChecksumRow label="sha256" value={a.checksums.sha256} />
              <ChecksumRow label="sha1" value={a.checksums.sha1} />
              <ChecksumRow label="sri" value={a.checksums.sri} />
            </div>
          </Card>
        )}
      </div>

      <div className="min-w-0 space-y-4">
        {a && (
          <>
            <Card>
              <CardTitle className="mb-3">Vulnerabilities</CardTitle>
              <VulnerabilitiesCard vulnerabilities={a.vulnerabilities} />
            </Card>
            {/* "Signature verification," not "Attestations" — this
                card is provenance-based, not ecosystem-based (see
                PackageSearch.dc.html's page-3 header note): every
                package GenericSection ever renders is proxied from a
                real upstream today (npm/nuget/cargo/pypi have no
                published-package detection yet — see
                PackageSelfPublished.dc.html, not started), so
                "Attestations" (build-provenance data, self-published
                only) never applies here. */}
            <Card>
              <CardTitle className="mb-3">Signature verification</CardTitle>
              <NotAvailableBanner reason={a.attestations.reason} />
            </Card>
          </>
        )}
      </div>
    </div>
  );
}
