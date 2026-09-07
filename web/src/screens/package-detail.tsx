import { Fragment, useEffect, useState, type ReactNode } from "react";
import { ChevronRight, Copy } from "lucide-react";
import { toast } from "sonner";
import { AlertTriangle } from "lucide-react";

import { useAuth } from "@/lib/auth";
import { cn, formatBytes } from "@/lib/utils";
import {
  useArtifact,
  useArtifactDetails,
  useDownloadArtifact,
  usePackageVersions,
  type ArtifactParams,
} from "@/lib/queries/packages";
import {
  useOCIChartMetadata,
  useOCIImageHistory,
  useOCIImageTags,
  useOCIManifest,
} from "@/lib/queries/oci-images";
import { useSBOMStatus, useDownloadSBOM, useRetrySBOM } from "@/lib/queries/sbom";
import type { ArtifactDetail, ArtifactSummary, OCIManifestEntry, SigningKey } from "@/lib/types";
import {
  useSetGovernanceOverride,
  useClearGovernanceOverride,
} from "@/lib/queries/governance";
import { useEntitlements } from "@/lib/queries/org";
import type { GovernanceDecision } from "@/lib/types";
import { PageHeader } from "@/components/page-header";
import { NotAvailableBanner } from "@/components/not-available-banner";
import { EnterprisePanel } from "@/components/enterprise-panel";
import { ActionsMenu } from "@/components/actions-menu";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Card, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { Alert, AlertDescription } from "@/components/ui/alert";
import {
  Select,
  SelectTrigger,
  SelectValue,
  SelectContent,
  SelectItem,
} from "@/components/ui/select";
import {
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
} from "@/components/ui/table";
import { ConfirmDeleteDialog } from "@/components/confirm-delete-dialog";
import { LocalDate, LocalDateTime } from "@/components/local-time";

// Ecosystems whose cached rows are docker/helm-style digest-addressed
// manifests/blobs (see manifestDigestOf) — share the same "only sha256
// matters" Metadata card and a Layers/Chart-contents table instead of the
// generic single-checksum-set card.
const OCI_ECOSYSTEMS = new Set(["docker", "helm"]);

// Ecosystems that already cache more than one file per version under a
// real, correctly-set Version (registry.Artifact.Version) — terraform's
// per-platform archives, maven's jar/sources/javadoc/pom, go's info/mod/
// zip triple. These get a Files/Platforms table showing every cached row
// for the selected version at once instead of hiding all but one behind
// the Platform selector. PyPI belongs here in spirit (npm/pypi/docker/
// helm never set Version at all) but needs its own client-side grouping
// reconstruction first — handled separately, see parsePyPIFilename.
const MULTI_FILE_ECOSYSTEMS = new Set(["terraform", "maven", "go"]);

// manifestPathPrefix is how a manifest row's Path is always shaped — see
// registry.Artifact.Path's doc — and is also the synthetic Path this
// screen builds for a tag selection, which has no cached_artifacts row
// of its own to read a real Path from (see manifestDigestOf's doc).
const manifestPathPrefix = "manifests/";

// manifestDigestOf returns path's digest when it's a manifest row
// ("manifests/sha256:…"), else "". Used both to detect "is the current
// selection a container/Helm image" and to drive the Layers panel's
// lookup — a manifest's structure is addressed by digest, not by the
// tag a user happened to pick it through.
function manifestDigestOf(path: string | undefined): string {
  return path?.startsWith(manifestPathPrefix) ? path.slice(manifestPathPrefix.length) : "";
}

// helmChartContentLabel names a Helm chart's Chart contents row the way
// PackageDetailHelm.dc.html does — a chart has exactly two layers, its
// config blob and its one content layer (see HelmMechanicsBanner) —
// falling back to the raw role for anything else so this stays a no-op
// for docker's Role column, which never calls it.
function helmChartContentLabel(role: OCIManifestEntry["role"]): string {
  switch (role) {
    case "layer":
      return "Chart archive";
    case "config":
      return "Chart config";
    default:
      return role;
  }
}

function ChecksumRow({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex items-center justify-between gap-2 rounded-[var(--radius)] border border-border-strong bg-surface-alt px-3 py-2">
      <div className="min-w-0">
        <div className="text-[10px] font-semibold uppercase tracking-wide text-text-muted">
          {label}
        </div>
        <code className="block truncate font-mono text-xs">{value}</code>
      </div>
      <Button
        type="button"
        size="icon"
        variant="outline"
        aria-label="Copy"
        title="Copy"
        onClick={() => {
          navigator.clipboard?.writeText(value);
          toast.success("Copied to clipboard");
        }}
      >
        <Copy />
      </Button>
    </div>
  );
}

const GOVERNANCE_BADGE_VARIANT = {
  allow: "success",
  block: "danger",
  quarantine: "outline",
} as const;

// Same decision vocabulary as Governance, since both wrap policy.Verdict
// server-side — but see the Reputation panel below for why it's a
// separate, read-only card rather than GovernanceStatus reused.
const REPUTATION_BADGE_VARIANT = {
  allow: "success",
  block: "danger",
  quarantine: "outline",
} as const;

// selectionKey/parseSelectionKey pack a version+path pair into the single
// string value Radix's Select needs — version alone isn't a unique row
// identity. Terraform's adapter is the sharpest example of why: its
// Artifact.Path is the whole opaque upstream download URL, one per OS/
// arch, so "hashicorp/random" v3.9.0 can have several cached rows that
// all share the version string but differ by path and platform (see
// internal/registry/registry.go's Artifact.Platform doc). Selecting by
// version text alone and always looking up path "" — what this screen
// did before this fix — 404s the moment a real row's path isn't empty.
// "\x1f" (unit separator) matches internal/catalog/postgres's own cursor
// encoding, chosen for the same reason: vanishingly unlikely to appear in
// either a version string or an upstream URL.
function selectionKey(version: string, path: string): string {
  return version + "\x1f" + path;
}

function parseSelectionKey(key: string): { version: string; path: string } {
  const [version, path = ""] = key.split("\x1f");
  return { version: version ?? "", path };
}

// groupKey is what the Version selector actually groups/identifies rows
// by: the real version when the ecosystem sets one, falling back to path
// when it doesn't. npm/PyPI/docker/helm never set Version at all
// (registry.Artifact.Version's doc — a real cached row's version is
// legitimately "" for these), so grouping by the raw version string
// collapsed every one of a repo's manifests/blobs into one blank entry;
// path is always the real distinguishing identity there (a manifest or
// blob digest). Every ecosystem that does set a real version (nuget,
// maven, cargo, go modules, Terraform) is completely unaffected — this
// only changes behavior when version is already empty.
function groupKey(v: { version: string; path: string }): string {
  return v.version || v.path;
}

// distinctVersions collapses versionList (one row per cached
// ecosystem/name/version/path) down to one entry per groupKey, keeping
// each group's first (most-recently-cached) row — that's what the
// Version selector offers; picking among rows that share a group is the
// Platform selector's job below. Exported (along with its siblings) so
// this selection logic is unit-testable without driving a real Radix
// Select open/close in jsdom, which needs more DOM shims than it's
// worth chasing in a test.
export function distinctVersions(list: ArtifactSummary[]): ArtifactSummary[] {
  const seen = new Set<string>();
  const out: ArtifactSummary[] = [];
  for (const v of list) {
    const key = groupKey(v);
    if (!seen.has(key)) {
      seen.add(key);
      out.push(v);
    }
  }
  return out;
}

// rowsForVersion's `version` argument is really a groupKey (see above) —
// callers passing a real, non-empty version string get exactly the same
// result either way, since groupKey only ever falls back to path when
// version is empty.
export function rowsForVersion(list: ArtifactSummary[], version: string): ArtifactSummary[] {
  return list.filter((v) => groupKey(v) === version);
}

// platformLabel prefers the real platform value the backend now records
// (see registry.Artifact.Platform's doc) and only falls back to guessing
// a filename out of path for rows cached before that existed. Doubles as
// the Version selector's own label fallback for a blank version (see
// versionLabel) — the same "last path segment, else the raw path" guess
// reads just as sensibly there (a digest, a tarball filename) as it does
// for an actual platform archive name.
// lastPathSegment is the filename/leaf a path ends in — the same "last
// segment, else the raw path" extraction platformLabel already did
// inline, pulled out so the multi-file tables (Filename/File columns)
// below can reuse it without a platform label's ecosystem-specific
// fallback logic.
export function lastPathSegment(path: string): string {
  const segments = path.split("/").filter(Boolean);
  return segments[segments.length - 1] || path;
}

export function platformLabel(v: ArtifactSummary): string {
  if (v.platform) return v.platform;
  return lastPathSegment(v.path) || "(unspecified)";
}

// mavenClassifier reads a jar/pom's classifier straight off its filename
// — internal/api/maven.go's adapter sets a real Version already, so
// unlike PyPI there's no grouping bug to route around, just a filename to
// label (gson-2.10.1-sources.jar → "sources", gson-2.10.1.pom → "pom").
export function mavenClassifier(path: string): "sources" | "javadoc" | "pom" | "none" {
  const filename = lastPathSegment(path);
  if (filename.endsWith(".pom")) return "pom";
  if (filename.endsWith("-sources.jar")) return "sources";
  if (filename.endsWith("-javadoc.jar")) return "javadoc";
  return "none";
}

// goFileRole labels one of the module proxy protocol's fixed three rows
// (docs/go/api.md) — internal/api/gomod.go sets Path to literally "info"/
// "mod"/"zip", nothing to parse.
export function goFileRole(path: string): string {
  switch (path) {
    case "info":
      return "Version metadata (JSON)";
    case "mod":
      return "go.mod contents";
    case "zip":
      return "Module source archive";
    default:
      return path;
  }
}

// parsePyPIFilename reconstructs a PyPI-cached file's version (and, for a
// wheel, its python/abi/platform tag) from its filename — a client-side
// workaround, not a fix: internal/api/pypi.go never sets
// registry.Artifact.Version, so every cached file's real Version is "",
// and the generic version selector's path-fallback grouping
// (see groupKey) shows one raw hash-path "version" per file instead of
// one entry per release. See PackageDetailPyPI.dc.html's "Grouping gap"
// card for the same diagnosis — the real fix belongs in the adapter, not
// here. Best-effort: a package name containing a run of characters that
// also looks like a version-ish token can still mis-split; good enough
// for a detail-page display, not a source of truth.
//
// The name/version boundary is matched with a PEP 503-loose pattern (the
// package name with each run of -_. treated as interchangeable,
// case-insensitively) rather than normalizing the whole filename first —
// normalizing would collapse a real version's dots ("1.26.4") into
// dashes right along with the name's, corrupting it before it's even
// split out.
export function parsePyPIFilename(
  pkgName: string,
  filename: string,
): { version: string; type: "sdist" | "wheel" | "other"; tag: string } {
  let type: "sdist" | "wheel" | "other" = "other";
  let stem = filename;
  if (filename.endsWith(".whl")) {
    type = "wheel";
    stem = filename.slice(0, -".whl".length);
  } else if (filename.endsWith(".tar.gz")) {
    type = "sdist";
    stem = filename.slice(0, -".tar.gz".length);
  } else if (filename.endsWith(".zip")) {
    type = "sdist";
    stem = filename.slice(0, -".zip".length);
  } else {
    return { version: "", type, tag: "" };
  }

  const escapedName = pkgName.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const namePattern = escapedName.replace(/[-_.]+/g, "[-_.]+");
  const match = stem.match(new RegExp(`^${namePattern}[-_.]+(.+)$`, "i"));
  if (!match) return { version: "", type, tag: "" };

  const parts = (match[1] ?? "").split("-");
  const version = parts[0] ?? "";
  const tag = type === "wheel" ? parts.slice(1).join("-") : "";
  return { version, type, tag };
}

// displayPath strips a leading "http://"/"https://" for the Metadata
// card's Path field. Terraform's Path is the full opaque upstream
// download URL (see registry.Artifact.Path's doc) — the scheme is dead
// weight for a human scanning the field, and every other ecosystem's
// Path (a filename, a manifest/blob digest) never had one to strip
// anyway. Display-only: the underlying path value used for version
// selection/lookup (selectionKey, groupKey, the artifact query itself)
// is never touched.
export function displayPath(path: string): string {
  return path.replace(/^https?:\/\//, "");
}

// versionLabel is what the Version selector displays — the real version
// when there is one, never a blank string.
export function versionLabel(v: ArtifactSummary): string {
  return v.version || platformLabel(v);
}

function truncateHash(hash: string): string {
  return hash.length > 20 ? `${hash.slice(0, 8)}...${hash.slice(-8)}` : hash;
}

// Sha256Cell renders one multi-file table row's checksum — sourced from
// useArtifactDetails, one extra per-row lookup, since ArtifactSummary (the
// list/versions rows the table is otherwise built from) never carries
// checksums, only a single fully-looked-up ArtifactDetail row does.
function Sha256Cell({ query }: { query: { data?: ArtifactDetail; isLoading: boolean } }) {
  if (query.isLoading) {
    return <span className="text-xs text-text-muted">Loading…</span>;
  }
  const sha256 = query.data?.checksums.sha256;
  if (!sha256) {
    return <span className="text-xs text-text-muted">—</span>;
  }
  return (
    <div className="flex items-center gap-2">
      <code className="font-mono text-xs">{truncateHash(sha256)}</code>
      <Button
        type="button"
        size="icon"
        variant="outline"
        aria-label="Copy"
        title="Copy"
        onClick={() => {
          navigator.clipboard?.writeText(sha256);
          toast.success("Copied to clipboard");
        }}
      >
        <Copy />
      </Button>
    </div>
  );
}

// attestationReasonPattern picks the GPG key fingerprint and verification
// timestamp out of a "verified" attestations.reason string — matches
// terraformAttestationStatus's Sprintf exactly (internal/api/
// terraform_attestation.go): "SHA256SUMS + GPG signature verified against
// key <fingerprint> at <RFC3339 timestamp>". reason is otherwise
// free-text/not machine-parsed (see types.ts's VerifiedAttestation doc),
// so a backend wording change just falls back to the plain string below —
// this only styles the two dynamic pieces, never blocks on parsing them.
const attestationReasonPattern = /^(.*\bkey )([0-9A-Fa-f]+)(\s+at\s+)(\S+)$/;

// renderAttestationReason re-renders attestations.reason with the key
// fingerprint in an inline code block (it's illegible as running prose)
// and the timestamp through LocalDateTime (local time, UTC on hover) —
// see attestationReasonPattern's doc for why a plain string still ends up
// here on a parse miss.
function renderAttestationReason(reason: string): ReactNode {
  const match = attestationReasonPattern.exec(reason);
  if (!match) return reason;
  // Every group is mandatory in attestationReasonPattern (no "?"), so a
  // successful match guarantees all four are set — TS's
  // noUncheckedIndexedAccess just can't see that through a capture array.
  const [prefix, key, middle, timestamp] = [match[1]!, match[2]!, match[3]!, match[4]!];
  return (
    <>
      {prefix}
      <code className="rounded-[var(--radius)] bg-surface-alt px-1 py-0.5 font-mono text-xs">
        {key}
      </code>
      {middle}
      <LocalDateTime iso={timestamp} />
    </>
  );
}

// AttestationCell renders one multi-file table row's signature-
// verification status — same per-row lookup as Sha256Cell, since
// ArtifactSummary never carries it either. "Not verified" covers both a
// row kurra genuinely hasn't checked (every non-Terraform ecosystem, or
// a Terraform archive cached before this feature existed) and one still
// loading its detail — the tooltip (query.data's real reason, once
// loaded) is what distinguishes them.
function AttestationCell({ query }: { query: { data?: ArtifactDetail; isLoading: boolean } }) {
  if (query.isLoading) {
    return <span className="text-xs text-text-muted">Loading…</span>;
  }
  const attestations = query.data?.attestations;
  if (attestations?.status === "verified") {
    return (
      <span title={attestations.reason}>
        <Badge variant="success">Verified</Badge>
      </span>
    );
  }
  return (
    <span className="text-xs text-text-muted" title={attestations?.reason}>
      Not verified
    </span>
  );
}

// SigningKeyPanel shows the public identity of the PGP key that verified
// a Terraform provider archive's SHASUMS file (api.signingKey, alongside
// renderAttestationReason's fingerprint/timestamp) — the same fields
// `gpg --list-keys` would show for that key, so a viewer can tell who
// they're trusting rather than just a bare fingerprint. Name/Email are
// absent when the key's primary user ID doesn't carry them; Expires
// reads "Never" rather than "—" since a missing expires_at is a real,
// meaningful fact about the key (no expiration set), not missing data.
function SigningKeyPanel({ signingKey }: { signingKey: SigningKey }) {
  return (
    <dl className="mt-3 grid grid-cols-2 gap-3 rounded-[var(--radius)] border border-border-strong bg-surface-alt p-3 text-sm sm:grid-cols-3">
      {signingKey.name && (
        <div>
          <dt className="text-text-muted">Name</dt>
          <dd>{signingKey.name}</dd>
        </div>
      )}
      {signingKey.email && (
        <div>
          <dt className="text-text-muted">Created</dt>
          <dd>
            <LocalDate iso={signingKey.created_at} />
          </dd>
        </div>
      )}
      <div>
        <dt className="text-text-muted">Key ID</dt>
        <dd className="break-all font-mono text-xs">{signingKey.key_id}</dd>
      </div>
      <div>
        <dt className="text-text-muted">Email</dt>
        <dd className="break-all font-mono text-xs">{signingKey.email}</dd>
      </div>
      <div>
        <dt className="text-text-muted">Expires</dt>
        <dd>{signingKey.expires_at ? <LocalDate iso={signingKey.expires_at} /> : "Never"}</dd>
      </div>
    </dl>
  );
}

// selectableRowProps is the click-to-select + highlight behavior every
// multi-file table row shares — selecting a row targets it for Download
// (via ActionsMenu) and Governance exactly the way the Version/Platform
// selectors above already do, via the same applySelection.
function selectableRowProps(isSelected: boolean, onClick: () => void) {
  return {
    onClick,
    "aria-selected": isSelected,
    className: cn("cursor-pointer", isSelected && "bg-surface-alt"),
  };
}

type FileDetailsQuery = { data?: ArtifactDetail; isLoading: boolean };

// VerificationFileRow shows one cached SHASUMS/signature file (see
// terraformProviderVerificationFileHandler's doc) in the Signature
// verification card — filename, its own sha256 (of the file kurra
// cached, not a claim about what it verifies), and a download link.
// Same layout/actions as ChecksumRow's copy button, download instead of
// copy since there's a real cached blob behind it, not just a hash
// string.
function VerificationFileRow({
  row,
  detail,
  onDownload,
}: {
  row: ArtifactSummary;
  detail: FileDetailsQuery;
  onDownload: () => void;
}) {
  return (
    <div className="flex items-center justify-between gap-2 rounded-[var(--radius)] border border-border-strong bg-surface-alt px-3 py-2">
      <div className="min-w-0">
        <div className="text-[10px] font-semibold uppercase tracking-wide text-text-muted">
          {lastPathSegment(row.path)}
        </div>
        <code className="block truncate font-mono text-xs">
          {detail.isLoading ? "Loading…" : (detail.data?.checksums.sha256 ?? "—")}
        </code>
      </div>
      <Button type="button" size="sm" variant="outline" onClick={onDownload}>
        Download
      </Button>
    </div>
  );
}

function isRowSelected(
  row: { version: string; path: string },
  selected: { version: string; path: string } | undefined,
): boolean {
  return Boolean(selected) && selected!.version === row.version && selected!.path === row.path;
}

// TerraformPlatformsTable — one row per cached os_arch archive
// (registry.Artifact.Platform), replacing the Platform selector's
// one-at-a-time dropdown with all of a version's platforms at once. See
// PackageDetailTerraform.dc.html.
function TerraformPlatformsTable({
  rows,
  details,
  selected,
  onSelect,
}: {
  rows: ArtifactSummary[];
  details: FileDetailsQuery[];
  selected?: { version: string; path: string };
  onSelect: (version: string, path: string) => void;
}) {
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>OS / Arch</TableHead>
          <TableHead>Filename</TableHead>
          <TableHead>Size</TableHead>
          <TableHead>SHA256</TableHead>
          <TableHead>Downloads</TableHead>
          <TableHead>Verified</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.map((row, i) => (
          <TableRow
            key={row.path}
            {...selectableRowProps(isRowSelected(row, selected), () => onSelect(row.version, row.path))}
          >
            <TableCell className="whitespace-nowrap font-mono text-xs">{platformLabel(row)}</TableCell>
            <TableCell className="whitespace-nowrap font-mono text-xs">{lastPathSegment(row.path)}</TableCell>
            <TableCell className="whitespace-nowrap">{formatBytes(row.size_bytes)}</TableCell>
            <TableCell>
              <Sha256Cell query={details[i] ?? { isLoading: true }} />
            </TableCell>
            <TableCell className="whitespace-nowrap">{row.download_count.toLocaleString()}</TableCell>
            <TableCell>
              <AttestationCell query={details[i] ?? { isLoading: true }} />
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

// MavenFilesTable — a jar's sources/javadoc/pom siblings side-by-side
// instead of one at a time behind the Platform selector; every value
// already comes from the same rows/lookups the generic page already
// fetches. See PackageDetailMaven.dc.html.
function MavenFilesTable({
  rows,
  details,
  selected,
  onSelect,
}: {
  rows: ArtifactSummary[];
  details: FileDetailsQuery[];
  selected?: { version: string; path: string };
  onSelect: (version: string, path: string) => void;
}) {
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>File</TableHead>
          <TableHead>Classifier</TableHead>
          <TableHead>Size</TableHead>
          <TableHead>SHA256</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.map((row, i) => (
          <TableRow
            key={row.path}
            {...selectableRowProps(isRowSelected(row, selected), () => onSelect(row.version, row.path))}
          >
            <TableCell className="whitespace-nowrap font-mono text-xs">{lastPathSegment(row.path)}</TableCell>
            <TableCell>
              <span className="inline-flex rounded border border-border bg-surface-alt px-1.5 py-0.5 text-[10px] font-semibold text-text-muted">
                {mavenClassifier(row.path)}
              </span>
            </TableCell>
            <TableCell className="whitespace-nowrap">{formatBytes(row.size_bytes)}</TableCell>
            <TableCell>
              <Sha256Cell query={details[i] ?? { isLoading: true }} />
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

// GoFilesTable — the module proxy protocol's fixed info/mod/zip triple
// surfaced all at once; the .mod row's checksum in particular is what a
// supply-chain review wants without pulling the full .zip first. See
// PackageDetailGo.dc.html.
function GoFilesTable({
  rows,
  details,
  selected,
  onSelect,
}: {
  rows: ArtifactSummary[];
  details: FileDetailsQuery[];
  selected?: { version: string; path: string };
  onSelect: (version: string, path: string) => void;
}) {
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>File</TableHead>
          <TableHead>Role</TableHead>
          <TableHead>Size</TableHead>
          <TableHead>SHA256</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.map((row, i) => (
          <TableRow
            key={row.path}
            {...selectableRowProps(isRowSelected(row, selected), () => onSelect(row.version, row.path))}
          >
            <TableCell className="whitespace-nowrap font-mono text-xs">
              {row.version}.{row.path}
            </TableCell>
            <TableCell className="whitespace-nowrap">{goFileRole(row.path)}</TableCell>
            <TableCell className="whitespace-nowrap">{formatBytes(row.size_bytes)}</TableCell>
            <TableCell>
              <Sha256Cell query={details[i] ?? { isLoading: true }} />
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

// PyPIRow is versionList's raw ArtifactSummary plus the filename this
// screen reconstructed a version/type/tag from (see parsePyPIFilename).
type PyPIRow = ArtifactSummary & { parsed: { version: string; type: "sdist" | "wheel" | "other"; tag: string } };

// PyPIFilesTable — one release's sdist + wheels grouped by the
// reconstructed version, matching PackageDetailPyPI.dc.html.
function PyPIFilesTable({
  rows,
  details,
  selected,
  onSelect,
}: {
  rows: PyPIRow[];
  details: FileDetailsQuery[];
  selected?: { version: string; path: string };
  onSelect: (version: string, path: string) => void;
}) {
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>File</TableHead>
          <TableHead>Type</TableHead>
          <TableHead>Tag</TableHead>
          <TableHead>Size</TableHead>
          <TableHead>SHA256</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.map((row, i) => (
          <TableRow
            key={row.path}
            {...selectableRowProps(isRowSelected(row, selected), () => onSelect(row.version, row.path))}
          >
            <TableCell className="whitespace-nowrap font-mono text-xs">{lastPathSegment(row.path)}</TableCell>
            <TableCell>
              <span className="inline-flex rounded border border-border bg-surface-alt px-1.5 py-0.5 text-[10px] font-semibold text-text-muted">
                {row.parsed.type}
              </span>
            </TableCell>
            <TableCell className="whitespace-nowrap font-mono text-xs">{row.parsed.tag || "—"}</TableCell>
            <TableCell className="whitespace-nowrap">{formatBytes(row.size_bytes)}</TableCell>
            <TableCell>
              <Sha256Cell query={details[i] ?? { isLoading: true }} />
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

// VersionSummaryCard is the small rollup (namespace/module/group, files
// cached, most-recently-cached, total downloads) every multi-file
// ecosystem's table sits under, replacing the generic single-row Metadata
// card for these ecosystems.
function VersionSummaryCard({
  items,
}: {
  items: { label: string; value: ReactNode; mono?: boolean }[];
}) {
  return (
    <Card className="mb-4">
      <CardTitle className="mb-3">Version Summary</CardTitle>
      <dl className="grid grid-cols-2 gap-3 text-sm sm:grid-cols-4">
        {items.map((item) => (
          <div key={item.label}>
            <dt className="text-xs uppercase tracking-wide text-text-muted">{item.label}</dt>
            <dd className={item.mono ? "break-all font-mono text-xs" : undefined}>{item.value}</dd>
          </div>
        ))}
      </dl>
    </Card>
  );
}

// HelmMechanicsBanner explains, once per Helm package page, that this
// is internal/api/oci.go's own Docker/OCI handlers under an
// ecosystem:"helm" label (docs/helm/README.md) — same digest-addressed
// manifest/blob caching, no separate Helm code path. See
// PackageDetailHelm.dc.html's identical intro card.
function HelmMechanicsBanner() {
  return (
    <Alert className="mb-4">
      <AlertDescription>
        <b className="text-text">Mechanically identical to Docker/OCI.</b> A Helm mirror is{" "}
        <code className="rounded-[var(--radius)] bg-surface-alt px-1 py-0.5 font-mono text-xs">
          internal/api/oci.go
        </code>
        &apos;s own handlers under an <code className="rounded-[var(--radius)] bg-surface-alt px-1 py-0.5 font-mono text-xs">ecosystem:&quot;helm&quot;</code>{" "}
        label — same digest-addressed manifest/blob caching, no per-layer
        history (a chart has exactly one content layer, the{" "}
        <code className="rounded-[var(--radius)] bg-surface-alt px-1 py-0.5 font-mono text-xs">.tgz</code>). Chart.yaml-derived
        fields (app version, description, maintainers, dependencies) are parsed straight off the
        config layer below the first time kurra downloads it — see Chart metadata.
      </AlertDescription>
    </Alert>
  );
}

// GroupingGapBanner flags the PyPI Files table as a client-side
// reconstruction, not real upstream grouping — see parsePyPIFilename's
// doc for the underlying gap (internal/api/pypi.go never sets Version).
function GroupingGapBanner() {
  return (
    <Alert variant="destructive" className="mb-4">
      <AlertTriangle aria-hidden="true" />
      <AlertDescription>
        <b className="text-danger">This isn't a missing layout, it's a broken one.</b> kurra's PyPI
        adapter never sets a real version on a cached file — every file is grouped by its own cache
        path instead. The table below reconstructs version groups by parsing filenames client-side;
        the real fix is teaching the adapter to set a version, which isn't done yet.
      </AlertDescription>
    </Alert>
  );
}

export function PackageDetail({
  params,
  onVersionChange,
}: {
  params: ArtifactParams;
  onVersionChange?: (version: string, path: string) => void;
}) {
  const { me } = useAuth();
  const versions = usePackageVersions(me.tenant.id, {
    ecosystem: params.ecosystem,
    name: params.name,
  });
  const versionList = versions.data?.pages.flatMap((page) => page.data) ?? [];

  // The tag a docker/helm image was actually pulled by — see
  // useOCIImageTags's doc for why this, not versionList above, is the
  // real "version" a container image has. Harmless empty result for
  // every non-OCI ecosystem. Most-recently-resolved first (see
  // ociimage.Store.ListTags's doc), so tagList[0] is a sensible default
  // the same way versionList[0] already is below.
  const tags = useOCIImageTags(me.tenant.id, { ecosystem: params.ecosystem, name: params.name });
  const tagList = tags.data?.data ?? [];
  const usingTags = tagList.length > 0;

  // A package can have thousands of cached versions — this selector is
  // how a user narrows down from "one row per package" (the browser
  // page) to a specific cached row's checksums/governance. It defaults
  // to the most-recently-resolved tag once known, falling back to the
  // most-recently-cached digest-grouped row for a repo with no known tag
  // (or any non-OCI ecosystem) — unless the URL already named a row
  // (params.version and/or params.path — checking version alone would
  // miss a direct link to a versionless ecosystem's row, npm/PyPI/
  // docker/helm, which only ever has path to name it by).
  const [selected, setSelected] = useState(
    params.version !== undefined || params.path !== undefined
      ? { version: params.version ?? "", path: params.path ?? "" }
      : undefined,
  );
  useEffect(() => {
    if (selected) return;
    // Wait to know whether a tag-based default exists before falling
    // back to versionList — picking a digest-grouped default first would
    // never get revisited once `selected` is set below.
    if (tags.isLoading) return;
    const firstTag = tagList[0];
    if (firstTag) {
      applySelection("", manifestPathPrefix + firstTag.manifest_digest);
      return;
    }
    const first = versionList[0];
    if (first) applySelection(first.version, first.path);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selected, tags.isLoading, usingTags, versionList.length]);

  function applySelection(version: string, path: string) {
    setSelected({ version, path });
    onVersionChange?.(version, path);
  }

  // The tag name to show selected in the Version dropdown — derived
  // rather than tracked in its own state, so a direct link
  // (params.path=manifests/<digest>) that happens to match a known tag
  // highlights correctly with no extra wiring. Ambiguous only when two
  // tags share a digest (e.g. "latest" and "v1.2.3" on the same image),
  // in which case either name is equally correct — picks the first.
  const manifestDigest = manifestDigestOf(selected?.path);
  const currentTag = tagList.find((t) => t.manifest_digest === manifestDigest);

  function handleTagSelect(tagName: string) {
    const tag = tagList.find((t) => t.tag === tagName);
    if (tag) applySelection("", manifestPathPrefix + tag.manifest_digest);
  }

  // Picking a version resets to that group's first (most-recently-
  // cached) row — if it turns out to have more than one platform, the
  // Platform selector below lets the user narrow further without
  // resetting the version choice. groupKeyValue is a groupKey (see its
  // doc), not necessarily a real version string.
  function handleVersionSelect(groupKeyValue: string) {
    const first = rowsForVersion(versionList, groupKeyValue)[0];
    if (first) applySelection(first.version, first.path);
  }

  function handlePlatformSelect(key: string) {
    const next = parseSelectionKey(key);
    applySelection(next.version, next.path);
  }

  // Only the rows sharing the selected group — usually one row, so the
  // Platform selector stays hidden (see its render guard below).
  const platformRows = selected ? rowsForVersion(versionList, groupKey(selected)) : [];

  const isOCI = OCI_ECOSYSTEMS.has(params.ecosystem);
  const isMultiFile = MULTI_FILE_ECOSYSTEMS.has(params.ecosystem);
  const isPyPI = params.ecosystem === "pypi";

  // PyPI's reconstructed groups (see parsePyPIFilename) — built from the
  // raw, ungrouped versionList, since groupKey's path-fallback is exactly
  // the bug this reconstruction routes around. Harmless empty arrays for
  // every other ecosystem.
  const pypiRows: PyPIRow[] = isPyPI
    ? versionList.map((v) => ({ ...v, parsed: parsePyPIFilename(params.name, lastPathSegment(v.path)) }))
    : [];
  const pypiVersions = Array.from(new Set(pypiRows.map((r) => r.parsed.version || "(unknown)")));
  const selectedPyPIVersion = selected
    ? pypiRows.find((r) => r.path === selected.path)?.parsed.version || "(unknown)"
    : "";
  const pypiGroupRows = pypiRows.filter(
    (r) => (r.parsed.version || "(unknown)") === selectedPyPIVersion,
  );

  function handlePyPIVersionSelect(version: string) {
    const first = pypiRows.find((r) => (r.parsed.version || "(unknown)") === version);
    if (first) applySelection(first.version, first.path);
  }

  // The rows (and, per row, the extra ArtifactDetail lookup for its
  // checksum — see useArtifactDetails's doc) the multi-file tables below
  // render — terraform/maven/go's real platformRows, or PyPI's
  // reconstructed group. Called unconditionally (every render, regardless
  // of ecosystem) per the rules of hooks; an empty rows array for every
  // other ecosystem is a no-op.
  const multiFileRows = isMultiFile ? platformRows : isPyPI ? pypiGroupRows : [];
  const multiFileDetails = useArtifactDetails(
    me.tenant.id,
    params.ecosystem,
    params.name,
    multiFileRows.map((r) => ({ version: r.version, path: r.path })),
  );

  // A cached SHASUMS/signature file (terraformProviderVerificationFileHandler)
  // shares its version group with the real per-platform archives but
  // carries no Platform (one pair covers every platform of a version,
  // not one — see registry.Artifact.Platform's doc) — the one thing that
  // tells them apart here. Split out of platformRows/multiFileDetails
  // (kept index-aligned via the same map) so the Platforms table/count
  // below only ever see real platform archives, and the Signature
  // verification card gets the verification files instead.
  const terraformIndexedRows = platformRows.map((row, i) => ({
    row,
    detail: multiFileDetails[i] ?? { isLoading: true },
  }));
  const terraformPlatformRows = terraformIndexedRows.filter((x) => x.row.platform);
  const terraformVerificationRows = terraformIndexedRows.filter((x) => !x.row.platform);

  const artifact = useArtifact(
    me.tenant.id,
    { ...params, version: selected?.version, path: selected?.path },
    Boolean(selected),
  );
  // A manifest's structure (its layers, or a multi-arch index's child
  // manifests) is addressed by digest, not by ArtifactSummary's
  // ecosystem/version/path shape — see useOCIManifest's doc. Enabled
  // only once a manifest row (tag or digest) is actually selected;
  // stays disabled forever for every other ecosystem.
  const manifest = useOCIManifest(
    me.tenant.id,
    { ecosystem: params.ecosystem, name: params.name, digest: manifestDigest },
    Boolean(manifestDigest),
  );
  const manifestEntries = manifest.data?.data ?? [];
  // The image's real compressed size: config blob + every layer blob,
  // per the OCI manifest itself — never the manifest JSON document's own
  // (tiny) byte count, which is all cached_artifacts.size_bytes reflects
  // for a manifest row. Stays 0 for a multi-arch index (its entries are
  // all role "manifest", one per child platform, each sized separately)
  // — there's no single "compressed size" for an index, so the Metadata
  // card below hides the field rather than showing a misleading number.
  const imageSizeBytes = manifestEntries
    .filter((e) => e.role === "config" || e.role === "layer")
    .reduce((sum, e) => sum + e.size_bytes, 0);

  // The image config blob's own digest — history is keyed by it, not by
  // the manifest digest (see OCIImageHistoryEntry's doc): a config blob's
  // "history" array is a property of its own content. Docker-only: Helm's
  // OCI config schema has no "history" field, so there's nothing to show
  // in the Chart contents table.
  const configDigest = manifestEntries.find((e) => e.role === "config")?.digest ?? "";
  // Whether this specific manifest is a Helm chart, not whether the
  // upstream's Ecosystem happens to say "helm" (params.ecosystem) — a
  // registry like ghcr.io serves both container images and Helm charts
  // under the same hostname, so an upstream commonly stays labeled
  // "docker" while still fronting real charts (see backend counterpart,
  // internal/api/oci_image_history.go's maybeRecordOCIConfigMetadata).
  // The config entry's own media type is the one signal that actually
  // tells them apart. Stays false until the manifest itself has loaded,
  // same posture as configDigest above.
  const isHelmChart = manifestEntries.some(
    (e) => e.role === "config" && e.media_type === "application/vnd.cncf.helm.config.v1+json",
  );
  // What the page actually shows as this artifact's ecosystem — usually
  // params.ecosystem (the route/upstream label), except a real Helm
  // chart pulled through a "docker"-labeled upstream, where showing
  // "docker" next to a Chart metadata card would be its own visible
  // inconsistency. No effect for any non-OCI ecosystem (isHelmChart is
  // always false there).
  const displayEcosystem = isHelmChart ? "helm" : params.ecosystem;
  const history = useOCIImageHistory(
    me.tenant.id,
    { ecosystem: params.ecosystem, name: params.name, config_digest: configDigest },
    Boolean(configDigest) && !isHelmChart,
  );
  // The history array's non-empty-layer entries line up 1:1, in order,
  // with the manifest's own layer entries (see OCIImageHistoryEntry's
  // doc) — empty_layer entries (ENV/CMD/LABEL/...) are dropped before
  // zipping, since they have no corresponding OCIManifestEntry at all.
  const layerHistoryByPosition = new Map<number, string>();
  (history.data?.data ?? [])
    .filter((h) => !h.empty_layer)
    .forEach((h, i) => layerHistoryByPosition.set(i, h.created_by));

  // history's helm-only counterpart, keyed by the same config digest —
  // see useOCIChartMetadata's doc.
  const chartMetadata = useOCIChartMetadata(
    me.tenant.id,
    { ecosystem: params.ecosystem, name: params.name, config_digest: configDigest },
    Boolean(configDigest) && isHelmChart,
  );

  // Enterprise-only automatic SBOM generation — keyed by the manifest
  // digest itself, not configDigest: an SBOM covers the whole image/
  // chart, not just its config blob. See enterprise/sbom.Trigger's doc.
  // ecosystem is params.ecosystem (the upstream's raw label), matching
  // how the backend's Trigger records it — the same choice
  // configDigest/history above already make, not displayEcosystem.
  const sbomFilter = { ecosystem: params.ecosystem, name: params.name, digest: manifestDigest };
  const sbomStatus = useSBOMStatus(me.tenant.id, sbomFilter, Boolean(manifestDigest));
  const downloadSBOM = useDownloadSBOM(me.tenant.id);
  const retrySBOM = useRetrySBOM(me.tenant.id);
  // Gated on the real resolved permission, not the display-only role
  // name — matches retryHandler's actual RequireAdminPermission check
  // (see api.ts's sbomRetry doc) exactly, including for a tenant's own
  // custom role that happens to bundle sbom:retry, not just the two
  // system roles that have it today (admin, security_manager).
  const canRetrySBOM = me.permissions.includes("sbom:retry");

  // A multi-arch index's own manifestEntries are role "manifest" — one per
  // platform, with no "config"/"layer" entries of their own to drive the
  // history column above. Clicking one of those rows expands it inline
  // by fetching *that* child's own structure+history, on the same digest-
  // keyed hooks as the top-level manifest — only one expanded at a time,
  // reset whenever the selected image itself changes so a stale child
  // doesn't linger after switching tags/digests.
  const [expandedChildDigest, setExpandedChildDigest] = useState<string | null>(null);
  useEffect(() => {
    setExpandedChildDigest(null);
  }, [manifestDigest]);
  const childManifest = useOCIManifest(
    me.tenant.id,
    { ecosystem: params.ecosystem, name: params.name, digest: expandedChildDigest ?? "" },
    Boolean(expandedChildDigest),
  );
  const childEntries = childManifest.data?.data ?? [];
  const childConfigDigest = childEntries.find((e) => e.role === "config")?.digest ?? "";
  // Same content-derived signal as isHelmChart above, applied to the
  // expanded child manifest — a multi-arch index's children are always
  // container images in practice (Helm charts don't have per-platform
  // child manifests), but this stays correct rather than assumed.
  const childIsHelmChart = childEntries.some(
    (e) => e.role === "config" && e.media_type === "application/vnd.cncf.helm.config.v1+json",
  );
  const childHistory = useOCIImageHistory(
    me.tenant.id,
    { ecosystem: params.ecosystem, name: params.name, config_digest: childConfigDigest },
    Boolean(childConfigDigest) && !childIsHelmChart,
  );
  const childLayerHistoryByPosition = new Map<number, string>();
  (childHistory.data?.data ?? [])
    .filter((h) => !h.empty_layer)
    .forEach((h, i) => childLayerHistoryByPosition.set(i, h.created_by));

  const entitlements = useEntitlements(me.organization.id);
  const setOverride = useSetGovernanceOverride(me.tenant.id);
  const clearOverride = useClearGovernanceOverride(me.tenant.id);
  const [reason, setReason] = useState("");
  const downloadArtifact = useDownloadArtifact(me.tenant.id);

  // Opens a fresh presigned url in a new tab rather than navigating the
  // console itself away — minted on click, not preloaded alongside the
  // rest of the detail page, so it's never stale by the time it's used.
  // "not_available" (see ArtifactDownload) means this tenant has no
  // S3-compatible bucket configured, or the store's copy of the blob was
  // evicted since it was catalogued — either way, a toast, not a link.
  // Takes version/path directly, not just `selected`, so the Signature
  // verification card's SHASUMS/signature rows (never the "selected" row
  // themselves) can trigger the same download flow.
  function downloadRow(version: string, path: string) {
    downloadArtifact.mutate(
      { ecosystem: params.ecosystem, name: params.name, version, path },
      {
        onSuccess: (result) => {
          if (result.status === "ok") {
            window.open(result.url, "_blank", "noopener,noreferrer");
          } else {
            toast.error(result.reason);
          }
        },
        onError: (err) => toast.error(`Couldn't get a download link: ${(err as Error).message}`),
      },
    );
  }
  function handleDownload() {
    if (!selected) return;
    downloadRow(selected.version, selected.path);
  }

  // focusGovernance is what the Actions menu's Isolate…/Blacklist… items
  // do on click — see ActionsMenu.dc.html's key: neither acts instantly
  // (a reason is required), so both just bring the Governance card's own
  // Blacklist/Isolate buttons into view and focus its reason field.
  function focusGovernance() {
    document.getElementById("governance-panel")?.scrollIntoView({ behavior: "smooth", block: "start" });
    document.getElementById("governance-reason")?.focus();
  }

  function applyDecision(decision: GovernanceDecision) {
    if (!selected) return;
    setOverride.mutate(
      { ecosystem: params.ecosystem, name: params.name, version: selected.version, decision, reason },
      {
        onSuccess: () => {
          toast.success(decision === "block" ? "Artifact blacklisted" : "Artifact isolated");
          setReason("");
        },
        onError: (err) => toast.error(`Couldn't update governance: ${(err as Error).message}`),
      },
    );
  }

  // PyPI drives its own version selector off the reconstructed groups
  // (see pypiVersions) rather than the generic groupKey-based one below —
  // groupKey's path-fallback is exactly the "one raw hash-path per file"
  // bug that reconstruction routes around.
  const versionSelector = isPyPI ? (
    <div className="mb-4 flex flex-wrap items-center gap-2">
      <Label htmlFor="version-select" className="text-xs text-text-muted">
        Version
      </Label>
      <Select
        value={selectedPyPIVersion}
        onValueChange={handlePyPIVersionSelect}
        disabled={versions.isLoading || pypiVersions.length === 0}
      >
        <SelectTrigger id="version-select" className="w-[220px]">
          <SelectValue placeholder="Select a version" />
        </SelectTrigger>
        <SelectContent>
          {pypiVersions.map((v) => (
            <SelectItem key={v} value={v}>
              {v}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
      {versions.hasNextPage && (
        <Button
          type="button"
          size="sm"
          variant="outline"
          onClick={() => versions.fetchNextPage()}
          disabled={versions.isFetchingNextPage}
        >
          {versions.isFetchingNextPage ? "Loading…" : "Load more versions"}
        </Button>
      )}
    </div>
  ) : (
    <div className="mb-4 flex flex-wrap items-center gap-2">
      <Label htmlFor="version-select" className="text-xs text-text-muted">
        {usingTags ? "Tag" : "Version"}
      </Label>
      {usingTags ? (
        // A docker/helm repo with at least one known tag — see
        // useOCIImageTags's doc for why this replaces the digest-grouped
        // selector below rather than feeding into it: a tag-addressed
        // pull was never cached, so most of these tags have no
        // ArtifactSummary row (and therefore no groupKey) at all.
        <Select
          value={currentTag?.tag ?? ""}
          onValueChange={handleTagSelect}
          disabled={tags.isLoading || tagList.length === 0}
        >
          <SelectTrigger id="version-select" className="w-[220px]">
            <SelectValue placeholder="Select a tag" />
          </SelectTrigger>
          <SelectContent>
            {tagList.map((t) => (
              <SelectItem key={t.tag} value={t.tag}>
                {t.tag}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      ) : (
        <>
          <Select
            value={selected ? groupKey(selected) : ""}
            onValueChange={handleVersionSelect}
            disabled={versions.isLoading || versionList.length === 0}
          >
            <SelectTrigger id="version-select" className="w-[220px]">
              <SelectValue placeholder="Select a version" />
            </SelectTrigger>
            <SelectContent>
              {distinctVersions(versionList).map((v) => {
                const key = groupKey(v);
                const rowsInGroup = rowsForVersion(versionList, key);
                // Terraform's SHASUMS/signature rows share a version
                // group with the real platform archives but aren't
                // platforms themselves — see terraformVerificationRows'
                // doc — so they don't count toward "(N platforms)".
                const count =
                  params.ecosystem === "terraform"
                    ? rowsInGroup.filter((r) => r.platform).length
                    : rowsInGroup.length;
                const label = versionLabel(v);
                const countNoun = params.ecosystem === "terraform" ? "platforms" : "files";
                return (
                  <SelectItem key={key} value={key}>
                    {count > 1 ? `${label} (${count} ${countNoun})` : label}
                  </SelectItem>
                );
              })}
            </SelectContent>
          </Select>

          {/* Some ecosystems cache more than one row per version —
              distinct platforms/architectures with distinct hashes, not
              distinct versions (Terraform's provider archives — see
              registry.Artifact.Platform's doc). Hidden whenever the
              selected version only has one cached row, the overwhelmingly
              common case — and always for terraform/maven/go, whose
              Platforms/Files table below already shows every row for the
              selected version at once. */}
          {platformRows.length > 1 && !isMultiFile && (
            <>
              <Label htmlFor="platform-select" className="text-xs text-text-muted">
                Platform
              </Label>
              <Select
                value={selected ? selectionKey(selected.version, selected.path) : ""}
                onValueChange={handlePlatformSelect}
              >
                <SelectTrigger id="platform-select" className="w-[220px]">
                  <SelectValue placeholder="Select a platform" />
                </SelectTrigger>
                <SelectContent>
                  {platformRows.map((v) => (
                    <SelectItem key={selectionKey(v.version, v.path)} value={selectionKey(v.version, v.path)}>
                      {platformLabel(v)}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </>
          )}
        </>
      )}

      {!usingTags && versions.hasNextPage && (
        <Button
          type="button"
          size="sm"
          variant="outline"
          onClick={() => versions.fetchNextPage()}
          disabled={versions.isFetchingNextPage}
        >
          {versions.isFetchingNextPage ? "Loading…" : "Load more versions"}
        </Button>
      )}
    </div>
  );

  if (versions.isLoading || tags.isLoading) {
    return <Skeleton className="h-64 w-full" />;
  }
  if (versionList.length === 0 && tagList.length === 0) {
    return (
      <div>
        <PageHeader title={params.name} subtitle={params.ecosystem} action={<Badge>{params.ecosystem}</Badge>} />
        <NotAvailableBanner reason="This package isn't in the cache — it may have been evicted, or never fetched." />
      </div>
    );
  }

  // A manifest row (tag or digest) only ever needs `manifest` to render
  // — `artifact` legitimately 404s for a tag-addressed pull, since
  // that's never cached, and React Query's own retry backoff otherwise
  // left `artifact.isLoading` true for several seconds after `manifest`
  // had already resolved, stranding the whole page on this skeleton the
  // entire time (see the manifestDigest-degrades-gracefully comment
  // below — `a` is already optional throughout that branch, so there's
  // nothing further downstream actually waiting on `artifact` to
  // settle). Every other row still gates on `artifact` exactly as
  // before.
  if (!selected || (!manifestDigest && artifact.isLoading) || (manifestDigest && manifest.isLoading)) {
    return (
      <div>
        <PageHeader title={params.name} subtitle={params.ecosystem} action={<Badge>{params.ecosystem}</Badge>} />
        {versionSelector}
        <Skeleton className="h-64 w-full" />
      </div>
    );
  }
  // A manifest row (tag or digest) degrades gracefully instead of
  // bailing out here — see manifestDigest's doc: a tag-addressed pull is
  // never cached, so `artifact` legitimately finds nothing for most
  // real-world images, but there's still a real tag/digest/layers view
  // to render from `manifest` below. Every other row has no such
  // fallback source, so keeps today's exact "not in cache" behavior.
  if (!manifestDigest && (artifact.isError || !artifact.data)) {
    return (
      <div>
        <PageHeader title={params.name} subtitle={params.ecosystem} action={<Badge>{params.ecosystem}</Badge>} />
        {versionSelector}
        <NotAvailableBanner reason="This artifact isn't in the cache — it may have been evicted, or never fetched." />
      </div>
    );
  }

  // Defined for every ecosystem but a manifest row where kurra never
  // durably cached the bytes (see manifestDigest's doc above) — the
  // guard just above only bails out on a missing `a` for a *non*-
  // manifest row, so downstream rendering has to treat `a` as optional.
  const a = artifact.data;

  return (
    <div>
      <PageHeader
        title={a?.name ?? params.name}
        subtitle={
          currentTag
            ? `${displayEcosystem} · ${currentTag.tag}`
            : a?.version
              ? // Go modules' real Version already carries its own "v"
              // prefix (e.g. "v0.9.1") — every other ecosystem that sets
              // one doesn't, so only add it when it isn't there already.
              `${displayEcosystem} · ${a.version.startsWith("v") ? a.version : `v${a.version}`}`
              : displayEcosystem
        }
        action={
          <div className="flex items-center gap-2">
            <ActionsMenu
              onDownload={handleDownload}
              downloadPending={downloadArtifact.isPending}
              downloadDisabled={downloadArtifact.isPending || !a}
              downloadTitle={!a ? "This image was pulled by tag and was never stored — nothing to download." : undefined}
              onIsolate={focusGovernance}
              onBlacklist={focusGovernance}
            />
            <Badge>{displayEcosystem}</Badge>
          </div>
        }
      />

      {isPyPI && <GroupingGapBanner />}
      {isHelmChart && <HelmMechanicsBanner />}
      {versionSelector}

      {/* Three distinct shapes below, one per set of wireframes — not a
          single generic layout with parts hidden: PackageDetailOCI.dc.html/
          PackageDetailHelm.dc.html merge identity+size+checksum into one
          Metadata card followed by Layers/Chart contents, no separate
          "Image" card; PackageDetailTerraform/Maven/Go.dc.html are single-
          column (no Vulnerabilities/Attestations — a multi-file table
          doesn't have one row's scan result to show); everything else
          (PackageDetail.dc.html, and PyPI's reconstruction of it) keeps
          the original two-card grid. */}
      {isMultiFile ? (
        <div className="space-y-4">
          <VersionSummaryCard
            items={[
              {
                label:
                  params.ecosystem === "terraform"
                    ? "Namespace"
                    : params.ecosystem === "go"
                      ? "Module"
                      : "Group : Artifact",
                value: params.ecosystem === "terraform" ? params.name.split("/")[0] : params.name,
                mono: params.ecosystem !== "terraform",
              },
              {
                label: "Files cached",
                value:
                  params.ecosystem === "go"
                    ? `${platformRows.length} of 3`
                    : `${platformRows.length} cached`,
              },
              {
                label: "Most recently cached",
                value: platformRows.length ? (
                  <LocalDateTime
                    iso={platformRows.reduce(
                      (latest, r) => (r.cached_at > latest ? r.cached_at : latest),
                      "",
                    )}
                  />
                ) : (
                  "—"
                ),
              },
              {
                label: "Total downloads",
                value: platformRows.reduce((sum, r) => sum + r.download_count, 0).toLocaleString(),
              },
            ]}
          />
          <Card>
            <CardTitle className="mb-3">{params.ecosystem === "terraform" ? "Platforms" : "Files"}</CardTitle>
            {params.ecosystem === "terraform" && (
              <TerraformPlatformsTable
                rows={terraformPlatformRows.map((x) => x.row)}
                details={terraformPlatformRows.map((x) => x.detail)}
                selected={selected}
                onSelect={applySelection}
              />
            )}
            {params.ecosystem === "maven" && (
              <MavenFilesTable
                rows={platformRows}
                details={multiFileDetails}
                selected={selected}
                onSelect={applySelection}
              />
            )}
            {params.ecosystem === "go" && (
              <GoFilesTable
                rows={platformRows}
                details={multiFileDetails}
                selected={selected}
                onSelect={applySelection}
              />
            )}
          </Card>
          {params.ecosystem === "terraform" && a && (
            <Card>
              <CardTitle className="mb-3">Signature Verification</CardTitle>
              {a.attestations.status === "verified" ? (
                <>
                  <Alert>
                    <AlertDescription>
                      <div className="flex items-center gap-2">
                        <Badge variant="success">Verified</Badge>
                        <span className="text-text-muted">
                          {renderAttestationReason(a.attestations.reason)}
                        </span>
                      </div>
                    </AlertDescription>
                  </Alert>
                  {a.attestations.signing_key && (
                    <SigningKeyPanel signingKey={a.attestations.signing_key} />
                  )}
                </>
              ) : (
                <NotAvailableBanner reason={a.attestations.reason} />
              )}
              {/* SHASUMS + its detached GPG signature, cached the same
                  way the provider zip is (terraformProviderVerificationFileHandler)
                  — shown for completeness once kurra has actually seen a
                  request for this version's download-metadata, same
                  "nothing to show until something's warmed the cache"
                  posture as everything else on this page. Absent (not a
                  loading state) until then. */}
              {terraformVerificationRows.length > 0 && (
                <div className="mt-3 space-y-2">
                  {terraformVerificationRows.map(({ row, detail }) => (
                    <VerificationFileRow
                      key={row.path}
                      row={row}
                      detail={detail}
                      onDownload={() => downloadRow(row.version, row.path)}
                    />
                  ))}
                </div>
              )}
            </Card>
          )}
        </div>
      ) : isOCI ? (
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
                                    ? () => setExpandedChildDigest(expanded ? null : e.digest)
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
                                    {childManifest.isLoading ? (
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
                  <NotAvailableBanner reason={a.vulnerabilities.reason} />
                </Card>
                <Card>
                  <CardTitle className="mb-3">Attestations</CardTitle>
                  <NotAvailableBanner reason={a.attestations.reason} />
                </Card>
              </>
            )}
          </div>
        </div>
      ) : (
        <div className={isPyPI ? "grid gap-4 lg:grid-cols-[1.35fr_0.65fr]" : "grid gap-4 lg:grid-cols-[1.1fr_0.9fr]"}>
          <div className="min-w-0 space-y-4">
            {isPyPI && (
              <Card>
                <CardTitle className="mb-3">Files</CardTitle>
                <PyPIFilesTable
                  rows={pypiGroupRows}
                  details={multiFileDetails}
                  selected={selected}
                  onSelect={applySelection}
                />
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
                  <NotAvailableBanner reason={a.vulnerabilities.reason} />
                </Card>
                <Card>
                  <CardTitle className="mb-3">Attestations</CardTitle>
                  <NotAvailableBanner reason={a.attestations.reason} />
                </Card>
              </>
            )}
          </div>
        </div>
      )}

      {a && (
        <div id="governance-panel" className="mt-4">
          <EnterprisePanel
            title="Governance"
            description="Blacklist or isolate this artifact to stop it being served further."
            unlocked={entitlements.data?.artifact_governance}
            loading={entitlements.isLoading}
            upsell="Upgrade to block or quarantine individual artifacts."
          >
            <div className="flex items-center gap-2">
              <span className="text-sm text-text-muted">Status:</span>
              <Badge variant={GOVERNANCE_BADGE_VARIANT[a.governance.decision]}>
                {a.governance.decision}
              </Badge>
              {a.governance.reasons && a.governance.reasons.length > 0 && (
                <span className="text-sm text-text-muted">
                  — {a.governance.reasons.join("; ")}
                </span>
              )}
            </div>

            {a.governance.decision === "allow" ? (
              <div className="mt-3 flex flex-wrap items-end gap-2">
                <div className="min-w-[200px] flex-1">
                  <Label htmlFor="governance-reason" className="text-xs">
                    Reason
                  </Label>
                  <Input
                    id="governance-reason"
                    value={reason}
                    onChange={(e) => setReason(e.target.value)}
                    placeholder="Why is this being flagged?"
                  />
                </div>
                <Button
                  variant="destructive"
                  size="sm"
                  disabled={setOverride.isPending}
                  onClick={() => applyDecision("block")}
                >
                  Blacklist
                </Button>
                <Button
                  variant="outline"
                  size="sm"
                  disabled={setOverride.isPending}
                  onClick={() => applyDecision("quarantine")}
                >
                  Isolate
                </Button>
              </div>
            ) : (
              <div className="mt-3 flex flex-wrap gap-2">
                {/* Isolated stays reversible/reviewable — Escalate turns a
                    pending quarantine into a permanent blacklist once
                    review confirms it's bad. A blacklisted artifact only
                    ever offers Clear (undoing a mistaken call), since
                    Block is already the permanent decision. See
                    screens/governance.tsx, the tenant-wide version of
                    this same pair of actions. */}
                {a.governance.decision === "quarantine" && (
                  <Button
                    variant="destructive"
                    size="sm"
                    disabled={setOverride.isPending}
                    onClick={() =>
                      setOverride.mutate(
                        {
                          ecosystem: params.ecosystem,
                          name: params.name,
                          version: selected.version,
                          decision: "block",
                          // Carries the original isolate reason forward
                          // rather than the (empty, not rendered in this
                          // branch) reason input — applyDecision's reason
                          // state is for the initial set only.
                          reason: a.governance.reasons?.join("; ") ?? "",
                        },
                        {
                          onSuccess: () => toast.success("Artifact escalated to blacklist"),
                          onError: (err) =>
                            toast.error(`Couldn't escalate: ${(err as Error).message}`),
                        },
                      )
                    }
                  >
                    Escalate to blacklist
                  </Button>
                )}
                <ConfirmDeleteDialog
                  trigger={
                    <Button variant="outline" size="sm">
                      Clear override
                    </Button>
                  }
                  title="Clear governance override"
                  description={`This allows ${a.name} v${a.version} to be served again.`}
                  confirmLabel="Clear"
                  pending={clearOverride.isPending}
                  onConfirm={() =>
                    clearOverride.mutate(
                      { ecosystem: params.ecosystem, name: params.name, version: selected.version },
                      {
                        onSuccess: () => toast.success("Governance override cleared"),
                        onError: (err) =>
                          toast.error(`Couldn't clear override: ${(err as Error).message}`),
                      },
                    )
                  }
                />
              </div>
            )}
          </EnterprisePanel>
        </div>
      )}

      {/* Read-only, unlike Governance above — reputation is a live,
          unreviewed heuristic guess with no persisted row and no
          override endpoint (see
          the reputation verdict plan), so
          there's nothing here to Blacklist/Isolate/Clear the way
          Governance's own stored decision has. Absent entirely (not
          just empty) for a caller without governance:read — see
          lookupArtifactHandler — so no separate permission check is
          needed here. */}
      {a?.reputation && (
        <div id="reputation-panel" className="mt-4">
          <EnterprisePanel
            title="Reputation"
            description="Automated name-similarity check against well-known package names."
            unlocked={entitlements.data?.typosquat_detection}
            loading={entitlements.isLoading}
            upsell="Upgrade to detect typosquatting and name-abuse risk automatically."
          >
            {a.reputation.status === "evaluated" ? (
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-sm text-text-muted">Status:</span>
                <Badge variant={REPUTATION_BADGE_VARIANT[a.reputation.decision]}>
                  {a.reputation.decision}
                </Badge>
                {/* Not a confirmed verdict, deliberately: the detector
                    has a real false-positive rate and no manual
                    review/appeal path exists yet — see the plan's
                    "What this plan does not decide" for why this exact
                    copy is a product/legal call, not an engineering
                    one, and why "allow" still shouldn't read as
                    "confirmed clean" (some ecosystems have no
                    popularity data to compare against at all). */}
                <span className="text-xs text-text-muted">
                  Automated flag — not a confirmed verdict
                </span>
                {a.reputation.reasons && a.reputation.reasons.length > 0 && (
                  <span className="text-sm text-text-muted">
                    — {a.reputation.reasons.join("; ")}
                  </span>
                )}
              </div>
            ) : (
              <span className="text-sm text-text-muted">
                {a.reputation.status === "error"
                  ? "Reputation check temporarily unavailable."
                  : a.reputation.reason}
              </span>
            )}
          </EnterprisePanel>
        </div>
      )}
    </div>
  );
}
