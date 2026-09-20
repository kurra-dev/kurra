import { Fragment } from "react";
import { ChevronRight } from "lucide-react";
import { toast } from "sonner";

import { cn, formatBytes } from "@/lib/utils";
import type { ArtifactDetail, OCIImageTag, OCIManifestEntry } from "@/lib/types";
import type { SBOMFilter, useDownloadSBOM, useRetrySBOM, useSBOMStatus } from "@/lib/queries/sbom";
import type { useOCIChartMetadata } from "@/lib/queries/oci-images";
import type { useEntitlements } from "@/lib/queries/org";
import { EnterprisePanel } from "@/components/enterprise-panel";
import { NotAvailableBanner } from "@/components/not-available-banner";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
} from "@/components/ui/table";
import { LocalDateTime } from "@/components/local-time";
import { ChecksumRow, VulnerabilitiesCard } from "./cells";
import { displayPath, helmChartContentLabel } from "./format";

// OCISection is PackageDetail's docker/helm-shaped view — a container/
// chart's identity, digest-addressed layers/chart contents, and (behind
// an enterprise entitlement) an auto-generated SBOM. See
// PackageDetailOCI.dc.html/PackageDetailHelm.dc.html.
export function OCISection({
  manifestDigest,
  imageSizeBytes,
  artifact: a,
  currentTag,
  isHelmChart,
  manifestEntries,
  layerHistoryByPosition,
  expandedChildDigest,
  onExpandedChildDigestChange,
  childManifestLoading,
  childEntries,
  childIsHelmChart,
  childLayerHistoryByPosition,
  chartMetadata,
  entitlements,
  sbomStatus,
  downloadSBOM,
  retrySBOM,
  canRetrySBOM,
  sbomFilter,
}: {
  manifestDigest: string;
  imageSizeBytes: number;
  artifact?: ArtifactDetail;
  currentTag?: OCIImageTag;
  isHelmChart: boolean;
  manifestEntries: OCIManifestEntry[];
  layerHistoryByPosition: Map<number, string>;
  expandedChildDigest: string | null;
  onExpandedChildDigestChange: (digest: string | null) => void;
  childManifestLoading: boolean;
  childEntries: OCIManifestEntry[];
  childIsHelmChart: boolean;
  childLayerHistoryByPosition: Map<number, string>;
  chartMetadata: ReturnType<typeof useOCIChartMetadata>;
  entitlements: ReturnType<typeof useEntitlements>;
  sbomStatus: ReturnType<typeof useSBOMStatus>;
  downloadSBOM: ReturnType<typeof useDownloadSBOM>;
  retrySBOM: ReturnType<typeof useRetrySBOM>;
  canRetrySBOM: boolean;
  sbomFilter: SBOMFilter;
}) {
  return (
    <div className="grid gap-4 lg:grid-cols-[1.1fr_0.9fr]">
      <div className="min-w-0 space-y-4">
        {/* One merged card, not a separate "Image" + "Metadata" pair —
            a container/chart's identity *is* its digest, so
            PackageDetailOCI.dc.html/PackageDetailHelm.dc.html fold
            tag/digest in with size/pulls/access stats. Compressed size
            comes from the manifest's own layers (imageSizeBytes), so it
            shows even for the common case of a tag pulled straight
            through with no cached_artifacts row of its own — pulls/
            cached/checksum still fall back to identity-only fields for
            that case — see manifestDigest's doc — never fabricating
            the rest. */}
        {manifestDigest ? (
          <>
            <Card>
              <CardTitle className="mb-3">Metadata</CardTitle>
              <dl className="grid grid-cols-2 gap-3 text-sm">
                <div className="col-span-2">
                  <dt className="text-text-muted">Manifest digest</dt>
                  <dd className="break-all font-mono text-xs">{manifestDigest}</dd>
                </div>
                {imageSizeBytes > 0 && (
                  <div>
                    <dt className="text-text-muted">Compressed size</dt>
                    <dd>{formatBytes(imageSizeBytes)}</dd>
                  </div>
                )}
                {a ? (
                  <>
                    <div>
                      <dt className="text-text-muted">Pulls</dt>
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
                  </>
                ) : (
                  <>
                    {currentTag && (
                      <div>
                        <dt className="text-text-muted">Resolved</dt>
                        <dd><LocalDateTime iso={currentTag.resolved_at} /></dd>
                      </div>
                    )}
                    {currentTag?.media_type && (
                      <div>
                        <dt className="text-text-muted">Media type</dt>
                        <dd className="font-mono text-xs">{currentTag.media_type}</dd>
                      </div>
                    )}
                  </>
                )}
              </dl>
              {a ? (
                <div className="mt-4">
                  <ChecksumRow label="sha256" value={a.checksums.sha256} />
                </div>
              ) : (
                <p className="mt-4 text-xs text-text-muted">
                  This image was pulled by tag and relayed straight through to the client. As a result Kurra never stored
                  its own manifest bytes, so there's no checksum/download history for it. Its
                  layers below are cached independently.
                </p>
              )}
            </Card>
            <Card>
              <CardTitle className="mb-3">{isHelmChart ? "Chart contents" : "Layers"}</CardTitle>
              {manifestEntries.length === 0 ? (
                <NotAvailableBanner reason="kurra hasn't recorded this manifest's structure yet." />
              ) : (
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>{isHelmChart ? "Layer" : "Role"}</TableHead>
                      {isHelmChart ? (
                        <TableHead>Media type</TableHead>
                      ) : (
                        <TableHead>Digest</TableHead>
                      )}
                      <TableHead>Size</TableHead>
                      {!isHelmChart && <TableHead>Created by</TableHead>}
                      {!isHelmChart && <TableHead>Vulnerabilities</TableHead>}
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {manifestEntries.map((e: OCIManifestEntry) => {
                      const columnCount = !isHelmChart ? 5 : 3;
                      const expanded = e.role === "manifest" && expandedChildDigest === e.digest;
                      return (
                        <Fragment key={`${e.role}-${e.position}`}>
                          <TableRow
                            className={e.role === "manifest" ? "cursor-pointer" : undefined}
                            onClick={
                              e.role === "manifest"
                                ? () => onExpandedChildDigestChange(expanded ? null : e.digest)
                                : undefined
                            }
                          >
                            <TableCell className="whitespace-nowrap">
                              <span className="inline-flex items-center gap-1">
                                {e.role === "manifest" && (
                                  <ChevronRight
                                    className={cn("h-3.5 w-3.5 text-text-muted transition-transform", expanded && "rotate-90")}
                                  />
                                )}
                                {e.role === "manifest"
                                  ? e.platform || "manifest"
                                  : isHelmChart
                                    ? helmChartContentLabel(e.role)
                                    : e.role}
                              </span>
                            </TableCell>
                            {isHelmChart ? (
                              <TableCell className="whitespace-nowrap font-mono text-xs text-text-muted">
                                {e.media_type}
                              </TableCell>
                            ) : (
                              <TableCell className="break-all font-mono text-xs">{e.digest}</TableCell>
                            )}
                            <TableCell className="whitespace-nowrap">{formatBytes(e.size_bytes)}</TableCell>
                            {!isHelmChart && (
                              <TableCell
                                className="max-w-xs truncate font-mono text-xs text-text-muted"
                                title={e.role === "layer" ? layerHistoryByPosition.get(e.position) : undefined}
                              >
                                {e.role === "layer" ? layerHistoryByPosition.get(e.position) ?? "—" : "—"}
                              </TableCell>
                            )}
                            {!isHelmChart && (
                              <TableCell className="whitespace-nowrap text-text-muted">not scanned</TableCell>
                            )}
                          </TableRow>
                          {expanded && (
                            <TableRow key={`${e.digest}-expanded`} className="hover:bg-transparent">
                              <TableCell colSpan={columnCount} className="bg-surface-alt p-0">
                                {childManifestLoading ? (
                                  <div className="px-4 py-3 text-xs text-text-muted">Loading {e.platform || "manifest"}'s layers…</div>
                                ) : childEntries.length === 0 ? (
                                  <div className="px-4 py-3 text-xs text-text-muted">
                                    kurra hasn't recorded this platform's manifest structure yet.
                                  </div>
                                ) : (
                                  <Table>
                                    <TableBody>
                                      {childEntries.map((ce: OCIManifestEntry) => (
                                        <TableRow key={`${ce.role}-${ce.position}`}>
                                          <TableCell className="whitespace-nowrap pl-8 text-text-muted">{ce.role}</TableCell>
                                          <TableCell className="break-all font-mono text-xs">{ce.digest}</TableCell>
                                          <TableCell className="whitespace-nowrap">{formatBytes(ce.size_bytes)}</TableCell>
                                          {!childIsHelmChart && (
                                            <TableCell
                                              className="max-w-xs truncate font-mono text-xs text-text-muted"
                                              title={ce.role === "layer" ? childLayerHistoryByPosition.get(ce.position) : undefined}
                                            >
                                              {ce.role === "layer" ? childLayerHistoryByPosition.get(ce.position) ?? "—" : "—"}
                                            </TableCell>
                                          )}
                                          <TableCell className="whitespace-nowrap text-text-muted">not scanned</TableCell>
                                        </TableRow>
                                      ))}
                                    </TableBody>
                                  </Table>
                                )}
                              </TableCell>
                            </TableRow>
                          )}
                        </Fragment>
                      );
                    })}
                  </TableBody>
                </Table>
              )}
            </Card>
            {isHelmChart && (
              <Card>
                <CardTitle className="mb-3">Chart metadata</CardTitle>
                {chartMetadata.isLoading ? (
                  <Skeleton className="h-24 w-full" />
                ) : chartMetadata.data?.found ? (
                  <dl className="grid grid-cols-2 gap-3 text-sm">
                    <div>
                      <dt className="text-text-muted">Chart version</dt>
                      <dd className="font-mono text-xs">{chartMetadata.data.data.version}</dd>
                    </div>
                    <div>
                      <dt className="text-text-muted">App version</dt>
                      <dd className="font-mono text-xs">{chartMetadata.data.data.app_version || "—"}</dd>
                    </div>
                    {chartMetadata.data.data.description && (
                      <div className="col-span-2">
                        <dt className="text-text-muted">Description</dt>
                        <dd>{chartMetadata.data.data.description}</dd>
                      </div>
                    )}
                    {chartMetadata.data.data.dependencies.length > 0 && (
                      <div className="col-span-2">
                        <dt className="text-text-muted">Dependencies</dt>
                        <dd className="font-mono text-xs">
                          {chartMetadata.data.data.dependencies
                            .map((d) => (d.version ? `${d.name} ${d.version}` : d.name))
                            .join(", ")}
                        </dd>
                      </div>
                    )}
                    {chartMetadata.data.data.maintainers.length > 0 && (
                      <div className="col-span-2">
                        <dt className="text-text-muted">Maintainers</dt>
                        <dd>
                          {chartMetadata.data.data.maintainers.map((m) => m.email || m.name).join(", ")}
                        </dd>
                      </div>
                    )}
                  </dl>
                ) : (
                  <NotAvailableBanner reason="kurra hasn't parsed this chart's Chart.yaml yet — pulled before this existed, or its config blob was never downloaded." />
                )}
              </Card>
            )}
            {manifestDigest && (
              <EnterprisePanel
                title="SBOM"
                description="Automatically generated CycloneDX bill of materials for this image/chart."
                unlocked={entitlements.data?.sbom}
                loading={entitlements.isLoading}
                upsell="Upgrade to auto-generate an SBOM for every image and chart you pull."
              >
                {sbomStatus.isLoading ? (
                  <Skeleton className="h-16 w-full" />
                ) : sbomStatus.data?.status === "ready" ? (
                  <div className="flex flex-wrap items-center gap-3">
                    <Badge variant="success">Ready</Badge>
                    <span className="text-sm text-text-muted">
                      {sbomStatus.data.format}
                      {sbomStatus.data.size_bytes ? ` · ${formatBytes(sbomStatus.data.size_bytes)}` : ""}
                      {sbomStatus.data.generated_at && (
                        <> · <LocalDateTime iso={sbomStatus.data.generated_at} /></>
                      )}
                    </span>
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={downloadSBOM.isPending}
                      onClick={() =>
                        downloadSBOM.mutate(sbomFilter, {
                          onSuccess: (result) => {
                            if (result.status === "ok") {
                              window.open(result.url, "_blank", "noopener,noreferrer");
                            } else {
                              toast.error(result.reason);
                            }
                          },
                          onError: (err) => toast.error(`Couldn't get a download link: ${(err as Error).message}`),
                        })
                      }
                    >
                      Download
                    </Button>
                  </div>
                ) : sbomStatus.data?.status === "failed" ? (
                  canRetrySBOM ? (
                    <div className="flex flex-wrap items-center gap-3">
                      <Badge variant="danger">Failed</Badge>
                      {sbomStatus.data.error && (
                        <span className="text-sm text-text-muted">{sbomStatus.data.error}</span>
                      )}
                      <Button
                        size="sm"
                        variant="outline"
                        disabled={retrySBOM.isPending}
                        onClick={() =>
                          retrySBOM.mutate(sbomFilter, {
                            onSuccess: () => toast.success("SBOM generation retried"),
                            onError: (err) => toast.error(`Couldn't retry: ${(err as Error).message}`),
                          })
                        }
                      >
                        Retry
                      </Button>
                    </div>
                  ) : (
                    // An ordinary member has no actionable next step for
                    // a failed generation — see the SBOM design's
                    // "Failed generation" section — so the panel just
                    // renders nothing rather than a dead-end error.
                    <NotAvailableBanner reason="SBOM generation hasn't completed for this artifact yet." />
                  )
                ) : sbomStatus.data?.status === "pending" ? (
                  <span className="text-sm text-text-muted">Generating…</span>
                ) : (
                  <NotAvailableBanner reason="SBOM generation hasn't been triggered for this artifact yet." />
                )}
              </EnterprisePanel>
            )}
          </>
        ) : (
          a && (
            // A blob row selected directly with no known manifest/tag
            // above it (see manifestDigest's doc) — rare, but real:
            // falls back to the same shape the non-OCI Metadata card
            // below uses rather than rendering an empty "Manifest
            // digest" field with nothing to show under it.
            <Card>
              <CardTitle className="mb-3">Metadata</CardTitle>
              <dl className="grid grid-cols-2 gap-3 text-sm">
                <div className="col-span-2">
                  <dt className="text-text-muted">Path</dt>
                  <dd className="break-all font-mono text-xs">{a.path ? displayPath(a.path) : "(none)"}</dd>
                </div>
                <div>
                  <dt className="text-text-muted">Size</dt>
                  <dd>{formatBytes(a.size_bytes)}</dd>
                </div>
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
              <div className="mt-4">
                <ChecksumRow label="sha256" value={a.checksums.sha256} />
              </div>
            </Card>
          )
        )}
      </div>
      <div className="min-w-0 space-y-4">
        {a && (
          <>
            <Card>
              <CardTitle className="mb-3">Vulnerabilities</CardTitle>
              <VulnerabilitiesCard vulnerabilities={a.vulnerabilities} />
            </Card>
            {/* "Signature verification," not "Attestations" — see
                generic-section.tsx's identical comment. docker/helm
                pulls are always proxied today. */}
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
