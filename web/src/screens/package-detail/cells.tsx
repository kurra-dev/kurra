import type { ReactNode } from "react";
import { Copy } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { LocalDate, LocalDateTime } from "@/components/local-time";
import type { ArtifactDetail, ArtifactSummary, SigningKey } from "@/lib/types";
import { lastPathSegment, truncateHash } from "./format";

export function ChecksumRow({ label, value }: { label: string; value: string }) {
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

export type FileDetailsQuery = { data?: ArtifactDetail; isLoading: boolean };

// Sha256Cell renders one multi-file table row's checksum — sourced from
// useArtifactDetails, one extra per-row lookup, since ArtifactSummary (the
// list/versions rows the table is otherwise built from) never carries
// checksums, only a single fully-looked-up ArtifactDetail row does.
export function Sha256Cell({ query }: { query: FileDetailsQuery }) {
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
export function renderAttestationReason(reason: string): ReactNode {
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
export function AttestationCell({ query }: { query: FileDetailsQuery }) {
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
export function SigningKeyPanel({ signingKey }: { signingKey: SigningKey }) {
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

// VerificationFileRow shows one cached SHASUMS/signature file (see
// terraformProviderVerificationFileHandler's doc) in the Signature
// verification card — filename, its own sha256 (of the file kurra
// cached, not a claim about what it verifies), and a download link.
// Same layout/actions as ChecksumRow's copy button, download instead of
// copy since there's a real cached blob behind it, not just a hash
// string.
export function VerificationFileRow({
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
